// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package nomad

import (
	"fmt"
	"slices"
	"testing"

	msgpackrpc "github.com/hashicorp/net-rpc-msgpackrpc"
	"github.com/shoenig/test/must"

	"github.com/open-wander/wander/acl"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/testutil"
)

func TestSearch_WildcardNamespace_ACL(t *testing.T) {
	ci.Parallel(t)

	s, root, cleanup := TestACLServer(t, func(c *Config) { c.NumSchedulers = 0 })
	defer cleanup()
	codec := rpcClient(t, s)
	testutil.WaitForLeader(t, s.RPC)
	store := s.fsm.State()

	namespaces := []string{"dev", "prod", "stage"}
	contexts := []structs.Context{
		structs.Jobs, structs.Allocs, structs.Evals, structs.Deployments, structs.Volumes,
	}
	ids := map[structs.Context]map[string]string{}
	for _, c := range contexts {
		ids[c] = map[string]string{}
	}

	for i, ns := range namespaces {
		index := uint64(1000 + 10*i)
		must.NoError(t, store.UpsertNamespaces(index, []*structs.Namespace{{Name: ns}}))

		id := func(kind int) string {
			return fmt.Sprintf("aaaaaaaa-%04d-%04d-0000-000000000000", kind, i)
		}

		job := mock.Job()
		job.Namespace, job.ID = ns, id(1)
		must.NoError(t, store.UpsertJob(structs.MsgTypeTestSetup, index+1, nil, job))
		ids[structs.Jobs][ns] = job.ID

		alloc := mock.Alloc()
		alloc.Namespace, alloc.ID, alloc.Job, alloc.JobID = ns, id(2), job, job.ID
		must.NoError(t, store.UpsertAllocs(structs.MsgTypeTestSetup, index+2, []*structs.Allocation{alloc}))
		ids[structs.Allocs][ns] = alloc.ID

		eval := mock.Eval()
		eval.Namespace, eval.ID = ns, id(3)
		must.NoError(t, store.UpsertEvals(structs.MsgTypeTestSetup, index+3, []*structs.Evaluation{eval}))
		ids[structs.Evals][ns] = eval.ID

		deployment := mock.Deployment()
		deployment.Namespace, deployment.ID = ns, id(4)
		must.NoError(t, store.UpsertDeployment(index+4, deployment))
		ids[structs.Deployments][ns] = deployment.ID

		volume := &structs.CSIVolume{ID: id(5), Namespace: ns, PluginID: "glade"}
		must.NoError(t, store.UpsertCSIVolume(index+5, []*structs.CSIVolume{volume}))
		ids[structs.Volumes][ns] = volume.ID
	}

	readJob := []string{acl.NamespaceCapabilityReadJob}
	devToken := mock.CreatePolicyAndToken(t, store, 2000, "dev",
		mock.NamespacePolicy("dev", "", readJob))
	twoToken := mock.CreatePolicyAndToken(t, store, 2002, "two",
		mock.NamespacePolicy("dev", "", readJob)+mock.NamespacePolicy("prod", "", readJob))
	mixedToken := mock.CreatePolicyAndToken(t, store, 2004, "mixed",
		mock.NamespacePolicy("dev", "", []string{acl.NamespaceCapabilityCSIListVolume})+
			mock.NamespacePolicy("prod", "", readJob))

	every := func(ns ...string) map[structs.Context][]string {
		m := map[structs.Context][]string{}
		for _, c := range contexts {
			m[c] = ns
		}
		return m
	}
	mixed := every("prod")
	mixed[structs.Volumes] = []string{"dev", "prod"}

	cases := []struct {
		name   string
		token  string
		expect map[structs.Context][]string
	}{
		{"one namespace", devToken.SecretID, every("dev")},
		{"two namespaces", twoToken.SecretID, every("dev", "prod")},
		{"different capabilities", mixedToken.SecretID, mixed},
		{"management", root.SecretID, every(namespaces...)},
	}

	expected := func(c structs.Context, nss []string) []string {
		out := []string{}
		for _, ns := range nss {
			out = append(out, ids[c][ns])
		}
		return out
	}
	sorted := func(in []string) []string {
		out := append([]string{}, in...)
		slices.Sort(out)
		return out
	}

	for _, tc := range cases {
		for _, searched := range append(slices.Clone(contexts), structs.All) {
			t.Run(fmt.Sprintf("prefix %s %s", tc.name, searched), func(t *testing.T) {
				req := &structs.SearchRequest{
					Prefix: "aaaaaaaa", Context: searched,
					Region: "global", Namespace: structs.AllNamespacesWildcard,
					AuthToken: tc.token,
				}
				var resp structs.SearchResponse
				must.NoError(t, msgpackrpc.CallWithCodec(codec, "Search.PrefixSearch", req, &resp))
				for _, c := range contexts {
					if searched != structs.All && searched != c {
						continue
					}
					must.Eq(t, expected(c, tc.expect[c]), sorted(resp.Matches[c]), must.Sprint(c))
				}
			})
		}

		// these contexts are prefix searched inside fuzzy search
		t.Run("fuzzy "+tc.name, func(t *testing.T) {
			req := &structs.FuzzySearchRequest{
				Text: "aaaaaaaa", Prefix: "aaaaaaaa", Context: structs.All,
				Region: "global", Namespace: structs.AllNamespacesWildcard,
				AuthToken: tc.token,
			}
			var resp structs.FuzzySearchResponse
			must.NoError(t, msgpackrpc.CallWithCodec(codec, "Search.FuzzySearch", req, &resp))
			for _, c := range []structs.Context{structs.Evals, structs.Deployments, structs.Volumes} {
				got := []string{}
				for _, m := range resp.Matches[c] {
					got = append(got, m.ID)
				}
				must.Eq(t, expected(c, tc.expect[c]), sorted(got), must.Sprint(c))
			}
		})
	}
}

