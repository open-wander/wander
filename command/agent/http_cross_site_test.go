// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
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

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/helper/uuid"
	"github.com/open-wander/wander/nomad/structs/config"
)

// apiRefusal is the part of the refusal that the UI's own cross-site rule does
// not share.
const apiRefusal = "may not change state through this agent"

const (
	foreignOrigin = "http://evil.example.com"
	listedOrigin  = "http://app.example.com:8080"
)

// crossSiteDo sends a request through the real listener and returns the
// response with its body already read.
func crossSiteDo(t *testing.T, s *TestAgent, method, path, body string, headers map[string]string) (*http.Response, string) {
	t.Helper()
	req, err := http.NewRequest(method, "http://"+s.Server.Addr+path, strings.NewReader(body))
	must.NoError(t, err)
	for name, value := range headers {
		// "self" stands for the agent's own origin, unknown until it starts.
		if value == "self" {
			value = "http://" + s.Server.Addr
		}
		req.Header.Set(name, value)
		// The client ignores a Host entry in the header map.
		if name == "Host" {
			req.Host = value
		}
	}

	client := noProxyHTTPClient()
	client.Transport.(*http.Transport).DisableCompression = true
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	defer client.CloseIdleConnections()

	resp, err := client.Do(req)
	must.NoError(t, err)
	defer func() { _ = resp.Body.Close() }()
	out, err := io.ReadAll(resp.Body)
	must.NoError(t, err)
	return resp, string(out)
}

func mustBeRefused(t *testing.T, resp *http.Response, body string) {
	t.Helper()
	must.EqOp(t, http.StatusForbidden, resp.StatusCode, must.Sprint(body))
	must.StrContains(t, body, apiRefusal)
	must.StrContains(t, body, "http_api_cors_allowed_origins")
	must.EqOp(t, "text/plain; charset=utf-8", resp.Header.Get("Content-Type"))
	must.EqOp(t, "nosniff", resp.Header.Get("X-Content-Type-Options"))
}

var crossSiteRefused = []struct {
	name    string
	headers map[string]string
}{
	{"foreign origin", map[string]string{"Origin": foreignOrigin}},
	{"sec-fetch-site cross-site", map[string]string{"Sec-Fetch-Site": "cross-site"}},
	{"same-site with foreign origin", map[string]string{"Sec-Fetch-Site": "same-site", "Origin": foreignOrigin}},
	{"null origin", map[string]string{"Origin": "null"}},
}

var crossSiteAccepted = []struct {
	name    string
	headers map[string]string
}{
	{"no browser headers", nil},
	{"sec-fetch-site same-origin", map[string]string{"Sec-Fetch-Site": "same-origin"}},
	{"origin equal to host", map[string]string{"Origin": "self"}},
}

var crossSiteWrites = []struct {
	name, method, path, body string
}{
	{"job register", http.MethodPost, "/v1/jobs", `{}`},
	{"node drain", http.MethodPost, "/v1/node/" + uuid.Generate() + "/drain", `{}`},
	{"acl bootstrap", http.MethodPut, "/v1/acl/bootstrap", ""},
	{"agent join", http.MethodPut, "/v1/agent/join?address=127.0.0.1:1", ""},
	{"agent force-leave", http.MethodPost, "/v1/agent/force-leave?node=absent", ""},
	{"variable write", http.MethodPut, "/v1/var/cross/site", `{}`},
	{"variable delete", http.MethodDelete, "/v1/var/cross/site", ""},
	{"allocation restart", http.MethodPut, "/v1/client/allocation/" + uuid.Generate() + "/restart", `{}`},
	{"uncleaned path", http.MethodPost, "/ui/../v1/jobs", `{}`},
}

