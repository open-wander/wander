// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"
	"time"

	"github.com/shoenig/test/must"
)

// Changes os.Args, so it must not run in parallel.
func TestHTTP_DebugPprofRoutes(t *testing.T) {
	s := makeHTTPServer(t, func(c *Config) { c.EnableDebug = true })
	defer s.Shutdown()

	original := os.Args
	defer func() { os.Args = original }()
	os.Args = []string{"wander", "agent", "-vault-token=shh", "-dev"}

	get := func(t *testing.T, target string) *httptest.ResponseRecorder {
		// A capture that is not refused runs until its caller goes away.
		ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		defer cancel()
		response := httptest.NewRecorder()
		s.Server.mux.ServeHTTP(response, httptest.NewRequestWithContext(ctx, http.MethodGet, target, nil))
		return response
	}

	t.Run("cmdline hides secret flags", func(t *testing.T) {
		response := get(t, "/debug/pprof/cmdline")
		must.EqOp(t, http.StatusOK, response.Code)
		must.EqOp(t, "wander\x00agent\x00-vault-token=<redacted>\x00-dev", response.Body.String())
	})

	cases := []struct {
		name   string
		target string
		code   int
	}{
		{name: "long CPU profile", target: "/debug/pprof/profile?seconds=601", code: http.StatusBadRequest},
		{name: "long trace", target: "/debug/pprof/trace?seconds=600.5", code: http.StatusBadRequest},
		{name: "CPU profile at the limit", target: "/debug/pprof/profile?seconds=600", code: http.StatusOK},
		{name: "short trace", target: "/debug/pprof/trace?seconds=0.01", code: http.StatusOK},
		{name: "other profiles", target: "/debug/pprof/goroutine?debug=1", code: http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			must.EqOp(t, tc.code, get(t, tc.target).Code)
		})
	}
}
