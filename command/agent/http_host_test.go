// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
	log "github.com/hashicorp/go-hclog"
	"github.com/shoenig/test/must"
	"golang.org/x/time/rate"

	"github.com/open-wander/wander/api"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/helper/uuid"
	"github.com/open-wander/wander/nomad/structs/config"
)

const (
	hostRefusal = "is not a name this agent serves"
	foreignHost = "evil.example.com"
	listedHost  = "Wander.Example.com."
)

func mustBeUnknownHost(t *testing.T, resp *http.Response, body string) {
	t.Helper()
	must.EqOp(t, http.StatusMisdirectedRequest, resp.StatusCode, must.Sprint(body))
	must.StrContains(t, body, hostRefusal)
	must.StrContains(t, body, "see http_allowed_hosts")
	must.EqOp(t, "text/plain; charset=utf-8", resp.Header.Get("Content-Type"))
	must.EqOp(t, "nosniff", resp.Header.Get("X-Content-Type-Options"))
}

// rawDo writes the request as given, for the forms that the Go client will not
// send.
func rawDo(t *testing.T, addr, request string) (int, string) {
	t.Helper()
	conn, err := net.Dial("tcp", addr)
	must.NoError(t, err)
	defer func() { _ = conn.Close() }()
	_, err = io.WriteString(conn, request)
	must.NoError(t, err)
	resp, err := http.ReadResponse(bufio.NewReader(conn), nil)
	must.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	must.NoError(t, err)
	return resp.StatusCode, string(body)
}

var hostRoutes = []struct {
	method, path string
}{
	{http.MethodGet, "/v1/jobs"},
	{http.MethodPut, "/v1/system/gc"},
	{http.MethodGet, "/v1/metrics"},
	{http.MethodGet, "/ui/"},
	{http.MethodGet, "/api/"},
	{http.MethodGet, "/"},
	{http.MethodGet, "/debug/pprof/"},
	{http.MethodGet, "//v1/jobs"},
}

func TestHTTP_Host_Unset(t *testing.T) {
	ci.Parallel(t)

	for name, list := range map[string][]string{"unset": nil, "empty": {}} {
		t.Run(name, func(t *testing.T) {
			httpTest(t, func(c *Config) {
				c.EnableDebug = true
				c.HTTPAllowedHosts = list
			}, func(s *TestAgent) {
				for _, r := range hostRoutes {
					t.Run(r.method+" "+r.path, func(t *testing.T) {
						resp, body := crossSiteDo(t, s, r.method, r.path, "", map[string]string{"Host": foreignHost})
						must.NotEq(t, http.StatusMisdirectedRequest, resp.StatusCode, must.Sprint(body))
						must.StrNotContains(t, body, hostRefusal)
					})
				}

				next := http.NewServeMux()
				must.True(t, s.Server.refuseUnknownHosts(next) == http.Handler(next))
			})
		})
	}
}