func TestHTTP_CrossSite_Writes(t *testing.T) {
	ci.Parallel(t)

	httpTest(t, func(c *Config) {
		c.HTTPAPIResponseHeaders = map[string]string{"X-Custom": "yes"}
	}, func(s *TestAgent) {
		for _, w := range crossSiteWrites {
			for _, tc := range crossSiteRefused {
				t.Run(w.name+"/"+tc.name, func(t *testing.T) {
					resp, body := crossSiteDo(t, s, w.method, w.path, w.body, tc.headers)
					mustBeRefused(t, resp, body)
					must.EqOp(t, "yes", resp.Header.Get("X-Custom"))
				})
			}
			for _, tc := range crossSiteAccepted {
				t.Run(w.name+"/"+tc.name, func(t *testing.T) {
					_, body := crossSiteDo(t, s, w.method, w.path, w.body, tc.headers)
					must.StrNotContains(t, body, apiRefusal)
				})
			}
		}
	})
}

// The UI has its own rule, which accepts htmx behind a proxy that rewrites
// Host.
func TestHTTP_CrossSite_UIRoutesKeepTheirRule(t *testing.T) {
	// Not parallel: it changes uiEnabled, which is false in builds without the
	// ui tag, and those register no /api/ routes.
	previous := uiEnabled
	t.Cleanup(func() { uiEnabled = previous })
	uiEnabled = true

	httpTest(t, func(c *Config) {
		c.UI = config.DefaultUIConfig()
	}, func(s *TestAgent) {
		for _, path := range []string{"/ui/variables", "/api/namespace/select"} {
			t.Run(path, func(t *testing.T) {
				_, body := crossSiteDo(t, s, http.MethodPost, path, "",
					map[string]string{"Origin": foreignOrigin, "HX-Request": "true"})
				must.StrNotContains(t, body, apiRefusal)
			})
		}
	})
}

func TestHTTP_CrossSite_ClientGC(t *testing.T) {
	ci.Parallel(t)

	httpTest(t, nil, func(s *TestAgent) {
		routes := []string{"/v1/client/gc", "/v1/client/allocation/" + uuid.Generate() + "/gc"}
		for _, path := range routes {
			for _, method := range []string{http.MethodGet, http.MethodPut, http.MethodPost} {
				for _, tc := range crossSiteRefused {
					t.Run(method+" "+path+" "+tc.name, func(t *testing.T) {
						resp, body := crossSiteDo(t, s, method, path, "", tc.headers)
						mustBeRefused(t, resp, body)
					})
				}
				for _, tc := range crossSiteAccepted {
					t.Run(method+" "+path+" "+tc.name, func(t *testing.T) {
						resp, body := crossSiteDo(t, s, method, path, "", tc.headers)
						must.StrNotContains(t, body, apiRefusal)
						must.NotEq(t, http.StatusMethodNotAllowed, resp.StatusCode)
					})
				}
			}
			for _, method := range []string{http.MethodOptions, http.MethodHead, http.MethodDelete, http.MethodPatch} {
				t.Run(method+" "+path, func(t *testing.T) {
					resp, body := crossSiteDo(t, s, method, path, "", nil)
					must.EqOp(t, http.StatusMethodNotAllowed, resp.StatusCode, must.Sprint(body))
				})
			}
		}
		t.Run("preflight "+routes[1], func(t *testing.T) {
			resp, body := crossSiteDo(t, s, http.MethodOptions, routes[1], "", map[string]string{
				"Origin":                        foreignOrigin,
				"Access-Control-Request-Method": http.MethodGet,
			})
			must.EqOp(t, http.StatusNoContent, resp.StatusCode, must.Sprint(body))
		})
	})
}

// The api client asks for gzip, and the agent compresses even an empty answer.
func TestHTTP_CrossSite_APIClientGC(t *testing.T) {
	ci.Parallel(t)

	httpTest(t, nil, func(s *TestAgent) {
		must.NoError(t, s.Client().Nodes().GC(s.Agent.client.NodeID(), nil))
	})
}

