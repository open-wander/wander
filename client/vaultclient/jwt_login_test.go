// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Vault JWT Login Tests
//
// Project: Wander
//
// Covers the client logging in to Vault's JWT auth with a workload identity
// token, and looking up the token it gets, against a real dev server; which
// request errors are retried; and the headers and locking of those requests
// against a fake one.
// -------------------------------------------------------------------------------

package vaultclient

import (
	"context"
	"crypto/ed25519"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	jwt "github.com/golang-jwt/jwt/v5"
	vaultapi "github.com/hashicorp/vault/api"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/helper/testlog"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/nomad/structs/config"
	"github.com/open-wander/wander/testutil"
	"github.com/shoenig/test/must"
)

// -------------------------------------------------------------------------
// HELPERS
// -------------------------------------------------------------------------

// testJWTVault starts a dev Vault whose JWT auth, mounted at mount, trusts a new
// Ed25519 key. It has a renewable role workloads, a default role, and a role
// batch that issues batch tokens, all bound to the audience vault.io.
func testJWTVault(t *testing.T, mount string) (*testutil.TestVault, ed25519.PrivateKey) {
	t.Helper()
	v := testutil.NewTestVault(t)
	t.Cleanup(v.Stop)

	pub, key, err := ed25519.GenerateKey(nil)
	must.NoError(t, err)
	der, err := x509.MarshalPKIXPublicKey(pub)
	must.NoError(t, err)
	pemKey := string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}))

	must.NoError(t, v.Client.Sys().EnableAuthWithOptions(mount, &vaultapi.EnableAuthOptions{Type: "jwt"}))
	must.NoError(t, v.Client.Sys().PutPolicy("wander-read", `path "secret/data/*" { capabilities = ["read"] }`))
	_, err = v.Client.Logical().Write("auth/"+mount+"/config", map[string]any{
		"jwt_validation_pubkeys": []string{pemKey},
		"jwt_supported_algs":     []string{"EdDSA"},
		"default_role":           "default-role",
	})
	must.NoError(t, err)
	for role, extra := range map[string]map[string]any{
		"workloads":    {"token_type": "service", "token_ttl": "1m"},
		"default-role": {"token_type": "service", "token_ttl": "1m"},
		"batch":        {"token_type": "batch", "token_ttl": "1m"},
	} {
		data := map[string]any{
			"role_type":       "jwt",
			"bound_audiences": []string{"vault.io"},
			"user_claim":      "sub",
			"token_policies":  []string{"wander-read"},
		}
		maps.Copy(data, extra)
		_, err = v.Client.Logical().Write("auth/"+mount+"/role/"+role, data)
		must.NoError(t, err)
	}
	return v, key
}

// testIdentityJWT signs a workload identity token for audience aud that expires
// in an hour, the way the servers sign a task's vault_default identity.
func testIdentityJWT(t *testing.T, key ed25519.PrivateKey, aud string) string {
	t.Helper()
	now := time.Now()
	claims := jwt.RegisteredClaims{
		Subject:   "global:default:web:g:t:vault_default",
		Audience:  jwt.ClaimStrings{aud},
		IssuedAt:  jwt.NewNumericDate(now),
		NotBefore: jwt.NewNumericDate(now),
		ExpiresAt: jwt.NewNumericDate(now.Add(time.Hour)),
	}
	signed, err := jwt.NewWithClaims(jwt.SigningMethodEdDSA, claims).SignedString(key)
	must.NoError(t, err)
	return signed
}

// testStartedClient builds and starts a Vault client for v's config.
func testStartedClient(t *testing.T, v *testutil.TestVault) *vaultClient {
	t.Helper()
	c, err := NewVaultClient(v.Config, testlog.HCLogger(t), nil)
	must.NoError(t, err)
	c.Start()
	t.Cleanup(c.Stop)
	return c
}

// -------------------------------------------------------------------------
// LOGIN
// -------------------------------------------------------------------------