func TestHTTP_Host_Refused(t *testing.T) {
	ci.Parallel(t)

	httpTest(t, func(c *Config) {
		c.EnableDebug = true
		c.HTTPAllowedHosts = []string{listedHost}
		c.HTTPAPIResponseHeaders = map[string]string{"X-Custom": "yes"}
	}, func(s *TestAgent) {
		_, port, err := net.SplitHostPort(s.Server.Addr)
		must.NoError(t, err)
		foreign := net.JoinHostPort(foreignHost, port)

		for _, r := range hostRoutes {
			t.Run(r.method+" "+r.path, func(t *testing.T) {
				resp, body := crossSiteDo(t, s, r.method, r.path, "", map[string]string{"Host": foreign})
				mustBeUnknownHost(t, resp, body)
				must.EqOp(t, "yes", resp.Header.Get("X-Custom"))
				must.StrContains(t, body, strconv.Quote(foreign))
				must.StrNotContains(t, strings.ToLower(body), "wander.example.com")
			})
		}

		// A page whose name resolves to the agent sends matching Origin and
		// Host, which the cross-site rule accepts.
		t.Run("rebound write", func(t *testing.T) {
			resp, body := crossSiteDo(t, s, http.MethodPut, "/v1/system/gc", "", map[string]string{
				"Host":           foreign,
				"Origin":         "http://" + foreign,
				"Sec-Fetch-Site": "same-origin",
			})
			mustBeUnknownHost(t, resp, body)
		})

		// The host check runs before the cross-site check and the compression.
		t.Run("refused before the cross-site check", func(t *testing.T) {
			resp, body := crossSiteDo(t, s, http.MethodPut, "/v1/system/gc", "", map[string]string{
				"Host":           foreign,
				"Origin":         "http://other.example.net",
				"Sec-Fetch-Site": "cross-site",
			})
			mustBeUnknownHost(t, resp, body)
		})
		t.Run("refused outside the compression", func(t *testing.T) {
			resp, body := crossSiteDo(t, s, http.MethodGet, "/v1/jobs", "", map[string]string{
				"Host":            foreign,
				"Accept-Encoding": "gzip",
			})
			mustBeUnknownHost(t, resp, body)
			must.Eq(t, []string(nil), resp.Header.Values("Content-Encoding"))
			must.Eq(t, []string(nil), resp.Header.Values("Vary"))
		})

		for _, host := range []string{
			"127.0.0.1.evil.example",
			"localhost.evil.example",
			"evil-wander.example.com",
			"sub.wander.example.com",
			"wander.example.com.evil.example",
			"wander.example.com..",
			"::1",
			"wander.example.com:80:80",
		} {
			t.Run("look-alike "+host, func(t *testing.T) {
				resp, body := crossSiteDo(t, s, http.MethodGet, "/v1/jobs", "", map[string]string{"Host": host})
				mustBeUnknownHost(t, resp, body)
			})
		}

		for _, host := range []string{
			"wander.example.com",
			"WANDER.example.COM",
			"wander.example.com.",
			"wander.example.com:1",
			"Wander.Example.Com.:" + port,
			"127.0.0.1",
			"10.1.2.3:4646",
			"[::1]",
			"[::1]:4646",
			"localhost",
			"LocalHost:" + port,
		} {
			t.Run("allowed "+host, func(t *testing.T) {
				resp, body := crossSiteDo(t, s, http.MethodGet, "/v1/jobs", "", map[string]string{"Host": host})
				must.EqOp(t, http.StatusOK, resp.StatusCode, must.Sprint(body))
			})
		}

		// Forwarding headers are the sender's to choose.
		t.Run("forwarded headers are not read", func(t *testing.T) {
			resp, body := crossSiteDo(t, s, http.MethodGet, "/v1/jobs", "", map[string]string{
				"Host":             foreign,
				"X-Forwarded-Host": "localhost",
				"Forwarded":        "host=localhost",
			})
			mustBeUnknownHost(t, resp, body)
		})

		raw := []struct {
			name, request string
			status        int
		}{
			{"no host", "GET /v1/jobs HTTP/1.0\r\n\r\n", http.StatusOK},
			{"empty host", "GET /v1/jobs HTTP/1.1\r\nHost:\r\nConnection: close\r\n\r\n", http.StatusOK},
			{"absolute form with a foreign target",
				"GET http://evil.example.com/v1/jobs HTTP/1.1\r\nHost: localhost\r\nConnection: close\r\n\r\n",
				http.StatusMisdirectedRequest},
			{"absolute form with a served target",
				"GET http://localhost/v1/jobs HTTP/1.1\r\nHost: evil.example.com\r\nConnection: close\r\n\r\n",
				http.StatusOK},
		}
		for _, tc := range raw {
			t.Run(tc.name, func(t *testing.T) {
				status, body := rawDo(t, s.Server.Addr, tc.request)
				must.EqOp(t, tc.status, status, must.Sprint(body))
			})
		}

		t.Run("exec upgrade", func(t *testing.T) {
			u := url.URL{
				Scheme:   "ws",
				Host:     s.Server.Addr,
				Path:     "/v1/client/allocation/" + uuid.Generate() + "/exec",
				RawQuery: url.Values{"command": {`["ls"]`}, "task": {"web"}}.Encode(),
			}
			for _, tc := range []struct {
				host   string
				status int
			}{
				{foreign, http.StatusMisdirectedRequest},
				{s.Server.Addr, http.StatusSwitchingProtocols},
			} {
				header := http.Header{}
				header.Set("Host", tc.host)
				header.Set("Origin", "http://"+tc.host)
				conn, resp, err := (&websocket.Dialer{}).Dial(u.String(), header)
				if conn != nil {
					defer func() { _ = conn.Close() }()
				}
				must.NotNil(t, resp, must.Sprint(err))
				must.EqOp(t, tc.status, resp.StatusCode)
			}
		})
	})
}

