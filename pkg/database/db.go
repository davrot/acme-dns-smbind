package database

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "github.com/glebarez/go-sqlite"
	_ "github.com/lib/pq"

	"go.uber.org/zap"

	"github.com/joohoi/acme-dns/pkg/acmedns"
)

type acmednsdb struct {
	DB     *sql.DB
	Mutex  sync.RWMutex
	Logger *zap.SugaredLogger
	Config *acmedns.AcmeDnsConfig
}

// DBVersion shows the database version this code uses. This is used for update checks.
var DBVersion = 1

// dbDefaultTimeout bounds every database operation. Without it, a single stalled
// query (e.g. a Postgres connection silently dropped by a stateful firewall, or a
// locked SQLite file) blocks forever while holding the shared lock, freezing the
// DNS hot path and leaking a goroutine per query until the process is OOM-killed.
const dbDefaultTimeout = 20 * time.Second

// dbReadTimeout bounds the DNS hot-path read (GetTXTForDomain). It is deliberately
// much shorter than dbDefaultTimeout: a DNS resolver abandons the query within a
// few seconds, so a 20s ceiling only lets a stalled connection pin a worker long
// after the client has given up. Failing fast frees the connection and prevents
// the goroutine pileup that bounded-but-still-slow reads would otherwise cause.
const dbReadTimeout = 5 * time.Second

var acmeTable = `
	CREATE TABLE IF NOT EXISTS acmedns(
		Name TEXT,
		Value TEXT
	);`

var txtTable = `
    CREATE TABLE IF NOT EXISTS txt(
		Subdomain TEXT NOT NULL,
		Value   TEXT NOT NULL DEFAULT '',
		LastUpdate INT
	);`

var txtTablePG = `
    CREATE TABLE IF NOT EXISTS txt(
		rowid SERIAL,
		Subdomain TEXT NOT NULL,
		Value   TEXT NOT NULL DEFAULT '',
		LastUpdate INT
	);`

// txtIndex backs the DNS hot-path lookup (SELECT ... FROM txt WHERE Subdomain=$1).
// Without it every DNS query is a full table scan whose latency grows with the
// number of registered accounts, eventually crossing the read timeout under load.
// CREATE INDEX IF NOT EXISTS is idempotent and valid for both SQLite and
// PostgreSQL, so existing deployments gain the index on the next startup with no
// explicit migration step.
var txtIndex = `
	CREATE INDEX IF NOT EXISTS idx_txt_subdomain ON txt (Subdomain);`

// getSQLiteStmt replaces all PostgreSQL prepared statement placeholders (eg. $1, $2) with SQLite variant "?"
func getSQLiteStmt(s string) string {
	re, _ := regexp.Compile(`\$[0-9]`)
	return re.ReplaceAllString(s, "?")
}

// sqliteBusyTimeout is appended to the sqlite connection string unless it
// already sets busy_timeout. Without it a write fails immediately with
// SQLITE_BUSY when another process (e.g. a backup job) holds a lock on the
// database file (upstream acme-dns#451).
const sqliteBusyTimeout = "_pragma=busy_timeout(5000)"

// sqliteConnection returns the connection string with a default busy_timeout
// pragma appended, unless the string already sets one.
func sqliteConnection(connection string) string {
	if strings.Contains(strings.ToLower(connection), "busy_timeout") {
		return connection
	}
	if strings.Contains(connection, "?") {
		return connection + "&" + sqliteBusyTimeout
	}
	return connection + "?" + sqliteBusyTimeout
}

