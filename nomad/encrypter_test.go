// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package nomad

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	msgpackrpc "github.com/hashicorp/net-rpc-msgpackrpc"
	"github.com/shoenig/test/must"
	"github.com/stretchr/testify/require"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/helper/uuid"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/testutil"
)

type mockSigner struct {
	calls []*structs.IdentityClaims

	nextToken, nextKeyID string
	nextErr              error
}

func (s *mockSigner) SignClaims(c *structs.IdentityClaims) (token, keyID string, err error) {
	s.calls = append(s.calls, c)
	return s.nextToken, s.nextKeyID, s.nextErr
}

// TestEncrypter_LoadSave exercises round-tripping keys to disk
func TestEncrypter_LoadSave(t *testing.T) {
	ci.Parallel(t)

	tmpDir := t.TempDir()
	encrypter, err := NewEncrypter(&Server{shutdownCtx: context.Background()}, tmpDir)
	require.NoError(t, err)

	algos := []structs.EncryptionAlgorithm{
		structs.EncryptionAlgorithmAES256GCM,
	}

	for _, algo := range algos {
		t.Run(string(algo), func(t *testing.T) {
			key, err := structs.NewRootKey(algo)
			require.NoError(t, err)
			require.NoError(t, encrypter.saveKeyToStore(key))

			gotKey, err := encrypter.loadKeyFromStore(
				filepath.Join(tmpDir, key.Meta.KeyID+".nks.json"))
			require.NoError(t, err)
			require.NoError(t, encrypter.addCipher(gotKey))
		})
	}
}

// TestEncrypter_Restore exercises the entire reload of a keystore,
// including pairing metadata with key material
func TestEncrypter_Restore(t *testing.T) {

	ci.Parallel(t)

	// use a known tempdir so that we can restore from it
	tmpDir := t.TempDir()

	srv, rootToken, shutdown := TestACLServer(t, func(c *Config) {
		c.NodeName = "node1"
		c.NumSchedulers = 0
		c.DevMode = false
		c.DataDir = tmpDir
	})
	defer shutdown()
	testutil.WaitForLeader(t, srv.RPC)
	codec := rpcClient(t, srv)
	nodeID := srv.GetConfig().NodeID

	// Verify we have a bootstrap key

	listReq := &structs.KeyringListRootKeyMetaRequest{
		Region: "global",
	}
	listReq.AuthToken = rootToken.SecretID
	var listResp structs.KeyringListRootKeyMetaResponse

	require.Eventually(t, func() bool {
		msgpackrpc.CallWithCodec(codec, "Keyring.List", listReq, &listResp)
		return len(listResp.Keys) == 1
	}, testutil.Timeout(5*time.Second), time.Second, "expected keyring to be initialized")

	// Send a few key rotations to add keys

	rotateReq := &structs.KeyringRotateRootKeyRequest{
		Region:    "global",
		AuthToken: rootToken.SecretID,
	}
	var rotateResp structs.KeyringRotateRootKeyResponse
	for range 4 {
		err := msgpackrpc.CallWithCodec(codec, "Keyring.Rotate", rotateReq, &rotateResp)
		require.NoError(t, err)
	}

	shutdown()

	srv2, rootToken, shutdown2 := TestACLServer(t, func(c *Config) {
		c.NodeID = nodeID
		c.NodeName = "node1"
		c.NumSchedulers = 0
		c.DevMode = false
		c.DataDir = tmpDir
	})
	defer shutdown2()
	testutil.WaitForLeader(t, srv2.RPC)
	codec = rpcClient(t, srv2)
	listReq.AuthToken = rootToken.SecretID

	// Verify we've restored all the keys from the old keystore

	require.Eventually(t, func() bool {
		msgpackrpc.CallWithCodec(codec, "Keyring.List", listReq, &listResp)
		return len(listResp.Keys) == 5 // 4 new + the bootstrap key
	}, testutil.Timeout(5*time.Second), time.Second, "expected keyring to be restored")

	for _, keyMeta := range listResp.Keys {

		getReq := &structs.KeyringGetRootKeyRequest{
			KeyID:  keyMeta.KeyID,
			Region: "global",
		}
		var getResp structs.KeyringGetRootKeyResponse
		err := msgpackrpc.CallWithCodec(codec, "Keyring.Get", getReq, &getResp)
		require.NoError(t, err)

		gotKey := getResp.Key
		require.Len(t, gotKey.Key, 32)
	}
}

