// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package nomad

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	msgpackrpc "github.com/hashicorp/net-rpc-msgpackrpc"
	"github.com/open-wander/wander/acl"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/helper/uuid"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/state/paginator"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/testutil"
	"github.com/shoenig/test/must"
)

// listFunc runs one list endpoint with the given query options and returns the
// identifiers of the rows it answered with.
type listFunc func(q structs.QueryOptions) ([]string, error)

// filterProbe is one expression against a hidden field, in a form that is true
// for the stored secret and a form that is not.
type filterProbe struct {
	field   string
	match   string
	noMatch string
}

func hiddenFieldError(field string) string {
	return fmt.Sprintf("struct field %q is ignored and cannot be used", field)
}

// mustHideField proves the answer does not depend on the value compared with.
func mustHideField(t *testing.T, list listFunc, q structs.QueryOptions, p filterProbe) {
	t.Helper()

	q.Filter = p.match
	_, matchErr := list(q)
	must.Error(t, matchErr, must.Sprintf("filter %s", p.match))
	must.StrContains(t, matchErr.Error(), hiddenFieldError(p.field))
	must.StrContains(t, matchErr.Error(), "400,")
	must.StrContains(t, matchErr.Error(), "failed to read result page")

	q.Filter = p.noMatch
	_, noMatchErr := list(q)
	must.Error(t, noMatchErr, must.Sprintf("filter %s", p.noMatch))
	must.Eq(t, matchErr.Error(), noMatchErr.Error())
}

func mustList(t *testing.T, list listFunc, q structs.QueryOptions, filter string, want ...string) {
	t.Helper()
	q.Filter = filter
	got, err := list(q)
	must.NoError(t, err, must.Sprintf("filter %s", filter))
	slices.Sort(got)
	slices.Sort(want)
	must.Eq(t, want, got, must.Sprintf("filter %s", filter))
}

func listOpts(token, namespace string) structs.QueryOptions {
	return structs.QueryOptions{Region: "global", AuthToken: token, Namespace: namespace}
}

// rpcList adapts one list RPC to a listFunc.
func rpcList[Resp, Row any](t *testing.T, s *Server, method string,
	request func(structs.QueryOptions) any, rows func(*Resp) []Row, id func(Row) string) listFunc {

	codec := rpcClient(t, s)
	return func(q structs.QueryOptions) ([]string, error) {
		var resp Resp
		err := msgpackrpc.CallWithCodec(codec, method, request(q), &resp)
		ids := []string{}
		for _, row := range rows(&resp) {
			ids = append(ids, id(row))
		}
		return ids, err
	}
}

func nodeList(t *testing.T, s *Server) listFunc {
	return rpcList(t, s, "Node.List",
		func(q structs.QueryOptions) any { return &structs.NodeListRequest{QueryOptions: q} },
		func(r *structs.NodeListResponse) []*structs.NodeListStub { return r.Nodes },
		func(row *structs.NodeListStub) string { return row.ID })
}

func nodePoolNodeList(t *testing.T, s *Server, pool string) listFunc {
	return rpcList(t, s, "NodePool.ListNodes",
		func(q structs.QueryOptions) any { return &structs.NodePoolNodesRequest{Name: pool, QueryOptions: q} },
		func(r *structs.NodePoolNodesResponse) []*structs.NodeListStub { return r.Nodes },
		func(row *structs.NodeListStub) string { return row.ID })
}

func jobList(t *testing.T, s *Server) listFunc {
	return rpcList(t, s, "Job.List",
		func(q structs.QueryOptions) any { return &structs.JobListRequest{QueryOptions: q} },
		func(r *structs.JobListResponse) []*structs.JobListStub { return r.Jobs },
		func(row *structs.JobListStub) string { return row.ID })
}

func nodePoolJobList(t *testing.T, s *Server, pool string) listFunc {
	return rpcList(t, s, "NodePool.ListJobs",
		func(q structs.QueryOptions) any { return &structs.NodePoolJobsRequest{Name: pool, QueryOptions: q} },
		func(r *structs.NodePoolJobsResponse) []*structs.JobListStub { return r.Jobs },
		func(row *structs.JobListStub) string { return row.ID })
}

// jobListEndpoints returns both endpoints which list jobs.
func jobListEndpoints(t *testing.T, s *Server) map[string]listFunc {
	return map[string]listFunc{
		"Job.List":          jobList(t, s),
		"NodePool.ListJobs": nodePoolJobList(t, s, structs.NodePoolDefault),
	}
}

func allocList(t *testing.T, s *Server) listFunc {
	return rpcList(t, s, "Alloc.List",
		func(q structs.QueryOptions) any { return &structs.AllocListRequest{QueryOptions: q} },
		func(r *structs.AllocListResponse) []*structs.AllocListStub { return r.Allocations },
		func(row *structs.AllocListStub) string { return row.ID })
}

func csiList(t *testing.T, s *Server) listFunc {
	return rpcList(t, s, "CSIVolume.List",
		func(q structs.QueryOptions) any { return &structs.CSIVolumeListRequest{QueryOptions: q} },
		func(r *structs.CSIVolumeListResponse) []*structs.CSIVolListStub { return r.Volumes },
		func(row *structs.CSIVolListStub) string { return row.ID })
}

func variableList(t *testing.T, s *Server) listFunc {
	return rpcList(t, s, "Variables.List",
		func(q structs.QueryOptions) any { return &structs.VariablesListRequest{QueryOptions: q} },
		func(r *structs.VariablesListResponse) []*structs.VariableMetadata { return r.Data },
		func(row *structs.VariableMetadata) string { return row.Path })
}

func evalList(t *testing.T, s *Server) listFunc {
	return rpcList(t, s, "Eval.List",
		func(q structs.QueryOptions) any { return &structs.EvalListRequest{QueryOptions: q} },
		func(r *structs.EvalListResponse) []*structs.Evaluation { return r.Evaluations },
		func(row *structs.Evaluation) string { return row.ID })
}

func deploymentList(t *testing.T, s *Server) listFunc {
	return rpcList(t, s, "Deployment.List",
		func(q structs.QueryOptions) any { return &structs.DeploymentListRequest{QueryOptions: q} },
		func(r *structs.DeploymentListResponse) []*structs.Deployment { return r.Deployments },
		func(row *structs.Deployment) string { return row.ID })
}

// nodeIDs returns the two stored nodes, failing if the store dropped either.
func nodeIDs(t *testing.T, s *Server) []string {
	t.Helper()
	iter, err := s.State().Nodes(nil)
	must.NoError(t, err)
	var ids []string
	for raw := iter.Next(); raw != nil; raw = iter.Next() {
		ids = append(ids, raw.(*structs.Node).ID)
	}
	must.SliceLen(t, 2, ids)
	return ids
}

