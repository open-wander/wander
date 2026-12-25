// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package nomad

import (
	"testing"
	"time"

	msgpackrpc "github.com/hashicorp/net-rpc-msgpackrpc"
	"github.com/open-wander/wander/acl"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/helper/uuid"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/testutil"
	"github.com/shoenig/test/must"
)

// Policies are looked up by ID alone, so the caller's rights have to be checked
// against the namespace of the policy that was found.
func TestScalingEndpoint_GetPolicy_NamespaceACL(t *testing.T) {
	ci.Parallel(t)

	srv, root, shutdown := TestACLServer(t, nil)
	defer shutdown()
	testutil.WaitForLeader(t, srv.RPC)
	codec := rpcClient(t, srv)
	store := srv.fsm.State()

	dev, prod := mock.Namespace(), mock.Namespace()
	dev.Name, prod.Name = "dev", "prod"
	must.NoError(t, store.UpsertNamespaces(1000, []*structs.Namespace{dev, prod}))

	policy := mock.ScalingPolicy()
	policy.Target[structs.ScalingTargetNamespace] = "prod"
	must.NoError(t, store.UpsertScalingPolicies(1001, []*structs.ScalingPolicy{policy}))

	// A later write moves the table index past the hidden policy's own index.
	other := mock.ScalingPolicy()
	must.NoError(t, store.UpsertScalingPolicies(1002, []*structs.ScalingPolicy{other}))

	readPolicy := []string{acl.NamespaceCapabilityReadScalingPolicy}
	listAndRead := []string{acl.NamespaceCapabilityListJobs, acl.NamespaceCapabilityReadJob}
	listOnly := []string{acl.NamespaceCapabilityListJobs}

	index := uint64(1100)
	token := func(name, devRules, prodRules string) string {
		index += 2
		return mock.CreatePolicyAndToken(t, store, index, name, devRules+prodRules).SecretID
	}
	devPolicy := func(caps []string) string {
		return mock.NamespacePolicy("dev", "", append([]string(nil), caps...))
	}
	prodPolicy := func(caps []string) string {
		return mock.NamespacePolicy("prod", "", append([]string(nil), caps...))
	}

	cases := []struct {
		name  string
		token string
		// namespace named by the request, dev if empty
		namespace string
		visible   bool
	}{
		{name: "read-scaling-policy on request namespace only", token: token("a", devPolicy(readPolicy), "")},
		{name: "job rights on request namespace only", token: token("b", devPolicy(listAndRead), "")},
		{name: "partial job rights on policy namespace", token: token("c", devPolicy(readPolicy), prodPolicy(listOnly))},
		{name: "wildcard request with rights on another namespace", token: token("w", devPolicy(readPolicy), ""), namespace: "*"},
		{name: "wildcard request with rights on policy namespace", token: token("x", "", prodPolicy(readPolicy)), namespace: "*", visible: true},
		{name: "read-scaling-policy on both", token: token("d", devPolicy(readPolicy), prodPolicy(readPolicy)), visible: true},
		{name: "job rights on policy namespace", token: token("e", devPolicy(readPolicy), prodPolicy(listAndRead)), visible: true},
		{name: "management token", token: root.SecretID, visible: true},
	}

	get := func(t *testing.T, id, ns, secret string) structs.SingleScalingPolicyResponse {
		req := &structs.ScalingPolicySpecificRequest{
			ID:           id,
			QueryOptions: structs.QueryOptions{Region: "global", Namespace: ns, AuthToken: secret},
		}
		var resp structs.SingleScalingPolicyResponse
		must.NoError(t, msgpackrpc.CallWithCodec(codec, "Scaling.GetPolicy", req, &resp))
		return resp
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ns := tc.namespace
			if ns == "" {
				ns = "dev"
			}
			resp := get(t, policy.ID, ns, tc.token)
			if tc.visible {
				must.NotNil(t, resp.Policy)
				must.Eq(t, policy.ID, resp.Policy.ID)
				return
			}
			must.Nil(t, resp.Policy)

			// A hidden policy must answer like an ID that does not exist.
			missing := get(t, uuid.Generate(), ns, tc.token)
			must.Eq(t, missing.Index, resp.Index)
		})
	}
}