// TestVaultClient_LoginWithJWT logs in to the default jwt-nomad mount with a
// role, with no role, and with a token for another audience. The first two get
// a token carrying the role's policy; the last is refused.
func TestVaultClient_LoginWithJWT(t *testing.T) {
	ci.Parallel(t)

	v, key := testJWTVault(t, "jwt-nomad")
	c := testStartedClient(t, v)
	ctx := context.Background()

	for _, role := range []string{"workloads", ""} {
		auth, err := c.LoginWithJWT(ctx, testIdentityJWT(t, key, "vault.io"), role)
		must.NoError(t, err)
		must.NotEq(t, "", auth.ClientToken)
		must.SliceContains(t, auth.TokenPolicies, "wander-read")
	}

	_, err := c.LoginWithJWT(ctx, testIdentityJWT(t, key, "other.example"), "workloads")
	must.ErrorContains(t, err, "audience")
}

// TestVaultClient_LoginWithJWT_ConfiguredMount logs in through the mount the
// client config names instead of the default jwt-nomad. The login succeeds.
func TestVaultClient_LoginWithJWT_ConfiguredMount(t *testing.T) {
	ci.Parallel(t)

	v, key := testJWTVault(t, "jwt-custom")
	v.Config.JWTAuthBackendPath = "jwt-custom"
	c := testStartedClient(t, v)

	auth, err := c.LoginWithJWT(context.Background(), testIdentityJWT(t, key, "vault.io"), "workloads")
	must.NoError(t, err)
	must.NotEq(t, "", auth.ClientToken)
}

// TestVaultClient_LoginWithJWT_NoAgentToken logs in from an agent whose
// environment sets VAULT_TOKEN, through a proxy that records the token header of
// each login. The login goes out without the agent's token and still succeeds.
func TestVaultClient_LoginWithJWT_NoAgentToken(t *testing.T) {
	v, key := testJWTVault(t, "jwt-nomad")
	target, err := url.Parse(v.Config.Addr)
	must.NoError(t, err)
	proxy := httputil.NewSingleHostReverseProxy(target)

	var lock sync.Mutex
	var loginTokens []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/login") {
			lock.Lock()
			loginTokens = append(loginTokens, r.Header.Get("X-Vault-Token"))
			lock.Unlock()
		}
		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)

	// The Vault API client reads VAULT_TOKEN when it is built, which is how the agent's token reaches it
	t.Setenv("VAULT_TOKEN", "agent-token")
	conf := v.Config.Copy()
	conf.Addr = srv.URL
	c, err := NewVaultClient(conf, testlog.HCLogger(t), nil)
	must.NoError(t, err)
	must.Eq(t, "agent-token", c.client.Token())
	c.Start()
	t.Cleanup(c.Stop)

	auth, err := c.LoginWithJWT(context.Background(), testIdentityJWT(t, key, "vault.io"), "workloads")
	must.NoError(t, err)
	must.NotEq(t, "", auth.ClientToken)

	lock.Lock()
	defer lock.Unlock()
	must.Eq(t, []string{""}, loginTokens)
}

// TestVaultClient_LoginWithJWT_Errors logs in when Vault refuses the token or
// the role, when the client has not started, and when Vault cannot be reached.
// A refusal cannot be recovered from; the other two can be retried. No error
// contains the identity token.
func TestVaultClient_LoginWithJWT_Errors(t *testing.T) {
	ci.Parallel(t)

	v, key := testJWTVault(t, "jwt-nomad")
	started := testStartedClient(t, v)
	notStarted, err := NewVaultClient(v.Config, testlog.HCLogger(t), nil)
	must.NoError(t, err)
	unreachableConfig := v.Config.Copy()
	unreachableConfig.Addr = "http://127.0.0.1:1"
	unreachable, err := NewVaultClient(unreachableConfig, testlog.HCLogger(t), nil)
	must.NoError(t, err)
	unreachable.Start()
	t.Cleanup(unreachable.Stop)

	cases := []struct {
		name        string
		client      *vaultClient
		aud         string
		role        string
		recoverable bool
	}{
		{name: "wrong audience", client: started, aud: "other.example", role: "workloads"},
		{name: "unknown role", client: started, aud: "vault.io", role: "nope"},
		{name: "client not started", client: notStarted, aud: "vault.io", role: "workloads", recoverable: true},
		{name: "vault unreachable", client: unreachable, aud: "vault.io", role: "workloads", recoverable: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			token := testIdentityJWT(t, key, tc.aud)
			_, err := tc.client.LoginWithJWT(context.Background(), token, tc.role)
			must.Error(t, err)
			must.Eq(t, tc.recoverable, structs.IsRecoverable(err), must.Sprintf("error: %v", err))
			must.StrNotContains(t, err.Error(), token)
		})
	}
}