func Init(config *acmedns.AcmeDnsConfig, logger *zap.SugaredLogger) (acmedns.AcmednsDB, error) {
	var d = &acmednsdb{Config: config, Logger: logger}
	d.Mutex.Lock()
	defer d.Mutex.Unlock()

	if config.Database.Engine == "sqlite3" {
		logger.Warn("DB: sqlite3 engine has been replaced by the sqlite engine. Please update your config")
		config.Database.Engine = "sqlite"
	}

	connection := config.Database.Connection
	if config.Database.Engine == "sqlite" {
		connection = sqliteConnection(connection)
	}
	db, err := sql.Open(config.Database.Engine, connection)
	if err != nil {
		return d, err
	}
	d.DB = db
	// Bound the connection pool. SQLite (file or :memory:) is not safe for
	// concurrent writers, so pin it to a single connection — this serializes
	// access at the pool level, which is the job the global mutex used to do.
	// For other engines, recycle connections so a silently-dropped TCP
	// connection is never reused for a query that would then block forever.
	if config.Database.Engine == "sqlite" {
		d.DB.SetMaxOpenConns(1)
	} else {
		d.DB.SetMaxOpenConns(10)
		d.DB.SetMaxIdleConns(2)
		d.DB.SetConnMaxLifetime(5 * time.Minute)
		// Recycle idle connections quickly so a silently-dropped TCP connection is
		// retired within a minute instead of lingering until ConnMaxLifetime and
		// stalling the next query that borrows it.
		d.DB.SetConnMaxIdleTime(1 * time.Minute)
	}
	// Check version first to try to catch old versions without version string
	var versionString string
	_ = d.DB.QueryRow("SELECT Value FROM acmedns WHERE Name='db_version'").Scan(&versionString)
	if versionString == "" {
		versionString = "0"
	}
	_, _ = d.DB.Exec(acmeTable)
	if config.Database.Engine == "sqlite" {
		_, _ = d.DB.Exec(txtTable)
	} else {
		_, _ = d.DB.Exec(txtTablePG)
	}
	_, _ = d.DB.Exec(txtIndex)
	// If everything is fine, handle db upgrade tasks
	if err == nil {
		err = d.checkDBUpgrades(versionString)
	}
	// The legacy records table was the credential store for the removed
	// API-key auth. Drop it on every startup so no deployment keeps a copy
	// of those credentials (idempotent; a no-op if it never existed).
	if err == nil {
		if _, derr := d.DB.Exec("DROP TABLE IF EXISTS records"); derr != nil {
			d.Logger.Warnw("Could not drop legacy records table",
				"error", derr.Error())
		}
	}
	if err == nil {
		if versionString == "0" {
			// No errors so we should now be in version 1
			insversion := fmt.Sprintf("INSERT INTO acmedns (Name, Value) values('db_version', '%d')", DBVersion)
			_, err = db.Exec(insversion)
		}
	}
	return d, err
}

func (d *acmednsdb) checkDBUpgrades(versionString string) error {
	var err error
	version, err := strconv.Atoi(versionString)
	if err != nil {
		return err
	}
	if version != DBVersion {
		return d.handleDBUpgrades(version)
	}
	return nil

}

func (d *acmednsdb) handleDBUpgrades(version int) error {
	if version == 0 {
		return d.handleDBUpgradeTo1()
	}
	return nil
}

func (d *acmednsdb) handleDBUpgradeTo1() error {
	// The records table (the legacy user-credential store) only exists on
	// old databases. Fresh installs no longer create it and have nothing to
	// migrate.
	hasRecords, err := d.hasTable("records")
	if err != nil {
		return err
	}
	if !hasRecords {
		// Fresh install: just record the new version.
		_, err = d.DB.Exec("UPDATE acmedns SET Value='1' WHERE Name='db_version'")
		return err
	}

	var subdomains []string
	rows, err := d.DB.Query("SELECT Subdomain FROM records")
	if err != nil {
		d.Logger.Errorw("Error in DB upgrade",
			"error", err.Error())
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var subdomain string
		err = rows.Scan(&subdomain)
		if err != nil {
			d.Logger.Errorw("Error in DB upgrade while reading values",
				"error", err.Error())
			return err
		}
		subdomains = append(subdomains, subdomain)
	}
	err = rows.Err()
	if err != nil {
		d.Logger.Errorw("Error in DB upgrade while reading values",
			"error", err.Error())
		return err
	}
	tx, err := d.DB.Begin()
	// Rollback if errored, commit if not
	defer func() {
		if err != nil {
			_ = tx.Rollback()
			return
		}
		_ = tx.Commit()
	}()
	_, _ = tx.Exec("DELETE FROM txt")
	for _, subdomain := range subdomains {
		if subdomain != "" {
			// Insert one row for each subdomain to txt table
			if _, err = tx.Exec("INSERT INTO txt (Subdomain, LastUpdate) values($1, 0)", subdomain); err != nil {
				d.Logger.Errorw("Error in DB upgrade while inserting values",
					"error", err.Error())
				return err
			}
		}
	}
	// The records table was the credential store for the removed API-key
	// auth; drop it now that its data has been migrated to txt.
	if _, err = tx.Exec("DROP TABLE IF EXISTS records"); err != nil {
		d.Logger.Errorw("Error in DB upgrade while dropping records table",
			"error", err.Error())
		return err
	}
	_, err = tx.Exec("UPDATE acmedns SET Value='1' WHERE Name='db_version'")
	return err
}

