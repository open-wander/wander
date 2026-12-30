// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package nomad

import (
	"crypto/ed25519"
	"sync"
	"testing"
	"time"

	msgpackrpc "github.com/hashicorp/net-rpc-msgpackrpc"
	"github.com/shoenig/test/must"
	"github.com/stretchr/testify/require"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/state"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/nomad/structs/config"
	"github.com/open-wander/wander/testutil"
)

// TestKeyringEndpoint_CRUD exercises the basic keyring operations
func TestKeyringEndpoint_CRUD(t *testing.T) {

	ci.Parallel(t)
	srv, rootToken, shutdown := TestACLServer(t, func(c *Config) {
		c.NumSchedulers = 0 // Prevent automatic dequeue
	})
	defer shutdown()
	testutil.WaitForLeader(t, srv.RPC)
	codec := rpcClient(t, srv)

	// Upsert a new key

	key, err := structs.NewRootKey(structs.EncryptionAlgorithmAES256GCM)
	require.NoError(t, err)
	id := key.Meta.KeyID
	key.Meta.SetActive()

	updateReq := &structs.KeyringUpdateRootKeyRequest{
		RootKey: key,
		Region:  "global",
	}
	var updateResp structs.KeyringUpdateRootKeyResponse

	err = msgpackrpc.CallWithCodec(codec, "Keyring.Update", updateReq, &updateResp)
	require.EqualError(t, err, structs.ErrPermissionDenied.Error())

	updateReq.AuthToken = rootToken.SecretID
	err = msgpackrpc.CallWithCodec(codec, "Keyring.Update", updateReq, &updateResp)
	require.NoError(t, err)
	require.NotEqual(t, uint64(0), updateResp.Index)

	// Get needs no token here because it relies on mTLS role verification
	getReq := &structs.KeyringGetRootKeyRequest{
		KeyID:  id,
		Region: "global",
	}
	var getResp structs.KeyringGetRootKeyResponse

	err = msgpackrpc.CallWithCodec(codec, "Keyring.Get", getReq, &getResp)
	require.NoError(t, err)
	require.Equal(t, updateResp.Index, getResp.Index)
	require.Equal(t, structs.EncryptionAlgorithmAES256GCM, getResp.Key.Meta.Algorithm)

	// Make a blocking query for List and wait for an Update. Note
	// that List/Get queries don't need ACL tokens in the test server
	// because they always pass the mTLS check

	var wg sync.WaitGroup
	wg.Add(1)
	var listResp structs.KeyringListRootKeyMetaResponse

	go func() {
		defer wg.Done()
		codec := rpcClient(t, srv) // not safe to share across goroutines
		listReq := &structs.KeyringListRootKeyMetaRequest{
			Region:        "global",
			MinQueryIndex: getResp.Index,
		}
		listReq.AuthToken = rootToken.SecretID
		err = msgpackrpc.CallWithCodec(codec, "Keyring.List", listReq, &listResp)
		require.NoError(t, err)
	}()

	updateReq.RootKey.Meta.CreateTime = time.Now().UTC().UnixNano()
	err = msgpackrpc.CallWithCodec(codec, "Keyring.Update", updateReq, &updateResp)
	require.NoError(t, err)
	require.NotEqual(t, uint64(0), updateResp.Index)

	// wait for the blocking query to complete and check the response
	wg.Wait()
	require.Equal(t, listResp.Index, updateResp.Index)
	require.Len(t, listResp.Keys, 2) // bootstrap + new one

	// Delete the key and verify that it's gone

	delReq := &structs.KeyringDeleteRootKeyRequest{
		KeyID:  id,
		Region: "global",
	}
	var delResp structs.KeyringDeleteRootKeyResponse

	err = msgpackrpc.CallWithCodec(codec, "Keyring.Delete", delReq, &delResp)
	require.EqualError(t, err, structs.ErrPermissionDenied.Error())

	delReq.AuthToken = rootToken.SecretID
	err = msgpackrpc.CallWithCodec(codec, "Keyring.Delete", delReq, &delResp)
	require.EqualError(t, err, "active root key cannot be deleted - call rotate first")

	// set inactive
	updateReq.RootKey.Meta.SetInactive()
	err = msgpackrpc.CallWithCodec(codec, "Keyring.Update", updateReq, &updateResp)
	require.NoError(t, err)

	err = msgpackrpc.CallWithCodec(codec, "Keyring.Delete", delReq, &delResp)
	require.NoError(t, err)
	require.Greater(t, delResp.Index, getResp.Index)

	listReq := &structs.KeyringListRootKeyMetaRequest{
		Region: "global",
	}
	listReq.AuthToken = rootToken.SecretID
	err = msgpackrpc.CallWithCodec(codec, "Keyring.List", listReq, &listResp)
	require.NoError(t, err)
	require.Greater(t, listResp.Index, getResp.Index)
	require.Len(t, listResp.Keys, 1) // just the bootstrap key
}

