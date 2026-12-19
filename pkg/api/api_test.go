package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/joohoi/acme-dns/pkg/acmedns"
	"github.com/joohoi/acme-dns/pkg/database"
	"github.com/joohoi/acme-dns/pkg/nameserver"

	"github.com/DATA-DOG/go-sqlmock"
	"github.com/caddyserver/certmagic"
	"github.com/gavv/httpexpect"
	"github.com/julienschmidt/httprouter"
	"github.com/rs/cors"
	"go.uber.org/zap"
)

func fakeConfigAndLogger() (acmedns.AcmeDnsConfig, *zap.SugaredLogger) {
	c := acmedns.AcmeDnsConfig{}
	c.Database.Engine = "sqlite"
	c.Database.Connection = ":memory:"
	c.General.Domain = "auth.example.org"
	c.Smbind.URL = "http://127.0.0.1:1/src/main.php" // overridden per test
	l := zap.NewNop().Sugar()
	return c, l
}

// noAuth writes the decoded update to context without performing the smbind
// permission check. Test-only helper to exercise the DB error path of
// webUpdatePost in isolation.
func noAuth(update httprouter.Handle) httprouter.Handle {
	return func(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
		postData := acmedns.ACMETxtPost{}
		dec := json.NewDecoder(r.Body)
		_ = dec.Decode(&postData)
		ctx := context.WithValue(r.Context(), ACMETxtKey, postData)
		update(w, r.WithContext(ctx), p)
	}
}

func getExpect(t *testing.T, server *httptest.Server) *httpexpect.Expect {
	return httpexpect.WithConfig(httpexpect.Config{
		BaseURL:  server.URL,
		Reporter: httpexpect.NewAssertReporter(t),
		Printers: []httpexpect.Printer{
			httpexpect.NewCurlPrinter(t),
			httpexpect.NewDebugPrinter(t, true),
		},
	})
}

func setupRouter(debug bool, noauth bool) (http.Handler, AcmednsAPI, acmedns.AcmednsDB) {
	api := httprouter.New()
	config, logger := fakeConfigAndLogger()
	config.API.Domain = ""
	config.API.Port = "8080"
	config.API.TLS = acmedns.ApiTlsProviderNone
	config.API.CorsOrigins = []string{"*"}

	db, _ := database.Init(&config, logger)
	errChan := make(chan error, 1)
	adnsapi := Init(&config, db, logger, errChan)
	c := cors.New(cors.Options{
		AllowedOrigins:     config.API.CorsOrigins,
		AllowedMethods:     []string{"GET", "POST"},
		OptionsPassthrough: false,
		Debug:              config.General.Debug,
	})
	api.GET("/health", adnsapi.healthCheck)
	if noauth {
		api.POST("/update", noAuth(adnsapi.webUpdatePost))
	} else {
		api.POST("/update", adnsapi.Auth(adnsapi.webUpdatePost))
	}
	return c.Handler(api), adnsapi, db
}

// loginPageHTML mimics the smbind login form.
const loginPageHTML = `<!DOCTYPE html>
<html><body>
<form method="post" name="login" action="">
<input type="text" name="username">
<input type="password" name="password">
<input type="submit" name="Submit" value="Login">
</form>
</body></html>`

// zonelistHTML renders a smbind zone list containing the given zones, all of
// which carry a delete link (i.e. the user may modify them).
func zonelistHTML(zones ...string) string {
	var b strings.Builder
	b.WriteString("<html><body><table>\n<tr><th>Name</th><th>Serial</th><th>Changed</th><th>Valid</th><th>Delete</th></tr>\n")
	for i, z := range zones {
		fmt.Fprintf(&b, `<tr><td><a class=normal href="./record.php?i=%d">%s</a></td><td>2026010101</td><td><img alt="NO"></td><td><img alt="YES"></td><td><a class="normal" href="./deletezone.php?i=%d">Delete</a></td></tr>`, i, z, i)
	}
	b.WriteString("</table></body></html>")
	return b.String()
}

// fakeSmbind serves a minimal smbind: the login form at /src/main.php
// (accepting user/pass and setting a session cookie) and /src/zonelist.php
// listing the modifiable zones.
func fakeSmbind(t *testing.T, user, pass string, zones ...string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/src/zonelist.php":
			if _, err := r.Cookie("PHPSESSID"); err != nil {
				w.Header().Set("Location", "/src/main.php")
				w.WriteHeader(http.StatusSeeOther)
				return
			}
			w.Write([]byte(zonelistHTML(zones...)))
		case r.URL.Path == "/src/main.php" && r.Method == http.MethodPost:
			_ = r.ParseForm()
			if r.FormValue("username") == user && r.FormValue("password") == pass {
				http.SetCookie(w, &http.Cookie{Name: "PHPSESSID", Value: "xyz", Path: "/"})
				w.Write([]byte("<html><body><a href=\"./zonelist.php\">Zones</a></body></html>"))
				return
			}
			w.Write([]byte(loginPageHTML))
		default:
			w.Write([]byte(loginPageHTML))
		}
	}))
}