// TestEncrypter_KeyringReplication exercises key replication between servers
func TestEncrypter_KeyringReplication(t *testing.T) {

	ci.Parallel(t)

	srv1, cleanupSRV1 := TestServer(t, func(c *Config) {
		c.BootstrapExpect = 3
		c.NumSchedulers = 0
	})
	defer cleanupSRV1()

	// add two more servers after we've bootstrapped

	srv2, cleanupSRV2 := TestServer(t, func(c *Config) {
		c.BootstrapExpect = 3
		c.NumSchedulers = 0
	})
	defer cleanupSRV2()
	srv3, cleanupSRV3 := TestServer(t, func(c *Config) {
		c.BootstrapExpect = 3
		c.NumSchedulers = 0
	})
	defer cleanupSRV3()

	TestJoin(t, srv1, srv2)
	TestJoin(t, srv1, srv3)

	testutil.WaitForLeader(t, srv1.RPC)
	testutil.WaitForLeader(t, srv2.RPC)
	testutil.WaitForLeader(t, srv3.RPC)

	servers := []*Server{srv1, srv2, srv3}
	var leader *Server

	for _, srv := range servers {
		if ok, _ := srv.getLeader(); ok {
			leader = srv
		}
	}
	require.NotNil(t, leader, "expected there to be a leader")
	codec := rpcClient(t, leader)
	t.Logf("leader is %s", leader.config.NodeName)

	// Verify we have a bootstrap key

	listReq := &structs.KeyringListRootKeyMetaRequest{
		Region: "global",
	}
	var listResp structs.KeyringListRootKeyMetaResponse

	require.Eventually(t, func() bool {
		msgpackrpc.CallWithCodec(codec, "Keyring.List", listReq, &listResp)
		return len(listResp.Keys) == 1
	}, testutil.Timeout(5*time.Second), time.Second, "expected keyring to be initialized")

	keyID1 := listResp.Keys[0].KeyID

	keyPath := filepath.Join(leader.GetConfig().DataDir, "keystore",
		keyID1+nomadKeystoreExtension)
	_, err := os.Stat(keyPath)
	require.NoError(t, err, "expected key to be found in leader keystore")

	// Helper function for checking that a specific key has been
	// replicated to followers

	checkReplicationFn := func(keyID string) func() bool {
		return func() bool {
			for _, srv := range servers {
				keyPath := filepath.Join(srv.GetConfig().DataDir, "keystore",
					keyID+nomadKeystoreExtension)
				if _, err := os.Stat(keyPath); err != nil {
					return false
				}
			}
			return true
		}
	}

	// Assert that the bootstrap key has been replicated to followers
	require.Eventually(t, checkReplicationFn(keyID1),
		testutil.Timeout(5*time.Second), time.Second,
		"expected keys to be replicated to followers after bootstrap")

	// Assert that key rotations are replicated to followers

	rotateReq := &structs.KeyringRotateRootKeyRequest{
		Region: "global",
	}
	var rotateResp structs.KeyringRotateRootKeyResponse
	err = msgpackrpc.CallWithCodec(codec, "Keyring.Rotate", rotateReq, &rotateResp)
	require.NoError(t, err)
	keyID2 := rotateResp.Key.KeyID

	getReq := &structs.KeyringGetRootKeyRequest{
		KeyID:  keyID2,
		Region: "global",
	}
	var getResp structs.KeyringGetRootKeyResponse
	err = msgpackrpc.CallWithCodec(codec, "Keyring.Get", getReq, &getResp)
	require.NoError(t, err)
	require.NotNil(t, getResp.Key, "expected key to be found on leader")

	keyPath = filepath.Join(leader.GetConfig().DataDir, "keystore",
		keyID2+nomadKeystoreExtension)
	_, err = os.Stat(keyPath)
	require.NoError(t, err, "expected key to be found in leader keystore")

	require.Eventually(t, checkReplicationFn(keyID2),
		testutil.Timeout(5*time.Second), time.Second,
		"expected keys to be replicated to followers after rotation")

	// Scenario: simulate a key rotation that doesn't get replicated
	// before a leader election by stopping replication, rotating the
	// key, and triggering a leader election.

	for _, srv := range servers {
		srv.keyringReplicator.stop()
	}

	err = msgpackrpc.CallWithCodec(codec, "Keyring.Rotate", rotateReq, &rotateResp)
	require.NoError(t, err)
	keyID3 := rotateResp.Key.KeyID

	err = leader.leadershipTransfer()
	require.NoError(t, err)

	testutil.WaitForLeader(t, leader.RPC)

	for _, srv := range servers {
		if ok, _ := srv.getLeader(); ok {
			t.Logf("new leader is %s", srv.config.NodeName)
		}

		ctx := t.Context()
		t.Logf("replicating on %s", srv.config.NodeName)
		go srv.keyringReplicator.run(ctx)
	}

	require.Eventually(t, checkReplicationFn(keyID3),
		testutil.Timeout(5*time.Second), time.Second,
		"expected keys to be replicated to followers after election")

	// Scenario: new members join the cluster

	srv4, cleanupSRV4 := TestServer(t, func(c *Config) {
		c.BootstrapExpect = 0
		c.NumSchedulers = 0
	})
	defer cleanupSRV4()
	srv5, cleanupSRV5 := TestServer(t, func(c *Config) {
		c.BootstrapExpect = 0
		c.NumSchedulers = 0
	})
	defer cleanupSRV5()

	TestJoin(t, srv4, srv5)
	TestJoin(t, srv5, srv1)
	servers = []*Server{srv1, srv2, srv3, srv4, srv5}

	testutil.WaitForLeader(t, srv4.RPC)
	testutil.WaitForLeader(t, srv5.RPC)

	require.Eventually(t, checkReplicationFn(keyID3),
		testutil.Timeout(5*time.Second), time.Second,
		"expected new servers to get replicated keys")

	// Scenario: reload a snapshot

	t.Logf("taking snapshot of node5")

	snapshot, err := srv5.fsm.Snapshot()
	must.NoError(t, err)

	defer snapshot.Release()

	// Persist so we can read it back
	buf := bytes.NewBuffer(nil)
	sink := &MockSink{buf, false}
	must.NoError(t, snapshot.Persist(sink))

	must.NoError(t, srv5.fsm.Restore(sink))

	// rotate the key

	err = msgpackrpc.CallWithCodec(codec, "Keyring.Rotate", rotateReq, &rotateResp)
	require.NoError(t, err)
	keyID4 := rotateResp.Key.KeyID

	require.Eventually(t, checkReplicationFn(keyID4),
		testutil.Timeout(5*time.Second), time.Second,
		"expected new servers to get replicated keys after snapshot restore")

}

