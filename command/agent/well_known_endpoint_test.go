// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Well-Known Identity Endpoint Tests
//
// Project: Wander
//
// Tests for the JWKS and OIDC discovery endpoints, requested over real HTTP
// with no ACL token, the way an outside verifier requests them.
// -------------------------------------------------------------------------------

package agent

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"github.com/shoenig/test/must"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/lib/auth/jwt"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/testutil"
)

// -------------------------------------------------------------------------
// FIXTURES
// -------------------------------------------------------------------------

// wellKnownRequest sends a request with no token to the agent and returns the
// response with its body read.
func wellKnownRequest(t *testing.T, s *TestAgent, method, path string) (*http.Response, []byte) {
	t.Helper()
	req, err := http.NewRequest(method, s.HTTPAddr()+path, nil)
	must.NoError(t, err)
	resp, err := http.DefaultClient.Do(req)
	must.NoError(t, err)
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	must.NoError(t, err)
	return resp, body
}

// activeRootKey waits for the agent's server to initialize its keyring and
// returns the active key's metadata.
func activeRootKey(t *testing.T, s *TestAgent) *structs.RootKeyMeta {
	t.Helper()
	var active *structs.RootKeyMeta
	testutil.WaitForResult(func() (bool, error) {
		var err error
		active, err = s.Agent.server.State().GetActiveRootKeyMeta(nil)
		return active != nil, err
	}, func(err error) {
		t.Fatalf("keyring was not initialized: %v", err)
	})
	return active
}

// -------------------------------------------------------------------------
// JWKS
// -------------------------------------------------------------------------

// TestHTTP_JWKS requests the key set with no token from an agent with ACLs
// enabled. It must answer 200 with the active key as an Ed25519 JWK whose x is
// the key's public half, set the index header, and allow caching for an hour.
// Other methods get 405.
func TestHTTP_JWKS(t *testing.T) {
	ci.Parallel(t)
	httpACLTest(t, nil, func(s *TestAgent) {
		active := activeRootKey(t, s)

		resp, body := wellKnownRequest(t, s, http.MethodGet, "/.well-known/jwks.json")
		must.Eq(t, http.StatusOK, resp.StatusCode)
		must.NotEq(t, "", resp.Header.Get("X-Nomad-Index"))
		must.Eq(t, "max-age=3600", resp.Header.Get("Cache-Control"))

		var set struct {
			Keys []map[string]string `json:"keys"`
		}
		must.NoError(t, json.Unmarshal(body, &set))
		must.Eq(t, []map[string]string{{
			"kty": "OKP",
			"crv": "Ed25519",
			"x":   base64.RawURLEncoding.EncodeToString(active.PublicKey),
			"kid": active.KeyID,
			"alg": "EdDSA",
			"use": "sig",
		}}, set.Keys)

		resp, _ = wellKnownRequest(t, s, http.MethodPost, "/.well-known/jwks.json")
		must.Eq(t, http.StatusMethodNotAllowed, resp.StatusCode)
	})
}

// TestHTTP_JWKS_NoPrivateKeyMaterial requests the key set with no token. No key
// in it may carry a private JWK member: d, p, q, dp, dq, qi or k.
func TestHTTP_JWKS_NoPrivateKeyMaterial(t *testing.T) {
	ci.Parallel(t)
	httpTest(t, nil, func(s *TestAgent) {
		activeRootKey(t, s)

		resp, body := wellKnownRequest(t, s, http.MethodGet, "/.well-known/jwks.json")
		must.Eq(t, http.StatusOK, resp.StatusCode)

		var set struct {
			Keys []map[string]any `json:"keys"`
		}
		must.NoError(t, json.Unmarshal(body, &set))
		must.SliceNotEmpty(t, set.Keys)
		for _, key := range set.Keys {
			for _, private := range []string{"d", "p", "q", "dp", "dq", "qi", "k"} {
				must.MapNotContainsKey(t, key, private)
			}
		}
	})
}

// TestHTTP_JWKS_VerifiesWorkloadIdentity runs a job and validates the identity
// token its alloc was signed with against the agent's JWKS URL, using the JWT
// library behind Vault's JWT auth. The token must verify and carry the job ID.
func TestHTTP_JWKS_VerifiesWorkloadIdentity(t *testing.T) {
	ci.Parallel(t)
	httpTest(t, nil, func(s *TestAgent) {
		job := MockRunnableJob()
		_, _, err := s.Client().Jobs().Register(job, nil)
		must.NoError(t, err)
		taskName := job.TaskGroups[0].Tasks[0].Name

		var token string
		testutil.WaitForResult(func() (bool, error) {
			allocs, err := s.Agent.server.State().AllocsByJob(nil, structs.DefaultNamespace, *job.ID, false)
			if err != nil || len(allocs) == 0 {
				return false, err
			}
			token = allocs[0].SignedIdentities[taskName]
			return token != "", nil
		}, func(err error) {
			t.Fatalf("alloc has no signed identity: %v", err)
		})

		claims, err := jwt.Validate(context.Background(), token, &structs.ACLAuthMethodConfig{
			JWKSURL:     s.HTTPAddr() + "/.well-known/jwks.json",
			SigningAlgs: []string{structs.PublicKeyAlgorithmEdDSA},
		})
		must.NoError(t, err)
		must.Eq[any](t, *job.ID, claims["nomad_job_id"])
	})
}

// -------------------------------------------------------------------------
// OIDC DISCOVERY
// -------------------------------------------------------------------------

// TestHTTP_OIDCDiscovery_Disabled requests the discovery document from an
// agent whose servers have no oidc_issuer. It must answer 404 with the text
// "OIDC Discovery endpoint disabled".
func TestHTTP_OIDCDiscovery_Disabled(t *testing.T) {
	ci.Parallel(t)
	httpTest(t, nil, func(s *TestAgent) {
		resp, body := wellKnownRequest(t, s, http.MethodGet, "/.well-known/openid-configuration")
		must.Eq(t, http.StatusNotFound, resp.StatusCode)
		must.StrContains(t, string(body), "OIDC Discovery endpoint disabled")
	})
}

// TestHTTP_OIDCDiscovery requests the discovery document with no token from an
// agent with ACLs enabled and an oidc_issuer. It must answer 200 with the
// issuer, the JWKS URL under it, and the supported values, and send no query
// index headers.
func TestHTTP_OIDCDiscovery(t *testing.T) {
	ci.Parallel(t)
	const issuer = "https://wander.example.invalid"
	httpACLTest(t, func(c *Config) {
		c.Server.OIDCIssuer = issuer
	}, func(s *TestAgent) {
		resp, body := wellKnownRequest(t, s, http.MethodGet, "/.well-known/openid-configuration")
		must.Eq(t, http.StatusOK, resp.StatusCode)
		for _, header := range []string{"X-Nomad-Index", "X-Nomad-Knownleader", "X-Nomad-Lastcontact"} {
			must.Eq(t, "", resp.Header.Get(header), must.Sprintf("unexpected %s header", header))
		}

		var doc map[string]any
		must.NoError(t, json.Unmarshal(body, &doc))
		must.Eq(t, map[string]any{
			"issuer":                                issuer,
			"jwks_uri":                              issuer + "/.well-known/jwks.json",
			"id_token_signing_alg_values_supported": []any{"EdDSA"},
			"response_types_supported":              []any{"code"},
			"subject_types_supported":               []any{"public"},
		}, doc)
	})
}
