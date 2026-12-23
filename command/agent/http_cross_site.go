// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"unicode"

	"golang.org/x/time/rate"
)

// maxEchoedValue bounds each request value repeated in a refusal or its log
// line, because the sender chooses them.
const maxEchoedValue = 256

// crossSiteGuard holds the rule for browser requests from another origin. A web
// page can make a browser send state-changing requests to any agent the browser
// can reach, without reading the answer, so CORS alone does not stop them.
type crossSiteGuard struct {
	protection *http.CrossOriginProtection
	allowed    map[string]bool
	allowAll   bool

	// logLimiter keeps a hostile page from flooding the log.
	logLimiter *rate.Limiter
}

func newCrossSiteGuard(origins []string) (*crossSiteGuard, error) {
	g := &crossSiteGuard{
		protection: http.NewCrossOriginProtection(),
		allowed:    make(map[string]bool, len(origins)),
		logLimiter: rate.NewLimiter(1, 10),
	}
	for _, origin := range origins {
		if origin == "*" {
			g.allowAll = true
			continue
		}
		if err := validateOrigin(origin); err != nil {
			return nil, fmt.Errorf("invalid http_api_cors_allowed_origins value %q: %w", origin, err)
		}
		if err := g.protection.AddTrustedOrigin(origin); err != nil {
			return nil, fmt.Errorf("invalid http_api_cors_allowed_origins value %q: %w", origin, err)
		}
		g.allowed[origin] = true
	}
	return g, nil
}

// validateCORSAllowedOrigins reports the first configured origin that the
// cross-site check would not accept.
func validateCORSAllowedOrigins(origins []string) error {
	_, err := newCrossSiteGuard(origins)
	return err
}

// validateOrigin accepts only the form a browser sends in the Origin header.
// Origins are compared as strings, so any other spelling would be accepted at
// start-up and then never match.
func validateOrigin(origin string) error {
	u, err := url.Parse(origin)
	if err != nil {
		return err
	}
	switch {
	case u.Scheme == "" || u.Hostname() == "" || origin != u.Scheme+"://"+u.Host:
		return errors.New("want scheme://host[:port] with a lower case scheme and nothing else")
	case strings.ContainsFunc(u.Host, func(r rune) bool { return r > unicode.MaxASCII }):
		return errors.New("browsers send a non-ASCII host in its punycode (xn--) form, so write it that way")
	case u.Host != strings.ToLower(u.Host):
		return errors.New("the host must be lower case")
	case strings.Contains(u.Host, "*"):
		return errors.New(`wildcard hosts are not supported; "*" on its own allows every origin`)
	case strings.HasSuffix(u.Host, ":"):
		return errors.New("there is no port after the colon")
	}
	if err := validateOriginPort(u.Scheme, u.Port()); err != nil {
		return err
	}
	if strings.HasPrefix(u.Host, "[") {
		return validateOriginIPv6(u.Hostname())
	}
	return nil
}

func validateOriginPort(scheme, port string) error {
	if port == "" {
		return nil
	}
	n, err := strconv.ParseUint(port, 10, 16)
	switch {
	case err != nil || n == 0:
		return errors.New("the port must be between 1 and 65535")
	case port != strconv.FormatUint(n, 10):
		return errors.New("write the port without leading zeros")
	case scheme == "http" && n == 80, scheme == "https" && n == 443:
		return errors.New("leave out the default port")
	}
	return nil
}

// validateOriginIPv6 requires the spelling a browser uses for an IPv6 literal.
func validateOriginIPv6(host string) error {
	addr, err := netip.ParseAddr(host)
	if err != nil || !addr.Is6() || addr.Zone() != "" {
		return errors.New("want an IPv6 address without a zone between the brackets")
	}
	canonical := addr.String()
	if addr.Is4In6() {
		// Browsers write the embedded IPv4 address in hexadecimal.
		b := addr.As16()
		canonical = fmt.Sprintf("::ffff:%x:%x", uint16(b[12])<<8|uint16(b[13]), uint16(b[14])<<8|uint16(b[15]))
	}
	if host != canonical {
		return fmt.Errorf("browsers send this address as %q", "["+canonical+"]")
	}
	return nil
}

// allows reports whether the configuration names the origin.
func (g *crossSiteGuard) allows(origin string) bool {
	return g.allowAll || g.allowed[origin]
}

// refuseCrossSiteWrites wraps the mux so that a browser cannot change state
// from another origin. Requests without the Origin and Sec-Fetch-Site headers,
// which is what non-browser clients send, always pass.
func (s *HTTPServer) refuseCrossSiteWrites(next http.Handler) http.Handler {
	return http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		// Ask the mux which route serves the request, so an uncleaned path
		// cannot borrow another route's exemption. The UI routes have their own
		// rule, which also accepts htmx behind a proxy that rewrites Host.
		_, pattern := s.mux.Handler(req)
		if s.crossSite.allowAll || pattern == "/ui/" || pattern == "/api/" {
			next.ServeHTTP(resp, req)
			return
		}

		checked := req
		if req.Method == http.MethodGet && changesStateOnGet(pattern, req.URL.Path) {
			asWrite := *req
			asWrite.Method = http.MethodPost
			checked = &asWrite
		}
		if err := s.crossSite.protection.Check(checked); err != nil {
			s.refuseCrossSite(resp, req)
			return
		}
		next.ServeHTTP(resp, req)
	})
}

// changesStateOnGet reports whether the route is one of the client garbage
// collection routes, which released API clients call with GET.
func changesStateOnGet(pattern, path string) bool {
	switch pattern {
	case "/v1/client/gc":
		return true
	case "/v1/client/allocation/":
		_, action, _ := strings.Cut(strings.TrimPrefix(path, pattern), "/")
		return action == "gc"
	}
	return false
}

func (s *HTTPServer) refuseCrossSite(resp http.ResponseWriter, req *http.Request) {
	origin := boundEchoed(req.Header.Get("Origin"))

	logf := s.logger.Debug
	if s.crossSite.logLimiter.Allow() {
		logf = s.logger.Warn
	}
	logf("refused cross-site request", "method", boundEchoed(req.Method),
		"path", boundEchoed(req.URL.Path), "origin", origin, "host", boundEchoed(req.Host))

	setHeaders(resp, s.agent.GetConfig().HTTPAPIResponseHeaders)
	http.Error(resp, fmt.Sprintf("Cross-site request refused: origin %s may not change state through this agent; see http_api_cors_allowed_origins",
		strconv.QuoteToASCII(origin)), http.StatusForbidden)
}

func boundEchoed(v string) string {
	if len(v) > maxEchoedValue {
		return v[:maxEchoedValue] + "..."
	}
	return v
}

// wrapVariableCORS grants the write methods in a preflight only to the
// configured origins. Reads get the same headers under either policy.
func (s *HTTPServer) wrapVariableCORS(f func(http.ResponseWriter, *http.Request)) http.Handler {
	read := wrapCORS(f)
	write := wrapCORSWithAllowedMethods(f, "HEAD", "GET", "PUT", "DELETE")
	return http.HandlerFunc(func(resp http.ResponseWriter, req *http.Request) {
		if s.crossSite.allows(req.Header.Get("Origin")) {
			write.ServeHTTP(resp, req)
			return
		}
		read.ServeHTTP(resp, req)
	})
}
