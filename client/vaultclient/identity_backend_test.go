// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Vault Workload Identity Backend Tests
//
// Project: Wander
//
// Covers turning Vault's login and lookup replies into the shared login result,
// and that the backend passes its role through and keeps whether a failed
// login can be retried.
// -------------------------------------------------------------------------------

package vaultclient

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	vaultapi "github.com/hashicorp/vault/api"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/client/identitylogin"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/shoenig/test/must"
)

// -------------------------------------------------------------------------
// TRANSLATION
// -------------------------------------------------------------------------

// TestLoginResult turns login auth blocks into results. The lease duration
// becomes a TTL in seconds, and renewability carries over as it is.
func TestLoginResult(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name string
		auth *vaultapi.SecretAuth
		want identitylogin.Result
	}{
		{
			name: "renewable service token",
			auth: &vaultapi.SecretAuth{ClientToken: "s.abc", Renewable: true, LeaseDuration: 30},
			want: identitylogin.Result{Token: "s.abc", Renewable: true, TTL: 30 * time.Second},
		},
		{
			name: "batch token",
			auth: &vaultapi.SecretAuth{ClientToken: "b.abc", LeaseDuration: 60},
			want: identitylogin.Result{Token: "b.abc", TTL: time.Minute},
		},
		{
			name: "no lease",
			auth: &vaultapi.SecretAuth{ClientToken: "s.root"},
			want: identitylogin.Result{Token: "s.root"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			must.Eq(t, tc.want, loginResult(tc.auth))
		})
	}
}

// TestLookupResult turns lookup-self replies for a recovered token into
// results. A missing reply, or one whose renewable or ttl field cannot be read,
// must fail so the caller logs in again.
func TestLookupResult(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name    string
		secret  *vaultapi.Secret
		want    identitylogin.Result
		wantErr string
	}{
		{
			name:   "renewable",
			secret: &vaultapi.Secret{Data: map[string]any{"renewable": true, "ttl": json.Number("30")}},
			want:   identitylogin.Result{Token: "s.abc", Renewable: true, TTL: 30 * time.Second},
		},
		{
			name:   "not renewable",
			secret: &vaultapi.Secret{Data: map[string]any{"renewable": false, "ttl": json.Number("60")}},
			want:   identitylogin.Result{Token: "s.abc", TTL: time.Minute},
		},
		{name: "no reply", wantErr: "token lookup returned nothing"},
		{
			name:    "unreadable renewable",
			secret:  &vaultapi.Secret{Data: map[string]any{"renewable": "maybe", "ttl": json.Number("30")}},
			wantErr: "failed to read whether token is renewable",
		},
		{
			name:    "unreadable ttl",
			secret:  &vaultapi.Secret{Data: map[string]any{"renewable": true, "ttl": "soon"}},
			wantErr: "failed to read token ttl",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := lookupResult("s.abc", tc.secret)
			if tc.wantErr != "" {
				must.ErrorContains(t, err, tc.wantErr)
				return
			}
			must.NoError(t, err)
			must.Eq(t, tc.want, got)
		})
	}
}

// -------------------------------------------------------------------------
// BACKEND
// -------------------------------------------------------------------------

// TestIdentityBackend_Login logs in through the mock client. The jwt and role
// must reach the client, and a failed login must come back unchanged so the
// caller can still tell a refusal from a retry.
func TestIdentityBackend_Login(t *testing.T) {
	ci.Parallel(t)

	var gotJWT, gotRole string
	client := NewMockVaultClient()
	client.LoginWithJWTFn = func(_ context.Context, jwt, role string) (*vaultapi.SecretAuth, error) {
		gotJWT, gotRole = jwt, role
		return &vaultapi.SecretAuth{ClientToken: "s.abc", Renewable: true, LeaseDuration: 30}, nil
	}
	backend := NewIdentityBackend(client, "workloads")

	must.Eq(t, "Vault", backend.Name())
	got, err := backend.Login(context.Background(), "identity-jwt")
	must.NoError(t, err)
	must.Eq(t, identitylogin.Result{Token: "s.abc", Renewable: true, TTL: 30 * time.Second}, got)
	must.Eq(t, "identity-jwt", gotJWT)
	must.Eq(t, "workloads", gotRole)

	retry := structs.NewRecoverableError(errors.New("sealed"), true)
	client.LoginWithJWTFn = func(context.Context, string, string) (*vaultapi.SecretAuth, error) {
		return nil, retry
	}
	_, err = backend.Login(context.Background(), "identity-jwt")
	must.Eq(t, retry, err)
	must.True(t, structs.IsRecoverable(err))
}

// TestIdentityBackend_Check checks recovered tokens through the mock client. A
// token Vault describes comes back as a result, and a failed lookup must come
// back unchanged so the caller can still tell an unreachable Vault from a
// token Vault cannot vouch for.
func TestIdentityBackend_Check(t *testing.T) {
	ci.Parallel(t)

	refused := errors.New("permission denied")
	unavailable := structs.NewRecoverableError(errors.New("connection refused"), true)
	client := NewMockVaultClient()
	client.LookupSelfFn = func(_ context.Context, token string) (*vaultapi.Secret, error) {
		switch token {
		case "s.gone":
			return nil, refused
		case "s.unreachable":
			return nil, unavailable
		}
		return &vaultapi.Secret{Data: map[string]any{"renewable": true, "ttl": json.Number("30")}}, nil
	}
	var checker identitylogin.Checker = NewIdentityBackend(client, "")

	got, err := checker.Check(context.Background(), "s.abc")
	must.NoError(t, err)
	must.Eq(t, identitylogin.Result{Token: "s.abc", Renewable: true, TTL: 30 * time.Second}, got)

	_, err = checker.Check(context.Background(), "s.gone")
	must.Eq(t, refused, err)
	must.False(t, structs.IsRecoverable(err))

	_, err = checker.Check(context.Background(), "s.unreachable")
	must.Eq(t, unavailable, err)
	must.True(t, structs.IsRecoverable(err))
}
