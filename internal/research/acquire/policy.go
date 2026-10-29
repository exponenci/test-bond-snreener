package acquire

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strings"
)

type SourceGrant struct {
	Host                   string
	AccessApproved         bool
	AutomationApproved     bool
	RetentionApproved      bool
	RedistributionApproved bool
}

// Resolver must be the resolver used by transport. A caller must dial the
// returned addresses and validate TLS against Host to prevent DNS rebinding.
type Resolver func(context.Context, string) ([]netip.Addr, error)

type ValidatedURL struct {
	URL       string
	Host      string
	Addresses []netip.Addr
}

type SourcePolicy struct{ Grants map[string]SourceGrant }

func (p SourcePolicy) Check(ctx context.Context, rawURL string, previous *ValidatedURL, resolve Resolver) (ValidatedURL, error) {
	if resolve == nil {
		return ValidatedURL{}, errors.New("DNS resolver required")
	}
	u, err := url.Parse(rawURL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.Opaque != "" || u.User != nil || u.Fragment != "" {
		return ValidatedURL{}, errors.New("only credential-free HTTPS source URLs allowed")
	}
	if u.Port() != "" && u.Port() != "443" {
		return ValidatedURL{}, errors.New("nonstandard HTTPS port blocked")
	}
	host := strings.ToLower(strings.TrimSuffix(u.Hostname(), "."))
	if host == "" || !isASCIIHostname(host) || strings.Contains(host, "..") || host == "localhost" || !strings.Contains(host, ".") {
		return ValidatedURL{}, errors.New("invalid source host")
	}
	if net.ParseIP(host) != nil {
		return ValidatedURL{}, errors.New("IP literal source URL blocked")
	}
	if hasSensitiveQuery(u.Query()) {
		return ValidatedURL{}, errors.New("URL contains credential-like query parameter")
	}
	grant, ok := p.Grants[host]
	if !ok || strings.ToLower(grant.Host) != host || !grant.AccessApproved || !grant.AutomationApproved || !grant.RetentionApproved || !grant.RedistributionApproved {
		return ValidatedURL{}, errors.New("source rights or robots policy unknown/disallowed")
	}
	if previous != nil && previous.URL == "" {
		return ValidatedURL{}, errors.New("invalid redirect origin")
	}
	addresses, err := resolve(ctx, host)
	if err != nil {
		return ValidatedURL{}, fmt.Errorf("source DNS unavailable: %w", err)
	}
	if len(addresses) == 0 {
		return ValidatedURL{}, errors.New("source DNS has no addresses")
	}
	for _, addr := range addresses {
		if !publicIP(addr) {
			return ValidatedURL{}, errors.New("non-public source address blocked")
		}
	}
	return ValidatedURL{URL: u.String(), Host: host, Addresses: append([]netip.Addr(nil), addresses...)}, nil
}

func isASCIIHostname(s string) bool {
	for _, c := range s {
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '.' || c == '-') {
			return false
		}
	}
	return true
}

func hasSensitiveQuery(values url.Values) bool {
	for key := range values {
		k := strings.ToLower(key)
		for _, marker := range []string{"token", "auth", "secret", "password", "passwd", "api_key", "apikey", "session", "signature"} {
			if strings.Contains(k, marker) {
				return true
			}
		}
	}
	return false
}

func publicIP(addr netip.Addr) bool {
	if !addr.IsValid() || !addr.IsGlobalUnicast() || addr.IsPrivate() || addr.IsLoopback() || addr.IsLinkLocalUnicast() || addr.IsMulticast() || addr.IsUnspecified() {
		return false
	}
	addr = addr.Unmap()
	// Documentation, benchmarking and carrier-grade NAT ranges are not public endpoints.
	for _, cidr := range []string{"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "192.88.99.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4", "64:ff9b::/96", "64:ff9b:1::/48", "2001::/23", "2001:db8::/32", "2002::/16", "fc00::/7", "fe80::/10"} {
		prefix := netip.MustParsePrefix(cidr)
		if prefix.Contains(addr) {
			return false
		}
	}
	return true
}
