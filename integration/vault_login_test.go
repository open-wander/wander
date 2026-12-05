// Copyright (c) Open Wander contributors
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Vault Login Integration Tests
//
// Project: Wander
//
// A task logs in to Vault on clients 1 and 2, and to OpenBao on client 3, with
// its vault_default workload identity. The client gets a token from the
// backend's JWT auth, renders a secret with it, and logs in again with the
// renewed identity once the token reaches its max TTL. Each subtest sets up
// JWT auth with the backend's root token.
// -------------------------------------------------------------------------------

//go:build integration

package integration

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	vaultapi "github.com/hashicorp/vault/api"
	"github.com/shoenig/test/must"
)

// loginRole is the JWT auth role the vault-login job's vault block names.
const loginRole = "wander-login"

// loginMaxTTL is the role's token max TTL. It is longer than the job's
// 1 minute identity TTL, so the identity token the task first logged in with
// has expired by the time the client has to log in again.
const loginMaxTTL = 100 * time.Second

// loginTimeout bounds how long the second login may take to appear: the first
// token's max TTL plus time to notice the failed renewal and log in again.
const loginTimeout = loginMaxTTL + 2*time.Minute

// TestVaultLogin proves a task with a vault_default identity logs in to Vault
// at the default jwt-nomad mount, and to OpenBao at the mount client 3
// configures. The token carries the role's policy and the alloc's ID, the
// task renders a secret with it, and when the token reaches its max TTL the
// client logs in again, which only works with the renewed identity token.
func TestVaultLogin(t *testing.T) {
	backends := []struct {
		name  string
		vc    *vaultapi.Client
		mount string
	}{
		{name: "vault", vc: vaultClient, mount: "jwt-nomad"},
		{name: "openbao", vc: openbaoClient, mount: "jwt-openbao"},
	}
	for _, b := range backends {
		t.Run(b.name, func(t *testing.T) {
			configureLoginAuth(t, b.vc, b.mount)
			client := servers["wander-server-1"]
			jobID := runJobAs(t, client, "vault-login", "vault-login-"+b.name, "", map[string]string{"backend": b.name})
			allocID := runningAllocs(t, client, jobID, 1)[0].ID

			eventually(t, vaultTimeout, func() error {
				out, err := allocFile(client, allocID, "sleep/local/db.env")
				if err != nil {
					return err
				}
				if !strings.Contains(out, "password=correct-horse-battery-staple") {
					return fmt.Errorf("secret not rendered, db.env is %q", out)
				}
				return nil
			})

			var first string
			var token *vaultapi.Secret
			eventually(t, vaultTimeout, func() error {
				var err error
				first, token, err = allocToken(b.vc, allocID)
				return err
			})
			policies, err := token.TokenPolicies()
			must.NoError(t, err)
			must.SliceContains(t, policies, "wander-it-read")

			eventually(t, loginTimeout, func() error {
				accessors, _, err := allocTokens(b.vc, allocID)
				if err != nil {
					return err
				}
				for _, acc := range accessors {
					if acc != first {
						return nil
					}
				}
				return errors.New("client has not logged in again yet")
			})
			alloc, _, err := client.Allocations().Info(allocID, nil)
			must.NoError(t, err)
			must.Eq(t, "running", alloc.ClientStatus)
		})
	}
}

// -------------------------------------------------------------------------
// HELPERS
// -------------------------------------------------------------------------

// configureLoginAuth mounts JWT auth at mount in vc, verifying tokens with the
// servers' JWKS, and writes the wander-login role. The role is bound to the
// vault.io audience, copies the alloc ID claim into token metadata, and grants
// wander-it-read with a 30 second TTL up to loginMaxTTL. It also writes the
// policy and secret the job reads, which vault-init writes in Vault but not in
// OpenBao. Anything already there is reused.
func configureLoginAuth(t *testing.T, vc *vaultapi.Client, mount string) {
	t.Helper()
	err := vc.Sys().EnableAuthWithOptions(mount, &vaultapi.EnableAuthOptions{Type: "jwt"})
	if err != nil && !strings.Contains(err.Error(), "path is already in use") {
		must.NoError(t, err)
	}

	_, err = vc.Logical().Write("auth/"+mount+"/config", map[string]any{
		"jwks_url":           identityIssuer + "/.well-known/jwks.json",
		"jwt_supported_algs": []string{"EdDSA"},
	})
	must.NoError(t, err)

	_, err = vc.Logical().Write("auth/"+mount+"/role/"+loginRole, map[string]any{
		"role_type":              "jwt",
		"bound_audiences":        []string{"vault.io"},
		"user_claim":             "sub",
		"claim_mappings":         map[string]string{"nomad_allocation_id": "AllocationID"},
		"token_policies":         []string{"wander-it-read"},
		"token_type":             "service",
		"token_ttl":              "30s",
		"token_explicit_max_ttl": fmt.Sprintf("%ds", int(loginMaxTTL.Seconds())),
	})
	must.NoError(t, err)

	must.NoError(t, vc.Sys().PutPolicy("wander-it-read", `path "secret/data/wander-it/*" { capabilities = ["read"] }`))
	err = vc.Sys().Mount("secret", &vaultapi.MountInput{Type: "kv", Options: map[string]string{"version": "2"}})
	if err != nil && !strings.Contains(err.Error(), "path is already in use") {
		must.NoError(t, err)
	}
	eventually(t, vaultTimeout, func() error {
		_, err := vc.KVv2("secret").Put(context.Background(), "wander-it/db", map[string]any{
			"password": "correct-horse-battery-staple",
		})
		return err
	})
}