func TestHTTP_CrossSite_AllocRestartMethods(t *testing.T) {
	ci.Parallel(t)

	httpTest(t, nil, func(s *TestAgent) {
		path := "/v1/client/allocation/" + uuid.Generate() + "/restart"
		for _, method := range []string{http.MethodGet, http.MethodHead, http.MethodDelete} {
			t.Run(method, func(t *testing.T) {
				resp, body := crossSiteDo(t, s, method, path, "", nil)
				must.EqOp(t, http.StatusMethodNotAllowed, resp.StatusCode, must.Sprint(body))
			})
		}
		for _, method := range []string{http.MethodPut, http.MethodPost} {
			t.Run(method, func(t *testing.T) {
				resp, body := crossSiteDo(t, s, method, path, `{}`, nil)
				must.EqOp(t, http.StatusNotFound, resp.StatusCode, must.Sprint(body))
			})
		}
	})
}

// With no origins configured every origin may read the CORS routes. Listing
// origins restricts the cross-origin responses to them.
func TestHTTP_CrossSite_ReadsAndPreflight(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name    string
		origins []string
		// wantAllowed is the Access-Control-Allow-Origin each origin gets.
		foreignAllowed, listedAllowed string
		listedMayWrite                bool
	}{
		{name: "unset", foreignAllowed: "*", listedAllowed: "*"},
		{name: "listed", origins: []string{listedOrigin}, listedAllowed: listedOrigin, listedMayWrite: true},
	}

	paths := []string{
		"/v1/client/fs/ls/" + uuid.Generate(),
		"/v1/client/stats",
		"/v1/client/allocation/" + uuid.Generate() + "/stats",
		"/v1/client/metadata",
		"/v1/vars",
		"/v1/var/cross/site",
	}

	for _, config := range cases {
		t.Run(config.name, func(t *testing.T) {
			ci.Parallel(t)

			httpTest(t, func(c *Config) {
				c.HTTPAPIResponseHeaders = map[string]string{"X-Custom": "yes"}
				c.HTTPAPICORSAllowedOrigins = config.origins
			}, func(s *TestAgent) {
				readers := map[string]string{foreignOrigin: config.foreignAllowed, listedOrigin: config.listedAllowed}
				for origin, allowed := range readers {
					for _, path := range paths {
						t.Run("read "+origin+" "+path, func(t *testing.T) {
							resp, body := crossSiteDo(t, s, http.MethodGet, path, "",
								map[string]string{"Origin": origin, "Sec-Fetch-Site": "cross-site"})
							must.StrNotContains(t, body, apiRefusal)
							must.EqOp(t, allowed, resp.Header.Get("Access-Control-Allow-Origin"))
							credentials := ""
							if allowed != "" {
								credentials = "true"
							}
							must.EqOp(t, credentials, resp.Header.Get("Access-Control-Allow-Credentials"))
							must.Eq(t, []string{"Accept-Encoding", "Origin"}, resp.Header.Values("Vary"))
							must.Eq(t, []string(nil), resp.Header.Values("Access-Control-Allow-Methods"))
							must.EqOp(t, "yes", resp.Header.Get("X-Custom"))
						})
					}
				}

				t.Run("read without a CORS route", func(t *testing.T) {
					resp, body := crossSiteDo(t, s, http.MethodGet, "/v1/jobs", "",
						map[string]string{"Origin": foreignOrigin, "Sec-Fetch-Site": "cross-site"})
					must.EqOp(t, http.StatusOK, resp.StatusCode, must.Sprint(body))
					must.EqOp(t, "", resp.Header.Get("Access-Control-Allow-Origin"))
					must.EqOp(t, "yes", resp.Header.Get("X-Custom"))
				})

				preflights := []struct {
					origin, method string
					wantOrigin     string
				}{
					{foreignOrigin, http.MethodGet, config.foreignAllowed},
					{foreignOrigin, http.MethodHead, config.foreignAllowed},
					{foreignOrigin, http.MethodPut, ""},
					{foreignOrigin, http.MethodDelete, ""},
					{listedOrigin, http.MethodGet, config.listedAllowed},
					{listedOrigin, http.MethodPut, ""},
					{listedOrigin, http.MethodDelete, ""},
				}
				for _, tc := range preflights {
					if tc.origin == listedOrigin && config.listedMayWrite {
						tc.wantOrigin = listedOrigin
					}
					t.Run("preflight "+tc.origin+" "+tc.method, func(t *testing.T) {
						resp, _ := crossSiteDo(t, s, http.MethodOptions, "/v1/var/cross/site", "", map[string]string{
							"Origin":                        tc.origin,
							"Access-Control-Request-Method": tc.method,
						})
						must.EqOp(t, http.StatusNoContent, resp.StatusCode)
						wantMethod := ""
						if tc.wantOrigin != "" {
							wantMethod = tc.method
						}
						must.EqOp(t, tc.wantOrigin, resp.Header.Get("Access-Control-Allow-Origin"))
						must.EqOp(t, wantMethod, resp.Header.Get("Access-Control-Allow-Methods"))
					})
				}

				t.Run("listed origin writes", func(t *testing.T) {
					resp, body := crossSiteDo(t, s, http.MethodPut, "/v1/var/cross/site", `{}`,
						map[string]string{"Origin": listedOrigin, "Sec-Fetch-Site": "cross-site"})
					if config.listedMayWrite {
						must.StrNotContains(t, body, apiRefusal)
					} else {
						mustBeRefused(t, resp, body)
					}
				})
				t.Run("unlisted origin still refused", func(t *testing.T) {
					resp, body := crossSiteDo(t, s, http.MethodPut, "/v1/var/cross/site", `{}`,
						map[string]string{"Origin": foreignOrigin})
					mustBeRefused(t, resp, body)
				})
			})
		})
	}
}

