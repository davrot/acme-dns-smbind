package smbind

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
)

func readFixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestParseZones(t *testing.T) {
	zones := ParseZones(readFixture(t, "zonelist.html"))
	if len(zones) != 10 {
		t.Fatalf("want 10 zones, got %d", len(zones))
	}
	want := map[string]int{
		"bernstein.uni-bremen.de":        32516,
		"brain.uni-bremen.de":            32563,
		"cognium.uni-bremen.de":          32597,
		"cogniummail.uni-bremen.de":      33543,
		"ecvp.uni-bremen.de":             33722,
		"isee.uni-bremen.de":             33836,
		"neuro.uni-bremen.de":            32975,
		"neurotec.uni-bremen.de":         33536,
		"neurotechnologie.uni-bremen.de": 33552,
		"zkw.uni-bremen.de":              33406,
	}
	seen := make(map[string]bool, len(zones))
	for _, z := range zones {
		if !z.CanModify {
			t.Errorf("zone %s: want CanModify=true (delete link present)", z.Name)
		}
		if !z.Valid {
			t.Errorf("zone %s: want Valid=true", z.Name)
		}
		if want[z.Name] != z.ID {
			t.Errorf("zone %s: got ID %d, want %d", z.Name, z.ID, want[z.Name])
		}
		seen[z.Name] = true
	}
	for name := range want {
		if !seen[name] {
			t.Errorf("zone %s not found", name)
		}
	}
}

func TestParseZonesEmpty(t *testing.T) {
	if z := ParseZones("<html><body>no table here</body></html>"); len(z) != 0 {
		t.Fatalf("want 0 zones, got %d", len(z))
	}
	if z := ParseZones(""); len(z) != 0 {
		t.Fatalf("want 0 zones for empty page, got %d", len(z))
	}
}

func TestParseLoginCheck(t *testing.T) {
	if !ParseLoginCheck(readFixture(t, "login.html")) {
		t.Error("login page should be detected as login form")
	}
	if ParseLoginCheck(readFixture(t, "zonelist.html")) {
		t.Error("authenticated page must not look like the login form")
	}
}

func TestCanModifyDomain(t *testing.T) {
	zones := []Zone{
		{Name: "uni-bremen.de", CanModify: true},
		{Name: "bremen.de", CanModify: true},
		{Name: "other.example.net", CanModify: true},
		{Name: "locked.example.org", CanModify: false},
	}
	cases := []struct {
		domain string
		want   bool
	}{
		{"foo.uni-bremen.de", true},
		{"uni-bremen.de", true},
		{"a.b.uni-bremen.de", true},
		{"bremen.de", true},
		{"sub.bremen.de", true},
		{"other.example.net", true},
		{"locked.example.org", false}, // not modifiable
		{"foo.locked.example.org", false},
		{"uni-bremen.de.evil.example", false}, // suffix attack
		{"example.org", false},
		{"", false},
		{"FOO.UNI-BREMEN.DE", true},  // case-insensitive
		{"foo.uni-bremen.de.", true}, // trailing dot
	}
	for _, c := range cases {
		if got := CanModifyDomain(zones, c.domain); got != c.want {
			t.Errorf("CanModifyDomain(%q) = %v, want %v", c.domain, got, c.want)
		}
	}
}

// fakeServer mimics smbind: login form until a successful POST sets the
// session cookie, then dashboard and /src/zonelist.php.
func fakeServer(t *testing.T, loginBody string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/src/zonelist.php" {
			if _, err := r.Cookie("PHPSESSID"); err != nil {
				w.Header().Set("Location", "/src/main.php")
				w.WriteHeader(http.StatusSeeOther)
				return
			}
			w.Write([]byte(readFixture(t, "zonelist.html")))
			return
		}
		if r.URL.Path == "/src/main.php" && r.Method == http.MethodPost {
			_ = r.ParseForm()
			if r.FormValue("username") == "alice" && r.FormValue("password") == "s3cret" {
				http.SetCookie(w, &http.Cookie{Name: "PHPSESSID", Value: "xyz", Path: "/"})
				w.Write([]byte(strings.Replace(readFixture(t, "zonelist.html"),
					"<title>smbind - Zones</title>",
					"<title>smbind - Dashboard</title>", 1)))
				return
			}
			w.Write([]byte(loginBody))
			return
		}
		w.Write([]byte(loginBody))
	}))
}

func TestLoginSuccessThenZones(t *testing.T) {
	srv := fakeServer(t, readFixture(t, "login.html"))
	defer srv.Close()

	c, err := New(srv.URL+"/src/main.php", Credentials{Username: "alice", Password: "s3cret"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Login(context.Background()); err != nil {
		t.Fatalf("Login: %v", err)
	}
	zones, err := c.Zones(context.Background())
	if err != nil {
		t.Fatalf("Zones: %v", err)
	}
	if len(zones) != 10 {
		t.Fatalf("want 10 zones, got %d", len(zones))
	}
	if !CanModifyDomain(zones, "a.bernstein.uni-bremen.de") {
		t.Error("expected a.bernstein.uni-bremen.de to be modifiable")
	}
	if CanModifyDomain(zones, "foo.uni-bremen.de") {
		t.Error("foo.uni-bremen.de must NOT be modifiable: user manages subzones, not uni-bremen.de itself")
	}
}

func TestLoginRejected(t *testing.T) {
	srv := fakeServer(t, readFixture(t, "login.html"))
	defer srv.Close()

	c, err := New(srv.URL+"/src/main.php", Credentials{Username: "alice", Password: "wrong"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.Login(context.Background()); !errors.Is(err, ErrCredentialsRejected) {
		t.Fatalf("want ErrCredentialsRejected with wrong password, got %v", err)
	}
}