func TestNode_List_FilterHiddenFields(t *testing.T) {
	ci.Parallel(t)
	s, root, cleanup := TestACLServer(t, nil)
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)

	// The state store drops a node whose secret is not a UUID.
	const secretID = "5ec2e700-0000-0000-0000-000000000001"
	for i, secret := range []string{secretID, "07e20000-0000-0000-0000-000000000002"} {
		node := mock.Node()
		node.SecretID = secret
		must.NoError(t, s.State().UpsertNode(structs.MsgTypeTestSetup, uint64(1000+i), node))
	}

	mustList(t, nodeList(t, s), listOpts(root.SecretID, ""), `Status != "down" or Status == "down"`,
		nodeIDs(t, s)...)

	quoted := fmt.Sprintf("%q", secretID)
	probes := []filterProbe{
		{"SecretID", `SecretID == ` + quoted, `SecretID == "nope"`},
		{"SecretID", `not SecretID == ` + quoted, `not SecretID == "nope"`},
		{"SecretID", `SecretID matches "^5"`, `SecretID matches "^z"`},
		{"SecretID", `SecretID is empty`, `SecretID is not empty`},
		{"SecretID", `"/SecretID" == ` + quoted, `"/SecretID" == "nope"`},
	}
	endpoints := map[string]listFunc{
		"Node.List":          nodeList(t, s),
		"NodePool.ListNodes": nodePoolNodeList(t, s, structs.NodePoolDefault),
	}
	for name, list := range endpoints {
		for _, p := range probes {
			t.Run(name+" "+p.match, func(t *testing.T) {
				mustHideField(t, list, listOpts(root.SecretID, ""), p)
			})
		}
	}
}

func TestNode_List_FilterHostVolumes(t *testing.T) {
	ci.Parallel(t)
	s, root, cleanup := TestACLServer(t, nil)
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)

	fixture := newNodeReadFixture(t, s)
	restricted := mock.CreatePolicyAndToken(t, s.State(), 1000, "hv-ns-a",
		mock.NodePolicy(acl.PolicyRead)+"\n"+
			mock.NodePoolPolicy("*", acl.PolicyRead, nil)+"\n"+
			mock.NamespacePolicy("ns-a", "", []string{acl.NamespaceCapabilityHostVolumeRead})).SecretID

	// The token may read the volume of ns-a and not the one of ns-b.
	cases := []struct {
		name       string
		filter     string
		restricted bool
		management bool
	}{
		{"key present", `"dyn-a" in HostVolumes`, true, true},
		{"hidden key", `"dyn-b" in HostVolumes`, false, true},
		{"hidden key negated", `"dyn-b" not in HostVolumes`, true, false},

		{"hidden value", `any HostVolumes as k, v { v.Path matches "vol-b$" }`, false, true},
		{"readable value", `any HostVolumes as k, v { v.Path matches "vol-a$" }`, true, true},
	}
	endpoints := map[string]listFunc{
		"Node.List":          nodeList(t, s),
		"NodePool.ListNodes": nodePoolNodeList(t, s, structs.NodePoolDefault),
	}
	for name, list := range endpoints {
		for _, tc := range cases {
			t.Run(name+" "+tc.name, func(t *testing.T) {
				for token, visible := range map[string]bool{restricted: tc.restricted, root.SecretID: tc.management} {
					want := []string{}
					if visible {
						want = []string{fixture.node.ID}
					}
					mustList(t, list, listOpts(token, ""), tc.filter, want...)
				}
			})
		}
	}

	// Selecting into a volume the token cannot read fails just as selecting
	// into one that does not exist.
	for name, list := range endpoints {
		t.Run(name+" hidden pointer", func(t *testing.T) {
			q := listOpts(restricted, "")
			q.Filter = `"/HostVolumes/dyn-none/ID" == "vol-b"`
			_, absent := list(q)
			must.Error(t, absent)
			q.Filter = `"/HostVolumes/dyn-b/ID" == "vol-b"`
			_, hidden := list(q)
			must.Error(t, hidden)
			must.Eq(t, strings.ReplaceAll(absent.Error(), "dyn-none", "dyn-b"), hidden.Error())

			mustList(t, list, listOpts(restricted, ""), `"/HostVolumes/dyn-a/ID" == "vol-a"`, fixture.node.ID)
			mustList(t, list, listOpts(root.SecretID, ""), `"/HostVolumes/dyn-b/ID" == "vol-b"`, fixture.node.ID)
		})
	}
	checkNodeUnchanged(t, s, fixture)
}

func TestAllocEndpoint_List_FilterHiddenFields(t *testing.T) {
	ci.Parallel(t)
	s, root, cleanup := TestACLServer(t, nil)
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)

	var allocs []*structs.Allocation
	for _, secret := range []string{"s3cret", "other"} {
		a := mock.Alloc()
		a.SignedIdentities = map[string]string{"web": secret}
		a.SignedNamedIdentities = map[string]map[string]string{"web": {"vault": secret}}
		a.SignedServiceIdentities = map[string]map[string]string{"web": {"consul": secret}}
		a.Job.VaultToken = secret
		a.Job.ConsulToken = secret
		a.Job.TaskGroups[0].Volumes = mountFlagVolumes(secret)
		a.Job.TaskGroups[0].Tasks[0].Env = map[string]string{"KEY": secret}
		a.Job.TaskGroups[0].Services = []*structs.Service{{
			Name:    "svc",
			Address: secret,
			Tags:    []string{secret},
			Checks:  []*structs.ServiceCheck{{Path: secret}},
		}}
		allocs = append(allocs, a)
	}
	must.NoError(t, s.State().UpsertAllocs(structs.MsgTypeTestSetup, 1000, allocs))

	list := allocList(t, s)
	probes := []filterProbe{
		{"SignedIdentities", `SignedIdentities.web == "s3cret"`, `SignedIdentities.web == "nope"`},
		{"SignedIdentities", `not SignedIdentities.web matches "^s"`, `not SignedIdentities.web matches "^z"`},
		{"SignedIdentities", `SignedIdentities is empty`, `SignedIdentities is not empty`},
		{"SignedIdentities", `"/SignedIdentities/web" == "s3cret"`, `"/SignedIdentities/web" == "nope"`},
		{"SignedIdentities", `any SignedIdentities as k, v { v == "s3cret" }`, `any SignedIdentities as k, v { v == "nope" }`},
		{"SignedNamedIdentities", `SignedNamedIdentities.web.vault == "s3cret"`, `SignedNamedIdentities.web.vault == "nope"`},
		{"SignedServiceIdentities", `SignedServiceIdentities.web.consul == "s3cret"`, `SignedServiceIdentities.web.consul == "nope"`},
		{"VaultToken", `Job.VaultToken == "s3cret"`, `Job.VaultToken == "nope"`},
		{"ConsulToken", `Job.ConsulToken matches "^s"`, `Job.ConsulToken matches "^z"`},
	}
	for _, p := range probes {
		t.Run(p.match, func(t *testing.T) {
			mustHideField(t, list, listOpts(root.SecretID, structs.DefaultNamespace), p)
		})
	}

	// Listing allocations needs read-job, so their jobs stay fully filterable.
	reader := mock.CreatePolicyAndToken(t, s.State(), 1100, "reader",
		mock.NamespacePolicy("default", "", []string{acl.NamespaceCapabilityReadJob})).SecretID
	t.Run("reader filters on task env", func(t *testing.T) {
		mustList(t, list, listOpts(reader, structs.DefaultNamespace),
			`any Job.TaskGroups as g { any g.Tasks as t { t.Env.KEY == "s3cret" } }`, allocs[0].ID)
	})
	t.Run("readers filter on service fields", func(t *testing.T) {
		for _, body := range []string{
			`s.Address == "s3cret"`,
			`"s3cret" in s.Tags`,
			`any s.Checks as c { c.Path == "s3cret" }`,
		} {
			for _, token := range []string{reader, root.SecretID} {
				mustList(t, list, listOpts(token, structs.DefaultNamespace),
					`any Job.TaskGroups as g { any g.Services as s { `+body+` } }`, allocs[0].ID)
			}
		}
	})
	t.Run("readers filter on mount flags", func(t *testing.T) {
		for _, token := range []string{reader, root.SecretID} {
			mustList(t, list, listOpts(token, structs.DefaultNamespace),
				`any Job.TaskGroups as g { "s3cret" in g.Volumes.v.MountOptions.MountFlags }`, allocs[0].ID)
		}
	})
}

