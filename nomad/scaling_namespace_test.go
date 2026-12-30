// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package nomad

import (
	"testing"

	msgpackrpc "github.com/hashicorp/net-rpc-msgpackrpc"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/testutil"
	"github.com/shoenig/test/must"
)

// namespaceJob is what the agent sends for a job file without a namespace that
// is submitted to namespace.
func namespaceJob(namespace string) *structs.Job {
	job, policy := mock.JobWithScalingPolicy()
	job.ID, job.Name, job.Namespace = "web", "web", namespace
	policy.ID = ""
	policy.TargetTaskGroup(job, job.TaskGroups[0])
	policy.Target[structs.ScalingTargetNamespace] = "default"
	return job
}

func scalingServer(t *testing.T, wanderVersion string) (*Server, func(string, *structs.Job)) {
	t.Helper()
	s, cleanup := TestServer(t, func(c *Config) {
		c.NumSchedulers = 0
		c.WanderVersion = wanderVersion
	})
	t.Cleanup(cleanup)
	testutil.WaitForLeader(t, s.RPC)
	_, _, err := s.raftApply(structs.NamespaceUpsertRequestType, &structs.NamespaceUpsertRequest{
		Namespaces: []*structs.Namespace{{Name: "prod"}, {Name: "qa"}}})
	must.NoError(t, err)

	codec := rpcClient(t, s)
	return s, func(namespace string, job *structs.Job) {
		t.Helper()
		var resp structs.JobRegisterResponse
		must.NoError(t, msgpackrpc.CallWithCodec(codec, "Job.Register", &structs.JobRegisterRequest{
			Job:          job,
			WriteRequest: structs.WriteRequest{Region: "global", Namespace: namespace},
		}, &resp))
	}
}

func listPolicies(t *testing.T, s *Server, namespace string) []*structs.ScalingPolicyListStub {
	t.Helper()
	var resp structs.ScalingPolicyListResponse
	must.NoError(t, msgpackrpc.CallWithCodec(rpcClient(t, s), "Scaling.ListPolicies",
		&structs.ScalingPolicyListRequest{
			QueryOptions: structs.QueryOptions{Region: "global", Namespace: namespace}}, &resp))
	return resp.Policies
}

func storedJob(t *testing.T, s *Server, namespace string) *structs.Job {
	t.Helper()
	job, err := s.State().JobByID(nil, namespace, "web")
	must.NoError(t, err)
	must.NotNil(t, job)
	return job
}

func TestJobRegister_ScalingPolicyNamespace(t *testing.T) {
	ci.Parallel(t)

	s, register := scalingServer(t, "0.3.1")
	corrected, err := s.State().ScalingPolicyNamespacesCorrected()
	must.NoError(t, err)
	must.False(t, corrected, must.Sprint("a cluster that needs no repair should not get the entry"))

	for _, namespace := range []string{"prod", "default", "qa"} {
		register(namespace, namespaceJob(namespace))
	}
	for _, namespace := range []string{"prod", "default", "qa"} {
		policies := listPolicies(t, s, namespace)
		must.Len(t, 1, policies)
		must.Eq(t, storedJob(t, s, namespace).TaskGroups[0].Scaling.ID, policies[0].ID)
	}

	// Submitting the same file again changes nothing.
	before := storedJob(t, s, "prod")
	register("prod", namespaceJob("prod"))
	register("prod", namespaceJob("prod"))
	must.Eq(t, before.Version, storedJob(t, s, "prod").Version)

	// Neither does a plan show a difference.
	var plan structs.JobPlanResponse
	must.NoError(t, msgpackrpc.CallWithCodec(rpcClient(t, s), "Job.Plan", &structs.JobPlanRequest{
		Job: namespaceJob("prod"), Diff: true,
		WriteRequest: structs.WriteRequest{Region: "global", Namespace: "prod"}}, &plan))
	must.Eq(t, structs.DiffTypeNone, plan.Diff.Type)

	// Removing the block, and purging a job, only touch the namespace concerned.
	bare := namespaceJob("prod")
	bare.TaskGroups[0].Scaling = nil
	register("prod", bare)
	must.Len(t, 0, listPolicies(t, s, "prod"))
	var dereg structs.JobDeregisterResponse
	must.NoError(t, msgpackrpc.CallWithCodec(rpcClient(t, s), "Job.Deregister", &structs.JobDeregisterRequest{
		JobID: "web", Purge: true,
		WriteRequest: structs.WriteRequest{Region: "global", Namespace: "default"}}, &dereg))
	must.Len(t, 0, listPolicies(t, s, "default"))
	must.Len(t, 1, listPolicies(t, s, "qa"))
}