// TestKeyringEndpoint_List_ACL checks that key metadata is listed only for a
// management token once ACLs are enabled, whichever server answers.
func TestKeyringEndpoint_List_ACL(t *testing.T) {
	ci.Parallel(t)
	srv, rootToken, shutdown := TestACLServer(t, func(c *Config) {
		c.NumSchedulers = 0
	})
	defer shutdown()
	testutil.WaitForLeader(t, srv.RPC)
	codec := rpcClient(t, srv)
	store := srv.fsm.State()
	// The leader creates the first key after it wins the election
	testActiveRootKey(t, store)

	writer := mock.ACLToken()
	writer.Policies = []string{"operator-write"}
	must.NoError(t, store.UpsertACLPolicies(structs.MsgTypeTestSetup, 1000, []*structs.ACLPolicy{
		{Name: "operator-write", Rules: `operator { policy = "write" }`},
	}))
	must.NoError(t, store.UpsertACLTokens(structs.MsgTypeTestSetup, 1001, []*structs.ACLToken{writer}))

	node := mock.Node()
	must.NoError(t, store.UpsertNode(structs.MsgTypeTestSetup, 1002, node))

	list := func(token string, stale bool) (*structs.KeyringListRootKeyMetaResponse, error) {
		req := &structs.KeyringListRootKeyMetaRequest{
			Region: "global", AuthToken: token, AllowStale: stale,
		}
		resp := &structs.KeyringListRootKeyMetaResponse{}
		return resp, msgpackrpc.CallWithCodec(codec, "Keyring.List", req, resp)
	}

	testCases := []struct {
		name  string
		token string
		// anonymousPolicy grants operator write to requests without a token
		anonymousPolicy bool
		allowed         bool
	}{
		{name: "no token"},
		{name: "no token with anonymous operator write", anonymousPolicy: true},
		{name: "client token with operator write", token: writer.SecretID},
		{name: "node secret", token: node.SecretID},
		{name: "management token", token: rootToken.SecretID, allowed: true},
	}

	// Rows share the server, so they run in order and each sets the anonymous
	// policy it needs.
	index := uint64(1003)
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			index++
			if tc.anonymousPolicy {
				must.NoError(t, store.UpsertACLPolicies(structs.MsgTypeTestSetup, index, []*structs.ACLPolicy{
					{Name: "anonymous", Rules: `operator { policy = "write" }`},
				}))
				defer func() {
					index++
					must.NoError(t, store.DeleteACLPolicies(structs.MsgTypeTestSetup, index, []string{"anonymous"}))
				}()
			}

			for _, stale := range []bool{false, true} {
				resp, err := list(tc.token, stale)
				if tc.allowed {
					must.NoError(t, err, must.Sprintf("stale=%t", stale))
					must.SliceNotEmpty(t, resp.Keys)
					continue
				}
				must.EqError(t, err, structs.ErrPermissionDenied.Error(), must.Sprintf("stale=%t", stale))
				must.SliceEmpty(t, resp.Keys)
			}
		})
	}
}