func mountFlagVolumes(flag string) map[string]*structs.VolumeRequest {
	return map[string]*structs.VolumeRequest{"v": {
		Name:         "v",
		Type:         structs.VolumeTypeCSI,
		Source:       "vol",
		MountOptions: &structs.CSIMountOptions{FSType: "ext4", MountFlags: []string{flag}},
	}}
}

// redactionJob returns a job carrying the given value in every field a
// list-only caller may not filter on.
func redactionJob(id, namespace, value string) *structs.Job {
	job := mock.Job()
	job.ID, job.Name, job.Namespace = id, id, namespace
	job.Meta = map[string]string{"team": "x"}
	job.Payload = []byte(value)
	job.DispatchIdempotencyToken = value
	job.NomadTokenID = value
	job.VaultToken = value
	job.ConsulToken = value
	job.UI = &structs.JobUIConfig{Links: []*structs.JobUILink{{Label: "docs", URL: value}}}

	kv := map[string]string{"KEY": value}
	cfg := map[string]any{"KEY": value}

	tg := job.TaskGroups[0]
	tg.Volumes = mountFlagVolumes(value)
	tg.Meta = kv
	tg.Scaling = &structs.ScalingPolicy{
		ID:     uuid.Generate(),
		Type:   structs.ScalingPolicyTypeHorizontal,
		Policy: cfg,
		Target: map[string]string{
			structs.ScalingTargetNamespace: namespace,
			structs.ScalingTargetJob:       id,
			structs.ScalingTargetGroup:     tg.Name,
		},
	}
	// addressed returns a service carrying the value in its tags, addresses and
	// check targets.
	addressed := func(name string, check structs.ServiceCheck) *structs.Service {
		check.Path, check.GRPCService, check.TLSServerName = value, value, value
		return &structs.Service{
			Name:            name,
			Address:         value,
			Tags:            []string{value},
			CanaryTags:      []string{value},
			TaggedAddresses: kv,
			Checks:          []*structs.ServiceCheck{&check},
		}
	}
	groupService := addressed("group-svc", structs.ServiceCheck{})
	groupService.Connect = &structs.ConsulConnect{
		SidecarService: &structs.ConsulSidecarService{
			Tags: []string{value},
			Meta: kv,
			Proxy: &structs.ConsulProxy{
				Expose: &structs.ConsulExposeConfig{
					Paths: []structs.ConsulExposePath{{Path: value}},
				},
				Config:    cfg,
				Upstreams: []structs.ConsulUpstream{{DestinationName: "db", Config: cfg}},
			},
		},
		SidecarTask: &structs.SidecarTask{Config: cfg, Env: kv, Meta: kv},
		Gateway: &structs.ConsulGateway{
			Proxy: &structs.ConsulGatewayProxy{
				Config: cfg,
				EnvoyGatewayBindAddresses: map[string]*structs.ConsulGatewayBindAddress{
					"KEY": {Address: value},
				},
			},
			Ingress: &structs.ConsulIngressConfigEntry{
				Listeners: []*structs.ConsulIngressListener{{
					Services: []*structs.ConsulIngressService{{Name: "web", Hosts: []string{value}}},
				}},
			},
			Terminating: &structs.ConsulTerminatingConfigEntry{
				Services: []*structs.ConsulLinkedService{{Name: "db", SNI: value}},
			},
		},
	}
	tg.Services = []*structs.Service{groupService}

	task := tg.Tasks[0]
	task.Config = cfg
	task.Env = kv
	task.Meta = kv
	task.Secrets = []*structs.Secret{{Name: "s", Env: kv}}
	task.Templates = []*structs.Template{{
		EmbeddedTmpl: value,
		ChangeScript: &structs.ChangeScript{Command: value, Args: []string{value}},
	}}
	task.Artifacts = []*structs.TaskArtifact{{
		GetterSource:  value,
		GetterOptions: kv,
		GetterHeaders: kv,
	}}
	taskService := addressed("task-svc", structs.ServiceCheck{
		Header:  map[string][]string{"Authorization": {value}},
		Body:    value,
		Command: value,
		Args:    []string{value},
	})
	taskService.Meta, taskService.CanaryMeta = kv, kv
	task.Services = []*structs.Service{taskService}
	return job
}

// valueProbe fills format with the stored secret and with a value nothing holds.
func valueProbe(field, format string) filterProbe {
	return filterProbe{field, fmt.Sprintf(format, "s3cret"), fmt.Sprintf(format, "nope")}
}