// TestEncrypter_KeyringReplication_ACL checks that followers still fetch new
// keys when ACLs are enabled: replication uses no token.
func TestEncrypter_KeyringReplication_ACL(t *testing.T) {
	ci.Parallel(t)

	cfg := func(c *Config) {
		c.ACLEnabled = true
		c.BootstrapExpect = 2
		c.NumSchedulers = 0
	}
	srv1, cleanupSRV1 := TestServer(t, cfg)
	defer cleanupSRV1()
	srv2, cleanupSRV2 := TestServer(t, cfg)
	defer cleanupSRV2()

	TestJoin(t, srv1, srv2)
	testutil.WaitForLeader(t, srv1.RPC)
	testutil.WaitForLeader(t, srv2.RPC)

	leader, follower := srv1, srv2
	if ok, _ := srv2.getLeader(); ok {
		leader, follower = srv2, srv1
	}
	codec := rpcClient(t, leader)

	var bootstrapResp structs.ACLTokenUpsertResponse
	must.NoError(t, msgpackrpc.CallWithCodec(codec, "ACL.Bootstrap",
		&structs.ACLTokenBootstrapRequest{Region: "global"}, &bootstrapResp))
	must.Len(t, 1, bootstrapResp.Tokens)

	rotateReq := &structs.KeyringRotateRootKeyRequest{
		Region:    "global",
		AuthToken: bootstrapResp.Tokens[0].SecretID,
	}
	var rotateResp structs.KeyringRotateRootKeyResponse
	require.Eventually(t, func() bool {
		return msgpackrpc.CallWithCodec(codec, "Keyring.Rotate", rotateReq, &rotateResp) == nil
	}, testutil.Timeout(5*time.Second), 100*time.Millisecond, "expected key rotation to succeed")

	keyPath := filepath.Join(follower.GetConfig().DataDir, "keystore",
		rotateResp.Key.KeyID+nomadKeystoreExtension)
	require.Eventually(t, func() bool {
		_, err := os.Stat(keyPath)
		return err == nil
	}, testutil.Timeout(5*time.Second), 100*time.Millisecond,
		"expected the rotated key to be replicated to the follower")
}

func TestEncrypter_EncryptDecrypt(t *testing.T) {
	ci.Parallel(t)
	srv, shutdown := TestServer(t, func(c *Config) {
		c.NumSchedulers = 0 // Prevent automatic dequeue
	})
	defer shutdown()
	testutil.WaitForLeader(t, srv.RPC)

	e := srv.encrypter

	cleartext := []byte("the quick brown fox jumps over the lazy dog")
	ciphertext, keyID, err := e.Encrypt(cleartext)
	require.NoError(t, err)

	got, err := e.Decrypt(ciphertext, keyID)
	require.NoError(t, err)
	require.Equal(t, cleartext, got)
}

