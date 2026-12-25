// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package nomad

import (
	"testing"

	msgpackrpc "github.com/hashicorp/net-rpc-msgpackrpc"
	"github.com/open-wander/wander/acl"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/helper/uuid"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/testutil"
	"github.com/shoenig/test/must"
)

type serviceReadCase struct {
	name string
	// token presented with the request
	token string
	// namespace whose services are requested
	namespace string
	denied    bool
}

// upsertServiceNamespaces stores one registration of the service "web" in each
// of the dev and prod namespaces.
func upsertServiceNamespaces(t *testing.T, srv *Server) {
	t.Helper()
	store := srv.fsm.State()

	var namespaces []*structs.Namespace
	var services []*structs.ServiceRegistration
	for _, name := range []string{"dev", "prod"} {
		ns := mock.Namespace()
		ns.Name = name
		namespaces = append(namespaces, ns)

		reg := mock.ServiceRegistrations()[0]
		reg.ID = uuid.Generate()
		reg.Namespace = name
		reg.ServiceName = "web"
		services = append(services, reg)
	}
	must.NoError(t, store.UpsertNamespaces(1000, namespaces))
	must.NoError(t, store.UpsertServiceRegistrations(structs.MsgTypeTestSetup, 1001, services))
}

// runServiceReadCases checks each case against both service read endpoints.
func runServiceReadCases(t *testing.T, srv *Server, cases []serviceReadCase) {
	t.Helper()
	codec := rpcClient(t, srv)

	for _, tc := range cases {
		options := structs.QueryOptions{
			Region:    srv.Region(),
			Namespace: tc.namespace,
			AuthToken: tc.token,
		}

		t.Run("list/"+tc.name, func(t *testing.T) {
			var resp structs.ServiceRegistrationListResponse
			err := msgpackrpc.CallWithCodec(codec, structs.ServiceRegistrationListRPCMethod,
				&structs.ServiceRegistrationListRequest{QueryOptions: options}, &resp)
			if tc.denied {
				must.EqError(t, err, structs.ErrPermissionDenied.Error())
				return
			}
			must.NoError(t, err)
			must.Len(t, 1, resp.Services)
			must.Eq(t, tc.namespace, resp.Services[0].Namespace)
			must.Len(t, 1, resp.Services[0].Services)
		})

		t.Run("get/"+tc.name, func(t *testing.T) {
			var resp structs.ServiceRegistrationByNameResponse
			err := msgpackrpc.CallWithCodec(codec, structs.ServiceRegistrationGetServiceRPCMethod,
				&structs.ServiceRegistrationByNameRequest{ServiceName: "web", QueryOptions: options}, &resp)
			if tc.denied {
				must.EqError(t, err, structs.ErrPermissionDenied.Error())
				return
			}
			must.NoError(t, err)
			must.Len(t, 1, resp.Services)
			must.Eq(t, tc.namespace, resp.Services[0].Namespace)
		})
	}
}