// addressingProbes are expressions over the service, gateway and link fields
// of redactionJob, each matching a job holding "s3cret" and none holding "other".
func addressingProbes() []filterProbe {
	var probes []filterProbe
	for _, services := range []string{
		`any TaskGroups as g { any g.Services as s { %s } }`,
		`any TaskGroups as g { any g.Tasks as t { any t.Services as s { %s } } }`,
	} {
		service := func(field, body string) filterProbe {
			return valueProbe(field, fmt.Sprintf(services, body))
		}
		probes = append(probes,
			service("Tags", `%q in s.Tags`),
			service("CanaryTags", `%q in s.CanaryTags`),
			service("TaggedAddresses", `s.TaggedAddresses.KEY == %q`),
			service("Address", `s.Address == %q`),
			service("Path", `any s.Checks as c { c.Path == %q }`),
			service("GRPCService", `any s.Checks as c { c.GRPCService == %q }`),
			service("TLSServerName", `any s.Checks as c { c.TLSServerName == %q }`),
		)
	}
	sidecar := `any TaskGroups as g { any g.Services as s { %s } }`
	return append(probes,
		valueProbe("Tags", fmt.Sprintf(sidecar, `%q in s.Connect.SidecarService.Tags`)),
		valueProbe("Path", fmt.Sprintf(sidecar, `any s.Connect.SidecarService.Proxy.Expose.Paths as p { p.Path == %q }`)),
		valueProbe("Address", fmt.Sprintf(sidecar,
			`s.Connect.Gateway.Proxy.EnvoyGatewayBindAddresses.KEY.Address == %q`)),
		valueProbe("Hosts", fmt.Sprintf(sidecar,
			`any s.Connect.Gateway.Ingress.Listeners as l { any l.Services as i { %q in i.Hosts } }`)),
		valueProbe("SNI", fmt.Sprintf(sidecar,
			`any s.Connect.Gateway.Terminating.Services as l { l.SNI == %q }`)),
		valueProbe("URL", `any UI.Links as l { l.URL == %q }`),
	)
}

// listOnlyProbes are expressions over the fields of redactionJob that need
// read-job, each true for the job holding "s3cret".
func listOnlyProbes() []filterProbe {
	groups := func(field, body string) filterProbe {
		expr := func(v string) string {
			return fmt.Sprintf(`any TaskGroups as g { %s }`, fmt.Sprintf(body, v))
		}
		return filterProbe{field, expr("s3cret"), expr("nope")}
	}
	tasks := func(field, body string) filterProbe {
		return groups(field, `any g.Tasks as t { `+body+` }`)
	}
	connect := func(field, path string) filterProbe {
		return groups(field, `any g.Services as s { s.Connect.`+path+` == %q }`)
	}
	return append(addressingProbes(), []filterProbe{
		valueProbe("Payload", `Payload matches %q`),
		valueProbe("Payload", `not Payload matches %q`),
		{"Payload", `Payload is empty`, `Payload is not empty`},
		valueProbe("DispatchIdempotencyToken", `DispatchIdempotencyToken == %q`),
		valueProbe("DispatchIdempotencyToken", `"/DispatchIdempotencyToken" == %q`),
		valueProbe("NomadTokenID", `NomadTokenID == %q`),
		groups("MountFlags", `%q in g.Volumes.v.MountOptions.MountFlags`),
		groups("Meta", `g.Meta.KEY == %q`),
		groups("Policy", `g.Scaling.Policy.KEY == %q`),
		tasks("Config", `t.Config.KEY == %q`),
		tasks("Env", `t.Env.KEY == %q`),
		tasks("Env", `not t.Env.KEY matches %q`),
		tasks("Env", `any t.Env as k, v { v == %q }`),
		{"Env", `any TaskGroups as g { any g.Tasks as t { t.Env is empty } }`,
			`any TaskGroups as g { any g.Tasks as t { t.Env is not empty } }`},
		valueProbe("Env", `"/TaskGroups/0/Tasks/0/Env/KEY" == %q`),
		tasks("Meta", `t.Meta.KEY == %q`),
		tasks("Secrets", `any t.Secrets as s { s.Env.KEY == %q }`),
		tasks("EmbeddedTmpl", `any t.Templates as tm { tm.EmbeddedTmpl == %q }`),
		tasks("Command", `any t.Templates as tm { tm.ChangeScript.Command == %q }`),
		tasks("Args", `any t.Templates as tm { %q in tm.ChangeScript.Args }`),
		tasks("GetterSource", `any t.Artifacts as a { a.GetterSource == %q }`),
		tasks("GetterOptions", `any t.Artifacts as a { a.GetterOptions.KEY == %q }`),
		tasks("GetterHeaders", `any t.Artifacts as a { a.GetterHeaders.KEY == %q }`),
		tasks("Meta", `any t.Services as s { s.Meta.KEY == %q }`),
		tasks("CanaryMeta", `any t.Services as s { s.CanaryMeta.KEY == %q }`),
		tasks("Header", `any t.Services as s { any s.Checks as c { %q in c.Header.Authorization } }`),
		tasks("Body", `any t.Services as s { any s.Checks as c { c.Body == %q } }`),
		tasks("Command", `any t.Services as s { any s.Checks as c { c.Command == %q } }`),
		tasks("Args", `any t.Services as s { any s.Checks as c { %q in c.Args } }`),
		connect("Meta", "SidecarService.Meta.KEY"),
		connect("Config", "SidecarService.Proxy.Config.KEY"),
		groups("Config", `any g.Services as s { any s.Connect.SidecarService.Proxy.Upstreams as u { u.Config.KEY == %q } }`),
		connect("Config", "SidecarTask.Config.KEY"),
		connect("Env", "SidecarTask.Env.KEY"),
		connect("Meta", "SidecarTask.Meta.KEY"),
		connect("Config", "Gateway.Proxy.Config.KEY"),
	}...)
}

// tokenProbes are hidden from every caller, whatever they may read.
var tokenProbes = []filterProbe{
	{"VaultToken", `VaultToken == "s3cret"`, `VaultToken == "nope"`},
	{"VaultToken", `"/VaultToken" matches "^s"`, `"/VaultToken" matches "^z"`},
	{"ConsulToken", `not ConsulToken == "s3cret"`, `not ConsulToken == "nope"`},
	{"ConsulToken", `ConsulToken is empty`, `ConsulToken is not empty`},
}

func upsertRedactionJobs(t *testing.T, s *Server, jobs ...*structs.Job) {
	t.Helper()
	for i, job := range jobs {
		must.NoError(t, s.State().UpsertJob(structs.MsgTypeTestSetup, uint64(1000+i), nil, job))
	}
}