func TestHTTP_Host_AdvertisedName(t *testing.T) {
	ci.Parallel(t)

	// sent is the Host that clients send for the advertised name.
	for _, tc := range []struct{ name, advertise, sent string }{
		{"ascii", "Agent.Wander.Test", "agent.wander.test"},
		{"non-ascii", "B\u00fccher.example", "xn--bcher-kva.example"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			httpTest(t, func(c *Config) {
				c.AdvertiseAddrs.HTTP = tc.advertise
				c.HTTPAllowedHosts = []string{"wander.example.com"}
			}, func(s *TestAgent) {
				_, port, err := net.SplitHostPort(s.Server.Addr)
				must.NoError(t, err)

				resp, body := crossSiteDo(t, s, http.MethodGet, "/v1/jobs", "",
					map[string]string{"Host": tc.sent + ":" + port})
				must.EqOp(t, http.StatusOK, resp.StatusCode, must.Sprint(body))

				// The web UI reaches the agent with an API client configured for the
				// advertised address. The name does not resolve here, so dial the
				// listener in its place.
				conf := api.DefaultConfig()
				conf.Address = "http://" + s.Config.AdvertiseAddrs.HTTP
				conf.HttpClient = &http.Client{Transport: &http.Transport{
					DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
						return (&net.Dialer{}).DialContext(ctx, network, s.Server.Addr)
					},
				}}
				client, err := api.NewClient(conf)
				must.NoError(t, err)
				_, _, err = client.Jobs().List(nil)
				must.NoError(t, err)
			})
		})
	}
}

// The UI's own requests to the agent pass through the same check.
func TestHTTP_Host_UIClient(t *testing.T) {
	// Not parallel: it changes uiEnabled, which is false in builds without the
	// ui tag.
	previous := uiEnabled
	t.Cleanup(func() { uiEnabled = previous })
	uiEnabled = true

	httpTest(t, func(c *Config) {
		c.UI = config.DefaultUIConfig()
		c.HTTPAllowedHosts = []string{"wander.example.com"}
	}, func(s *TestAgent) {
		// The page names the server only if the UI's request was served.
		resp, body := crossSiteDo(t, s, http.MethodGet, "/ui/servers", "",
			map[string]string{"Host": "wander.example.com"})
		must.EqOp(t, http.StatusOK, resp.StatusCode, must.Sprint(body))
		must.StrContains(t, body, s.Config.NodeName)
	})
}