// A workload identity reads the services of its own namespace without a policy;
// any other namespace needs a policy attached to its job.
func TestServiceRegistrationEndpoint_NamespaceReadACL(t *testing.T) {
	ci.Parallel(t)

	srv, root, shutdown := TestACLServer(t, nil)
	defer shutdown()
	testutil.WaitForLeader(t, srv.RPC)
	upsertServiceNamespaces(t, srv)
	store := srv.fsm.State()

	index := uint64(1100)

	// workload stores a running allocation in dev and returns its identity. A
	// non-empty rules string is attached to the allocation's job as a policy.
	workload := func(rules string) string {
		alloc := mock.Alloc()
		alloc.Job.ID = uuid.Generate()
		alloc.JobID = alloc.Job.ID
		alloc.Namespace = "dev"
		alloc.Job.Namespace = "dev"

		claims := alloc.ToWorkloadIdentityClaims(alloc.Job, structs.TaskIdentityOwner("web"), nil, "")
		token, _, err := srv.encrypter.SignClaims(claims)
		must.NoError(t, err)
		alloc.SignedIdentities = map[string]string{"web": token}

		index++
		must.NoError(t, store.UpsertAllocs(structs.MsgTypeTestSetup, index, []*structs.Allocation{alloc}))

		if rules != "" {
			policy := mock.ACLPolicy()
			policy.Name = uuid.Generate()
			policy.Rules = rules
			policy.JobACL = &structs.JobACL{Namespace: "dev", JobID: alloc.JobID}
			policy.SetHash()
			index++
			must.NoError(t, store.UpsertACLPolicies(structs.MsgTypeTestSetup, index, []*structs.ACLPolicy{policy}))
		}
		return token
	}

	rule := func(ns, capability string) string {
		return mock.NamespacePolicy(ns, "", []string{capability})
	}

	aclToken := func(name, rules string) string {
		index += 2
		return mock.CreatePolicyAndToken(t, store, index, name, rules).SecretID
	}

	node := mock.Node()
	must.NoError(t, store.UpsertNode(structs.MsgTypeTestSetup, 1002, node))

	noPolicy := workload("")
	readProd := workload(rule("prod", acl.NamespaceCapabilityReadJob))
	listProd := workload(rule("prod", acl.NamespaceCapabilityListJobs))
	readElsewhere := workload(rule("qa", acl.NamespaceCapabilityReadJob))

	runServiceReadCases(t, srv, []serviceReadCase{
		{name: "workload own namespace without policy", token: noPolicy, namespace: "dev"},
		{name: "workload own namespace with policy for another", token: readProd, namespace: "dev"},
		{name: "workload other namespace without policy", token: noPolicy, namespace: "prod", denied: true},
		{name: "workload other namespace granted by job policy", token: readProd, namespace: "prod"},
		{name: "workload policy grants another capability", token: listProd, namespace: "prod", denied: true},
		{name: "workload policy grants another namespace", token: readElsewhere, namespace: "prod", denied: true},
		{name: "ACL token with read-job", token: aclToken("reader", rule("prod", acl.NamespaceCapabilityReadJob)), namespace: "prod"},
		{name: "ACL token without read-job", token: aclToken("lister", rule("prod", acl.NamespaceCapabilityListJobs)), namespace: "prod", denied: true},
		{name: "management token", token: root.SecretID, namespace: "prod"},
		{name: "client node", token: node.SecretID, namespace: "prod"},
		{name: "anonymous", namespace: "prod", denied: true},
	})
}

func TestServiceRegistrationEndpoint_NamespaceReadACLDisabled(t *testing.T) {
	ci.Parallel(t)

	srv, shutdown := TestServer(t, nil)
	defer shutdown()
	testutil.WaitForLeader(t, srv.RPC)
	upsertServiceNamespaces(t, srv)

	runServiceReadCases(t, srv, []serviceReadCase{
		{name: "no token", namespace: "prod"},
	})
}

// No registration can be in a namespace named "*", so looking one service up
// across all namespaces answers a workload identity with an empty list rather
// than refusing it.
func TestServiceRegistrationEndpoint_GetServiceWildcard(t *testing.T) {
	ci.Parallel(t)

	srv, _, shutdown := TestACLServer(t, nil)
	defer shutdown()
	testutil.WaitForLeader(t, srv.RPC)
	upsertServiceNamespaces(t, srv)

	alloc := mock.Alloc()
	alloc.Namespace, alloc.Job.Namespace = "dev", "dev"
	claims := alloc.ToWorkloadIdentityClaims(alloc.Job, structs.TaskIdentityOwner("web"), nil, "")
	token, _, err := srv.encrypter.SignClaims(claims)
	must.NoError(t, err)
	alloc.SignedIdentities = map[string]string{"web": token}
	must.NoError(t, srv.fsm.State().UpsertAllocs(structs.MsgTypeTestSetup, 1100, []*structs.Allocation{alloc}))

	var resp structs.ServiceRegistrationByNameResponse
	must.NoError(t, msgpackrpc.CallWithCodec(rpcClient(t, srv), structs.ServiceRegistrationGetServiceRPCMethod,
		&structs.ServiceRegistrationByNameRequest{
			ServiceName: "web",
			QueryOptions: structs.QueryOptions{
				Region:    srv.Region(),
				Namespace: structs.AllNamespacesWildcard,
				AuthToken: token,
			},
		}, &resp))
	must.Len(t, 0, resp.Services)
}
