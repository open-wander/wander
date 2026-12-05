// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Workload Identity Upgrade Tests
//
// Project: Wander
//
// Restores a synthetic snapshot shaped the way Wander 0.1.x writes one, and
// checks that the keyring and the allocations' identity tokens survive it.
// -------------------------------------------------------------------------------

package nomad

import (
	"bytes"
	"crypto/ed25519"
	"io"
	"testing"

	"github.com/hashicorp/go-msgpack/codec"
	msgpackrpc "github.com/hashicorp/net-rpc-msgpackrpc"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/testutil"
	"github.com/shoenig/test/must"
)

// -------------------------------------------------------------------------
// HELPERS
// -------------------------------------------------------------------------

// asOldRecord encodes v and decodes it into a generic map, so a test can reshape
// a record into the fields an older version wrote before it is restored.
func asOldRecord(t *testing.T, v any) map[string]any {
	t.Helper()
	var raw []byte
	must.NoError(t, codec.NewEncoderBytes(&raw, structs.MsgpackHandle).Encode(v))
	record := map[string]any{}
	must.NoError(t, codec.NewDecoderBytes(raw, structs.MsgpackHandle).Decode(&record))
	return record
}

// writeSnapshotRecord appends one typed record to a snapshot stream in the
// FSM's format, a type byte followed by the msgpack value.
func writeSnapshotRecord(t *testing.T, buf *bytes.Buffer, snapType SnapshotType, record any) {
	t.Helper()
	buf.WriteByte(byte(snapType))
	must.NoError(t, codec.NewEncoder(buf, structs.MsgpackHandle).Encode(record))
}

// -------------------------------------------------------------------------
// RESTORE
// -------------------------------------------------------------------------

// TestServer_Restore_0_1_Snapshot restores a snapshot whose root key metadata
// has no public key or activation time and whose alloc names its signing key in
// the old SigningKeyID field. The key and its material survive, the alloc's old
// token still verifies and keeps its key in use, and the leader's backfill then
// publishes the key.
func TestServer_Restore_0_1_Snapshot(t *testing.T) {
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

	alloc := mock.Alloc()
	alloc.Job.TaskGroups[0].Tasks[0].Identity = &structs.WorkloadIdentity{Name: structs.WorkloadIdentityDefaultName}
	must.NoError(t, signAllocIdentities(srv.encrypter, alloc.Job, []*structs.Allocation{alloc}, ""))
	token := alloc.SignedIdentities["web"]
	must.NotEq(t, "", token)

	oldMeta := asOldRecord(t, active)
	delete(oldMeta, "PublicKey")
	delete(oldMeta, "ActivateTime")
	oldAlloc := asOldRecord(t, alloc)
	delete(oldAlloc, "SigningKeyIDs")
	oldAlloc["SigningKeyID"] = active.KeyID

	buf := bytes.NewBuffer(nil)
	must.NoError(t, codec.NewEncoder(buf, structs.MsgpackHandle).Encode(&snapshotHeader{}))
	writeSnapshotRecord(t, buf, RootKeyMetaSnapshot, oldMeta)
	writeSnapshotRecord(t, buf, AllocSnapshot, oldAlloc)
	must.NoError(t, srv.fsm.Restore(io.NopCloser(buf)))
	store = srv.fsm.State()

	restored, err := store.RootKeyMetaByID(nil, active.KeyID)
	must.NoError(t, err)
	must.NotNil(t, restored)
	must.True(t, restored.Active())
	must.SliceEmpty(t, restored.PublicKey)

	claims, err := srv.encrypter.VerifyClaim(token)
	must.NoError(t, err)
	must.Eq(t, alloc.ID, claims.AllocationID)

	restoredAlloc, err := store.AllocByID(nil, alloc.ID)
	must.NoError(t, err)
	must.Eq(t, []string{active.KeyID}, restoredAlloc.SigningKeyIDs)
	inUse, err := store.IsRootKeyMetaInUse(active.KeyID)
	must.NoError(t, err)
	must.True(t, inUse)

	must.NoError(t, srv.backfillRootKeyPublicKeys())
	key, err := srv.encrypter.GetKey(active.KeyID)
	must.NoError(t, err)
	published, err := srv.fsm.State().RootKeyMetaByID(nil, active.KeyID)
	must.NoError(t, err)
	must.Eq(t, ed25519.NewKeyFromSeed(key).Public().(ed25519.PublicKey), published.PublicKey)
}

// TestServer_Restore_0_1_Snapshot_ReadsVariable restores, on a server with ACLs,
// a snapshot shaped as 0.1.x writes it whose running alloc holds a default token
// signed the 1.6.5 way, with no aud and no exp. After restore that token still
// reads a variable under the alloc's job.
func TestServer_Restore_0_1_Snapshot_ReadsVariable(t *testing.T) {
	ci.Parallel(t)
	srv, root, shutdown := TestACLServer(t, func(c *Config) {
		c.NumSchedulers = 0
	})
	defer shutdown()
	testutil.WaitForLeader(t, srv.RPC)
	rpcCodec := rpcClient(t, srv)

	var active *structs.RootKeyMeta
	testutil.WaitForResult(func() (bool, error) {
		var err error
		active, err = srv.fsm.State().GetActiveRootKeyMeta(nil)
		return active != nil, err
	}, func(err error) {
		t.Fatalf("keyring was not initialized: %v", err)
	})

	alloc := mock.Alloc()
	alloc.ClientStatus = structs.AllocClientStatusRunning
	token, _, err := srv.encrypter.SignClaims(alloc.ToTaskIdentityClaims(alloc.Job, "web"))
	must.NoError(t, err)
	alloc.SignedIdentities = map[string]string{"web": token}

	oldMeta := asOldRecord(t, active)
	delete(oldMeta, "PublicKey")
	delete(oldMeta, "ActivateTime")
	oldAlloc := asOldRecord(t, alloc)
	delete(oldAlloc, "SigningKeyIDs")
	oldAlloc["SigningKeyID"] = active.KeyID

	buf := bytes.NewBuffer(nil)
	must.NoError(t, codec.NewEncoder(buf, structs.MsgpackHandle).Encode(&snapshotHeader{}))
	writeSnapshotRecord(t, buf, ACLTokenSnapshot, root)
	writeSnapshotRecord(t, buf, RootKeyMetaSnapshot, oldMeta)
	writeSnapshotRecord(t, buf, AllocSnapshot, oldAlloc)
	must.NoError(t, srv.fsm.Restore(io.NopCloser(buf)))

	path := "nomad/jobs/" + alloc.JobID
	apply := &structs.VariablesApplyRequest{
		Op: structs.VarOpSet,
		Var: &structs.VariableDecrypted{
			VariableMetadata: structs.VariableMetadata{Namespace: alloc.Namespace, Path: path},
			Items:            structs.VariableItems{"password": "synthetic"},
		},
		WriteRequest: structs.WriteRequest{Region: "global", Namespace: alloc.Namespace, AuthToken: root.SecretID},
	}
	must.NoError(t, msgpackrpc.CallWithCodec(rpcCodec, "Variables.Apply", apply, &structs.VariablesApplyResponse{}))

	read := &structs.VariablesReadRequest{
		Path:         path,
		QueryOptions: structs.QueryOptions{Region: "global", Namespace: alloc.Namespace, AuthToken: token},
	}
	var resp structs.VariablesReadResponse
	must.NoError(t, msgpackrpc.CallWithCodec(rpcCodec, "Variables.Read", read, &resp))
	must.NotNil(t, resp.Data)
	must.Eq(t, "synthetic", resp.Data.Items["password"])
}