func TestKeyringEndpoint_List_ACLDisabled(t *testing.T) {
	ci.Parallel(t)
	srv, shutdown := TestServer(t, func(c *Config) {
		c.NumSchedulers = 0
	})
	defer shutdown()
	testutil.WaitForLeader(t, srv.RPC)
	codec := rpcClient(t, srv)

	req := &structs.KeyringListRootKeyMetaRequest{
		Region: "global",
	}
	var resp structs.KeyringListRootKeyMetaResponse
	must.NoError(t, msgpackrpc.CallWithCodec(codec, "Keyring.List", req, &resp))
}

// A server certificate identifies a peer, not the caller whose request it may
// be forwarding, so it does not stand in for a token.
func TestKeyringEndpoint_List_ServerCertificate(t *testing.T) {
	ci.Parallel(t)

	tlsCfg := &config.TLSConfig{
		EnableRPC:            true,
		VerifyServerHostname: true,
		CAFile:               "../helper/tlsutil/testdata/nomad-agent-ca.pem",
		CertFile:             "../helper/tlsutil/testdata/regionFoo-server-nomad.pem",
		KeyFile:              "../helper/tlsutil/testdata/regionFoo-server-nomad-key.pem",
	}
	srv, rootToken, shutdown := TestACLServer(t, func(c *Config) {
		c.Region = "regionFoo"
		c.AuthoritativeRegion = "regionFoo"
		c.NumSchedulers = 0
		c.TLSConfig = tlsCfg
	})
	defer shutdown()
	testutil.WaitForLeader(t, srv.RPC)
	codec := rpcClientWithTLS(t, srv, tlsCfg)

	req := &structs.KeyringListRootKeyMetaRequest{
		Region: "regionFoo",
	}
	var resp structs.KeyringListRootKeyMetaResponse
	err := msgpackrpc.CallWithCodec(codec, "Keyring.List", req, &resp)
	must.EqError(t, err, structs.ErrPermissionDenied.Error())

	// The same connection with a management token shows the refusal is not a
	// failure of the TLS set-up.
	req.AuthToken = rootToken.SecretID
	must.NoError(t, msgpackrpc.CallWithCodec(codec, "Keyring.List", req, &resp))
}

// TestKeyringEndpoint_Delete_InUse stores a variable encrypted with an inactive
// root key and deletes that key through the RPC. The delete must fail and keep
// the key; with Force set it must remove the key.
func TestKeyringEndpoint_Delete_InUse(t *testing.T) {
	ci.Parallel(t)
	srv, rootToken, shutdown := TestACLServer(t, func(c *Config) {
		c.NumSchedulers = 0 // Prevent automatic dequeue
	})
	defer shutdown()
	testutil.WaitForLeader(t, srv.RPC)
	codec := rpcClient(t, srv)
	store := srv.fsm.State()
	testActiveRootKey(t, store)

	key := structs.NewRootKeyMeta()
	key.SetInactive()
	must.NoError(t, store.UpsertRootKeyMeta(1000, key, false))
	variable := mock.VariableEncrypted()
	variable.KeyID = key.KeyID
	must.NoError(t, store.VarSet(1001, &structs.VarApplyStateRequest{Op: structs.VarOpSet, Var: variable}).Error)

	req := &structs.KeyringDeleteRootKeyRequest{
		KeyID:  key.KeyID,
		Region: "global", AuthToken: rootToken.SecretID,
	}
	var resp structs.KeyringDeleteRootKeyResponse
	err := msgpackrpc.CallWithCodec(codec, "Keyring.Delete", req, &resp)
	must.ErrorContains(t, err, "root key is in use")
	kept, err := store.RootKeyMetaByID(nil, key.KeyID)
	must.NoError(t, err)
	must.NotNil(t, kept)

	req.Force = true
	must.NoError(t, msgpackrpc.CallWithCodec(codec, "Keyring.Delete", req, &resp))
	gone, err := store.RootKeyMetaByID(nil, key.KeyID)
	must.NoError(t, err)
	must.Nil(t, gone)
}