func TestJobEndpoint_List_FilterHiddenFields(t *testing.T) {
	ci.Parallel(t)
	s, root, cleanup := TestACLServer(t, nil)
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)

	must.NoError(t, s.State().UpsertNamespaces(900, []*structs.Namespace{{Name: "listonly"}, {Name: "readable"}}))
	upsertRedactionJobs(t, s,
		redactionJob("job-a", "readable", "s3cret"),
		redactionJob("job-b", "readable", "other"),
		redactionJob("job-c", "listonly", "s3cret"),
		redactionJob("job-d", "listonly", "other"),
	)

	listCap := []string{acl.NamespaceCapabilityListJobs}
	readCap := []string{acl.NamespaceCapabilityListJobs, acl.NamespaceCapabilityReadJob}
	poolPolicy := mock.NodePoolPolicy("*", acl.PolicyRead, nil)
	lister := mock.CreatePolicyAndToken(t, s.State(), 1100, "lister",
		mock.NamespacePolicy("*", "", listCap)+poolPolicy).SecretID
	reader := mock.CreatePolicyAndToken(t, s.State(), 1102, "reader",
		mock.NamespacePolicy("*", acl.PolicyRead, nil)+poolPolicy).SecretID
	mixed := mock.CreatePolicyAndToken(t, s.State(), 1104, "mixed",
		mock.NamespacePolicy("listonly", "", slices.Clone(listCap))+"\n"+
			mock.NamespacePolicy("readable", "", readCap)+poolPolicy).SecretID

	endpoints := jobListEndpoints(t, s)
	for name, list := range endpoints {
		t.Run(name, func(t *testing.T) {
			for _, p := range tokenProbes {
				for _, token := range []string{lister, reader, root.SecretID} {
					mustHideField(t, list, listOpts(token, "readable"), p)
				}
			}

			for _, p := range listOnlyProbes() {
				t.Run(p.match, func(t *testing.T) {
					mustHideField(t, list, listOpts(lister, "listonly"), p)
					mustHideField(t, list, listOpts(lister, structs.AllNamespacesWildcard), p)
					mustHideField(t, list, listOpts(mixed, "listonly"), p)
					mustHideField(t, list, listOpts(mixed, structs.AllNamespacesWildcard), p)

					for _, token := range []string{reader, root.SecretID, mixed} {
						q := listOpts(token, "readable")
						q.Filter = p.match
						_, err := list(q)
						must.NoError(t, err, must.Sprintf("filter %s", p.match))
					}
				})
			}

			t.Run("readers keep matching", func(t *testing.T) {
				env := `any TaskGroups as g { any g.Tasks as t { t.Env.KEY == "s3cret" } }`
				mustList(t, list, listOpts(reader, structs.AllNamespacesWildcard), env, "job-a", "job-c")
				mustList(t, list, listOpts(root.SecretID, structs.AllNamespacesWildcard), env, "job-a", "job-c")
				mustList(t, list, listOpts(mixed, "readable"), env, "job-a")
				mustList(t, list, listOpts(reader, "readable"), `Payload matches "^s"`, "job-a")

				flags := `any TaskGroups as g { "s3cret" in g.Volumes.v.MountOptions.MountFlags }`
				mustList(t, list, listOpts(reader, structs.AllNamespacesWildcard), flags, "job-a", "job-c")
				mustList(t, list, listOpts(root.SecretID, structs.AllNamespacesWildcard), flags, "job-a", "job-c")
				mustList(t, list, listOpts(mixed, "readable"), flags, "job-a")

				for _, p := range addressingProbes() {
					for _, token := range []string{reader, root.SecretID} {
						mustList(t, list, listOpts(token, structs.AllNamespacesWildcard), p.match, "job-a", "job-c")
						mustList(t, list, listOpts(token, structs.AllNamespacesWildcard), p.noMatch, []string{}...)
					}
					mustList(t, list, listOpts(mixed, "readable"), p.match, "job-a")
				}
			})

			t.Run("view is chosen per row", func(t *testing.T) {
				mustList(t, list, listOpts(mixed, structs.AllNamespacesWildcard),
					`Namespace == "readable" and NomadTokenID == "s3cret"`, "job-a")
				mustHideField(t, list, listOpts(mixed, structs.AllNamespacesWildcard), filterProbe{
					"NomadTokenID",
					`Namespace == "listonly" and NomadTokenID == "s3cret"`,
					`Namespace == "listonly" and NomadTokenID == "nope"`,
				})
			})

			t.Run("list only filters that still work", func(t *testing.T) {
				q := listOpts(lister, "listonly")
				mustList(t, list, q, `Meta.team == "x"`, "job-c", "job-d")
				mustList(t, list, q, `Type == "service"`, "job-c", "job-d")
				mustList(t, list, q, `Status != "dead"`, "job-c", "job-d")
				mustList(t, list, q, `any TaskGroups as g { any g.Tasks as t { t.Driver == "exec" } }`, "job-c", "job-d")
			})
		})
	}
}

func TestJobEndpoint_List_FilterHiddenFields_ACLDisabled(t *testing.T) {
	ci.Parallel(t)
	s, cleanup := TestServer(t, nil)
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)

	upsertRedactionJobs(t, s,
		redactionJob("job-a", structs.DefaultNamespace, "s3cret"),
		redactionJob("job-b", structs.DefaultNamespace, "other"),
	)

	endpoints := jobListEndpoints(t, s)
	for name, list := range endpoints {
		t.Run(name, func(t *testing.T) {
			q := listOpts("", structs.DefaultNamespace)
			for _, p := range tokenProbes {
				mustHideField(t, list, q, p)
			}
			for _, p := range listOnlyProbes() {
				for _, filter := range []string{p.match, p.noMatch} {
					q.Filter = filter
					_, err := list(q)
					must.NoError(t, err, must.Sprintf("filter %s", filter))
				}
			}
			mustList(t, list, q, `NomadTokenID == "s3cret"`, "job-a")
			mustList(t, list, q, `any TaskGroups as g { "s3cret" in g.Volumes.v.MountOptions.MountFlags }`, "job-a")
			for _, p := range addressingProbes() {
				mustList(t, list, q, p.match, "job-a")
				mustList(t, list, q, p.noMatch, []string{}...)
			}
		})
	}
}

// TestJobEndpoint_List_FilterMultiregionMeta pins that region meta, which the
// list response returns, stays filterable without read-job.
func TestJobEndpoint_List_FilterMultiregionMeta(t *testing.T) {
	ci.Parallel(t)
	s, _, cleanup := TestACLServer(t, nil)
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)

	var jobs []*structs.Job
	for _, team := range []string{"a", "b"} {
		job := mock.Job()
		job.ID = "job-" + team
		job.Multiregion = &structs.Multiregion{
			Regions: []*structs.MultiregionRegion{{Name: "global", Meta: map[string]string{"team": team}}},
		}
		jobs = append(jobs, job)
	}
	upsertRedactionJobs(t, s, jobs...)

	lister := mock.CreatePolicyAndToken(t, s.State(), 1100, "lister",
		mock.NamespacePolicy("default", "", []string{acl.NamespaceCapabilityListJobs})+
			mock.NodePoolPolicy("*", acl.PolicyRead, nil)).SecretID

	endpoints := jobListEndpoints(t, s)
	for name, list := range endpoints {
		t.Run(name, func(t *testing.T) {
			q := listOpts(lister, structs.DefaultNamespace)
			mustList(t, list, q, `any Multiregion.Regions as r { r.Meta.team == "a" }`, "job-a")
			mustList(t, list, q, `any Multiregion.Regions as r { r.Meta.team == "nope" }`, []string{}...)
		})
	}
}

