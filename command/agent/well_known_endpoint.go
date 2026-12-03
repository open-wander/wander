// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Well-Known Identity Endpoints
//
// Project: Wander
//
// The JWKS and OIDC discovery documents that let outside verifiers, such as
// Vault and OpenBao JWT auth, check workload identity tokens. Any agent serves
// them from the servers' Raft state, with no ACL token.
// -------------------------------------------------------------------------------

package agent

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/open-wander/wander/nomad/structs"
)

// -------------------------------------------------------------------------
// CONSTANTS
// -------------------------------------------------------------------------

// jwksCacheControl lets verifiers cache the key set for an hour, well inside the
// lead a prepublished key gets before it signs at the default rotation threshold.
const jwksCacheControl = "max-age=3600"

// -------------------------------------------------------------------------
// TYPES
// -------------------------------------------------------------------------

// jsonWebKey is one Ed25519 public key in the JWK form of RFC 8037.
type jsonWebKey struct {
	KeyType   string `json:"kty"`
	Curve     string `json:"crv"`
	X         string `json:"x"`
	KeyID     string `json:"kid"`
	Algorithm string `json:"alg"`
	Use       string `json:"use"`
}

// jsonWebKeySet is the document served at the JWKS path.
type jsonWebKeySet struct {
	Keys []jsonWebKey `json:"keys"`
}

// oidcDiscovery is the part of the OIDC provider metadata a JWT verifier reads.
type oidcDiscovery struct {
	Issuer                           string   `json:"issuer"`
	JWKSURI                          string   `json:"jwks_uri"`
	IDTokenSigningAlgValuesSupported []string `json:"id_token_signing_alg_values_supported"`
	ResponseTypesSupported           []string `json:"response_types_supported"`
	SubjectTypesSupported            []string `json:"subject_types_supported"`
}

// -------------------------------------------------------------------------
// HANDLERS
// -------------------------------------------------------------------------

// JWKSRequest serves the public signing keys of every root key as a JSON Web
// Key Set, with the key set's Raft index for blocking queries and a cache age.
func (s *HTTPServer) JWKSRequest(resp http.ResponseWriter, req *http.Request) ([]byte, error) {
	keys, ok, err := s.listPublicKeys(resp, req)
	if err != nil || !ok {
		return nil, err
	}
	setMeta(resp, &keys.QueryMeta)
	resp.Header().Set("Cache-Control", jwksCacheControl)

	set := jsonWebKeySet{Keys: make([]jsonWebKey, 0, len(keys.PublicKeys))}
	for _, key := range keys.PublicKeys {
		set.Keys = append(set.Keys, jsonWebKey{
			KeyType:   "OKP",
			Curve:     "Ed25519",
			X:         base64.RawURLEncoding.EncodeToString(key.PublicKey),
			KeyID:     key.KeyID,
			Algorithm: key.Algorithm,
			Use:       "sig",
		})
	}
	return wellKnownJSON(resp, set)
}

// OIDCDiscoveryRequest serves the OIDC discovery document when the servers
// have an oidc_issuer, and answers 404 when they do not.
func (s *HTTPServer) OIDCDiscoveryRequest(resp http.ResponseWriter, req *http.Request) ([]byte, error) {
	keys, ok, err := s.listPublicKeys(resp, req)
	if err != nil || !ok {
		return nil, err
	}
	if keys.Issuer == "" {
		return nil, CodedError(http.StatusNotFound, "OIDC Discovery endpoint disabled")
	}

	return wellKnownJSON(resp, oidcDiscovery{
		Issuer:                           keys.Issuer,
		JWKSURI:                          strings.TrimSuffix(keys.Issuer, "/") + "/.well-known/jwks.json",
		IDTokenSigningAlgValuesSupported: []string{structs.PublicKeyAlgorithmEdDSA},
		ResponseTypesSupported:           []string{"code"},
		SubjectTypesSupported:            []string{"public"},
	})
}

// -------------------------------------------------------------------------
// HELPERS
// -------------------------------------------------------------------------

// listPublicKeys fetches the public keys and issuer with a stale read, so any
// server can answer. It reports false when parse has already answered, and
// leaves the query headers to the caller.
func (s *HTTPServer) listPublicKeys(resp http.ResponseWriter, req *http.Request) (*structs.KeyringListPublicResponse, bool, error) {
	if req.Method != http.MethodGet {
		return nil, false, CodedError(http.StatusMethodNotAllowed, ErrInvalidMethod)
	}

	args := structs.KeyringListPublicRequest{}
	if s.parse(resp, req, &args.Region, &args.QueryOptions) {
		return nil, false, nil
	}
	args.AllowStale = true

	var out structs.KeyringListPublicResponse
	if err := s.agent.RPC("Keyring.ListPublic", &args, &out); err != nil {
		return nil, false, err
	}
	return &out, true, nil
}

// wellKnownJSON encodes a well-known document and sets the JSON content type,
// since the non-JSON wrapper writes the body as given.
func wellKnownJSON(resp http.ResponseWriter, doc any) ([]byte, error) {
	body, err := json.Marshal(doc)
	if err != nil {
		return nil, err
	}
	resp.Header().Set("Content-Type", "application/json")
	return body, nil
}
