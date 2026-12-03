// Copyright (c) Open Wander contributors
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Workload Identity Integration Tests
//
// Project: Wander
//
// Vault's JWT auth verifies a task's named identity against the servers' JWKS,
// both as first signed and after the client renews it, and a server serves the
// OIDC discovery document for its configured issuer.
// -------------------------------------------------------------------------------

//go:build integration

package integration

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	vaultapi "github.com/hashicorp/vault/api"
	"github.com/shoenig/test/must"

	"github.com/open-wander/wander/api"
)

// identityIssuer is the oidc_issuer config/server.hcl sets: server 1's address
// on the compose network, where Vault fetches the JWKS.
const identityIssuer = "http://10.77.0.31:4646"

// identityTimeout bounds how long a token may take to appear, and to be renewed
// once about half of the test job's one minute TTL has passed.
const identityTimeout = 2 * time.Minute

// jwtRole is the Vault JWT auth role the test job's identity logs in as.
const jwtRole = "wander-workload"

// TestWorkloadIdentity_VaultLogin proves Vault's JWT auth, reading the servers'
// JWKS, logs in a task's vault_default identity with the role's policy, and
// does so again with the token the client renews it to.
func TestWorkloadIdentity_VaultLogin(t *testing.T) {
	configureJWTAuth(t)
	client := servers["wander-server-1"]
	jobID := runJob(t, client, "vault-identity")
	allocID := runningAllocs(t, client, jobID, 1)[0].ID

	var first string
	eventually(t, identityTimeout, func() error {
		var err error
		first, err = identityToken(client, allocID)
		return err
	})
	must.SliceContains(t, jwtLogin(t, first), "wander-it-read")

	var renewed string
	eventually(t, identityTimeout, func() error {
		token, err := identityToken(client, allocID)
		if err != nil {
			return err
		}
		if token == first {
			return errors.New("identity token not renewed yet")
		}
		renewed = token
		return nil
	})
	must.SliceContains(t, jwtLogin(t, renewed), "wander-it-read")
}

// TestWorkloadIdentity_Discovery proves a server serves the OIDC discovery
// document for its oidc_issuer, naming the issuer, its JWKS URL and EdDSA.
func TestWorkloadIdentity_Discovery(t *testing.T) {
	resp, err := http.Get(servers["wander-server-1"].Address() + "/.well-known/openid-configuration")
	must.NoError(t, err)
	defer resp.Body.Close()
	must.Eq(t, http.StatusOK, resp.StatusCode)

	var doc struct {
		Issuer  string   `json:"issuer"`
		JWKSURI string   `json:"jwks_uri"`
		Algs    []string `json:"id_token_signing_alg_values_supported"`
	}
	must.NoError(t, json.NewDecoder(resp.Body).Decode(&doc))
	must.Eq(t, identityIssuer, doc.Issuer)
	must.Eq(t, identityIssuer+"/.well-known/jwks.json", doc.JWKSURI)
	must.Eq(t, []string{"EdDSA"}, doc.Algs)
}

// -------------------------------------------------------------------------
// HELPERS
// -------------------------------------------------------------------------

// configureJWTAuth mounts Vault's JWT auth, verifying tokens with the servers'
// JWKS, and writes a role bound to the vault.io audience that grants
// wander-it-read. A mount that already exists is reused.
func configureJWTAuth(t *testing.T) {
	t.Helper()
	err := vaultClient.Sys().EnableAuthWithOptions("jwt", &vaultapi.EnableAuthOptions{Type: "jwt"})
	if err != nil && !strings.Contains(err.Error(), "path is already in use") {
		must.NoError(t, err)
	}

	_, err = vaultClient.Logical().Write("auth/jwt/config", map[string]any{
		"jwks_url":           identityIssuer + "/.well-known/jwks.json",
		"jwt_supported_algs": []string{"EdDSA"},
	})
	must.NoError(t, err)

	_, err = vaultClient.Logical().Write("auth/jwt/role/"+jwtRole, map[string]any{
		"role_type":       "jwt",
		"bound_audiences": []string{"vault.io"},
		"user_claim":      "sub",
		"token_policies":  []string{"wander-it-read"},
		"token_ttl":       "5m",
	})
	must.NoError(t, err)
}

// jwtLogin logs in to Vault's JWT auth with token as the workload role and
// returns the policies of the Vault token it gets.
func jwtLogin(t *testing.T, token string) []string {
	t.Helper()
	secret, err := vaultClient.Logical().Write("auth/jwt/login", map[string]any{
		"role": jwtRole,
		"jwt":  token,
	})
	must.NoError(t, err)
	must.NotNil(t, secret)
	must.NotNil(t, secret.Auth)
	return secret.Auth.TokenPolicies
}

// identityToken reads the vault_default token the client wrote for the alloc's
// task.
func identityToken(client *api.Client, allocID string) (string, error) {
	token, err := allocFile(client, allocID, "sleep/local/vault.jwt")
	if err != nil {
		return "", err
	}
	if token == "" {
		return "", errors.New("identity token file is empty")
	}
	return token, nil
}