// A blocking query for a hidden policy must be woken, and answered, like one for
// an ID that does not exist, or the difference would confirm the ID.
func TestScalingEndpoint_GetPolicy_HiddenBlocksLikeMissing(t *testing.T) {
	ci.Parallel(t)

	srv, _, shutdown := TestACLServer(t, nil)
	defer shutdown()
	testutil.WaitForLeader(t, srv.RPC)
	store := srv.fsm.State()

	dev, prod := mock.Namespace(), mock.Namespace()
	dev.Name, prod.Name = "dev", "prod"
	must.NoError(t, store.UpsertNamespaces(1000, []*structs.Namespace{dev, prod}))

	hidden := mock.ScalingPolicy()
	hidden.Target[structs.ScalingTargetNamespace] = "prod"
	must.NoError(t, store.UpsertScalingPolicies(1001, []*structs.ScalingPolicy{hidden}))

	secret := mock.CreatePolicyAndToken(t, store, 1002, "dev-only",
		mock.NamespacePolicy("dev", "", []string{acl.NamespaceCapabilityReadScalingPolicy})).SecretID

	type result struct {
		resp structs.SingleScalingPolicyResponse
		err  error
	}
	block := func(id string) <-chan result {
		codec := rpcClient(t, srv)
		ch := make(chan result, 1)
		go func() {
			req := &structs.ScalingPolicySpecificRequest{
				ID: id,
				QueryOptions: structs.QueryOptions{
					Region:        "global",
					Namespace:     "dev",
					AuthToken:     secret,
					MinQueryIndex: 1001,
					MaxQueryTime:  5 * time.Second,
				},
			}
			var r result
			r.err = msgpackrpc.CallWithCodec(codec, "Scaling.GetPolicy", req, &r.resp)
			ch <- r
		}()
		return ch
	}

	hiddenCh, missingCh := block(hidden.ID), block(uuid.Generate())
	time.Sleep(300 * time.Millisecond)

	// An unrelated policy, written after both queries have started to block.
	must.NoError(t, store.UpsertScalingPolicies(1100, []*structs.ScalingPolicy{mock.ScalingPolicy()}))

	timeout := time.After(3 * time.Second)
	for _, ch := range []<-chan result{hiddenCh, missingCh} {
		select {
		case r := <-ch:
			must.NoError(t, r.err)
			must.Nil(t, r.resp.Policy)
			must.Eq(t, 1100, r.resp.Index)
		case <-timeout:
			t.Fatal("blocking query was not woken by a write to the policy table")
		}
	}
}

// Jobs with the same ID in two namespaces can hold one policy between them.
// Rights on either job's namespace are enough to read it, as they were before
// the policy's namespace was checked.
func TestScalingEndpoint_GetPolicy_SharedByTwoJobs(t *testing.T) {
	ci.Parallel(t)

	srv, _, shutdown := TestACLServer(t, nil)
	defer shutdown()
	testutil.WaitForLeader(t, srv.RPC)
	codec := rpcClient(t, srv)
	store := srv.fsm.State()

	dev, prod, other := mock.Namespace(), mock.Namespace(), mock.Namespace()
	dev.Name, prod.Name, other.Name = "dev", "prod", "other"
	must.NoError(t, store.UpsertNamespaces(1000, []*structs.Namespace{dev, prod, other}))

	policy := mock.ScalingPolicy()
	index := uint64(1001)
	for _, ns := range []string{"dev", "prod"} {
		job := mock.Job()
		job.ID = policy.Target[structs.ScalingTargetJob]
		job.Namespace = ns
		job.TaskGroups[0].Scaling = policy.Copy()
		must.NoError(t, store.UpsertJob(structs.MsgTypeTestSetup, index, nil, job))
		index++
	}
	must.NoError(t, store.UpsertScalingPolicies(index, []*structs.ScalingPolicy{policy}))

	readPolicy := []string{acl.NamespaceCapabilityReadScalingPolicy}
	cases := []struct {
		namespace string
		visible   bool
	}{
		{namespace: "dev", visible: true},
		{namespace: "prod", visible: true},
		{namespace: "other"},
	}
	for _, tc := range cases {
		t.Run(tc.namespace, func(t *testing.T) {
			index += 2
			token := mock.CreatePolicyAndToken(t, store, index, "only-"+tc.namespace,
				mock.NamespacePolicy(tc.namespace, "", readPolicy))
			req := &structs.ScalingPolicySpecificRequest{
				ID: policy.ID,
				QueryOptions: structs.QueryOptions{
					Region: "global", Namespace: tc.namespace, AuthToken: token.SecretID},
			}
			var resp structs.SingleScalingPolicyResponse
			must.NoError(t, msgpackrpc.CallWithCodec(codec, "Scaling.GetPolicy", req, &resp))
			must.Eq(t, tc.visible, resp.Policy != nil)
		})
	}
}