const validTxtData = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"

func TestApiUpdateWithoutCredentials(t *testing.T) {
	router, adnsapi, _ := setupRouter(false, false)
	smbind := fakeSmbind(t, "user1", "pass1", "auth.example.org")
	defer smbind.Close()
	adnsapi.Config.Smbind.URL = smbind.URL + "/src/main.php"

	server := httptest.NewServer(router)
	defer server.Close()
	e := getExpect(t, server)
	e.POST("/update").
		WithJSON(map[string]interface{}{"subdomain": "abc123", "txt": validTxtData}).
		Expect().
		Status(http.StatusUnauthorized).
		JSON().Object().
		ContainsKey("error").
		ValueEqual("error", "missing_credentials")
}

func TestApiUpdateInvalidSmbindCredentials(t *testing.T) {
	router, adnsapi, _ := setupRouter(false, false)
	smbind := fakeSmbind(t, "user1", "pass1", "auth.example.org")
	defer smbind.Close()
	adnsapi.Config.Smbind.URL = smbind.URL + "/src/main.php"

	server := httptest.NewServer(router)
	defer server.Close()
	e := getExpect(t, server)
	e.POST("/update").
		WithJSON(map[string]interface{}{"subdomain": "abc123", "txt": validTxtData}).
		WithHeader("X-Api-User", "user1").
		WithHeader("X-Api-Key", "wrongpass").
		Expect().
		Status(http.StatusUnauthorized).
		JSON().Object().
		ContainsKey("error").
		ValueEqual("error", "invalid_smbind_credentials")
}

func TestApiUpdateZoneNotModifiable(t *testing.T) {
	// The smbind user logs in fine, but may only modify other.example.net,
	// not the zone of the updated subdomain (auth.example.org).
	router, adnsapi, _ := setupRouter(false, false)
	smbind := fakeSmbind(t, "user1", "pass1", "other.example.net")
	defer smbind.Close()
	adnsapi.Config.Smbind.URL = smbind.URL + "/src/main.php"

	server := httptest.NewServer(router)
	defer server.Close()
	e := getExpect(t, server)
	e.POST("/update").
		WithJSON(map[string]interface{}{"subdomain": "abc123", "txt": validTxtData}).
		WithHeader("X-Api-User", "user1").
		WithHeader("X-Api-Key", "pass1").
		Expect().
		Status(http.StatusForbidden).
		JSON().Object().
		ContainsKey("error").
		ValueEqual("error", "zone_not_modifiable")
}

func TestApiUpdateSmbindUnavailable(t *testing.T) {
	router, adnsapi, _ := setupRouter(false, false)
	adnsapi.Config.Smbind.URL = "http://127.0.0.1:1/src/main.php" // nothing listens here

	server := httptest.NewServer(router)
	defer server.Close()
	e := getExpect(t, server)
	e.POST("/update").
		WithJSON(map[string]interface{}{"subdomain": "abc123", "txt": validTxtData}).
		WithHeader("X-Api-User", "user1").
		WithHeader("X-Api-Key", "pass1").
		Expect().
		Status(http.StatusBadGateway).
		JSON().Object().
		ContainsKey("error").
		ValueEqual("error", "smbind_unavailable")
}

func TestApiUpdateInvalidSubdomain(t *testing.T) {
	router, adnsapi, _ := setupRouter(false, false)
	smbind := fakeSmbind(t, "user1", "pass1", "auth.example.org")
	defer smbind.Close()
	adnsapi.Config.Smbind.URL = smbind.URL + "/src/main.php"

	server := httptest.NewServer(router)
	defer server.Close()
	e := getExpect(t, server)
	// smbind credentials are fine, but the subdomain label is invalid.
	e.POST("/update").
		WithJSON(map[string]interface{}{"subdomain": "example.com", "txt": validTxtData}).
		WithHeader("X-Api-User", "user1").
		WithHeader("X-Api-Key", "pass1").
		Expect().
		Status(http.StatusBadRequest).
		JSON().Object().
		ContainsKey("error").
		ValueEqual("error", "bad_subdomain")
}