// Matches the token cannot see must not use up the result limit.
func TestSearch_WildcardNamespace_LimitAfterFilter(t *testing.T) {
	ci.Parallel(t)

	s, _, cleanup := TestACLServer(t, func(c *Config) { c.NumSchedulers = 0 })
	defer cleanup()
	codec := rpcClient(t, s)
	testutil.WaitForLeader(t, s.RPC)
	store := s.fsm.State()

	must.NoError(t, store.UpsertNamespaces(999, []*structs.Namespace{{Name: "aaa"}, {Name: "zzz"}}))
	upsert := func(index uint64, ns, id string) {
		job := mock.Job()
		job.Namespace, job.ID = ns, id
		must.NoError(t, store.UpsertJob(structs.MsgTypeTestSetup, index, nil, job))
	}
	for i := range truncateLimit + 5 {
		upsert(uint64(1000+i), "aaa", fmt.Sprintf("job-%02d", i))
	}
	upsert(2000, "zzz", "job-mine")

	token := mock.CreatePolicyAndToken(t, store, 2001, "zzz",
		mock.NamespacePolicy("zzz", "", []string{acl.NamespaceCapabilityReadJob}))

	req := &structs.SearchRequest{
		Prefix: "job-", Context: structs.Jobs,
		Region: "global", Namespace: structs.AllNamespacesWildcard,
		AuthToken: token.SecretID,
	}
	var resp structs.SearchResponse
	must.NoError(t, msgpackrpc.CallWithCodec(codec, "Search.PrefixSearch", req, &resp))
	must.Eq(t, []string{"job-mine"}, resp.Matches[structs.Jobs])
	must.False(t, resp.Truncations[structs.Jobs])
}

func TestSearch_VariablePaths_ACL(t *testing.T) {
	ci.Parallel(t)

	s, root, cleanup := TestACLServer(t, func(c *Config) { c.NumSchedulers = 0 })
	defer cleanup()
	codec := rpcClient(t, s)
	testutil.WaitForLeader(t, s.RPC)
	store := s.fsm.State()

	variables := []struct{ ns, path string }{
		{"dev", "app/one"},
		{"dev", "app/two"},
		{"dev", "nomad/jobs/secret"},
		{"team-a-dev", "other/dev"},
		{"team-a", "other/a"},
	}
	for i, v := range variables {
		ev := mock.VariableEncrypted()
		ev.Namespace, ev.Path = v.ns, v.path
		must.NoError(t, store.VarSet(uint64(1000+i), &structs.VarApplyStateRequest{
			Op: structs.VarOpSet, Var: ev,
		}).Error)
	}

	index := uint64(2000)
	token := func(name, ns string, paths map[string][]string) string {
		index += 2
		return mock.CreatePolicyAndToken(t, store, index, name,
			mock.NamespacePolicyWithVariables(ns, "", nil, paths)).SecretID
	}

	appRead := token("app-read", "dev", map[string][]string{"app/*": {"read"}})
	appDeny := token("app-deny", "dev", map[string][]string{"app/*": {"deny"}})
	oneList := token("one-list", "dev", map[string][]string{"app/one": {"list"}})
	otherNS := token("other-ns", "team-a-dev", map[string][]string{"*": {"read"}})
	globNS := token("glob-ns", "*-a", map[string][]string{"*": {"read"}})
	longerGlobNS := token("longer-glob-ns", "team-a-*", map[string][]string{"*": {"read"}})

	wildcardNS := structs.AllNamespacesWildcard
	cases := []struct {
		name    string
		token   string
		ns      string
		text    string
		context structs.Context
		expect  []string
		// fuzzy search stays within the queried namespace, while prefix search
		// returns listable paths from any namespace
		fuzzyNone bool
	}{
		{name: "path outside rule", token: appRead, ns: "dev", text: "nomad/jobs/"},
		{name: "path inside rule", token: appRead, ns: "dev", text: "app/",
			expect: []string{"app/one", "app/two"}},
		{name: "wildcard namespace", token: appRead, ns: wildcardNS, text: "app/",
			expect: []string{"app/one", "app/two"}},
		{name: "wildcard namespace outside rule", token: appRead, ns: wildcardNS, text: "other/"},
		{name: "deny only", token: appDeny, ns: "dev", text: "app/"},
		{name: "list on one path", token: oneList, ns: "dev", text: "app/",
			expect: []string{"app/one"}},
		// "other/a" is in the queried namespace and these tokens may not list it
		{name: "rule in longer namespace name, all", token: otherNS, ns: "team-a",
			text: "other/", context: structs.All,
			expect: []string{"other/dev"}, fuzzyNone: true},
		{name: "rule in longer namespace name, variables", token: otherNS, ns: "team-a",
			text: "other/", expect: []string{"other/dev"}, fuzzyNone: true},
		{name: "rule in longer glob namespace name", token: longerGlobNS, ns: "team-a",
			text: "other/", expect: []string{"other/dev"}, fuzzyNone: true},
		{name: "glob namespace rule", token: globNS, ns: "team-a", text: "other/",
			expect: []string{"other/a"}},
		{name: "management", token: root.SecretID, ns: "dev", text: "app/",
			expect: []string{"app/one", "app/two"}},
	}

	for _, tc := range cases {
		searched := tc.context
		if searched == "" {
			searched = structs.Variables
		}

		t.Run("prefix "+tc.name, func(t *testing.T) {
			req := &structs.SearchRequest{
				Prefix: tc.text, Context: searched,
				Region: "global", Namespace: tc.ns, AuthToken: tc.token,
			}
			var resp structs.SearchResponse
			must.NoError(t, msgpackrpc.CallWithCodec(codec, "Search.PrefixSearch", req, &resp))
			got := slices.Sorted(slices.Values(resp.Matches[structs.Variables]))
			must.Eq(t, tc.expect, got, must.Sprint(got))
		})

		t.Run("fuzzy "+tc.name, func(t *testing.T) {
			req := &structs.FuzzySearchRequest{
				Text: tc.text, Context: searched,
				Region: "global", Namespace: tc.ns, AuthToken: tc.token,
			}
			var resp structs.FuzzySearchResponse
			must.NoError(t, msgpackrpc.CallWithCodec(codec, "Search.FuzzySearch", req, &resp))
			expect := tc.expect
			if tc.fuzzyNone {
				expect = nil
			}
			var got []string
			for _, m := range resp.Matches[structs.Variables] {
				got = append(got, m.ID)
			}
			slices.Sort(got)
			must.Eq(t, expect, got, must.Sprint(got))
		})
	}
}