func TestEncrypter_SignVerify(t *testing.T) {

	ci.Parallel(t)
	srv, shutdown := TestServer(t, func(c *Config) {
		c.NumSchedulers = 0 // Prevent automatic dequeue
	})
	defer shutdown()
	testutil.WaitForLeader(t, srv.RPC)

	alloc := mock.Alloc()
	claim := alloc.ToWorkloadIdentityClaims(nil, structs.TaskIdentityOwner("web"), nil, "")
	e := srv.encrypter

	var out string
	testutil.WaitForResult(func() (bool, error) {
		var err error
		out, _, err = e.SignClaims(claim)
		return err == nil, err
	}, func(err error) {
		require.NoError(t, err)
	})

	got, err := e.VerifyClaim(out)
	require.NoError(t, err)
	require.NotNil(t, got)
	require.Equal(t, alloc.ID, got.AllocationID)
	require.Equal(t, alloc.JobID, got.JobID)
	require.Equal(t, "web", got.TaskName)
}

// TestEncrypter_VerifyClaim_TamperedAllocID signs a token for one alloc, then
// rewrites its payload to name another alloc while keeping the signature. The
// original verifies, and the rewritten token fails verification.
func TestEncrypter_VerifyClaim_TamperedAllocID(t *testing.T) {
	ci.Parallel(t)
	srv, shutdown := TestServer(t, func(c *Config) {
		c.NumSchedulers = 0
	})
	defer shutdown()
	testutil.WaitForLeader(t, srv.RPC)

	alloc := mock.Alloc()
	var token string
	testutil.WaitForResult(func() (bool, error) {
		var err error
		token, _, err = srv.encrypter.SignClaims(alloc.ToWorkloadIdentityClaims(nil, structs.TaskIdentityOwner("web"), nil, ""))
		return err == nil, err
	}, func(err error) {
		must.NoError(t, err)
	})
	_, err := srv.encrypter.VerifyClaim(token)
	must.NoError(t, err)

	parts := strings.Split(token, ".")
	must.Len(t, 3, parts)
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	must.NoError(t, err)
	payload := map[string]any{}
	must.NoError(t, json.Unmarshal(raw, &payload))
	payload["nomad_allocation_id"] = uuid.Generate()
	raw, err = json.Marshal(payload)
	must.NoError(t, err)
	tampered := parts[0] + "." + base64.RawURLEncoding.EncodeToString(raw) + "." + parts[2]

	_, err = srv.encrypter.VerifyClaim(tampered)
	must.Error(t, err)
}

// TestEncrypter_SignClaims_KeyArrivesDuringRetry removes the active key from
// the keyring and adds it back 200ms later, while SignClaims is retrying.
// SignClaims must return a valid token signed with that key in under 2s.
func TestEncrypter_SignClaims_KeyArrivesDuringRetry(t *testing.T) {
	ci.Parallel(t)
	srv, shutdown := TestServer(t, func(c *Config) {
		c.NumSchedulers = 0 // Prevent automatic dequeue
	})
	defer shutdown()
	testutil.WaitForLeader(t, srv.RPC)

	e := srv.encrypter
	var active *keyset
	testutil.WaitForResult(func() (bool, error) {
		var err error
		active, err = e.activeKeySet()
		return err == nil, err
	}, func(err error) {
		t.Fatalf("keyring was not initialized: %v", err)
	})

	// Leave the key's metadata in Raft but remove its material, as when the
	// key has not reached this server yet.
	keyID := active.rootKey.Meta.KeyID
	must.NoError(t, e.RemoveKey(keyID))

	added := make(chan error, 1)
	go func() {
		time.Sleep(200 * time.Millisecond)
		added <- e.AddKey(active.rootKey)
	}()

	start := time.Now()
	token, gotKeyID, err := e.SignClaims(mock.Alloc().ToWorkloadIdentityClaims(nil, structs.TaskIdentityOwner("web"), nil, ""))
	elapsed := time.Since(start)
	must.NoError(t, <-added)

	must.NoError(t, err)
	must.NotEq(t, "", token)
	must.Eq(t, keyID, gotKeyID)
	must.Less(t, 2*time.Second, elapsed)

	_, err = e.VerifyClaim(token)
	must.NoError(t, err)
}

// TestEncrypter_RemoveKey_DeletesKeystoreFile adds a key to the keyring and
// removes it again. The key must be gone from memory and its keystore file
// deleted, so a restart cannot load it back.
func TestEncrypter_RemoveKey_DeletesKeystoreFile(t *testing.T) {
	ci.Parallel(t)

	tmpDir := t.TempDir()
	encrypter, err := NewEncrypter(&Server{shutdownCtx: context.Background()}, tmpDir)
	must.NoError(t, err)

	key, err := structs.NewRootKey(structs.EncryptionAlgorithmAES256GCM)
	must.NoError(t, err)
	must.NoError(t, encrypter.AddKey(key))

	path := filepath.Join(tmpDir, key.Meta.KeyID+nomadKeystoreExtension)
	must.FileExists(t, path)

	must.NoError(t, encrypter.RemoveKey(key.Meta.KeyID))
	_, err = encrypter.GetKey(key.Meta.KeyID)
	must.Error(t, err)
	must.FileNotExists(t, path)
}