// Workloads reach the task API with whatever Host value they like.
func TestHTTP_Host_TaskAPI(t *testing.T) {
	ci.Parallel(t)

	httpACLTest(t, func(c *Config) {
		c.HTTPAllowedHosts = []string{"wander.example.com"}
	}, func(s *TestAgent) {
		client := &http.Client{Transport: &http.Transport{
			DialContext: func(context.Context, string, string) (net.Conn, error) {
				return s.Agent.builtinDialer.Dial("tcp", "builtin")
			},
		}}
		defer client.CloseIdleConnections()

		req, err := http.NewRequest(http.MethodGet, "http://"+foreignHost+"/v1/agent/self", nil)
		must.NoError(t, err)
		setToken(req, s.RootToken)
		resp, err := client.Do(req)
		must.NoError(t, err)
		defer func() { _ = resp.Body.Close() }()
		body, err := io.ReadAll(resp.Body)
		must.NoError(t, err)
		must.EqOp(t, http.StatusOK, resp.StatusCode, must.Sprint(string(body)))
	})
}

// A reload keeps the list that the agent started with, also when it rebuilds
// the listeners, as a TLS change makes it do.
func TestAgent_Reload_KeepsHTTPAllowedHosts(t *testing.T) {
	ci.Parallel(t)

	httpTest(t, func(c *Config) {
		c.HTTPAllowedHosts = []string{"wander.example.com"}
	}, func(s *TestAgent) {
		next := s.Agent.GetConfig().Copy()
		next.LogLevel = "trace"
		next.HTTPAllowedHosts = []string{"other.example.com"}
		must.NoError(t, s.Agent.Reload(next))
		must.Eq(t, []string{"wander.example.com"}, s.Agent.GetConfig().HTTPAllowedHosts)

		// Bind a free port, as another test can take the old one while it is
		// closed.
		s.Agent.GetConfig().normalizedAddrs = &NormalizedAddrs{HTTP: []string{"127.0.0.1:0"}}
		command := &Command{agent: s.Agent, httpServers: s.Servers}
		must.NoError(t, command.reloadHTTPServer())
		s.Servers, s.Server = command.httpServers, command.httpServers[0]

		for host, status := range map[string]int{
			"wander.example.com": http.StatusOK,
			"other.example.com":  http.StatusMisdirectedRequest,
		} {
			resp, body := crossSiteDo(t, s, http.MethodGet, "/v1/jobs", "", map[string]string{"Host": host})
			must.EqOp(t, status, resp.StatusCode, must.Sprint(body))
		}
	})
}

func TestHostGuard_Entries(t *testing.T) {
	ci.Parallel(t)

	label := strings.Repeat("a", 63)
	longest := strings.Join([]string{label, label, label, strings.Repeat("a", 61)}, ".")

	cases := []struct {
		entry  string
		host   string // a Host value the entry admits
		reason string // empty when the entry is valid
	}{
		{entry: "wander.example.com", host: "wander.example.com"},
		{entry: "Wander.Example.COM.", host: "wander.example.com"},
		{entry: "wander_server.consul", host: "wander_server.consul"},
		{entry: "xn--bcher-kva.example", host: "xn--bcher-kva.example"},
		{entry: "wander", host: "wander:4646"},
		{entry: "1.example", host: "1.example"},
		{entry: "192.0.2.1", host: "192.0.2.1"},
		{entry: "2001:db8::1", host: "[2001:db8::1]"},
		{entry: "[2001:db8::1]", host: "[2001:db8::1]:4646"},
		{entry: label + ".example", host: label + ".example"},
		{entry: longest, host: longest},
		{entry: "", reason: "empty"},
		{entry: ".", reason: "empty label"},
		{entry: "http://wander.example.com", reason: "without a scheme or path"},
		{entry: "wander.example.com/ui", reason: "without a scheme or path"},
		{entry: "wander.example.com:4646", reason: "ports are ignored"},
		{entry: "192.0.2.1:4646", reason: "ports are ignored"},
		{entry: "[::1]:4646", reason: "ports are ignored"},
		{entry: "*", reason: "wildcards"},
		{entry: "*.example.com", reason: "wildcards"},
		{entry: "b\u00fccher.example", reason: "punycode"},
		{entry: "wander..example.com", reason: "empty label"},
		{entry: ".example.com", reason: "empty label"},
		{entry: "wander.example.com..", reason: "empty label"},
		{entry: label + "a.example", reason: "63"},
		{entry: longest + "a", reason: "253"},
		{entry: "fe80::1%en0", reason: "zone"},
		{entry: "[fe80::1%en0]", reason: "zone"},
		{entry: "[192.0.2.1]", reason: "IPv6"},
		{entry: "[wander]", reason: "IPv6"},
		{entry: "2001:db8::zz", reason: "IPv6"},
		{entry: "999.0.0.1", reason: "not a valid IP address"},
		{entry: "127.1", reason: "not a valid IP address"},
		{entry: "wander example", reason: "letters, digits"},
		{entry: "user@wander", reason: "letters, digits"},
	}
	for _, tc := range cases {
		t.Run(tc.entry, func(t *testing.T) {
			guard, err := newHostGuard(&Config{HTTPAllowedHosts: []string{tc.entry}})
			if tc.reason == "" {
				must.NoError(t, err)
				must.True(t, guard.allows(tc.host))
				return
			}
			must.ErrorContains(t, err, "invalid http_allowed_hosts value "+strconv.Quote(tc.entry))
			must.ErrorContains(t, err, tc.reason)
		})
	}
}