// TestKeyringEndpoint_validateUpdate exercises all the various
// validations we make for the update RPC
func TestKeyringEndpoint_InvalidUpdates(t *testing.T) {

	ci.Parallel(t)
	srv, rootToken, shutdown := TestACLServer(t, func(c *Config) {
		c.NumSchedulers = 0 // Prevent automatic dequeue
	})
	defer shutdown()
	testutil.WaitForLeader(t, srv.RPC)
	codec := rpcClient(t, srv)

	// Setup an existing key
	key, err := structs.NewRootKey(structs.EncryptionAlgorithmAES256GCM)
	require.NoError(t, err)
	id := key.Meta.KeyID
	key.Meta.SetActive()

	updateReq := &structs.KeyringUpdateRootKeyRequest{
		RootKey:   key,
		Region:    "global",
		AuthToken: rootToken.SecretID,
	}
	var updateResp structs.KeyringUpdateRootKeyResponse
	err = msgpackrpc.CallWithCodec(codec, "Keyring.Update", updateReq, &updateResp)
	require.NoError(t, err)

	testCases := []struct {
		key            *structs.RootKey
		expectedErrMsg string
	}{
		{
			key:            &structs.RootKey{},
			expectedErrMsg: "root key metadata is required",
		},
		{
			key:            &structs.RootKey{Meta: &structs.RootKeyMeta{}},
			expectedErrMsg: "root key UUID is required",
		},
		{
			key:            &structs.RootKey{Meta: &structs.RootKeyMeta{KeyID: "invalid"}},
			expectedErrMsg: "root key UUID is required",
		},
		{
			key: &structs.RootKey{Meta: &structs.RootKeyMeta{
				KeyID:     id,
				Algorithm: structs.EncryptionAlgorithmAES256GCM,
			}},
			expectedErrMsg: "root key state \"\" is invalid",
		},
		{
			key: &structs.RootKey{Meta: &structs.RootKeyMeta{
				KeyID:     id,
				Algorithm: structs.EncryptionAlgorithmAES256GCM,
				State:     structs.RootKeyStateActive,
			}},
			expectedErrMsg: "root key material is required",
		},

		{
			key: &structs.RootKey{
				Key: []byte{0x01},
				Meta: &structs.RootKeyMeta{
					KeyID:     id,
					Algorithm: "whatever",
					State:     structs.RootKeyStateActive,
				}},
			expectedErrMsg: "root key algorithm cannot be changed after a key is created",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.expectedErrMsg, func(t *testing.T) {
			updateReq := &structs.KeyringUpdateRootKeyRequest{
				RootKey:   tc.key,
				Region:    "global",
				AuthToken: rootToken.SecretID,
			}
			var updateResp structs.KeyringUpdateRootKeyResponse
			err := msgpackrpc.CallWithCodec(codec, "Keyring.Update", updateReq, &updateResp)
			require.EqualError(t, err, tc.expectedErrMsg)
		})
	}

}