func TestHTTP_CrossSite_Wildcard(t *testing.T) {
	ci.Parallel(t)

	httpTest(t, func(c *Config) {
		c.HTTPAPICORSAllowedOrigins = []string{"*"}
	}, func(s *TestAgent) {
		for _, w := range crossSiteWrites {
			for _, tc := range crossSiteRefused {
				t.Run(w.name+"/"+tc.name, func(t *testing.T) {
					_, body := crossSiteDo(t, s, w.method, w.path, w.body, tc.headers)
					must.StrNotContains(t, body, apiRefusal)
				})
			}
		}
		resp, _ := crossSiteDo(t, s, http.MethodOptions, "/v1/var/cross/site", "", map[string]string{
			"Origin":                        foreignOrigin,
			"Access-Control-Request-Method": http.MethodPut,
		})
		must.EqOp(t, http.MethodPut, resp.Header.Get("Access-Control-Allow-Methods"))
	})
}

func TestHTTP_CrossSite_ExecUpgrade(t *testing.T) {
	ci.Parallel(t)

	httpTest(t, nil, func(s *TestAgent) {
		u := url.URL{
			Scheme:   "ws",
			Host:     s.Server.Addr,
			Path:     "/v1/client/allocation/" + uuid.Generate() + "/exec",
			RawQuery: url.Values{"command": {`["ls"]`}, "task": {"web"}}.Encode(),
		}
		cases := []struct {
			name, origin string
			status       int
		}{
			{"foreign origin", foreignOrigin, http.StatusForbidden},
			{"no origin", "", http.StatusSwitchingProtocols},
			{"same origin", "http://" + s.Server.Addr, http.StatusSwitchingProtocols},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				header := http.Header{}
				if tc.origin != "" {
					header.Set("Origin", tc.origin)
				}
				dialer := &websocket.Dialer{}
				conn, resp, err := dialer.Dial(u.String(), header)
				if conn != nil {
					defer func() { _ = conn.Close() }()
				}
				must.NotNil(t, resp, must.Sprint(err))
				must.EqOp(t, tc.status, resp.StatusCode)
			})
		}
	})
}

