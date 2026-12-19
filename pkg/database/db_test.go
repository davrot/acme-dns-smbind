package database

import (
	"database/sql"
	"database/sql/driver"
	"errors"
	"testing"

	"github.com/erikstmartin/go-testdb"
	"go.uber.org/zap"

	"github.com/joohoi/acme-dns/pkg/acmedns"
)

type testResult struct {
	lastID       int64
	affectedRows int64
}

func (r testResult) LastInsertId() (int64, error) {
	return r.lastID, nil
}

func (r testResult) RowsAffected() (int64, error) {
	return r.affectedRows, nil
}

func fakeConfigAndLogger() (acmedns.AcmeDnsConfig, *zap.SugaredLogger) {
	c := acmedns.AcmeDnsConfig{}
	c.Database.Engine = "sqlite"
	c.Database.Connection = ":memory:"
	l := zap.NewNop().Sugar()
	return c, l
}

func fakeDB() acmedns.AcmednsDB {
	conf, logger := fakeConfigAndLogger()
	db, _ := Init(&conf, logger)
	return db
}

func TestUpdateCreatesMissingRow(t *testing.T) {
	// Without registration, the first update for a subdomain must create
	// its txt row (upsert).
	DB := fakeDB()
	validTXT := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	if err := DB.Update(acmedns.ACMETxtPost{Subdomain: "abc123", Value: validTXT}); err != nil {
		t.Errorf("Update failed, got error: [%v]", err)
	}
	got, err := DB.GetTXTForDomain("abc123")
	if err != nil {
		t.Errorf("GetTXTForDomain failed, got error: [%v]", err)
	}
	if len(got) != 1 || got[0] != validTXT {
		t.Errorf("Expected [ %q ] after first update, got [ %v ]", validTXT, got)
	}
}

func TestUpdateOverwritesExistingRow(t *testing.T) {
	DB := fakeDB()
	txtval1 := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	txtval2 := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb2"

	if err := DB.Update(acmedns.ACMETxtPost{Subdomain: "abc123", Value: txtval1}); err != nil {
		t.Errorf("Update failed, got error: [%v]", err)
	}
	if err := DB.Update(acmedns.ACMETxtPost{Subdomain: "abc123", Value: txtval2}); err != nil {
		t.Errorf("Update failed, got error: [%v]", err)
	}
	got, err := DB.GetTXTForDomain("abc123")
	if err != nil {
		t.Errorf("GetTXTForDomain failed, got error: [%v]", err)
	}
	if len(got) != 1 || got[0] != txtval2 {
		t.Errorf("Expected [ %q ] after second update, got [ %v ]", txtval2, got)
	}
}

func TestGetTXTForDomain(t *testing.T) {
	DB := fakeDB()
	txtval := "___validation_token_received_from_the_ca___"
	if err := DB.Update(acmedns.ACMETxtPost{Subdomain: "abc123", Value: txtval}); err != nil {
		t.Errorf("Update failed, got error: [%v]", err)
	}

	domainSlice, err := DB.GetTXTForDomain("abc123")
	if err != nil {
		t.Errorf("Could not get TXT for domain, got error [%v]", err)
	}
	if len(domainSlice) == 0 {
		t.Errorf("No rows returned for GetTXTForDomain [abc123]")
	}
	found := false
	for _, v := range domainSlice {
		if v == txtval {
			found = true
		}
	}
	if !found {
		t.Errorf("No TXT value found for %q", txtval)
	}

	// Not found
	notfound, _ := DB.GetTXTForDomain("does-not-exist")
	if len(notfound) > 0 {
		t.Errorf("No records should be returned.")
	}
}