// TestVaultClient_RenewToken_DefaultIncrement renews a login token with an
// increment of 0, which asks Vault for the token's own ttl, as Nomad clients do.
// The renewal is accepted and the token stays valid.
func TestVaultClient_RenewToken_DefaultIncrement(t *testing.T) {
	ci.Parallel(t)

	v, key := testJWTVault(t, "jwt-nomad")
	c := testStartedClient(t, v)

	auth, err := c.LoginWithJWT(context.Background(), testIdentityJWT(t, key, "vault.io"), "workloads")
	must.NoError(t, err)
	renewCh, err := c.RenewToken(auth.ClientToken, 0)
	must.NoError(t, err)
	t.Cleanup(func() { _ = c.StopRenewToken(auth.ClientToken) })

	select {
	case err := <-renewCh:
		t.Fatalf("renewal failed: %v", err)
	default:
	}
	secret, err := c.LookupSelf(context.Background(), auth.ClientToken)
	must.NoError(t, err)
	ttl, err := secret.TokenTTL()
	must.NoError(t, err)
	must.Positive(t, ttl)
}

// TestVaultClient_LookupSelf looks up tokens from a service role and a batch
// role. The service token is renewable with time left; the batch token is not
// renewable and reports its type.
func TestVaultClient_LookupSelf(t *testing.T) {
	ci.Parallel(t)

	v, key := testJWTVault(t, "jwt-nomad")
	c := testStartedClient(t, v)
	ctx := context.Background()

	service, err := c.LoginWithJWT(ctx, testIdentityJWT(t, key, "vault.io"), "workloads")
	must.NoError(t, err)
	secret, err := c.LookupSelf(ctx, service.ClientToken)
	must.NoError(t, err)
	renewable, err := secret.TokenIsRenewable()
	must.NoError(t, err)
	must.True(t, renewable)
	ttl, err := secret.TokenTTL()
	must.NoError(t, err)
	must.Positive(t, ttl)

	batch, err := c.LoginWithJWT(ctx, testIdentityJWT(t, key, "vault.io"), "batch")
	must.NoError(t, err)
	secret, err = c.LookupSelf(ctx, batch.ClientToken)
	must.NoError(t, err)
	renewable, err = secret.TokenIsRenewable()
	must.NoError(t, err)
	must.False(t, renewable)
	must.Eq(t, "batch", secret.Data["type"])
}

// TestVaultClient_LookupSelf_Errors looks up a token Vault does not know, and a
// valid token from a client that cannot reach Vault. The unknown token cannot
// be recovered from; the unreachable Vault can be retried. No error contains
// the token.
func TestVaultClient_LookupSelf_Errors(t *testing.T) {
	ci.Parallel(t)

	v, key := testJWTVault(t, "jwt-nomad")
	started := testStartedClient(t, v)
	unreachableConfig := v.Config.Copy()
	unreachableConfig.Addr = "http://127.0.0.1:1"
	unreachable, err := NewVaultClient(unreachableConfig, testlog.HCLogger(t), nil)
	must.NoError(t, err)
	unreachable.Start()
	t.Cleanup(unreachable.Stop)

	auth, err := started.LoginWithJWT(context.Background(), testIdentityJWT(t, key, "vault.io"), "workloads")
	must.NoError(t, err)

	cases := []struct {
		name        string
		client      *vaultClient
		token       string
		recoverable bool
	}{
		{name: "unknown token", client: started, token: "hvs.unknown-token"},
		{name: "vault unreachable", client: unreachable, token: auth.ClientToken, recoverable: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := tc.client.LookupSelf(context.Background(), tc.token)
			must.Error(t, err)
			must.Eq(t, tc.recoverable, structs.IsRecoverable(err), must.Sprintf("error: %v", err))
			must.StrNotContains(t, err.Error(), tc.token)
		})
	}
}