// TestKeyringEndpoint_Rotate exercises the key rotation logic
func TestKeyringEndpoint_Rotate(t *testing.T) {

	ci.Parallel(t)
	srv, rootToken, shutdown := TestACLServer(t, func(c *Config) {
		c.NumSchedulers = 0 // Prevent automatic dequeue
	})
	defer shutdown()
	testutil.WaitForLeader(t, srv.RPC)
	codec := rpcClient(t, srv)

	// Setup an existing key
	key, err := structs.NewRootKey(structs.EncryptionAlgorithmAES256GCM)
	require.NoError(t, err)
	key.Meta.SetActive()

	updateReq := &structs.KeyringUpdateRootKeyRequest{
		RootKey:   key,
		Region:    "global",
		AuthToken: rootToken.SecretID,
	}
	var updateResp structs.KeyringUpdateRootKeyResponse
	err = msgpackrpc.CallWithCodec(codec, "Keyring.Update", updateReq, &updateResp)
	require.NoError(t, err)

	// Rotate the key

	rotateReq := &structs.KeyringRotateRootKeyRequest{
		Region: "global",
	}
	var rotateResp structs.KeyringRotateRootKeyResponse
	err = msgpackrpc.CallWithCodec(codec, "Keyring.Rotate", rotateReq, &rotateResp)
	require.EqualError(t, err, structs.ErrPermissionDenied.Error())

	rotateReq.AuthToken = rootToken.SecretID
	err = msgpackrpc.CallWithCodec(codec, "Keyring.Rotate", rotateReq, &rotateResp)
	require.NoError(t, err)
	require.NotEqual(t, updateResp.Index, rotateResp.Index)

	newID := rotateResp.Key.KeyID

	// Verify we have a new key and the old one is inactive

	listReq := &structs.KeyringListRootKeyMetaRequest{
		Region: "global",
	}
	listReq.AuthToken = rootToken.SecretID
	var listResp structs.KeyringListRootKeyMetaResponse
	err = msgpackrpc.CallWithCodec(codec, "Keyring.List", listReq, &listResp)
	require.NoError(t, err)

	require.Greater(t, listResp.Index, updateResp.Index)
	require.Len(t, listResp.Keys, 3) // bootstrap + old + new

	for _, keyMeta := range listResp.Keys {
		if keyMeta.KeyID != newID {
			require.False(t, keyMeta.Active(), "expected old keys to be inactive")
		} else {
			require.True(t, keyMeta.Active(), "expected new key to be inactive")
		}
	}

	getReq := &structs.KeyringGetRootKeyRequest{
		KeyID:  newID,
		Region: "global",
	}
	var getResp structs.KeyringGetRootKeyResponse
	err = msgpackrpc.CallWithCodec(codec, "Keyring.Get", getReq, &getResp)
	require.NoError(t, err)

	gotKey := getResp.Key
	require.Len(t, gotKey.Key, 32)
}

// TestKeyringEndpoint_Rotate_PromotesPrepublished prepublishes a key and then
// rotates through the RPC with Promote set, as the rotation core job does. The
// rotation must return that key, now active, and create no new key; the
// previous active key must go inactive.
func TestKeyringEndpoint_Rotate_PromotesPrepublished(t *testing.T) {
	ci.Parallel(t)
	srv, rootToken, shutdown := TestACLServer(t, func(c *Config) {
		c.NumSchedulers = 0 // Prevent automatic dequeue
	})
	defer shutdown()
	testutil.WaitForLeader(t, srv.RPC)
	codec := rpcClient(t, srv)

	store := srv.fsm.State()
	var before *structs.RootKeyMeta
	testutil.WaitForResult(func() (bool, error) {
		var err error
		before, err = store.GetActiveRootKeyMeta(nil)
		return before != nil, err
	}, func(err error) {
		t.Fatalf("keyring was not initialized: %v", err)
	})

	published, _, err := srv.createRootKey(structs.EncryptionAlgorithmAES256GCM,
		structs.RootKeyStatePrepublished, false, structs.WriteRequest{})
	must.NoError(t, err)

	req := &structs.KeyringRotateRootKeyRequest{
		Promote:   true,
		Region:    "global",
		AuthToken: rootToken.SecretID,
	}
	var resp structs.KeyringRotateRootKeyResponse
	must.NoError(t, msgpackrpc.CallWithCodec(codec, "Keyring.Rotate", req, &resp))
	must.Eq(t, published.KeyID, resp.Key.KeyID)

	active, err := store.GetActiveRootKeyMeta(nil)
	must.NoError(t, err)
	must.Eq(t, published.KeyID, active.KeyID)

	old, err := store.RootKeyMetaByID(nil, before.KeyID)
	must.NoError(t, err)
	must.True(t, old.Inactive())
}

// testActiveRootKey waits for the leader to initialize the keyring and returns
// the active key's metadata.
func testActiveRootKey(t *testing.T, store *state.StateStore) *structs.RootKeyMeta {
	t.Helper()
	var active *structs.RootKeyMeta
	testutil.WaitForResult(func() (bool, error) {
		var err error
		active, err = store.GetActiveRootKeyMeta(nil)
		return active != nil, err
	}, func(err error) {
		t.Fatalf("keyring was not initialized: %v", err)
	})
	return active
}