func TestPrepareErrors(t *testing.T) {
	DB := fakeDB()
	tdb, err := sql.Open("testdb", "")
	if err != nil {
		t.Errorf("Got error: %v", err)
	}
	oldDb := DB.GetBackend()
	DB.SetBackend(tdb)
	defer DB.SetBackend(oldDb)
	defer testdb.Reset()

	_, err = DB.GetTXTForDomain("abc123")
	if err == nil {
		t.Errorf("Expected error, but didn't get one")
	}

	err = DB.Update(acmedns.ACMETxtPost{Subdomain: "abc123", Value: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"})
	if err == nil {
		t.Errorf("Expected error, but didn't get one")
	}
}

func TestQueryExecErrors(t *testing.T) {
	DB := fakeDB()
	testdb.SetExecWithArgsFunc(func(query string, args []driver.Value) (result driver.Result, err error) {
		return testResult{1, 0}, errors.New("Prepared query error")
	})

	testdb.SetQueryWithArgsFunc(func(query string, args []driver.Value) (result driver.Rows, err error) {
		columns := []string{"Value"}
		return testdb.RowsFromSlice(columns, [][]driver.Value{}), errors.New("Prepared query error")
	})

	defer testdb.Reset()

	tdb, err := sql.Open("testdb", "")
	if err != nil {
		t.Errorf("Got error: %v", err)
	}
	oldDb := DB.GetBackend()

	DB.SetBackend(tdb)
	defer DB.SetBackend(oldDb)

	_, err = DB.GetTXTForDomain("abc123")
	if err == nil {
		t.Errorf("Expected error from exec in GetByDomain, but got none")
	}

	// The upsert insert must surface exec errors as well.
	err = DB.Update(acmedns.ACMETxtPost{Subdomain: "abc123", Value: "xxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx"})
	if err == nil {
		t.Errorf("Expected error from exec in Update, but got none")
	}
}

func TestQueryScanErrors(t *testing.T) {
	DB := fakeDB()

	testdb.SetExecWithArgsFunc(func(query string, args []driver.Value) (result driver.Result, err error) {
		return testResult{1, 0}, errors.New("Prepared query error")
	})

	testdb.SetQueryWithArgsFunc(func(query string, args []driver.Value) (result driver.Rows, err error) {
		columns := []string{"Value", "Extra"}
		resultrows := "this value"
		return testdb.RowsFromCSVString(columns, resultrows), nil
	})

	defer testdb.Reset()
	tdb, err := sql.Open("testdb", "")
	if err != nil {
		t.Errorf("Got error: %v", err)
	}
	oldDb := DB.GetBackend()

	DB.SetBackend(tdb)
	defer DB.SetBackend(oldDb)

	_, err = DB.GetTXTForDomain("abc123")
	if err == nil {
		t.Errorf("Expected error from scan in, but got none")
	}
}

func TestBadDBValues(t *testing.T) {
	DB := fakeDB()

	testdb.SetQueryWithArgsFunc(func(query string, args []driver.Value) (result driver.Rows, err error) {
		columns := []string{"Value", "Extra"}
		resultrows := "invalid,invalid"
		return testdb.RowsFromCSVString(columns, resultrows), nil
	})

	defer testdb.Reset()
	tdb, err := sql.Open("testdb", "")
	if err != nil {
		t.Errorf("Got error: %v", err)
	}
	oldDb := DB.GetBackend()

	DB.SetBackend(tdb)
	defer DB.SetBackend(oldDb)

	_, err = DB.GetTXTForDomain("abc123")
	if err == nil {
		t.Errorf("Expected error from scan in GetByDomain, but got none")
	}
}

func TestTXTSubdomainIndex(t *testing.T) {
	// The DNS hot path filters txt rows by Subdomain on every query; without this
	// index the lookup degrades to a full table scan as registrations grow.
	DB := fakeDB()
	backend := DB.GetBackend()
	var name string
	err := backend.QueryRow(
		"SELECT name FROM sqlite_master WHERE type='index' AND name='idx_txt_subdomain'").Scan(&name)
	if err != nil {
		t.Errorf("Expected idx_txt_subdomain index to exist after Init, got error [%v]", err)
	}
	if name != "idx_txt_subdomain" {
		t.Errorf("Expected index name [idx_txt_subdomain], got [%s]", name)
	}
}

func TestRecordsTableDropped(t *testing.T) {
	// The legacy credential store must not survive a startup.
	DB := fakeDB()
	backend := DB.GetBackend()
	var name string
	err := backend.QueryRow(
		"SELECT name FROM sqlite_master WHERE type='table' AND name='records'").Scan(&name)
	if err == sql.ErrNoRows {
		return // good: table does not exist
	}
	if err != nil {
		t.Fatalf("unexpected error checking for records table: [%v]", err)
	}
	t.Errorf("legacy records table still exists after Init")
}
