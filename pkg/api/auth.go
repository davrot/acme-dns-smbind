package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/julienschmidt/httprouter"

	"github.com/joohoi/acme-dns/pkg/acmedns"
	"github.com/joohoi/acme-dns/pkg/smbind"
)

type key int

// ACMETxtKey is a context key for the ACMETxtPost struct
const ACMETxtKey key = 0

// Auth is the sole permission gate for update requests.
//
// The client must present smbind credentials via the X-Api-User / X-Api-Key
// headers and the site's fully qualified domain in the "domain" field of the
// update body. The server accepts the update only if, at that moment:
//
//  1. the smbind credentials are valid,
//  2. smbind reports that the user may modify the zone containing the site
//     domain, and
//  3. _acme-challenge.<site> CNAMEs to the subdomain's label under the
//     acme-dns domain (the per-site linkage created once by the DNS
//     operators).
//
// Every other credential mechanism (DB API keys, IP allowlists, subdomain
// ownership) has been removed. In particular, write access to the acme-dns
// zone itself is NOT required - the acme-dns zone is operator-only, and a
// user can only write the labels that the DNS operators assigned to sites
// in zones the user may modify.
func (a *AcmednsAPI) Auth(update httprouter.Handle) httprouter.Handle {
	return func(w http.ResponseWriter, r *http.Request, p httprouter.Params) {
		postData := acmedns.ACMETxtPost{}
		if err := json.NewDecoder(r.Body).Decode(&postData); err != nil {
			a.Logger.Errorw("Decoding error",
				"error", err.Error())
			respondUnauthorized(w, "bad_request")
			return
		}

		smbindUser := r.Header.Get("X-Api-User")
		smbindPass := r.Header.Get("X-Api-Key")
		remoteAddr := r.RemoteAddr

		if postData.Domain == "" {
			a.Logger.Errorw("Update rejected: missing site domain",
				"error", "missing_domain",
				"remote", remoteAddr,
				"subdomain", postData.Subdomain)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusBadRequest)
			_, _ = w.Write(jsonError("missing_domain"))
			return
		}

		if smbindUser == "" || smbindPass == "" {
			a.Logger.Errorw("Update rejected: missing smbind credentials",
				"error", "missing_credentials",
				"remote", remoteAddr,
				"subdomain", postData.Subdomain,
				"domain", postData.Domain)
			respondUnauthorized(w, "missing_credentials")
			return
		}

		allowed, status, msg := a.checkUpdateAccess(r.Context(), smbindUser, smbindPass, postData.Subdomain, postData.Domain)
		if !allowed {
			a.Logger.Errorw("Update rejected: permission check failed",
				"error", msg,
				"user", smbindUser,
				"remote", remoteAddr,
				"subdomain", postData.Subdomain,
				"domain", postData.Domain)
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(status)
			_, _ = w.Write(jsonError(msg))
			return
		}

		// Set the decoded update to context to pull in from update function
		ctx := context.WithValue(r.Context(), ACMETxtKey, postData)
		update(w, r.WithContext(ctx), p)
	}
}

// checkUpdateAccess verifies the full access contract for an update. It
// returns (allowed, httpStatus, message).
func (a *AcmednsAPI) checkUpdateAccess(ctx context.Context, user, pass, subdomain, siteDomain string) (bool, int, string) {
	if !validDomain(siteDomain) {
		return false, http.StatusBadRequest, "bad_domain"
	}

	client, err := smbind.New(a.Config.Smbind.URL, smbind.Credentials{Username: user, Password: pass}, nil)
	if err != nil {
		return false, http.StatusInternalServerError, "smbind_config_error"
	}
	if err := client.Login(ctx); err != nil {
		if errors.Is(err, smbind.ErrCredentialsRejected) {
			return false, http.StatusUnauthorized, "invalid_smbind_credentials"
		}
		return false, http.StatusBadGateway, "smbind_unavailable"
	}
	zones, err := client.Zones(ctx)
	if err != nil {
		return false, http.StatusBadGateway, "smbind_unavailable"
	}
	if !smbind.CanModifyDomain(zones, siteDomain) {
		return false, http.StatusForbidden, "site_zone_not_modifiable"
	}

	target := fullDomainFor(a.Config.General.Domain, subdomain)
	ok, err := a.cnameLinked(ctx, siteDomain, target)
	if err != nil {
		return false, http.StatusBadGateway, "cname_check_failed"
	}
	if !ok {
		return false, http.StatusForbidden, "cname_not_linked"
	}
	return true, 0, ""
}

// fullDomainFor builds the fully qualified name of an update subdomain under
// the acme-dns domain.
func fullDomainFor(domain, subdomain string) string {
	domain = strings.TrimSuffix(domain, ".")
	subdomain = strings.TrimSuffix(subdomain, ".")
	if subdomain == "" {
		return domain
	}
	return subdomain + "." + domain
}

func respondUnauthorized(w http.ResponseWriter, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusUnauthorized)
	_, _ = w.Write(jsonError(msg))
}
