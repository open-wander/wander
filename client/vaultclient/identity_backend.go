// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Vault Workload Identity Backend
//
// Project: Wander
//
// Logs tasks in to Vault or OpenBao JWT auth with their workload identity
// tokens and checks recovered tokens, turning each reply into the result every
// identity login shares. The translations are pure, so they are tested
// without a Vault.
// -------------------------------------------------------------------------------

package vaultclient

import (
	"context"
	"errors"
	"fmt"
	"time"

	vaultapi "github.com/hashicorp/vault/api"

	"github.com/open-wander/wander/client/identitylogin"
)

// -------------------------------------------------------------------------
// BACKEND
// -------------------------------------------------------------------------

// IdentityBackend logs in to Vault through a client with one role. An empty
// role lets Vault use the auth method's default role.
type IdentityBackend struct {
	client VaultClient
	role   string
}

// NewIdentityBackend returns the Vault backend for a task's identity login,
// using client for every call and role for every login.
func NewIdentityBackend(client VaultClient, role string) *IdentityBackend {
	return &IdentityBackend{client: client, role: role}
}

// Name returns how messages refer to the service. Vault and OpenBao share it,
// as they share the vault block.
func (b *IdentityBackend) Name() string {
	return "Vault"
}

// Login logs in with jwt and the backend's role. The client marks a refusal as
// not recoverable.
func (b *IdentityBackend) Login(ctx context.Context, jwt string) (identitylogin.Result, error) {
	auth, err := b.client.LoginWithJWT(ctx, jwt, b.role)
	if err != nil {
		return identitylogin.Result{}, err
	}
	return loginResult(auth), nil
}

// Check asks Vault about a recovered token. A failed lookup comes back
// unchanged, so the caller can still tell an unreachable Vault, which the
// client marks recoverable, from a token Vault cannot vouch for.
func (b *IdentityBackend) Check(ctx context.Context, token string) (identitylogin.Result, error) {
	secret, err := b.client.LookupSelf(ctx, token)
	if err != nil {
		return identitylogin.Result{}, err
	}
	return lookupResult(token, secret)
}

// -------------------------------------------------------------------------
// TRANSLATION
// -------------------------------------------------------------------------

// loginResult turns a login's auth block into the shared result. The lease
// duration is in seconds.
func loginResult(auth *vaultapi.SecretAuth) identitylogin.Result {
	return identitylogin.Result{
		Token:     auth.ClientToken,
		Renewable: auth.Renewable,
		TTL:       time.Duration(auth.LeaseDuration) * time.Second,
	}
}

// lookupResult turns a lookup-self reply for token into the shared result. It
// fails when the reply is missing or does not say whether the token renews.
func lookupResult(token string, secret *vaultapi.Secret) (identitylogin.Result, error) {
	if secret == nil {
		return identitylogin.Result{}, errors.New("token lookup returned nothing")
	}
	renewable, err := secret.TokenIsRenewable()
	if err != nil {
		return identitylogin.Result{}, fmt.Errorf("failed to read whether token is renewable: %w", err)
	}
	ttl, err := secret.TokenTTL()
	if err != nil {
		return identitylogin.Result{}, fmt.Errorf("failed to read token ttl: %w", err)
	}
	return identitylogin.Result{Token: token, Renewable: renewable, TTL: ttl}, nil
}
