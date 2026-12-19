// Package smbind provides a client for the "smbind" DNS-administration web
// interface. It is used by acme-dns to verify that the credentials presented
// by an API client are allowed to modify a given DNS zone.
//
// Typical usage:
//
//	c, err := smbind.New(url, smbind.Credentials{Username: u, Password: p}, nil)
//	if err != nil { ... }
//	if err := c.Login(ctx); err != nil { ... }
//	zones, err := c.Zones(ctx) // zones the user is allowed to modify
//	if !smbind.CanModifyDomain(zones, "foo.example.org") { ... }
package smbind

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"path"
	"strings"
	"time"
)

// ErrCredentialsRejected is returned by Login when smbind rejects the
// credentials (the login form is rendered again). Any other error from
// Login means the smbind endpoint could not be reached.
var ErrCredentialsRejected = errors.New("login failed: bad username or password")

// defaultTimeout bounds every smbind request so a slow or unreachable smbind
// endpoint can never hang an /update handler.
const defaultTimeout = 30 * time.Second

// Credentials are the user credentials for the smbind interface.
type Credentials struct {
	Username string
	Password string
}

// Zone is one zone listed on the Zones menu page.
type Zone struct {
	ID    int // numeric id used by record.php?i=<id>
	Name  string
	Valid bool // zone passes validation on the name server
	// CanModify is true when the interface offers modification actions
	// (delete link) for this zone, i.e. the logged-in user maintains it.
	CanModify bool
}

// Client is a session-bound client for one smbind instance.
type Client struct {
	HTTP     *http.Client
	Endpoint string // full URL of main.php (the login/dashboard endpoint)
	Creds    Credentials
}

// New creates a Client. httpClient may be nil (a default client with a cookie
// jar and a sane timeout is used in that case).
func New(endpoint string, creds Credentials, httpClient *http.Client) (*Client, error) {
	if _, err := url.Parse(endpoint); err != nil {
		return nil, fmt.Errorf("invalid endpoint %q: %w", endpoint, err)
	}
	if httpClient == nil {
		jar, err := cookiejar.New(nil)
		if err != nil {
			return nil, err
		}
		httpClient = &http.Client{Jar: jar, Timeout: defaultTimeout}
	}
	if httpClient.Jar == nil {
		jar, _ := cookiejar.New(nil)
		httpClient.Jar = jar
	}
	return &Client{HTTP: httpClient, Endpoint: endpoint, Creds: creds}, nil
}

// dirOf returns the URL of the directory containing the endpoint
// (e.g. https://host/src/main.php -> https://host/src/).
func dirOf(endpoint string) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return "", err
	}
	u.Path = path.Dir(u.Path) + "/"
	u.RawQuery, u.Fragment = "", ""
	return u.String(), nil
}

// Login performs the form login at the endpoint and keeps the session cookie.
// It errors when the credentials are rejected.
func (c *Client) Login(ctx context.Context) error {
	form := url.Values{}
	form.Set("username", c.Creds.Username)
	form.Set("password", c.Creds.Password)
	form.Set("Submit", "Login")

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.Endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := c.HTTP.Do(req)
	if err != nil {
		return fmt.Errorf("login request: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("reading login response: %w", err)
	}
	if ParseLoginCheck(string(body)) {
		// The login form was returned again: credentials rejected.
		return ErrCredentialsRejected
	}
	return nil
}

// Zones opens the "Zones" menu item (zonelist.php) and returns the zones the
// logged-in user is allowed to modify.
func (c *Client) Zones(ctx context.Context) ([]Zone, error) {
	base, err := dirOf(c.Endpoint)
	if err != nil {
		return nil, err
	}
	zonesURL, err := url.JoinPath(base, "zonelist.php")
	if err != nil {
		return nil, err
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, zonesURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetching zone list: %w", err)
	}
	defer resp.Body.Close()

	if strings.Contains(strings.ToLower(resp.Header.Get("Location")), "main.php") {
		return nil, errors.New("not logged in (session expired?)")
	}
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("reading zone list: %w", err)
	}
	return ParseZones(string(body)), nil
}

// CanModifyDomain reports whether any zone the user may modify contains
// domain. domain is fully qualified (e.g. "foo.example.org"); a zone matches
// when it equals domain or is a domain-name suffix of it (e.g. zone
// "example.org" contains "foo.example.org").
func CanModifyDomain(zones []Zone, domain string) bool {
	d := strings.ToLower(strings.TrimSuffix(domain, "."))
	if d == "" {
		return false
	}
	for _, z := range zones {
		if !z.CanModify {
			continue
		}
		zn := strings.ToLower(strings.TrimSuffix(z.Name, "."))
		if zn == "" {
			continue
		}
		if d == zn || strings.HasSuffix(d, "."+zn) {
			return true
		}
	}
	return false
}