// TestKeyringEndpoint_Rotate_ManualRetiresPrepublished prepublishes a key and
// rotates through the RPC without Promote, as an operator does. The rotation
// must create and activate a new key, and the prepublished key must go
// inactive so it is never promoted.
func TestKeyringEndpoint_Rotate_ManualRetiresPrepublished(t *testing.T) {
	ci.Parallel(t)
	srv, rootToken, shutdown := TestACLServer(t, func(c *Config) {
		c.NumSchedulers = 0 // Prevent automatic dequeue
	})
	defer shutdown()
	testutil.WaitForLeader(t, srv.RPC)
	codec := rpcClient(t, srv)
	store := srv.fsm.State()
	testActiveRootKey(t, store)

	published, _, err := srv.createRootKey(structs.EncryptionAlgorithmAES256GCM,
		structs.RootKeyStatePrepublished, false, structs.WriteRequest{})
	must.NoError(t, err)

	req := &structs.KeyringRotateRootKeyRequest{
		Algorithm: structs.EncryptionAlgorithmAES256GCM,
		Region:    "global",
		AuthToken: rootToken.SecretID,
	}
	var resp structs.KeyringRotateRootKeyResponse
	must.NoError(t, msgpackrpc.CallWithCodec(codec, "Keyring.Rotate", req, &resp))
	must.NotEq(t, published.KeyID, resp.Key.KeyID)

	active, err := store.GetActiveRootKeyMeta(nil)
	must.NoError(t, err)
	must.Eq(t, resp.Key.KeyID, active.KeyID)

	retired, err := store.RootKeyMetaByID(nil, published.KeyID)
	must.NoError(t, err)
	must.True(t, retired.Inactive())
}

// TestKeyringEndpoint_Rotate_PromoteWithoutKeyMaterial records a prepublished
// key whose material never reached the leader and rotates with Promote set.
// The rotation must create and activate a new key instead of failing, and the
// unusable prepublished key must go inactive.
func TestKeyringEndpoint_Rotate_PromoteWithoutKeyMaterial(t *testing.T) {
	ci.Parallel(t)
	srv, rootToken, shutdown := TestACLServer(t, func(c *Config) {
		c.NumSchedulers = 0 // Prevent automatic dequeue
	})
	defer shutdown()
	testutil.WaitForLeader(t, srv.RPC)
	codec := rpcClient(t, srv)
	store := srv.fsm.State()
	testActiveRootKey(t, store)

	missing := structs.NewRootKeyMeta()
	missing.SetPrepublished()
	must.NoError(t, store.UpsertRootKeyMeta(1000, missing, false))

	req := &structs.KeyringRotateRootKeyRequest{
		Promote:   true,
		Region:    "global",
		AuthToken: rootToken.SecretID,
	}
	var resp structs.KeyringRotateRootKeyResponse
	must.NoError(t, msgpackrpc.CallWithCodec(codec, "Keyring.Rotate", req, &resp))
	must.NotEq(t, missing.KeyID, resp.Key.KeyID)

	active, err := store.GetActiveRootKeyMeta(nil)
	must.NoError(t, err)
	must.Eq(t, resp.Key.KeyID, active.KeyID)

	retired, err := store.RootKeyMetaByID(nil, missing.KeyID)
	must.NoError(t, err)
	must.True(t, retired.Inactive())
}