func TestHostGuard_Allows(t *testing.T) {
	ci.Parallel(t)

	for _, list := range [][]string{nil, {}} {
		guard, err := newHostGuard(&Config{HTTPAllowedHosts: list})
		must.NoError(t, err)
		must.Nil(t, guard)
	}

	guard, err := newHostGuard(&Config{
		HTTPAllowedHosts: []string{"listed.example", "kiosk.example"},
		// Implied names are not validated, so that an odd advertise value
		// cannot stop the agent from starting.
		AdvertiseAddrs:  &AdvertiseAddrs{HTTP: "Odd Name.example.:4646"},
		normalizedAddrs: &NormalizedAddrs{HTTP: []string{"Bound.example:4646", "0.0.0.0:4646", ":4646"}},
	})
	must.NoError(t, err)

	for host, want := range map[string]bool{
		"":                    true,
		"listed.example":      true,
		"bound.example":       true,
		"odd name.example":    true,
		"127.0.0.1.":          true,
		"[::ffff:192.0.2.1]":  true,
		":4646":               false,
		".":                   false,
		"listed.example:":     false,
		"listed.example:http": false,
		"[::1":                false,
		"[::1]4646":           false,
		"[::1]:":              false,
		"[::1%evil.example]":  false,
		"[127.0.0.1]":         false,
		"[listed.example]":    false,
		"a:b:c":               false,
		"kiosk.example":       true,
		// The Kelvin sign lower-cases to "k".
		"\u212aiosk.example": false,
		"other.example":      false,
	} {
		t.Run(host, func(t *testing.T) {
			must.EqOp(t, want, guard.allows(host))
		})
	}
}

func TestHTTPServer_HostStartUp(t *testing.T) {
	ci.Parallel(t)

	start := func(hosts []string) ([]*HTTPServer, error) {
		logger := log.NewInterceptLogger(&log.LoggerOptions{Output: io.Discard})
		conf := DevConfig(nil)
		conf.HTTPAllowedHosts = hosts
		conf.normalizedAddrs = &NormalizedAddrs{HTTP: []string{"127.0.0.1:0", "127.0.0.1:0"}}
		agent := &Agent{logger: logger, httpLogger: logger, config: conf}
		srvs, err := NewHTTPServers(agent, conf)
		for _, srv := range srvs {
			srv.Shutdown()
		}
		return srvs, err
	}

	t.Run("invalid entry", func(t *testing.T) {
		_, err := start([]string{"ok.example", "*"})
		must.ErrorContains(t, err, `"*"`)
	})
	t.Run("one guard for both listeners", func(t *testing.T) {
		srvs, err := start([]string{"ok.example"})
		must.NoError(t, err)
		must.Len(t, 2, srvs)
		must.NotNil(t, srvs[0].hosts)
		must.True(t, srvs[0].hosts == srvs[1].hosts)
		must.True(t, srvs[0].hosts.logLimiter != srvs[0].crossSite.logLimiter)
	})
}

