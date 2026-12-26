// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/hashicorp/go-hclog"
	"github.com/shoenig/test/must"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/structs"
)

func TestHTTP_AgentSelf_HidesConfigCredentials(t *testing.T) {
	ci.Parallel(t)

	const provider = "provider=digitalocean api_token=shh"
	const hidden = "provider=digitalocean api_token=<redacted>"

	httpTest(t, nil, func(s *TestAgent) {
		// Set after start, so that nothing tries to use them.
		s.Config.Consul.Auth = "user:shh"
		s.Config.Telemetry.CirconusCheckSubmissionURL = "https://broker/module/httptrap/id/shh"
		s.Config.Server.RetryJoin = []string{provider}
		s.Config.Server.StartJoin = []string{"10.0.0.1"}
		s.Config.Server.ServerJoin = &ServerJoin{RetryJoin: []string{provider}, StartJoin: []string{provider}}
		s.Config.Client.ServerJoin = &ServerJoin{RetryJoin: []string{provider}}

		obj, err := s.Server.AgentSelfRequest(httptest.NewRecorder(),
			httptest.NewRequest(http.MethodGet, "/v1/agent/self", nil))
		must.NoError(t, err)
		got := obj.(agentSelf).Config

		must.EqOp(t, "user:<redacted>", got.Consul.Auth)
		must.EqOp(t, "<redacted>", got.Telemetry.CirconusCheckSubmissionURL)
		must.Eq(t, []string{hidden}, got.Server.RetryJoin)
		must.Eq(t, []string{"10.0.0.1"}, got.Server.StartJoin)
		must.Eq(t, []string{hidden}, got.Server.ServerJoin.RetryJoin)
		must.Eq(t, []string{hidden}, got.Server.ServerJoin.StartJoin)
		must.Eq(t, []string{hidden}, got.Client.ServerJoin.RetryJoin)

		// The agent's own configuration is left as it was.
		must.EqOp(t, "user:shh", s.Config.Consul.Auth)
		must.Eq(t, []string{provider}, s.Config.Server.RetryJoin)
		must.Eq(t, []string{provider}, s.Config.Server.ServerJoin.RetryJoin)
		must.Eq(t, []string{provider}, s.Config.Client.ServerJoin.RetryJoin)
	})
}

func TestRetryJoin_LogHidesCredentials(t *testing.T) {
	ci.Parallel(t)

	var out bytes.Buffer
	joiner := retryJoiner{
		discover:      &MockDiscover{},
		serverEnabled: true,
		serverJoin:    func([]string) (int, error) { return 1, nil },
		logger:        hclog.New(&hclog.LoggerOptions{Output: &out}),
		errCh:         make(chan struct{}),
	}
	joiner.RetryJoin(&ServerJoin{RetryJoin: []string{"provider=digitalocean api_token=shh"}})

	must.StrContains(t, out.String(), "starting retry join")
	must.StrContains(t, out.String(), "api_token=<redacted>")
	must.StrNotContains(t, out.String(), "shh")
}

func TestHTTP_Metrics_Token(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name    string
		require bool
		token   bool
		refused bool
	}{
		{name: "open by default"},
		{name: "token required and absent", require: true, refused: true},
		{name: "token required and given", require: true, token: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			httpACLTest(t, func(c *Config) { c.Telemetry.RequireTokenForMetrics = tc.require }, func(s *TestAgent) {
				req := httptest.NewRequest(http.MethodGet, "/v1/metrics", nil)
				if tc.token {
					setToken(req, s.RootToken)
				}
				_, err := s.Server.MetricsRequest(httptest.NewRecorder(), req)
				if tc.refused {
					must.ErrorContains(t, err, structs.ErrPermissionDenied.Error())
					return
				}
				must.NoError(t, err)
			})
		})
	}
}
