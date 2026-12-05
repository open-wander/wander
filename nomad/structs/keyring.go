// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"crypto/ed25519"
	"fmt"
	"slices"
	"time"

	"github.com/open-wander/wander/helper"
	"github.com/open-wander/wander/helper/crypto"
	"github.com/open-wander/wander/helper/uuid"
)

// RootKey is used to encrypt and decrypt variables. It is never stored in raft.
type RootKey struct {
	Meta *RootKeyMeta
	Key  []byte // serialized to keystore as base64 blob
}

// NewRootKey returns a new root key and its metadata.
func NewRootKey(algorithm EncryptionAlgorithm) (*RootKey, error) {
	meta := NewRootKeyMeta()
	meta.Algorithm = algorithm

	rootKey := &RootKey{
		Meta: meta,
	}

	switch algorithm {
	case EncryptionAlgorithmAES256GCM:
		key, err := crypto.Bytes(32)
		if err != nil {
			return nil, fmt.Errorf("failed to generate key: %v", err)
		}
		rootKey.Key = key
		meta.PublicKey = ed25519.NewKeyFromSeed(key).Public().(ed25519.PublicKey)
	}

	return rootKey, nil
}

// RootKeyMeta is the metadata used to refer to a RootKey. It is
// stored in raft.
//
// PublicKey is the public half of the Ed25519 signing key derived from the
// root key. It is not secret, so it travels in Raft and every server can
// publish it to identity verifiers without holding the key material.
//
// ActivateTime is when the key became active, which for a prepublished key is
// later than its CreateTime. Rotation counts the active key's age from it.
//
// InactiveTime is when another key replaced it as the active key, the last
// moment it signed. Root key GC keeps the key published for the longest
// identity ttl after it.
type RootKeyMeta struct {
	KeyID        string // UUID
	Algorithm    EncryptionAlgorithm
	CreateTime   int64
	ActivateTime int64
	InactiveTime int64
	CreateIndex  uint64
	ModifyIndex  uint64
	State        RootKeyState
	PublicKey    ed25519.PublicKey
}

// RootKeyState enum describes the lifecycle of a root key.
type RootKeyState string

const (
	RootKeyStateInactive     RootKeyState = "inactive"
	RootKeyStateActive                    = "active"
	RootKeyStateRekeying                  = "rekeying"
	RootKeyStatePrepublished RootKeyState = "prepublished"

	// RootKeyStateDeprecated is, itself, deprecated and is no longer in
	// use. For backwards compatibility, any existing keys with this state will
	// be treated as RootKeyStateInactive
	RootKeyStateDeprecated = "deprecated"
)

// NewRootKeyMeta returns a new RootKeyMeta with default values
func NewRootKeyMeta() *RootKeyMeta {
	now := time.Now().UTC().UnixNano()
	return &RootKeyMeta{
		KeyID:      uuid.Generate(),
		Algorithm:  EncryptionAlgorithmAES256GCM,
		State:      RootKeyStateInactive,
		CreateTime: now,
	}
}

// RootKeyMetaStub is for serializing root key metadata to the
// keystore, not for the List API. It excludes frequently-changing
// fields such as ModifyIndex so we don't have to sync them to the
// on-disk keystore when the fields are already in raft.
type RootKeyMetaStub struct {
	KeyID      string
	Algorithm  EncryptionAlgorithm
	CreateTime int64
	State      RootKeyState
}

// Active indicates his key is the one currently being used for
// crypto operations (at most one key can be Active)
func (rkm *RootKeyMeta) Active() bool {
	return rkm.State == RootKeyStateActive
}

func (rkm *RootKeyMeta) SetActive() {
	rkm.State = RootKeyStateActive
}

// Rekeying indicates that variables encrypted with this key should be
// rekeyed
func (rkm *RootKeyMeta) Rekeying() bool {
	return rkm.State == RootKeyStateRekeying
}

func (rkm *RootKeyMeta) SetRekeying() {
	rkm.State = RootKeyStateRekeying
}

func (rkm *RootKeyMeta) SetInactive() {
	rkm.State = RootKeyStateInactive
}

// Inactive indicates that this key is no longer being used to encrypt new
// variables or workload identities.
func (rkm *RootKeyMeta) Inactive() bool {
	return rkm.State == RootKeyStateInactive || rkm.State == RootKeyStateDeprecated
}

// Prepublished indicates that this key is published to identity verifiers
// ahead of its activation and is not yet used for any crypto operation.
func (rkm *RootKeyMeta) Prepublished() bool {
	return rkm.State == RootKeyStatePrepublished
}

// SetPrepublished marks the key as published ahead of its activation, so that
// verifiers can fetch it before any token is signed with it.
func (rkm *RootKeyMeta) SetPrepublished() {
	rkm.State = RootKeyStatePrepublished
}