func redactionVolume(id, namespace, value string) *structs.CSIVolume {
	vol := mock.CSIVolume(mock.CSIPlugin())
	vol.ID, vol.Namespace, vol.PluginID = id, namespace, "plug"
	kv := map[string]string{"KEY": value}
	claim := map[string]*structs.CSIVolumeClaim{"c1": {AllocationID: value}}
	// The state store keeps the allocation IDs but not the allocations.
	alloc := map[string]*structs.Allocation{value: nil}
	vol.Secrets = structs.CSISecrets(kv)
	vol.MountOptions = &structs.CSIMountOptions{FSType: "ext4", MountFlags: []string{value}}
	vol.Parameters, vol.Context = kv, kv
	vol.ReadAllocs, vol.WriteAllocs = alloc, alloc
	vol.ReadClaims, vol.WriteClaims, vol.PastClaims = claim, claim, claim
	return vol
}

var csiSecretProbes = []filterProbe{
	{"Secrets", `Secrets.KEY == "s3cret"`, `Secrets.KEY == "nope"`},
	{"Secrets", `not Secrets.KEY matches "^s"`, `not Secrets.KEY matches "^z"`},
	{"Secrets", `Secrets is empty`, `Secrets is not empty`},
	{"Secrets", `"/Secrets/KEY" == "s3cret"`, `"/Secrets/KEY" == "nope"`},
	{"Secrets", `any Secrets as k, v { v == "s3cret" }`, `any Secrets as k, v { v == "nope" }`},
}

var csiListOnlyProbes = []filterProbe{
	{"Parameters", `Parameters.KEY == "s3cret"`, `Parameters.KEY == "nope"`},
	{"Context", `"/Context/KEY" == "s3cret"`, `"/Context/KEY" == "nope"`},
	{"ReadAllocs", `"s3cret" in ReadAllocs`, `"nope" in ReadAllocs`},
	{"WriteAllocs", `any WriteAllocs as id, _ { id == "s3cret" }`, `any WriteAllocs as id, _ { id == "nope" }`},
	{"ReadClaims", `ReadClaims.c1.AllocationID == "s3cret"`, `ReadClaims.c1.AllocationID == "nope"`},
	{"WriteClaims", `any WriteClaims as k, c { c.AllocationID == "s3cret" }`, `any WriteClaims as k, c { c.AllocationID == "nope" }`},
	{"PastClaims", `PastClaims is empty`, `PastClaims is not empty`},
}

func TestCSIVolumeEndpoint_List_FilterHiddenFields(t *testing.T) {
	ci.Parallel(t)
	s, root, cleanup := TestACLServer(t, nil)
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)

	must.NoError(t, s.State().UpsertNamespaces(900, []*structs.Namespace{{Name: "listonly"}, {Name: "readable"}}))
	must.NoError(t, s.State().UpsertCSIVolume(1000, []*structs.CSIVolume{
		redactionVolume("vol-a", "readable", "s3cret"),
		redactionVolume("vol-b", "readable", "other"),
		redactionVolume("vol-c", "listonly", "s3cret"),
		redactionVolume("vol-d", "listonly", "other"),
	}))

	token := func(index uint64, name, policy string) string {
		return mock.CreatePolicyAndToken(t, s.State(), index, name, policy).SecretID
	}
	capability := func(namespace string, caps ...string) string {
		return mock.NamespacePolicy(namespace, "", caps) + "\n"
	}
	lister := token(1100, "lister", capability("*", acl.NamespaceCapabilityCSIListVolume))
	mixed := token(1102, "mixed", capability("listonly", acl.NamespaceCapabilityCSIListVolume)+
		capability("readable", acl.NamespaceCapabilityCSIReadVolume))
	readers := map[string]string{
		"management": root.SecretID,
		"csi read":   token(1104, "csi-read", capability("*", acl.NamespaceCapabilityCSIReadVolume)),
		"csi mount":  token(1106, "csi-mount", capability("*", acl.NamespaceCapabilityCSIMountVolume)),
		"read job":   token(1108, "read-job", capability("*", acl.NamespaceCapabilityListJobs, acl.NamespaceCapabilityReadJob)),
	}

	list := csiList(t, s)
	for _, p := range csiSecretProbes {
		t.Run(p.match, func(t *testing.T) {
			mustHideField(t, list, listOpts(lister, "listonly"), p)
			for _, tok := range readers {
				mustHideField(t, list, listOpts(tok, "readable"), p)
			}
		})
	}

	for _, p := range csiListOnlyProbes {
		t.Run(p.match, func(t *testing.T) {
			mustHideField(t, list, listOpts(lister, "listonly"), p)
			mustHideField(t, list, listOpts(lister, structs.AllNamespacesWildcard), p)
			mustHideField(t, list, listOpts(mixed, structs.AllNamespacesWildcard), p)
			for name, tok := range readers {
				q := listOpts(tok, "readable")
				q.Filter = p.match
				_, err := list(q)
				must.NoError(t, err, must.Sprintf("%s: filter %s", name, p.match))
			}
		})
	}

	for name, tok := range readers {
		t.Run(name+" keeps matching", func(t *testing.T) {
			mustList(t, list, listOpts(tok, structs.AllNamespacesWildcard), `Parameters.KEY == "s3cret"`, "vol-a", "vol-c")
		})
	}
	t.Run("view is chosen per row", func(t *testing.T) {
		mustList(t, list, listOpts(mixed, structs.AllNamespacesWildcard),
			`Namespace == "readable" and Context.KEY == "s3cret"`, "vol-a")
	})
	t.Run("list only filters that still work", func(t *testing.T) {
		mustList(t, list, listOpts(lister, "listonly"), `PluginID == "plug" and MountOptions.FSType == "ext4"`, "vol-c", "vol-d")
	})
}

func TestCSIVolumeEndpoint_List_FilterHiddenFields_ACLDisabled(t *testing.T) {
	ci.Parallel(t)
	s, cleanup := TestServer(t, nil)
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)

	must.NoError(t, s.State().UpsertCSIVolume(1000, []*structs.CSIVolume{
		redactionVolume("vol-a", structs.DefaultNamespace, "s3cret"),
		redactionVolume("vol-b", structs.DefaultNamespace, "other"),
	}))

	list := csiList(t, s)
	q := listOpts("", structs.DefaultNamespace)
	for _, p := range csiSecretProbes {
		mustHideField(t, list, q, p)
	}
	mustList(t, list, q, `Parameters.KEY == "s3cret"`, "vol-a")
}