func TestHTTP_CrossSite_TaskAPI(t *testing.T) {
	ci.Parallel(t)

	httpACLTest(t, nil, func(s *TestAgent) {
		client := &http.Client{Transport: &http.Transport{
			DialContext: func(context.Context, string, string) (net.Conn, error) {
				return s.Agent.builtinDialer.Dial("tcp", "builtin")
			},
		}}
		defer client.CloseIdleConnections()

		do := func(method, path, origin string) (int, string) {
			req, err := http.NewRequest(method, "http://builtin"+path, nil)
			must.NoError(t, err)
			setToken(req, s.RootToken)
			if origin != "" {
				req.Header.Set("Origin", origin)
			}
			resp, err := client.Do(req)
			must.NoError(t, err)
			defer func() { _ = resp.Body.Close() }()
			body, err := io.ReadAll(resp.Body)
			must.NoError(t, err)
			return resp.StatusCode, string(body)
		}

		status, body := do(http.MethodPut, "/v1/system/gc", foreignOrigin)
		must.EqOp(t, http.StatusForbidden, status)
		must.StrContains(t, body, apiRefusal)

		status, body = do(http.MethodPut, "/v1/system/gc", "")
		must.EqOp(t, http.StatusOK, status, must.Sprint(body))

		status, body = do(http.MethodGet, "/v1/agent/self", "")
		must.EqOp(t, http.StatusOK, status, must.Sprint(body))
	})
}

func TestCrossSiteGuard_Origins(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		origin string
		reason string // empty when the origin is valid
	}{
		{"https://app.example.com", ""},
		{"http://localhost:3000", ""},
		{"http://app.example.com:65535", ""},
		{"https://xn--bcher-kva.example", ""},
		{"http://[::1]:3000", ""},
		{"http://[2001:db8::1]", ""},
		{"http://[::ffff:102:304]", ""},
		{"chrome-extension://abcdefgh", ""},
		{"*", ""},
		{"", "scheme://host[:port]"},
		{"null", "scheme://host[:port]"},
		{"app.example.com", "scheme://host[:port]"},
		{"https://", "scheme://host[:port]"},
		{"https://app.example.com/", "scheme://host[:port]"},
		{"https://app.example.com/path", "scheme://host[:port]"},
		{"https://app.example.com?x=1", "scheme://host[:port]"},
		{"https://app.example.com#x", "scheme://host[:port]"},
		{"https://user@app.example.com", "scheme://host[:port]"},
		{"HTTPS://app.example.com", "scheme://host[:port]"},
		{"https://*.example.com", "wildcard"},
		{"https://App.example.com", "lower case"},
		{"https://app.example.com:443", "default port"},
		{"http://app.example.com:80", "default port"},
		{"http://app.example.com:", "no port after the colon"},
		{"http://[::1]:", "no port after the colon"},
		{"http://app.example.com:65536", "between 1 and 65535"},
		{"http://app.example.com:0", "between 1 and 65535"},
		{"http://app.example.com:08080", "leading zeros"},
		{"https://b\u00fccher.example", "punycode"},
		{"http://[0:0:0:0:0:0:0:1]:3000", `"[::1]"`},
		{"http://[2001:db8:0::1]", `"[2001:db8::1]"`},
		{"http://[::ffff:1.2.3.4]", `"[::ffff:102:304]"`},
		{"http://[fe80::1%25en0]", "scheme://host[:port]"},
	}
	for _, tc := range cases {
		t.Run(tc.origin, func(t *testing.T) {
			_, err := newCrossSiteGuard([]string{tc.origin})
			if tc.reason == "" {
				must.NoError(t, err)
				return
			}
			must.ErrorContains(t, err, "http_api_cors_allowed_origins")
			must.StrContains(t, err.Error(), strconv.Quote(tc.origin))
			must.StrContains(t, err.Error(), tc.reason)
		})
	}
}

