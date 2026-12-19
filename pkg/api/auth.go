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
// The client must present smbind credentials via the X-Api-User /
// X-Api-Key headers. The server logs in to the configured smbind
// instance with those credentials and accepts the update only if smbind
// reports that the user is allowed to modify the zone that the updated
// subdomain belongs to. Every other credential mechanism (DB API keys,
// IP allowlists, subdomain ownership) has been removed.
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
		if smbindUser == "" || smbindPass == "" {
			a.Logger.Errorw("Update rejected: missing smbind credentials",
				"error", "missing_credentials",
				"remote", remoteAddr,
				"subdomain", postData.Subdomain)
			respondUnauthorized(w, "missing_credentials")
			return
		}

		allowed, status, msg := a.checkSmbindZonePermission(r.Context(), smbindUser, smbindPass, postData.Subdomain)
		if !allowed {
			a.Logger.Errorw("Update rejected: smbind permission check failed",
				"error", msg,
				"user", smbindUser,
				"remote", remoteAddr,
				"subdomain", postData.Subdomain)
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

// checkSmbindZonePermission verifies that the smbind user may modify the zone
// containing subdomain. It returns (allowed, httpStatus, message).
func (a *AcmednsAPI) checkSmbindZonePermission(ctx context.Context, user, pass, subdomain string) (bool, int, string) {
	fullDomain := fullDomainFor(a.Config.General.Domain, subdomain)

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
	if !smbind.CanModifyDomain(zones, fullDomain) {
		return false, http.StatusForbidden, "zone_not_modifiable"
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
