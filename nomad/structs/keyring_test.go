// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Root Key Tests
//
// Project: Wander
//
// Tests for root key creation. The metadata of a new root key carries the
// public half of the Ed25519 signing key derived from it, so any server can
// serve identity verifiers from Raft alone.
// -------------------------------------------------------------------------------

package structs

import (
	"crypto/ed25519"
	"testing"

	"github.com/shoenig/test/must"

	"github.com/open-wander/wander/ci"
)

// TestNewRootKey_PublicKey creates a root key and derives its signing key the
// way the encrypter does. The metadata's PublicKey must be that key's public
// half, and a signature made with the private key must verify against it.
func TestNewRootKey_PublicKey(t *testing.T) {
	ci.Parallel(t)

	rootKey, err := NewRootKey(EncryptionAlgorithmAES256GCM)
	must.NoError(t, err)

	signer := ed25519.NewKeyFromSeed(rootKey.Key)
	must.Eq(t, signer.Public().(ed25519.PublicKey), rootKey.Meta.PublicKey)

	msg := []byte("synthetic message")
	must.True(t, ed25519.Verify(rootKey.Meta.PublicKey, msg, ed25519.Sign(signer, msg)))
}