func TestHTTPServer_CrossSiteStartUp(t *testing.T) {
	ci.Parallel(t)

	start := func(origins []string) (string, error) {
		var buf bytes.Buffer
		logger := log.NewInterceptLogger(&log.LoggerOptions{Output: &buf, Level: log.Warn})
		conf := DevConfig(nil)
		conf.HTTPAPICORSAllowedOrigins = origins
		conf.normalizedAddrs = &NormalizedAddrs{HTTP: []string{"127.0.0.1:0", "127.0.0.1:0"}}
		agent := &Agent{logger: logger, httpLogger: logger, config: conf}
		srvs, err := NewHTTPServers(agent, conf)
		for _, srv := range srvs {
			srv.Shutdown()
		}
		return buf.String(), err
	}

	t.Run("invalid origin", func(t *testing.T) {
		_, err := start([]string{"https://ok.example.com", "nonsense"})
		must.ErrorContains(t, err, `"nonsense"`)
	})
	t.Run("wildcard warns once", func(t *testing.T) {
		out, err := start([]string{"*"})
		must.NoError(t, err)
		must.EqOp(t, 1, strings.Count(out, "cross-site write check is off"), must.Sprint(out))
	})
	t.Run("list does not warn", func(t *testing.T) {
		out, err := start([]string{listedOrigin})
		must.NoError(t, err)
		must.StrNotContains(t, out, "cross-site write check is off")
	})
}

func TestCrossSiteGuard_RefusalLog(t *testing.T) {
	ci.Parallel(t)

	var buf bytes.Buffer
	guard, err := newCrossSiteGuard(nil)
	must.NoError(t, err)
	s := &HTTPServer{
		agent:     &Agent{config: &Config{}},
		mux:       http.NewServeMux(),
		crossSite: guard,
		logger:    log.New(&log.LoggerOptions{Output: &buf, Level: log.Warn}),
	}
	h := s.refuseCrossSiteWrites(s.mux)

	origin := "http://\"<script>\x1b\n" + strings.Repeat("a", 4000)
	for range 500 {
		req := httptest.NewRequest(http.MethodPost, "http://wander.test/v1/jobs", nil)
		req.Header["Origin"] = []string{origin}
		resp := httptest.NewRecorder()
		h.ServeHTTP(resp, req)
		must.EqOp(t, http.StatusForbidden, resp.Code)
		must.Less(t, 600, resp.Body.Len())
		must.StrNotContains(t, resp.Body.String(), "\x1b")
		must.StrNotContains(t, strings.TrimSuffix(resp.Body.String(), "\n"), "\n")
		must.StrContains(t, resp.Body.String(), `origin "http://\"<script>\x1b\naaa`)
	}

	lines := strings.Count(buf.String(), "refused cross-site request")
	must.Greater(t, 0, lines)
	must.Less(t, 500, lines)
	must.StrContains(t, buf.String(), "method=POST")
	must.StrContains(t, buf.String(), "path=/v1/jobs")
	must.StrContains(t, buf.String(), "host=wander.test")

	// The sender also chooses the method, the path and the host.
	buf.Reset()
	s.crossSite.logLimiter = rate.NewLimiter(1, 1)
	req := httptest.NewRequest(http.MethodPost, "http://wander.test/v1/job/"+strings.Repeat("p", 4000), nil)
	req.Host = strings.Repeat("h", 4000)
	req.Method = strings.Repeat("M", 4000)
	req.Header.Set("Origin", foreignOrigin)
	h.ServeHTTP(httptest.NewRecorder(), req)

	must.StrContains(t, buf.String(), "path=/v1/job/ppp")
	must.StrContains(t, buf.String(), "host=hhh")
	must.StrNotContains(t, buf.String(), strings.Repeat("p", maxEchoedValue))
	must.StrNotContains(t, buf.String(), strings.Repeat("h", maxEchoedValue+1))
	must.StrContains(t, buf.String(), "method=MMM")
	must.StrNotContains(t, buf.String(), strings.Repeat("M", maxEchoedValue+1))
}
