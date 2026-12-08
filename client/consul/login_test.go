// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package consul

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	consulapi "github.com/hashicorp/consul/api"
	"github.com/shoenig/test/must"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/client/identitylogin"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/nomad/structs/config"
)

// fakeConsul answers the ACL login, token self and logout endpoints with
// status, and records each request's path, token header and login body.
type fakeConsul struct {
	status   int
	mu       sync.Mutex
	requests []fakeRequest
}

type fakeRequest struct {
	path  string
	token string
	login consulapi.ACLLoginParams
}

func (f *fakeConsul) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	req := fakeRequest{path: r.URL.Path, token: r.Header.Get("X-Consul-Token")}
	if r.URL.Path == "/v1/acl/login" {
		_ = json.NewDecoder(r.Body).Decode(&req.login)
	}
	f.mu.Lock()
	f.requests = append(f.requests, req)
	f.mu.Unlock()
	if f.status != 0 && f.status != http.StatusOK {
		w.WriteHeader(f.status)
		_, _ = w.Write([]byte("Permission denied"))
		return
	}
	_, _ = w.Write([]byte(`{"AccessorID":"accessor","SecretID":"secret"}`))
}

func (f *fakeConsul) seen() []fakeRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]fakeRequest(nil), f.requests...)
}

// testLogins starts f and returns logins for it, built from an agent config
// that sets its own token.
func testLogins(t *testing.T, f *fakeConsul) *Logins {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	logins, err := NewLogins(&config.ConsulConfig{Addr: strings.TrimPrefix(srv.URL, "http://"), Token: "agent-token"})
	must.NoError(t, err)
	return logins
}

// TestLogins_Login logs in against replies of each kind. Success returns the
// token and its accessor from a request without a token header; a 4xx other
// than 429 is a refusal; 429 and 5xx are retried. Errors name the auth method.
func TestLogins_Login(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name        string
		status      int
		wantErr     bool
		recoverable bool
	}{
		{name: "ok", status: http.StatusOK},
		{name: "refused", status: http.StatusForbidden, wantErr: true},
		{name: "bad request", status: http.StatusBadRequest, wantErr: true},
		{name: "rate limited", status: http.StatusTooManyRequests, wantErr: true, recoverable: true},
		{name: "server error", status: http.StatusInternalServerError, wantErr: true, recoverable: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeConsul{status: tc.status}
			backend := testLogins(t, f).Backend("nomad-workloads", "node-1", "nomad_task_web")

			got, err := backend.Login(context.Background(), "jwt")
			must.Eq(t, []fakeRequest{{
				path: "/v1/acl/login",
				login: consulapi.ACLLoginParams{
					AuthMethod:  "nomad-workloads",
					BearerToken: "jwt",
					Meta:        map[string]string{"node_id": "node-1", "requested_by": "nomad_task_web"},
				},
			}}, f.seen())
			if !tc.wantErr {
				must.NoError(t, err)
				must.Eq(t, identitylogin.Result{Token: "secret", Accessor: "accessor"}, got)
				return
			}
			must.Error(t, err)
			must.Eq(t, tc.recoverable, structs.IsRecoverable(err))
			must.StrContains(t, err.Error(), `auth method "nomad-workloads"`)
		})
	}
}

// TestLogins_Unreachable logs in, checks and logs out while Consul is down.
// Login and check failures are retried; logout reports the error.
func TestLogins_Unreachable(t *testing.T) {
	ci.Parallel(t)

	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	logins, err := NewLogins(&config.ConsulConfig{Addr: strings.TrimPrefix(srv.URL, "http://")})
	must.NoError(t, err)

	_, err = logins.Backend("nomad-workloads", "node-1", "nomad_task_web").Login(context.Background(), "jwt")
	must.True(t, structs.IsRecoverable(err))
	must.True(t, structs.IsRecoverable(logins.Check(context.Background(), "secret")))
	must.Error(t, logins.Logout(context.Background(), "secret"))
}

// TestLogins_CheckAndLogout checks and logs out a token. Each request carries
// that token only; Consul refusing the check means it no longer holds the
// token, and a 5xx is retried.
func TestLogins_CheckAndLogout(t *testing.T) {
	ci.Parallel(t)

	f := &fakeConsul{}
	logins := testLogins(t, f)
	must.NoError(t, logins.Check(context.Background(), "secret"))
	must.NoError(t, logins.Logout(context.Background(), "secret"))
	must.Eq(t, []fakeRequest{
		{path: "/v1/acl/token/self", token: "secret"},
		{path: "/v1/acl/logout", token: "secret"},
	}, f.seen())

	err := testLogins(t, &fakeConsul{status: http.StatusForbidden}).Check(context.Background(), "secret")
	must.Error(t, err)
	must.False(t, structs.IsRecoverable(err))

	err = testLogins(t, &fakeConsul{status: http.StatusInternalServerError}).Check(context.Background(), "secret")
	must.True(t, structs.IsRecoverable(err))

	must.Error(t, testLogins(t, &fakeConsul{status: http.StatusInternalServerError}).Logout(context.Background(), "secret"))
}

// TestLogins_IgnoresAgentEnvironment runs with the agent's Consul token in
// CONSUL_HTTP_TOKEN and CONSUL_HTTP_TOKEN_FILE. The login must still go
// without a token, and the check and logout with only theirs.
func TestLogins_IgnoresAgentEnvironment(t *testing.T) {
	tokenFile := filepath.Join(t.TempDir(), "token")
	must.NoError(t, os.WriteFile(tokenFile, []byte("file-token"), 0o600))
	t.Setenv("CONSUL_HTTP_TOKEN", "env-token")
	t.Setenv("CONSUL_HTTP_TOKEN_FILE", tokenFile)

	f := &fakeConsul{}
	logins := testLogins(t, f)
	_, err := logins.Backend("nomad-workloads", "node-1", "nomad_task_web").Login(context.Background(), "jwt")
	must.NoError(t, err)
	must.NoError(t, logins.Check(context.Background(), "secret"))
	must.NoError(t, logins.Logout(context.Background(), "secret"))

	tokens := []string{}
	for _, req := range f.seen() {
		tokens = append(tokens, req.token)
	}
	must.Eq(t, []string{"", "secret", "secret"}, tokens)
}