// TestRequestError marks Vault errors by status: 400, 403 and 404 are final,
// while 412, 429, 500 and 503, and an error with no Vault response, must be
// recoverable so the request is retried.
func TestRequestError(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name        string
		err         error
		recoverable bool
	}{
		{name: "400", err: &vaultapi.ResponseError{StatusCode: http.StatusBadRequest}},
		{name: "403", err: &vaultapi.ResponseError{StatusCode: http.StatusForbidden}},
		{name: "404", err: &vaultapi.ResponseError{StatusCode: http.StatusNotFound}},
		{name: "412", err: &vaultapi.ResponseError{StatusCode: http.StatusPreconditionFailed}, recoverable: true},
		{name: "429", err: &vaultapi.ResponseError{StatusCode: http.StatusTooManyRequests}, recoverable: true},
		{name: "500", err: &vaultapi.ResponseError{StatusCode: http.StatusInternalServerError}, recoverable: true},
		{name: "503", err: &vaultapi.ResponseError{StatusCode: http.StatusServiceUnavailable}, recoverable: true},
		{name: "no response", err: errors.New("connection refused"), recoverable: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			wrapped := fmt.Errorf("Vault request failed: %w", tc.err)
			must.Eq(t, tc.recoverable, structs.IsRecoverable(requestError(wrapped)))
		})
	}
}

// -------------------------------------------------------------------------
// LOCKING
// -------------------------------------------------------------------------

// TestVaultClient_RequestsWithoutLock sends a login and a token lookup to a
// Vault that holds each request until the test releases it. Both requests must
// reach Vault at once while the client's lock stays free, each carrying the
// client's namespace and user agent, the login no token and the lookup its own.
func TestVaultClient_RequestsWithoutLock(t *testing.T) {
	ci.Parallel(t)

	release := make(chan struct{})
	var once sync.Once
	releaseAll := func() { once.Do(func() { close(release) }) }
	arrived := make(chan *http.Request, 2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		arrived <- r.Clone(context.Background())
		<-release
		w.Header().Set("Content-Type", "application/json")
		if strings.HasSuffix(r.URL.Path, "/login") {
			_, _ = w.Write([]byte(`{"auth":{"client_token":"vault-token","renewable":true,"lease_duration":60}}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":{"renewable":true,"ttl":60}}`))
	}))
	t.Cleanup(srv.Close)

	c, err := NewVaultClient(&config.VaultConfig{Enabled: new(true), Addr: srv.URL, Namespace: "team-a"}, testlog.HCLogger(t), nil)
	must.NoError(t, err)
	c.Start()
	t.Cleanup(c.Stop)

	// Cleanups run last first, so held requests are released before Stop waits for the lock
	t.Cleanup(releaseAll)

	errs := make(chan error, 2)
	go func() {
		_, err := c.LoginWithJWT(context.Background(), "identity-jwt", "workloads")
		errs <- err
	}()
	go func() {
		_, err := c.LookupSelf(context.Background(), "task-token")
		errs <- err
	}()

	requests := make(map[string]*http.Request)
	for range 2 {
		select {
		case r := <-arrived:
			requests[r.URL.Path] = r
		case <-time.After(5 * time.Second):
			t.Fatal("both requests did not reach Vault at once")
		}
	}
	locked := make(chan struct{})
	go func() {
		c.lock.Lock()
		defer c.lock.Unlock()
		close(locked)
	}()
	select {
	case <-locked:
	case <-time.After(5 * time.Second):
		t.Fatal("a request held the client lock")
	}

	releaseAll()
	for range 2 {
		must.NoError(t, <-errs)
	}
	login := requests["/v1/auth/jwt-nomad/login"]
	lookup := requests["/v1/auth/token/lookup-self"]
	must.NotNil(t, login)
	must.NotNil(t, lookup)
	userAgent := c.client.Headers().Get("User-Agent")
	for _, r := range []*http.Request{login, lookup} {
		must.Eq(t, "team-a", r.Header.Get("X-Vault-Namespace"))
		must.Eq(t, userAgent, r.Header.Get("User-Agent"))
	}
	must.Eq(t, "", login.Header.Get("X-Vault-Token"))
	must.Eq(t, "task-token", lookup.Header.Get("X-Vault-Token"))
}