func (rkm *RootKeyMeta) Stub() *RootKeyMetaStub {
	if rkm == nil {
		return nil
	}
	return &RootKeyMetaStub{
		KeyID:      rkm.KeyID,
		Algorithm:  rkm.Algorithm,
		CreateTime: rkm.CreateTime,
		State:      rkm.State,
	}

}
func (rkm *RootKeyMeta) Copy() *RootKeyMeta {
	if rkm == nil {
		return nil
	}
	out := *rkm
	out.PublicKey = slices.Clone(rkm.PublicKey)
	return &out
}

func (rkm *RootKeyMeta) Validate() error {
	if rkm == nil {
		return fmt.Errorf("root key metadata is required")
	}
	if rkm.KeyID == "" || !helper.IsUUID(rkm.KeyID) {
		return fmt.Errorf("root key UUID is required")
	}
	if rkm.Algorithm == "" {
		return fmt.Errorf("root key algorithm is required")
	}
	switch rkm.State {
	case RootKeyStateInactive, RootKeyStateActive,
		RootKeyStateRekeying, RootKeyStateDeprecated, RootKeyStatePrepublished:
	default:
		return fmt.Errorf("root key state %q is invalid", rkm.State)
	}
	return nil
}

// KeyEncryptionKeyWrapper is the struct that gets serialized for the on-disk
// KMS wrapper. This struct includes the server-specific key-wrapping key and
// should never be sent over RPC.
type KeyEncryptionKeyWrapper struct {
	Meta                       *RootKeyMeta
	EncryptedDataEncryptionKey []byte `json:"DEK"`
	KeyEncryptionKey           []byte `json:"KEK"`
}

// EncryptionAlgorithm chooses which algorithm is used for
// encrypting / decrypting entries with this key
type EncryptionAlgorithm string

const (
	EncryptionAlgorithmAES256GCM EncryptionAlgorithm = "aes256-gcm"
)

// KeyringRotateRootKeyRequest is the argument to the Keyring.Rotate RPC
//
// Prepublish asks for the next key to be created in the prepublished state
// instead of a rotation. Promote asks for the prepublished key to become
// active, or a new key when the leader cannot use it. Without either, a
// rotation creates a new key and retires any prepublished one. Only the key
// rotation core job sets the two; the HTTP API does not expose them.
type KeyringRotateRootKeyRequest struct {
	Algorithm  EncryptionAlgorithm
	Full       bool
	Prepublish bool
	Promote    bool
	WriteRequest
}

// KeyringRotateRootKeyResponse returns the full key metadata
type KeyringRotateRootKeyResponse struct {
	Key *RootKeyMeta
	WriteMeta
}

// KeyringListRootKeyMetaRequest is the argument to the Keyring.List RPC
type KeyringListRootKeyMetaRequest struct {
	QueryOptions
}

// KeyringListRootKeyMetaRequest is the response value of the List RPC
type KeyringListRootKeyMetaResponse struct {
	Keys []*RootKeyMeta
	QueryMeta
}

// PublicKeyAlgorithmEdDSA is the JWS algorithm of root key signing keys.
const PublicKeyAlgorithmEdDSA = "EdDSA"

// KeyringPublicKey is the public half of one root key's signing key.
type KeyringPublicKey struct {
	KeyID      string
	Algorithm  string
	PublicKey  ed25519.PublicKey
	CreateTime int64
}

// KeyringListPublicRequest is the argument to the Keyring.ListPublic RPC.
type KeyringListPublicRequest struct {
	QueryOptions
}

// KeyringListPublicResponse is the response value of the ListPublic RPC.
type KeyringListPublicResponse struct {
	PublicKeys []*KeyringPublicKey
	Issuer     string
	QueryMeta
}

// KeyringUpdateRootKeyRequest is used internally for key replication
// only and for keyring restores. The RootKeyMeta will be extracted
// for applying to the FSM with the KeyringUpdateRootKeyMetaRequest
// (see below)
type KeyringUpdateRootKeyRequest struct {
	RootKey *RootKey
	Rekey   bool
	WriteRequest
}

type KeyringUpdateRootKeyResponse struct {
	WriteMeta
}

// KeyringGetRootKeyRequest is used internally for key replication
// only and for keyring restores.
type KeyringGetRootKeyRequest struct {
	KeyID string
	QueryOptions
}

type KeyringGetRootKeyResponse struct {
	Key *RootKey
	QueryMeta
}

// KeyringUpdateRootKeyMetaRequest is used internally for key
// replication so that we have a request wrapper for writing the
// metadata to the FSM without including the key material
type KeyringUpdateRootKeyMetaRequest struct {
	RootKeyMeta *RootKeyMeta
	Rekey       bool
	WriteRequest
}

type KeyringUpdateRootKeyMetaResponse struct {
	WriteMeta
}

// KeyringDeleteRootKeyRequest is the argument to the Keyring.Delete RPC. Force
// deletes the key even while it encrypts variables or signed identities that
// live allocations still hold.
type KeyringDeleteRootKeyRequest struct {
	KeyID string
	Force bool
	WriteRequest
}

type KeyringDeleteRootKeyResponse struct {
	WriteMeta
}