func TestHostGuard_RefusalLog(t *testing.T) {
	ci.Parallel(t)

	var buf bytes.Buffer
	guard, err := newHostGuard(&Config{HTTPAllowedHosts: []string{"wander.test"}})
	must.NoError(t, err)
	s := &HTTPServer{
		agent:  &Agent{config: &Config{}},
		hosts:  guard,
		logger: log.New(&log.LoggerOptions{Output: &buf, Level: log.Warn}),
	}
	h := s.refuseUnknownHosts(http.NotFoundHandler())

	for range 500 {
		req := httptest.NewRequest(http.MethodPost, "http://wander.test/v1/jobs", nil)
		req.Host = "\"<script>\x1b\n" + strings.Repeat("a", 4000)
		resp := httptest.NewRecorder()
		h.ServeHTTP(resp, req)
		must.EqOp(t, http.StatusMisdirectedRequest, resp.Code)
		must.Less(t, 600, resp.Body.Len())
		must.StrNotContains(t, resp.Body.String(), "\x1b")
		must.StrNotContains(t, strings.TrimSuffix(resp.Body.String(), "\n"), "\n")
		must.StrContains(t, resp.Body.String(), `Host "\"<script>\x1b\naaa`)
	}

	lines := strings.Count(buf.String(), "refused request for unknown host")
	must.Greater(t, 0, lines)
	must.Less(t, 500, lines)
	must.StrContains(t, buf.String(), "method=POST")
	must.StrContains(t, buf.String(), "path=/v1/jobs")
	must.StrContains(t, buf.String(), "remote_address=192.0.2.1:1234")

	// The sender also chooses the path.
	buf.Reset()
	guard.logLimiter = rate.NewLimiter(1, 1)
	req := httptest.NewRequest(http.MethodGet, "http://wander.test/v1/job/"+strings.Repeat("p", 4000), nil)
	req.Host = strings.Repeat("h", 4000)
	req.Method = strings.Repeat("M", 4000)
	h.ServeHTTP(httptest.NewRecorder(), req)

	must.StrContains(t, buf.String(), "path=/v1/job/ppp")
	must.StrContains(t, buf.String(), "host=hhh")
	must.StrNotContains(t, buf.String(), strings.Repeat("p", maxEchoedValue))
	must.StrNotContains(t, buf.String(), strings.Repeat("h", maxEchoedValue+1))
	must.StrContains(t, buf.String(), "method=MMM")
	must.StrNotContains(t, buf.String(), strings.Repeat("M", maxEchoedValue+1))
}

// OPTIONS * names no path, and the standard library answers it ahead of every
// handler unless the server says otherwise.
func TestHTTP_Host_ServerOptions(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name    string
		allowed []string
		host    string
		status  int
		body    string
	}{
		{name: "no list", host: foreignHost, status: http.StatusOK},
		{name: "listed host", allowed: []string{listedHost}, host: listedHost, status: http.StatusOK},
		{name: "unknown host", allowed: []string{listedHost}, host: foreignHost,
			status: http.StatusMisdirectedRequest, body: hostRefusal},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			httpTest(t, func(c *Config) {
				c.HTTPAllowedHosts = tc.allowed
			}, func(s *TestAgent) {
				status, body := rawDo(t, s.Server.Addr, "OPTIONS * HTTP/1.1\r\nHost: "+tc.host+
					"\r\nAccept-Encoding: gzip\r\nContent-Length: 4\r\nConnection: close\r\n\r\nbody")
				must.EqOp(t, tc.status, status, must.Sprint(body))
				if tc.body == "" {
					must.EqOp(t, "", body)
					return
				}
				must.StrContains(t, body, tc.body)
			})
		})
	}
}
