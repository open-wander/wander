// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package nomad

import (
	"testing"

	msgpackrpc "github.com/hashicorp/net-rpc-msgpackrpc"
	"github.com/open-wander/wander/acl"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/testutil"
	"github.com/shoenig/test/must"
)

// The capabilities of a token are read from its policies when each call
// arrives. Changing the policy changes the answer of the next call, in both
// directions, and the volume record is not touched by the change.
func TestHostVolumeEndpoint_ACLFollowsPolicy(t *testing.T) {
	ci.Parallel(t)

	s, _, cleanup := TestACLServer(t, nil)
	defer cleanup()
	codec := rpcClient(t, s)
	testutil.WaitForLeader(t, s.RPC)

	ns := structs.DefaultNamespace
	must.NoError(t, s.State().UpsertDynamicHostVolumes(100,
		[]*structs.DynamicHostVolume{testHostVolume(ns, "vol-1", "node-1", "default")}))

	secret := mock.CreatePolicyAndToken(t, s.State(), 1000, "follows",
		mock.NamespacePolicy(ns, "", []string{acl.NamespaceCapabilityHostVolumeRead})).SecretID

	list := func() error {
		qo := structs.QueryOptions{Region: "global", Namespace: ns, AuthToken: secret}
		var resp structs.HostVolumeListResponse
		return msgpackrpc.CallWithCodec(codec, "HostVolume.List", &structs.HostVolumeListRequest{QueryOptions: qo}, &resp)
	}
	setPolicy := func(index uint64, rules string) {
		p := &structs.ACLPolicy{Name: "follows", Rules: rules}
		p.SetHash()
		must.NoError(t, s.State().UpsertACLPolicies(structs.MsgTypeTestSetup, index, []*structs.ACLPolicy{p}))
	}

	must.NoError(t, list())

	setPolicy(2000, mock.NamespacePolicy(ns, "", []string{acl.NamespaceCapabilityHostVolumeDelete}))
	must.EqError(t, list(), structs.ErrPermissionDenied.Error())

	setPolicy(2002, mock.NamespacePolicy(ns, acl.PolicyDeny, []string{acl.NamespaceCapabilityHostVolumeRead}))
	must.EqError(t, list(), structs.ErrPermissionDenied.Error())

	// create implies read, so it brings the listing back.
	setPolicy(2004, mock.NamespacePolicy(ns, "", []string{acl.NamespaceCapabilityHostVolumeCreate}))
	must.NoError(t, list())

	rec, err := s.State().DynamicHostVolumeByID(nil, ns, "vol-1")
	must.NoError(t, err)
	must.NotNil(t, rec)
	must.Eq(t, uint64(100), rec.ModifyIndex)
}