func TestApiUpdateInvalidTxt(t *testing.T) {
	router, adnsapi, _ := setupRouter(false, false)
	smbind := fakeSmbind(t, "user1", "pass1", "auth.example.org")
	defer smbind.Close()
	adnsapi.Config.Smbind.URL = smbind.URL + "/src/main.php"

	server := httptest.NewServer(router)
	defer server.Close()
	e := getExpect(t, server)
	e.POST("/update").
		WithJSON(map[string]interface{}{"subdomain": "abc123", "txt": "idk m8 bbl lmao"}).
		WithHeader("X-Api-User", "user1").
		WithHeader("X-Api-Key", "pass1").
		Expect().
		Status(http.StatusBadRequest).
		JSON().Object().
		ContainsKey("error").
		ValueEqual("error", "bad_txt")
}

func TestApiUpdateWithCredentials(t *testing.T) {
	router, adnsapi, _ := setupRouter(false, false)
	smbind := fakeSmbind(t, "user1", "pass1", "auth.example.org")
	defer smbind.Close()
	adnsapi.Config.Smbind.URL = smbind.URL + "/src/main.php"

	server := httptest.NewServer(router)
	defer server.Close()
	e := getExpect(t, server)
	e.POST("/update").
		WithJSON(map[string]interface{}{"subdomain": "abc123", "txt": validTxtData}).
		WithHeader("X-Api-User", "user1").
		WithHeader("X-Api-Key", "pass1").
		Expect().
		Status(http.StatusOK).
		JSON().Object().
		ContainsKey("txt").
		NotContainsKey("error").
		ValueEqual("txt", validTxtData)
}

// The acme-dns domain can be a subzone the user maintains, e.g.
// General.Domain = "sub.auth.example.org" and the smbind user may modify
// that zone.
func TestApiUpdateSubdomainInMaintainedSubzone(t *testing.T) {
	router, adnsapi, _ := setupRouter(false, false)
	smbind := fakeSmbind(t, "user1", "pass1", "sub.auth.example.org")
	defer smbind.Close()
	adnsapi.Config.Smbind.URL = smbind.URL + "/src/main.php"
	adnsapi.Config.General.Domain = "sub.auth.example.org"

	server := httptest.NewServer(router)
	defer server.Close()
	e := getExpect(t, server)
	// subdomain "abc123" -> full domain "abc123.sub.auth.example.org",
	// which is contained in the maintained zone sub.auth.example.org.
	e.POST("/update").
		WithJSON(map[string]interface{}{"subdomain": "abc123", "txt": validTxtData}).
		WithHeader("X-Api-User", "user1").
		WithHeader("X-Api-Key", "pass1").
		Expect().
		Status(http.StatusOK).
		JSON().Object().
		ContainsKey("txt").
		ValueEqual("txt", validTxtData)
}

func TestApiUpdateWithCredentialsMockDB(t *testing.T) {
	updateJSON := map[string]interface{}{
		"subdomain": "abc123",
		"txt":       validTxtData}

	// noauth=true: exercise the DB error path without the smbind gate
	router, _, db := setupRouter(false, true)
	server := httptest.NewServer(router)
	defer server.Close()
	e := getExpect(t, server)
	oldDb := db.GetBackend()
	mdb, mock, _ := sqlmock.New()
	db.SetBackend(mdb)
	defer db.Close()
	mock.ExpectBegin()
	mock.ExpectPrepare("UPDATE").WillReturnError(errors.New("error"))
	e.POST("/update").
		WithJSON(updateJSON).
		Expect().
		Status(http.StatusInternalServerError).
		JSON().Object().
		ContainsKey("error")
	db.SetBackend(oldDb)
}

func TestApiHealthCheck(t *testing.T) {
	router, _, _ := setupRouter(false, false)
	server := httptest.NewServer(router)
	defer server.Close()
	e := getExpect(t, server)
	e.GET("/health").Expect().Status(http.StatusOK)
}

func TestSetupTLS(t *testing.T) {
	_, svr, _ := setupRouter(false, false)

	for _, test := range []struct {
		apiTls     string
		expectedCA string
	}{
		{
			apiTls:     acmedns.ApiTlsProviderLetsEncrypt,
			expectedCA: certmagic.LetsEncryptProductionCA,
		},
		{
			apiTls:     acmedns.ApiTlsProviderLetsEncryptStaging,
			expectedCA: certmagic.LetsEncryptStagingCA,
		},
	} {
		svr.Config.API.TLS = test.apiTls
		ns := &nameserver.Nameserver{}
		magic := svr.setupTLS([]acmedns.AcmednsNS{ns})

		if test.expectedCA != certmagic.DefaultACME.CA {
			t.Errorf("failed to configure default ACME CA. got %s, want %s", certmagic.DefaultACME.CA, test.expectedCA)
		}

		if magic.DefaultServerName != svr.Config.General.Domain {
			t.Errorf("failed to set the correct doman. got: %s, want %s", magic.DefaultServerName, svr.Config.General.Domain)
		}
	}
}
