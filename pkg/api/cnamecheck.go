package api

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"time"

	"github.com/miekg/dns"
)

// cnameCheckTimeout bounds a single CNAME verification query.
const cnameCheckTimeout = 3 * time.Second

// systemResolver marks the system resolver in the cname_dns list.
const systemResolver = "system"

// cnameLinked reports whether _acme-challenge.<siteDomain> currently CNAMEs to
// target (the label under the acme-dns domain that the update wants to write).
//
// This is the per-site linkage check: the CNAME is created once per site by
// the DNS operators and binds the site to exactly one acme-dns label. Nameservers are
// tried in the order of Config.Smbind.CnameDNS; an empty list uses the system
// resolver. A definitive DNS answer (CNAME present or absent, NXDOMAIN)
// returns immediately; transport failures fall through to the next server,
// and if no server yields a definitive answer an error is returned (fail
// closed).
func (a *AcmednsAPI) cnameLinked(ctx context.Context, siteDomain, target string) (bool, error) {
	challenge := "_acme-challenge." + strings.TrimSuffix(strings.ToLower(siteDomain), ".") + "."
	servers := a.Config.Smbind.CnameDNS
	if len(servers) == 0 {
		servers = []string{systemResolver}
	}
	var lastErr error
	for _, s := range servers {
		ok, err := queryCnameChallenge(ctx, challenge, target, s)
		if err == nil {
			return ok, nil
		}
		lastErr = err
	}
	return false, fmt.Errorf("no definitive CNAME answer for %s: %w", challenge, lastErr)
}

// queryCnameChallenge asks one nameserver whether name CNAMEs to target.
// A definitive answer returns (linked, nil); non-definitive outcomes
// (transport errors, SERVFAIL) return an error so the caller can try the
// next server.
func queryCnameChallenge(ctx context.Context, name, target, server string) (bool, error) {
	target = normDNS(target)
	if server == systemResolver {
		target0, err := net.DefaultResolver.LookupCNAME(ctx, name)
		if err != nil {
			var dnsErr *net.DNSError
			if errors.As(err, &dnsErr) && dnsErr.IsNotFound {
				return false, nil // NXDOMAIN: definitively not linked
			}
			return false, err
		}
		if target0 == "" {
			return false, nil // name exists without a CNAME
		}
		return normDNS(target0) == target, nil
	}

	client := &dns.Client{Timeout: cnameCheckTimeout, DialTimeout: cnameCheckTimeout}
	m := new(dns.Msg)
	m.SetQuestion(name, dns.TypeCNAME)
	r, _, err := client.ExchangeContext(ctx, m, server)
	if err != nil {
		return false, err
	}
	switch r.Rcode {
	case dns.RcodeSuccess:
		for _, ans := range r.Answer {
			if cname, ok := ans.(*dns.CNAME); ok {
				return normDNS(cname.Target) == target, nil
			}
		}
		return false, nil // NOERROR without a CNAME (NODATA): not linked
	case dns.RcodeNameError:
		return false, nil // NXDOMAIN: not linked
	default:
		return false, fmt.Errorf("rcode %d", r.Rcode)
	}
}

// normDNS lowercases a DNS name and strips one trailing dot.
func normDNS(name string) string {
	return strings.TrimSuffix(strings.ToLower(name), ".")
}
