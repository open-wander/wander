// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/net/idna"
	"golang.org/x/time/rate"
)

const (
	maxHostNameLength  = 253
	maxHostLabelLength = 63
)

// hostGuard holds the names that the agent serves. A page on another domain can
// make that domain resolve to the agent's address, which a browser then treats
// as the page's own origin, so the cross-site check cannot tell the two apart.
// Only the name in Host gives it away.
type hostGuard struct {
	allowed map[string]bool

	// logLimiter is separate from the cross-site guard's, so that a flood of
	// one kind of refusal cannot hide the other.
	logLimiter *rate.Limiter
}

// newHostGuard returns nil when the configuration lists no hosts, which leaves
// the check off.
func newHostGuard(c *Config) (*hostGuard, error) {
	if len(c.HTTPAllowedHosts) == 0 {
		return nil, nil
	}

	g := &hostGuard{
		allowed:    map[string]bool{"localhost": true},
		logLimiter: rate.NewLimiter(1, 10),
	}
	for _, entry := range c.HTTPAllowedHosts {
		name, err := validateAllowedHost(entry)
		if err != nil {
			return nil, fmt.Errorf("invalid http_allowed_hosts value %q: %w", entry, err)
		}
		g.allowed[name] = true
	}

	// The names the agent is configured with are not validated, so that an odd
	// advertise address cannot stop it from starting.
	var own []string
	if c.AdvertiseAddrs != nil {
		own = append(own, c.AdvertiseAddrs.HTTP)
	}
	if c.normalizedAddrs != nil {
		own = append(own, c.normalizedAddrs.HTTP...)
	}
	for _, addr := range own {
		host, _, err := net.SplitHostPort(addr)
		if err != nil {
			host = addr
		}
		// Clients send a non-ASCII name in its punycode form.
		if strings.ContainsFunc(host, isNonASCII) {
			if ascii, err := idna.Lookup.ToASCII(host); err == nil {
				host = ascii
			}
		}
		if name := normalizeHostName(host); name != "" {
			g.allowed[name] = true
		}
	}
	return g, nil
}

// validateAllowedHosts reports the first configured entry that the host check
// would not accept.
func validateAllowedHosts(hosts []string) error {
	_, err := newHostGuard(&Config{HTTPAllowedHosts: hosts})
	return err
}

func normalizeHostName(name string) string {
	return strings.ToLower(strings.TrimSuffix(name, "."))
}

func isNonASCII(r rune) bool { return r > unicode.MaxASCII }

// validateAllowedHost returns the form in which a configured entry is compared.
func validateAllowedHost(entry string) (string, error) {
	switch {
	case entry == "":
		return "", errors.New("the value is empty")
	case strings.ContainsFunc(entry, isNonASCII):
		return "", errors.New("use punycode (the xn-- form) for a non-ASCII name")
	case strings.Contains(entry, "*"):
		return "", errors.New("wildcards are not supported")
	case strings.Contains(entry, "/"):
		return "", errors.New("list the host only, without a scheme or path")
	}

	if strings.HasPrefix(entry, "[") || strings.Contains(entry, ":") {
		return validateAllowedIPv6(entry)
	}

	name := normalizeHostName(entry)
	if addr, err := netip.ParseAddr(name); err == nil {
		return addr.String(), nil
	}
	return name, validateDNSName(name)
}

// validateAllowedIPv6 handles the entries that can only be an IPv6 address,
// with or without brackets.
func validateAllowedIPv6(entry string) (string, error) {
	if _, _, err := net.SplitHostPort(entry); err == nil {
		return "", errors.New("list the host only; ports are ignored")
	}
	literal := entry
	if inner, ok := strings.CutPrefix(entry, "["); ok {
		literal, ok = strings.CutSuffix(inner, "]")
		if !ok {
			return "", errors.New("want an IPv6 address between the brackets")
		}
	}
	addr, err := netip.ParseAddr(literal)
	switch {
	case err != nil || !addr.Is6():
		return "", errors.New("want an IPv6 address")
	case addr.Zone() != "":
		return "", errors.New("leave out the IPv6 zone")
	}
	return addr.String(), nil
}

func validateDNSName(name string) error {
	if len(name) > maxHostNameLength {
		return fmt.Errorf("a name is at most %d characters", maxHostNameLength)
	}
	labels := strings.Split(name, ".")
	for _, label := range labels {
		switch {
		case label == "":
			return errors.New("the name has an empty label")
		case len(label) > maxHostLabelLength:
			return fmt.Errorf("a label is at most %d characters", maxHostLabelLength)
		case strings.Trim(label, "abcdefghijklmnopqrstuvwxyz0123456789-_") != "":
			return errors.New("a name has only letters, digits, hyphens, underscores and dots")
		}
	}
	// No top-level domain is a number, so this is a mistyped address.
	if isDigits(labels[len(labels)-1]) {
		return errors.New("not a valid IP address, and a name cannot end in a number")
	}
	return nil
}

func isDigits(s string) bool {
	return s != "" && strings.Trim(s, "0123456789") == ""
}

// allows reports whether a request with this Host value is served. Browsers
// always send a Host, so an empty one comes from something like an HTTP/1.0
// health check.
func (g *hostGuard) allows(value string) bool {
	if value == "" {
		return true
	}
	// ToLower maps some other characters onto ASCII letters.
	if strings.ContainsFunc(value, isNonASCII) {
		return false
	}

	if rest, ok := strings.CutPrefix(value, "["); ok {
		literal, port, ok := strings.Cut(rest, "]")
		if !ok {
			return false
		}
		if digits, found := strings.CutPrefix(port, ":"); port != "" && (!found || !isDigits(digits)) {
			return false
		}
		addr, err := netip.ParseAddr(literal)
		return err == nil && addr.Is6() && addr.Zone() == ""
	}

	// A second colon leaves something other than digits after the first.
	host, port, found := strings.Cut(value, ":")
	if found && !isDigits(port) {
		return false
	}
	name := normalizeHostName(host)
	if _, err := netip.ParseAddr(name); err == nil {
		return true
	}
	return g.allowed[name]
}

// refuseUnknownHosts wraps a listener's handler so that only requests naming a
// host the agent serves reach it. It never looks at the path, so no route is
// exempt. Without a list it returns the handler unchanged.
func (s *HTTPServer) refuseUnknownHosts(next http.Handler) http.Handler {
	if s.hosts == nil {
		return next
	}
	return http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		if !s.hosts.allows(req.Host) {
			s.refuseUnknownHost(resp, req)
			return
		}
		next.ServeHTTP(resp, req)
	})
}

// refuseUnknownHost answers 421 rather than 403, which API clients and the web
// UI read as a missing permission. The allowed names are not repeated to the
// sender.
func (s *HTTPServer) refuseUnknownHost(resp http.ResponseWriter, req *http.Request) {
	host := boundEchoed(req.Host)

	logf := s.logger.Debug
	if s.hosts.logLimiter.Allow() {
		logf = s.logger.Warn
	}
	logf("refused request for unknown host", "method", boundEchoed(req.Method),
		"path", boundEchoed(req.URL.Path), "host", host, "remote_address", req.RemoteAddr)

	setHeaders(resp, s.agent.GetConfig().HTTPAPIResponseHeaders)
	http.Error(resp, fmt.Sprintf("Host %s is not a name this agent serves; see http_allowed_hosts",
		strconv.QuoteToASCII(host)), http.StatusMisdirectedRequest)
}