// hasTable reports whether a table exists in the database.
func (d *acmednsdb) hasTable(name string) (bool, error) {
	var n string
	var err error
	if d.Config.Database.Engine == "sqlite" {
		err = d.DB.QueryRow("SELECT name FROM sqlite_master WHERE type='table' AND name=?", name).Scan(&n)
	} else {
		err = d.DB.QueryRow("SELECT tablename FROM pg_catalog.pg_tables WHERE tablename=$1", name).Scan(&n)
	}
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

func (d *acmednsdb) GetTXTForDomain(domain string) ([]string, error) {
	d.Mutex.RLock()
	defer d.Mutex.RUnlock()
	ctx, cancel := context.WithTimeout(context.Background(), dbReadTimeout)
	defer cancel()
	domain = acmedns.SanitizeString(domain)
	var txts []string
	getSQL := `
	SELECT Value FROM txt WHERE Subdomain=$1 LIMIT 2
	`
	if d.Config.Database.Engine == "sqlite" {
		getSQL = getSQLiteStmt(getSQL)
	}

	sm, err := d.DB.PrepareContext(ctx, getSQL)
	if err != nil {
		return txts, err
	}
	defer sm.Close()
	rows, err := sm.QueryContext(ctx, domain)
	if err != nil {
		return txts, err
	}
	defer rows.Close()

	for rows.Next() {
		var rtxt string
		err = rows.Scan(&rtxt)
		if err != nil {
			return txts, err
		}
		txts = append(txts, rtxt)
	}
	return txts, nil
}

func (d *acmednsdb) Update(a acmedns.ACMETxtPost) error {
	d.Mutex.Lock()
	defer d.Mutex.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), dbDefaultTimeout)
	defer cancel()
	var err error
	// Data in a is already sanitized
	timenow := time.Now().Unix()

	updSQL := `
	UPDATE txt SET Value=$1, LastUpdate=$2
	WHERE Subdomain=$3
	`
	if d.Config.Database.Engine == "sqlite" {
		updSQL = getSQLiteStmt(updSQL)
	}

	sm, err := d.DB.PrepareContext(ctx, updSQL)
	if err != nil {
		return err
	}
	defer sm.Close()
	res, err := sm.ExecContext(ctx, a.Value, timenow, a.Subdomain)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n > 0 {
		return nil
	}
	// No row for this subdomain yet (registration no longer pre-creates
	// records), so insert one.
	insSQL := `
	INSERT INTO txt (Subdomain, Value, LastUpdate) values($1, $2, $3)
	`
	if d.Config.Database.Engine == "sqlite" {
		insSQL = getSQLiteStmt(insSQL)
	}
	ism, err := d.DB.PrepareContext(ctx, insSQL)
	if err != nil {
		return err
	}
	defer ism.Close()
	_, err = ism.ExecContext(ctx, a.Subdomain, a.Value, timenow)
	return err
}

func (d *acmednsdb) Close() {
	d.DB.Close()
}

func (d *acmednsdb) GetBackend() *sql.DB {
	return d.DB
}

func (d *acmednsdb) SetBackend(backend *sql.DB) {
	d.DB = backend
}