// mountFlagProbes are expressions on volume mount flags with the volumes each
// matches. vol-a and vol-b differ only in their flags, vol-c has none.
var mountFlagProbes = []struct {
	filter string
	want   []string
}{
	{`"s3cret" in MountOptions.MountFlags`, nil},
	{`"other" in MountOptions.MountFlags`, nil},
	{`"s3cret" not in MountOptions.MountFlags`, []string{"vol-a", "vol-b", "vol-c"}},
	{`any MountOptions.MountFlags as f { f matches "^s" }`, nil},
	{`MountOptions.MountFlags is not empty and "/MountOptions/MountFlags/0" == "s3cret"`, nil},
	{`MountOptions.MountFlags is not empty and "/MountOptions/MountFlags/0" == "[REDACTED]"`, []string{"vol-a", "vol-b"}},
	{`"[REDACTED]" in MountOptions.MountFlags`, []string{"vol-a", "vol-b"}},
	{`MountOptions.MountFlags is empty`, []string{"vol-c"}},
}

func upsertMountFlagVolumes(t *testing.T, s *Server) {
	t.Helper()
	plugin := mock.CSIPlugin()
	var vols []*structs.CSIVolume
	for id, flags := range map[string][]string{"vol-a": {"s3cret"}, "vol-b": {"other", "second"}, "vol-c": nil} {
		vol := mock.CSIVolume(plugin)
		vol.ID = id
		vol.MountOptions = &structs.CSIMountOptions{FSType: "ext4", MountFlags: flags}
		vols = append(vols, vol)
	}
	must.NoError(t, s.State().UpsertCSIVolume(1000, vols))
}

func mustHideMountFlags(t *testing.T, s *Server, tokens map[string]string) {
	t.Helper()
	list := csiList(t, s)
	for name, token := range tokens {
		for _, p := range mountFlagProbes {
			t.Run(name+" "+p.filter, func(t *testing.T) {
				// An empty page is answered as an empty, not a nil, slice.
				want := append([]string{}, p.want...)
				mustList(t, list, listOpts(token, structs.DefaultNamespace), p.filter, want...)
			})
		}
	}

	// The filter works on a copy.
	for id, flags := range map[string][]string{"vol-a": {"s3cret"}, "vol-b": {"other", "second"}} {
		vol, err := s.State().CSIVolumeByID(nil, structs.DefaultNamespace, id)
		must.NoError(t, err)
		must.Eq(t, flags, vol.MountOptions.MountFlags)
	}
}

func TestCSIVolumeEndpoint_List_FilterMountFlags(t *testing.T) {
	ci.Parallel(t)
	s, root, cleanup := TestACLServer(t, nil)
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)
	upsertMountFlagVolumes(t, s)

	token := func(index uint64, name, capability string) string {
		return mock.CreatePolicyAndToken(t, s.State(), index, name,
			mock.NamespacePolicy("default", "", []string{capability})).SecretID
	}
	mustHideMountFlags(t, s, map[string]string{
		"management": root.SecretID,
		"csi read":   token(1100, "csi-read", acl.NamespaceCapabilityCSIReadVolume),
		"csi mount":  token(1102, "csi-mount", acl.NamespaceCapabilityCSIMountVolume),
	})

	mustHideField(t, csiList(t, s),
		listOpts(token(1104, "lister", acl.NamespaceCapabilityCSIListVolume), structs.DefaultNamespace),
		filterProbe{"MountFlags", `"s3cret" in MountOptions.MountFlags`, `"nope" in MountOptions.MountFlags`})
}

func TestCSIVolumeEndpoint_List_FilterMountFlags_ACLDisabled(t *testing.T) {
	ci.Parallel(t)
	s, cleanup := TestServer(t, nil)
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)
	upsertMountFlagVolumes(t, s)

	mustHideMountFlags(t, s, map[string]string{"no acl": ""})
}

// TestList_FilterViewGuard pins which list endpoints let a filter select the
// fields hidden from list-only callers. No endpoint using the default view
// lists a type with such a field today, so the default is checked directly on a
// job.
func TestList_FilterViewGuard(t *testing.T) {
	ci.Parallel(t)

	want := map[string]bool{
		"ACL.ListTokens":                 false,
		"Alloc.List":                     true,
		"CSIVolume.List":                 true,
		"Deployment.List":                false,
		"Eval.List":                      true,
		"HostVolume.List":                false,
		"HostVolume.ListClaims":          false,
		"Job.List":                       true,
		"Node.List":                      true,
		"NodePool.List":                  false,
		"NodePool.ListJobs":              true,
		"NodePool.ListNodes":             true,
		"ServiceRegistration.GetService": false,
		"Variables.List":                 false,
		"Variables.listAllVariables":     false,
	}
	must.Eq(t, want, paginatorCallers(t))

	job := redactionJob("job-a", structs.DefaultNamespace, "s3cret")
	p, err := paginator.NewPaginator(&oneRow{row: job},
		paginator.StructsTokenizer{}, nil,
		structs.QueryOptions{Filter: `NomadTokenID == "s3cret"`},
		func(any) error { return nil })
	must.NoError(t, err)
	_, err = p.Page()
	must.ErrorContains(t, err, hiddenFieldError("NomadTokenID"))
}

type oneRow struct{ row any }

func (o *oneRow) Next() any {
	row := o.row
	o.row = nil
	return row
}

// paginatorCallers reports, for every method of this package which paginates,
// whether it passes the full read option.
func paginatorCallers(t *testing.T) map[string]bool {
	t.Helper()
	files, err := filepath.Glob("*.go")
	must.NoError(t, err)

	callers := map[string]bool{}
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, 0)
		must.NoError(t, err)
		for _, decl := range parsed.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok {
				continue
			}
			ast.Inspect(fn, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok || !isPaginatorCall(call, "NewPaginator") {
					return true
				}
				full := slices.ContainsFunc(call.Args, func(arg ast.Expr) bool {
					option, ok := arg.(*ast.CallExpr)
					return ok && isPaginatorCall(option, "WithFullRead")
				})
				name := fn.Name.Name
				if fn.Recv != nil {
					name = types.ExprString(fn.Recv.List[0].Type)[1:] + "." + name
				}
				callers[name] = full
				return true
			})
		}
	}
	return callers
}

func isPaginatorCall(call *ast.CallExpr, name string) bool {
	return types.ExprString(call.Fun) == "paginator."+name
}