// TestKeyringEndpoint_ListPublic calls ListPublic with no token on a server
// with ACLs enabled. It must return the configured issuer and list the active
// and a prepublished key, each with the public key of its Raft record, and
// stop listing a key once it is deleted.
func TestKeyringEndpoint_ListPublic(t *testing.T) {
	ci.Parallel(t)
	srv, _, shutdown := TestACLServer(t, func(c *Config) {
		c.NumSchedulers = 0 // Prevent automatic dequeue
		c.OIDCIssuer = "https://wander.example.invalid"
	})
	defer shutdown()
	testutil.WaitForLeader(t, srv.RPC)
	codec := rpcClient(t, srv)

	store := srv.fsm.State()
	var active *structs.RootKeyMeta
	testutil.WaitForResult(func() (bool, error) {
		var err error
		active, err = store.GetActiveRootKeyMeta(nil)
		return active != nil, err
	}, func(err error) {
		t.Fatalf("keyring was not initialized: %v", err)
	})
	published, _, err := srv.createRootKey(structs.EncryptionAlgorithmAES256GCM,
		structs.RootKeyStatePrepublished, false, structs.WriteRequest{})
	must.NoError(t, err)

	list := func() *structs.KeyringListPublicResponse {
		req := &structs.KeyringListPublicRequest{
			Region: "global",
		}
		var resp structs.KeyringListPublicResponse
		must.NoError(t, msgpackrpc.CallWithCodec(codec, "Keyring.ListPublic", req, &resp))
		return &resp
	}

	resp := list()
	must.Positive(t, resp.Index)
	must.Eq(t, "https://wander.example.invalid", resp.Issuer)
	got := map[string]ed25519.PublicKey{}
	for _, key := range resp.PublicKeys {
		must.Eq(t, structs.PublicKeyAlgorithmEdDSA, key.Algorithm)
		got[key.KeyID] = key.PublicKey
	}
	must.Eq(t, map[string]ed25519.PublicKey{
		active.KeyID:    active.PublicKey,
		published.KeyID: published.PublicKey,
	}, got)

	_, _, err = srv.raftApply(structs.RootKeyMetaDeleteRequestType,
		structs.KeyringDeleteRootKeyRequest{KeyID: published.KeyID})
	must.NoError(t, err)

	resp = list()
	must.SliceLen(t, 1, resp.PublicKeys)
	must.Eq(t, active.KeyID, resp.PublicKeys[0].KeyID)
}

// TestKeyringEndpoint_ListPublic_Blocking starts a ListPublic call that waits
// past the current index, then creates a key. The call must return with the
// new key listed and a higher index.
// TestServer_BackfillRootKeyPublicKeys clears the public key from the active
// key's metadata, as a keyring from 0.1.x has it, and adds metadata for a key
// this server has no material for. The backfill derives the active key's public
// key from its material and leaves the other one alone.
func TestServer_BackfillRootKeyPublicKeys(t *testing.T) {
	ci.Parallel(t)
	srv, shutdown := TestServer(t, func(c *Config) {
		c.NumSchedulers = 0
	})
	defer shutdown()
	testutil.WaitForLeader(t, srv.RPC)

	store := srv.fsm.State()
	var active *structs.RootKeyMeta
	testutil.WaitForResult(func() (bool, error) {
		var err error
		active, err = store.GetActiveRootKeyMeta(nil)
		return active != nil, err
	}, func(err error) {
		t.Fatalf("keyring was not initialized: %v", err)
	})

	old := active.Copy()
	old.PublicKey = nil
	missing := structs.NewRootKeyMeta()
	missing.SetInactive()
	index, err := store.LatestIndex()
	must.NoError(t, err)
	must.NoError(t, store.UpsertRootKeyMeta(index+1, old, false))
	must.NoError(t, store.UpsertRootKeyMeta(index+2, missing, false))

	must.NoError(t, srv.backfillRootKeyPublicKeys())

	key, err := srv.encrypter.GetKey(active.KeyID)
	must.NoError(t, err)
	got, err := store.RootKeyMetaByID(nil, active.KeyID)
	must.NoError(t, err)
	must.Eq(t, ed25519.NewKeyFromSeed(key).Public().(ed25519.PublicKey), got.PublicKey)

	got, err = store.RootKeyMetaByID(nil, missing.KeyID)
	must.NoError(t, err)
	must.SliceEmpty(t, got.PublicKey)
}

// TestServer_InitializeKeyring_BackfillsPublicKeys clears the active key's
// public key and runs the leader's keyring setup again, as a newly elected
// leader of an upgraded cluster does. The public key is filled in.
func TestServer_InitializeKeyring_BackfillsPublicKeys(t *testing.T) {
	ci.Parallel(t)
	srv, shutdown := TestServer(t, func(c *Config) {
		c.NumSchedulers = 0
	})
	defer shutdown()
	testutil.WaitForLeader(t, srv.RPC)

	store := srv.fsm.State()
	var active *structs.RootKeyMeta
	testutil.WaitForResult(func() (bool, error) {
		var err error
		active, err = store.GetActiveRootKeyMeta(nil)
		return active != nil, err
	}, func(err error) {
		t.Fatalf("keyring was not initialized: %v", err)
	})

	old := active.Copy()
	old.PublicKey = nil
	index, err := store.LatestIndex()
	must.NoError(t, err)
	must.NoError(t, store.UpsertRootKeyMeta(index+1, old, false))

	srv.initializeKeyring(make(chan struct{}))

	got, err := store.RootKeyMetaByID(nil, active.KeyID)
	must.NoError(t, err)
	must.Eq(t, active.PublicKey, got.PublicKey)
}