// TestScalingPolicyNamespace_Upgrade starts from the state an older release
// leaves and checks that nothing happens before every server is new enough.
func TestScalingPolicyNamespace_Upgrade(t *testing.T) {
	ci.Parallel(t)

	s, register := scalingServer(t, "0.3.0")
	register("prod", namespaceJob("prod"))
	register("qa", namespaceJob("qa"))
	must.NoError(t, s.correctScalingPolicyNamespaces())
	corrected, err := s.State().ScalingPolicyNamespacesCorrected()
	must.NoError(t, err)
	must.False(t, corrected)
	must.Len(t, 1, listPolicies(t, s, "default"))
	must.Len(t, 0, listPolicies(t, s, "prod"))
	before := storedJob(t, s, "prod")

	setDrainPeerVersion(t, s, "0.3.1")
	testutil.WaitForResult(func() (bool, error) {
		return ServersMeetMinimumWanderVersion(s.serf.Members(), s.Region(),
			minWanderVersionScalingPolicyNamespaces), nil
	}, func(error) { t.Fatal("server did not advertise the new version") })

	// The loop the leader starts finds the jobs and stops by itself.
	done := make(chan struct{})
	go func() {
		defer close(done)
		s.repairScalingPolicyNamespaces(s.shutdownCh)
	}()
	testutil.WaitForResult(func() (bool, error) {
		return s.State().ScalingPolicyNamespacesCorrected()
	}, func(err error) { t.Fatalf("repair did not run: %v", err) })

	must.Len(t, 0, listPolicies(t, s, "default"))
	must.Len(t, 1, listPolicies(t, s, "prod"))
	must.Len(t, 1, listPolicies(t, s, "qa"))
	must.Eq(t, before.Version, storedJob(t, s, "prod").Version)

	// The marker survives a snapshot, so a server restored from it agrees.
	restored := testSnapshotRestore(t, s.fsm)
	corrected, err = restored.State().ScalingPolicyNamespacesCorrected()
	must.NoError(t, err)
	must.True(t, corrected)

	// Job.Scale stores the job without passing through Job.Register.
	policy := storedJob(t, s, "prod").TaskGroups[0].Scaling
	count := storedJob(t, s, "prod").TaskGroups[0].Count
	var scale structs.JobRegisterResponse
	must.NoError(t, msgpackrpc.CallWithCodec(rpcClient(t, s), "Job.Scale", &structs.JobScaleRequest{
		JobID: "web", Target: policy.Target, Count: new(int64(count)),
		WriteRequest: structs.WriteRequest{Region: "global", Namespace: "prod"}}, &scale))
	must.Eq(t, policy.ID, listPolicies(t, s, "prod")[0].ID)
}

// TestScalingPolicyNamespace_AfterWorkaround checks through the RPCs that jobs
// which collided before the upgrade stop taking each other's policy.
func TestScalingPolicyNamespace_AfterWorkaround(t *testing.T) {
	ci.Parallel(t)

	s, register := scalingServer(t, "0.3.0")
	withMax := func(namespace, target string, limit int64) *structs.Job {
		job := namespaceJob(namespace)
		job.TaskGroups[0].Scaling.Max = limit
		job.TaskGroups[0].Scaling.Target[structs.ScalingTargetNamespace] = target
		return job
	}
	register("default", withMax("default", "default", 20))
	register("prod", withMax("prod", "default", 30))
	register("prod", withMax("prod", "prod", 30))
	must.Len(t, 0, listPolicies(t, s, "default"))

	setDrainPeerVersion(t, s, "0.3.1")
	testutil.WaitForResult(func() (bool, error) {
		return s.canCorrectScalingPolicyNamespaces(), nil
	}, func(error) { t.Fatal("server did not advertise the new version") })
	var checked uint64
	done, err := s.repairScalingPoliciesIfNeeded(&checked)
	must.NoError(t, err)
	must.True(t, done)

	for i := range int64(2) {
		must.Len(t, 1, listPolicies(t, s, "default"))
		must.Len(t, 1, listPolicies(t, s, "prod"))
		register("default", withMax("default", "default", 40+i))
		must.Len(t, 1, listPolicies(t, s, "prod"))
		register("prod", withMax("prod", "prod", 50+i))
	}
	must.Len(t, 1, listPolicies(t, s, "default"))
}

// TestJobRegister_ScalingPolicyNamespace_Refused checks that a refused job does
// not cause the repair, which limits a later rollback.
func TestJobRegister_ScalingPolicyNamespace_Refused(t *testing.T) {
	ci.Parallel(t)

	s, _ := scalingServer(t, "0.3.1")
	var resp structs.JobRegisterResponse
	err := msgpackrpc.CallWithCodec(rpcClient(t, s), "Job.Register", &structs.JobRegisterRequest{
		Job: namespaceJob("prod"), EnforceIndex: true, JobModifyIndex: 42,
		WriteRequest: structs.WriteRequest{Region: "global", Namespace: "prod"}}, &resp)
	must.ErrorContains(t, err, "job does not exist")
	corrected, err := s.State().ScalingPolicyNamespacesCorrected()
	must.NoError(t, err)
	must.False(t, corrected)
}

// TestJobRegister_ScalingPolicy_WrongContent checks that submitting a job again
// restores a policy that a purged job of another namespace has overwritten.
func TestJobRegister_ScalingPolicy_WrongContent(t *testing.T) {
	ci.Parallel(t)

	s, register := scalingServer(t, "0.3.0")
	withMax := func(namespace string, limit int64) *structs.Job {
		job := namespaceJob(namespace)
		job.TaskGroups[0].Scaling.Max = limit
		return job
	}
	register("default", withMax("default", 20))
	register("prod", withMax("prod", 30))
	policy := func() *structs.ScalingPolicy {
		row, err := s.State().ScalingPolicyByTargetAndType(nil,
			storedJob(t, s, "default").TaskGroups[0].Scaling.Target, structs.ScalingPolicyTypeHorizontal)
		must.NoError(t, err)
		return row
	}
	must.Eq(t, int64(30), policy().Max)
	register("default", withMax("default", 20))
	must.Eq(t, int64(20), policy().Max)
}