func TestVariablesEndpoint_List_FilterHiddenFields(t *testing.T) {
	ci.Parallel(t)
	s, root, cleanup := TestACLServer(t, nil)
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)

	for i, value := range []string{"s3cret", "other"} {
		sv := mock.VariableEncrypted()
		sv.Namespace, sv.Path = structs.DefaultNamespace, "app/"+value
		sv.Data, sv.KeyID = []byte(value), value
		resp := s.State().VarSet(uint64(1000+i), &structs.VarApplyStateRequest{Op: structs.VarOpSet, Var: sv})
		must.NoError(t, resp.Error)
	}

	list := variableList(t, s)
	probes := []filterProbe{
		{"VariableData", `VariableData.KeyID == "s3cret"`, `VariableData.KeyID == "nope"`},
		{"VariableData", `not VariableData.Data matches "^s"`, `not VariableData.Data matches "^z"`},
		{"VariableData", `VariableData.Data is empty`, `VariableData.Data is not empty`},
		{"VariableData", `"/VariableData/KeyID" == "s3cret"`, `"/VariableData/KeyID" == "nope"`},
	}
	for _, namespace := range []string{structs.DefaultNamespace, structs.AllNamespacesWildcard} {
		q := listOpts(root.SecretID, namespace)
		for _, p := range probes {
			t.Run(namespace+" "+p.match, func(t *testing.T) {
				mustHideField(t, list, q, p)
			})
		}
		t.Run(namespace+" path", func(t *testing.T) {
			mustList(t, list, q, `VariableMetadata.Path == "app/s3cret"`, "app/s3cret")
		})
	}
}

func TestEvalEndpoint_List_FilterHiddenFields(t *testing.T) {
	ci.Parallel(t)
	s, root, cleanup := TestACLServer(t, nil)
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)

	var evals []*structs.Evaluation
	for _, secret := range []string{"s3cret", "other"} {
		eval := mock.Eval()
		eval.LeaderACL = secret
		evals = append(evals, eval)
	}
	must.NoError(t, s.State().UpsertEvals(structs.MsgTypeTestSetup, 1000, evals))

	codec := rpcClient(t, s)
	count := func(q structs.QueryOptions) ([]string, error) {
		var resp structs.EvalCountResponse
		err := msgpackrpc.CallWithCodec(codec, "Eval.Count", &structs.EvalCountRequest{QueryOptions: q}, &resp)
		return []string{fmt.Sprint(resp.Count)}, err
	}

	probes := []filterProbe{
		{"LeaderACL", `LeaderACL == "s3cret"`, `LeaderACL == "nope"`},
		{"LeaderACL", `not LeaderACL matches "^s"`, `not LeaderACL matches "^z"`},
		{"LeaderACL", `LeaderACL is empty`, `LeaderACL is not empty`},
		{"LeaderACL", `"/LeaderACL" == "s3cret"`, `"/LeaderACL" == "nope"`},
	}
	list := evalList(t, s)
	q := listOpts(root.SecretID, structs.DefaultNamespace)
	for _, p := range probes {
		t.Run("list "+p.match, func(t *testing.T) {
			mustHideField(t, list, q, p)
		})
		t.Run("count "+p.match, func(t *testing.T) {
			for _, filter := range []string{p.match, p.noMatch} {
				q.Filter = filter
				_, err := count(q)
				must.EqError(t, err, structs.NewErrRPCCodedf(400,
					"failed to evaluate filter expression: error finding value in datum: /LeaderACL at part 0: %s",
					hiddenFieldError("LeaderACL")).Error(), must.Sprintf("filter %s", filter))
			}
		})
	}

	// A filter which fails to evaluate for another reason still matches nothing.
	q.Filter = `NoSuchField == "x"`
	got, err := count(q)
	must.NoError(t, err)
	must.Eq(t, []string{"0"}, got)
}

// TestList_FilterResultsUnchanged pins expressions over fields that are not
// hidden.
func TestList_FilterResultsUnchanged(t *testing.T) {
	ci.Parallel(t)
	s, root, cleanup := TestACLServer(t, nil)
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)
	store := s.State()

	eval := mock.Eval()
	otherEval := mock.Eval()
	otherEval.Status, otherEval.Type = structs.EvalStatusComplete, structs.JobTypeBatch
	must.NoError(t, store.UpsertEvals(structs.MsgTypeTestSetup, 1000, []*structs.Evaluation{eval, otherEval}))

	deployment := mock.Deployment()
	otherDeployment := mock.Deployment()
	otherDeployment.Status = structs.DeploymentStatusFailed
	must.NoError(t, store.UpsertDeployment(1001, deployment))
	must.NoError(t, store.UpsertDeployment(1002, otherDeployment))

	job := mock.Job()
	job.Meta = map[string]string{"team": "x"}
	must.NoError(t, store.UpsertJob(structs.MsgTypeTestSetup, 1003, nil, job))

	node := mock.Node()
	node.Name = "worker-1"
	node.Attributes["kernel.name"] = "linux"
	node.Meta = map[string]string{"foo": "bar"}
	must.NoError(t, store.UpsertNode(structs.MsgTypeTestSetup, 1004, node))

	sv := mock.VariableEncrypted()
	sv.Namespace, sv.Path = structs.DefaultNamespace, "app/config"
	must.NoError(t, store.VarSet(1005, &structs.VarApplyStateRequest{Op: structs.VarOpSet, Var: sv}).Error)

	alloc := mock.Alloc()
	must.NoError(t, store.UpsertAllocs(structs.MsgTypeTestSetup, 1006, []*structs.Allocation{alloc}))

	cases := []struct {
		list   listFunc
		filter string
		want   string
	}{
		{evalList(t, s), fmt.Sprintf(`Status == "pending" and Type == "service" and JobID == %q`, eval.JobID), eval.ID},
		{deploymentList(t, s), `Status == "failed"`, otherDeployment.ID},
		{deploymentList(t, s), fmt.Sprintf(`JobID == %q`, deployment.JobID), deployment.ID},
		{jobList(t, s), `Meta.team == "x"`, job.ID},
		{jobList(t, s), `Meta.team == "x" and Type == "service"`, job.ID},
		{jobList(t, s), `Meta.team == "x" and Status != "dead"`, job.ID},
		{nodeList(t, s), `Attributes["kernel.name"] == "linux"`, node.ID},
		{nodeList(t, s), `Meta["foo"] == "bar"`, node.ID},
		{nodeList(t, s), `Name matches "^worker"`, node.ID},
		{variableList(t, s), `VariableMetadata.Path == "app/config"`, "app/config"},
		{allocList(t, s), fmt.Sprintf(`TaskGroup == "web" and ID == %q`, alloc.ID), alloc.ID},
		{allocList(t, s), `Job.Type == "service"`, alloc.ID},
	}
	for _, tc := range cases {
		t.Run(tc.filter, func(t *testing.T) {
			mustList(t, tc.list, listOpts(root.SecretID, structs.DefaultNamespace), tc.filter, tc.want)
		})
	}
}