func TestKeyringEndpoint_ListPublic_Blocking(t *testing.T) {
	ci.Parallel(t)
	srv, shutdown := TestServer(t, func(c *Config) {
		c.NumSchedulers = 0 // Prevent automatic dequeue
	})
	defer shutdown()
	testutil.WaitForLeader(t, srv.RPC)
	codec := rpcClient(t, srv)

	store := srv.fsm.State()
	testutil.WaitForResult(func() (bool, error) {
		active, err := store.GetActiveRootKeyMeta(nil)
		return active != nil, err
	}, func(err error) {
		t.Fatalf("keyring was not initialized: %v", err)
	})
	index, err := store.Index(state.TableRootKeyMeta)
	must.NoError(t, err)

	created := make(chan *structs.RootKeyMeta, 1)
	go func() {
		time.Sleep(100 * time.Millisecond)
		meta, _, err := srv.createRootKey(structs.EncryptionAlgorithmAES256GCM,
			structs.RootKeyStatePrepublished, false, structs.WriteRequest{})
		if err != nil {
			meta = nil
		}
		created <- meta
	}()

	req := &structs.KeyringListPublicRequest{
		Region:        "global",
		MinQueryIndex: index,
		MaxQueryTime:  5 * time.Second,
	}
	var resp structs.KeyringListPublicResponse
	must.NoError(t, msgpackrpc.CallWithCodec(codec, "Keyring.ListPublic", req, &resp))

	meta := <-created
	must.NotNil(t, meta)
	must.Greater(t, index, resp.Index)
	ids := []string{}
	for _, key := range resp.PublicKeys {
		ids = append(ids, key.KeyID)
	}
	must.SliceContains(t, ids, meta.KeyID)
}

// The keyring-rotate capability allows a rotation and nothing else about keys.
func TestKeyringEndpoint_Rotate_Capability(t *testing.T) {
	ci.Parallel(t)
	srv, _, shutdown := TestACLServer(t, func(c *Config) { c.NumSchedulers = 0 })
	defer shutdown()
	testutil.WaitForLeader(t, srv.RPC)
	codec := rpcClient(t, srv)

	store := srv.fsm.State()
	write := mock.CreatePolicyAndToken(t, store, 1001, "write", `operator { policy = "write" }`)
	save := mock.CreatePolicyAndToken(t, store, 1003, "save", `operator { capabilities = ["snapshot-save"] }`)
	rotate := mock.CreatePolicyAndToken(t, store, 1005, "rotate", `operator { capabilities = ["keyring-rotate"] }`)

	call := func(token *structs.ACLToken) error {
		req := &structs.KeyringRotateRootKeyRequest{WriteRequest: structs.WriteRequest{Region: "global", AuthToken: token.SecretID}}
		return msgpackrpc.CallWithCodec(codec, "Keyring.Rotate", req, new(structs.KeyringRotateRootKeyResponse))
	}
	must.EqError(t, call(write), structs.ErrPermissionDenied.Error())
	must.EqError(t, call(save), structs.ErrPermissionDenied.Error())
	must.NoError(t, call(rotate))

	list := &structs.KeyringListRootKeyMetaRequest{QueryOptions: structs.QueryOptions{Region: "global", AuthToken: rotate.SecretID}}
	err := msgpackrpc.CallWithCodec(codec, "Keyring.List", list, new(structs.KeyringListRootKeyMetaResponse))
	must.EqError(t, err, structs.ErrPermissionDenied.Error())
}