// A workload identity keeps the automatic access to its own job's variables
// that listing them gives it.
func TestSearch_VariablePaths_WorkloadIdentity(t *testing.T) {
	ci.Parallel(t)

	s, _, cleanup := TestACLServer(t, func(c *Config) { c.NumSchedulers = 0 })
	defer cleanup()
	codec := rpcClient(t, s)
	testutil.WaitForLeader(t, s.RPC)
	waitForKeyring(t, s)
	store := s.fsm.State()

	alloc := mock.Alloc()
	alloc.ClientStatus = structs.AllocClientStatusRunning
	claims := alloc.ToWorkloadIdentityClaims(alloc.Job, structs.TaskIdentityOwner("web"), nil, "")
	jwt, _, err := s.encrypter.SignClaims(claims)
	must.NoError(t, err)
	alloc.SignedIdentities = map[string]string{"web": jwt}
	must.NoError(t, store.UpsertAllocs(structs.MsgTypeTestSetup, 1000, []*structs.Allocation{alloc}))

	own := "nomad/jobs/" + alloc.JobID
	for i, path := range []string{own, "nomad/jobs/another", "shared/one"} {
		ev := mock.VariableEncrypted()
		ev.Namespace, ev.Path = alloc.Namespace, path
		must.NoError(t, store.VarSet(uint64(1100+i), &structs.VarApplyStateRequest{
			Op: structs.VarOpSet, Var: ev,
		}).Error)
	}

	policy := &structs.ACLPolicy{
		Name: "for-job",
		Rules: mock.NamespacePolicyWithVariables(alloc.Namespace, "", nil,
			map[string][]string{"shared/*": {"read"}}),
		JobACL: &structs.JobACL{Namespace: alloc.Namespace, JobID: alloc.JobID},
	}
	policy.SetHash()
	must.NoError(t, store.UpsertACLPolicies(structs.MsgTypeTestSetup, 1200, []*structs.ACLPolicy{policy}))

	req := &structs.SearchRequest{
		Prefix: "", Context: structs.Variables,
		Region: "global", Namespace: alloc.Namespace, AuthToken: jwt,
	}
	var resp structs.SearchResponse
	must.NoError(t, msgpackrpc.CallWithCodec(codec, "Search.PrefixSearch", req, &resp))
	got := slices.Sorted(slices.Values(resp.Matches[structs.Variables]))
	must.Eq(t, []string{own, "shared/one"}, got)
}

// waitForKeyring blocks until the leader can sign workload identities.
func waitForKeyring(t *testing.T, s *Server) {
	t.Helper()
	testutil.WaitForResult(func() (bool, error) {
		_, err := s.encrypter.activeKeySet()
		return err == nil, err
	}, func(err error) { t.Fatal(err) })
}
