// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package nomad

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	jwt "github.com/golang-jwt/jwt/v5"

	memdb "github.com/hashicorp/go-memdb"
	"github.com/hashicorp/raft"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/helper/testlog"
	"github.com/open-wander/wander/helper/uuid"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/state"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/testutil"
	"github.com/shoenig/test/must"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

const (
	// workerPoolSize is the size of the worker pool
	workerPoolSize = 2
)

// planWaitFuture is used to wait for the Raft future to complete
func planWaitFuture(future raft.ApplyFuture) (uint64, error) {
	if err := future.Error(); err != nil {
		return 0, err
	}
	return future.Index(), nil
}

func testRegisterNode(t *testing.T, s *Server, n *structs.Node) {
	// Create the register request
	req := &structs.NodeRegisterRequest{
		Node:   n,
		Region: "global",
	}

	// Fetch the response
	var resp structs.NodeUpdateResponse
	if err := s.RPC("Node.Register", req, &resp); err != nil {
		t.Fatalf("err: %v", err)
	}
	if resp.Index == 0 {
		t.Fatalf("bad index: %d", resp.Index)
	}
}

func testRegisterJob(t *testing.T, s *Server, j *structs.Job) {
	// Create the register request
	req := &structs.JobRegisterRequest{
		Job:    j,
		Region: "global",
	}

	// Fetch the response
	var resp structs.JobRegisterResponse
	if err := s.RPC("Job.Register", req, &resp); err != nil {
		t.Fatalf("err: %v", err)
	}
	if resp.Index == 0 {
		t.Fatalf("bad index: %d", resp.Index)
	}
}

// COMPAT 0.11: Tests the older unoptimized code path for applyPlan
func TestPlanApply_applyPlan(t *testing.T) {
	ci.Parallel(t)

	s1, cleanupS1 := TestServer(t, nil)
	defer cleanupS1()
	testutil.WaitForLeader(t, s1.RPC)

	// Register node
	node := mock.Node()
	testRegisterNode(t, s1, node)

	// Register a fake deployment
	oldDeployment := mock.Deployment()
	if err := s1.State().UpsertDeployment(900, oldDeployment); err != nil {
		t.Fatalf("UpsertDeployment failed: %v", err)
	}

	// Create a deployment
	dnew := mock.Deployment()

	// Create a deployment update for the old deployment id
	desiredStatus, desiredStatusDescription := "foo", "bar"
	updates := []*structs.DeploymentStatusUpdate{
		{
			DeploymentID:      oldDeployment.ID,
			Status:            desiredStatus,
			StatusDescription: desiredStatusDescription,
		},
	}

	// Register alloc, deployment and deployment update
	alloc := mock.Alloc()
	s1.State().UpsertJobSummary(1000, mock.JobSummary(alloc.JobID))
	// Create an eval
	eval := mock.Eval()
	eval.JobID = alloc.JobID
	if err := s1.State().UpsertEvals(structs.MsgTypeTestSetup, 1, []*structs.Evaluation{eval}); err != nil {
		t.Fatalf("err: %v", err)
	}

	planRes := &structs.PlanResult{
		NodeAllocation: map[string][]*structs.Allocation{
			node.ID: {alloc},
		},
		Deployment:        dnew,
		DeploymentUpdates: updates,
	}

	// Snapshot the state
	snap, err := s1.State().Snapshot()
	if err != nil {
		t.Fatalf("err: %v", err)
	}

	// Create the plan with a deployment
	plan := &structs.Plan{
		Job:               alloc.Job,
		Deployment:        dnew,
		DeploymentUpdates: updates,
		EvalID:            eval.ID,
	}

	// Apply the plan
	future, err := s1.applyPlan(plan, planRes, snap)
	assert := assert.New(t)
	assert.Nil(err)

	// Verify our optimistic snapshot is updated
	ws := memdb.NewWatchSet()
	allocOut, err := snap.AllocByID(ws, alloc.ID)
	assert.Nil(err)
	assert.NotNil(allocOut)

	deploymentOut, err := snap.DeploymentByID(ws, plan.Deployment.ID)
	assert.Nil(err)
	assert.NotNil(deploymentOut)

	// Check plan does apply cleanly
	index, err := planWaitFuture(future)
	assert.Nil(err)
	assert.NotEqual(0, index)

	// Lookup the allocation
	fsmState := s1.fsm.State()
	allocOut, err = fsmState.AllocByID(ws, alloc.ID)
	assert.Nil(err)
	assert.NotNil(allocOut)
	assert.True(allocOut.CreateTime > 0)
	assert.True(allocOut.ModifyTime > 0)
	assert.Equal(allocOut.CreateTime, allocOut.ModifyTime)

	// Lookup the new deployment
	dout, err := fsmState.DeploymentByID(ws, plan.Deployment.ID)
	assert.Nil(err)
	assert.NotNil(dout)

	// Lookup the updated deployment
	dout2, err := fsmState.DeploymentByID(ws, oldDeployment.ID)
	assert.Nil(err)
	assert.NotNil(dout2)
	assert.Equal(desiredStatus, dout2.Status)
	assert.Equal(desiredStatusDescription, dout2.StatusDescription)

	// Lookup updated eval
	evalOut, err := fsmState.EvalByID(ws, eval.ID)
	assert.Nil(err)
	assert.NotNil(evalOut)
	assert.Equal(index, evalOut.ModifyIndex)

	// Evict alloc, Register alloc2
	allocEvict := new(structs.Allocation)
	*allocEvict = *alloc
	allocEvict.DesiredStatus = structs.AllocDesiredStatusEvict
	job := allocEvict.Job
	allocEvict.Job = nil
	alloc2 := mock.Alloc()
	s1.State().UpsertJobSummary(1500, mock.JobSummary(alloc2.JobID))
	planRes = &structs.PlanResult{
		NodeUpdate: map[string][]*structs.Allocation{
			node.ID: {allocEvict},
		},
		NodeAllocation: map[string][]*structs.Allocation{
			node.ID: {alloc2},
		},
	}

	// Snapshot the state
	snap, err = s1.State().Snapshot()
	assert.Nil(err)

	// Apply the plan
	plan = &structs.Plan{
		Job:    job,
		EvalID: eval.ID,
	}
	future, err = s1.applyPlan(plan, planRes, snap)
	assert.Nil(err)

	// Check that our optimistic view is updated
	out, _ := snap.AllocByID(ws, allocEvict.ID)
	if out.DesiredStatus != structs.AllocDesiredStatusEvict && out.DesiredStatus != structs.AllocDesiredStatusStop {
		assert.Equal(structs.AllocDesiredStatusEvict, out.DesiredStatus)
	}

	// Verify plan applies cleanly
	index, err = planWaitFuture(future)
	assert.Nil(err)
	assert.NotEqual(0, index)

	// Lookup the allocation
	allocOut, err = s1.fsm.State().AllocByID(ws, alloc.ID)
	assert.Nil(err)
	if allocOut.DesiredStatus != structs.AllocDesiredStatusEvict && allocOut.DesiredStatus != structs.AllocDesiredStatusStop {
		assert.Equal(structs.AllocDesiredStatusEvict, allocOut.DesiredStatus)
	}

	assert.NotNil(allocOut.Job)
	assert.True(allocOut.ModifyTime > 0)

	// Lookup the allocation
	allocOut, err = s1.fsm.State().AllocByID(ws, alloc2.ID)
	assert.Nil(err)
	assert.NotNil(allocOut)
	assert.NotNil(allocOut.Job)

	// Lookup updated eval
	evalOut, err = fsmState.EvalByID(ws, eval.ID)
	assert.Nil(err)
	assert.NotNil(evalOut)
	assert.Equal(index, evalOut.ModifyIndex)
}

// Verifies that applyPlan properly updates the constituent objects in MemDB,
// when the plan contains normalized allocs.
func TestPlanApply_applyPlanWithNormalizedAllocs(t *testing.T) {
	ci.Parallel(t)

	s1, cleanupS1 := TestServer(t, func(c *Config) {
		c.Build = "1.4.0"
	})
	defer cleanupS1()
	testutil.WaitForLeader(t, s1.RPC)

	// Register node
	node := mock.Node()
	testRegisterNode(t, s1, node)

	// Register a fake deployment
	oldDeployment := mock.Deployment()
	if err := s1.State().UpsertDeployment(900, oldDeployment); err != nil {
		t.Fatalf("UpsertDeployment failed: %v", err)
	}

	// Create a deployment
	dnew := mock.Deployment()

	// Create a deployment update for the old deployment id
	desiredStatus, desiredStatusDescription := "foo", "bar"
	updates := []*structs.DeploymentStatusUpdate{
		{
			DeploymentID:      oldDeployment.ID,
			Status:            desiredStatus,
			StatusDescription: desiredStatusDescription,
		},
	}

	// Register allocs, deployment and deployment update
	alloc := mock.Alloc()
	stoppedAlloc := mock.Alloc()
	stoppedAllocDiff := &structs.Allocation{
		ID:                 stoppedAlloc.ID,
		DesiredDescription: "Desired Description",
		ClientStatus:       structs.AllocClientStatusLost,
	}
	preemptedAlloc := mock.Alloc()
	preemptedAllocDiff := &structs.Allocation{
		ID:                    preemptedAlloc.ID,
		PreemptedByAllocation: alloc.ID,
	}
	s1.State().UpsertJobSummary(1000, mock.JobSummary(alloc.JobID))
	s1.State().UpsertAllocs(structs.MsgTypeTestSetup, 1100, []*structs.Allocation{stoppedAlloc, preemptedAlloc})
	// Create an eval
	eval := mock.Eval()
	eval.JobID = alloc.JobID
	if err := s1.State().UpsertEvals(structs.MsgTypeTestSetup, 1, []*structs.Evaluation{eval}); err != nil {
		t.Fatalf("err: %v", err)
	}

	timestampBeforeCommit := time.Now().UTC().UnixNano()
	planRes := &structs.PlanResult{
		NodeAllocation: map[string][]*structs.Allocation{
			node.ID: {alloc},
		},
		NodeUpdate: map[string][]*structs.Allocation{
			stoppedAlloc.NodeID: {stoppedAllocDiff},
		},
		NodePreemptions: map[string][]*structs.Allocation{
			preemptedAlloc.NodeID: {preemptedAllocDiff},
		},
		Deployment:        dnew,
		DeploymentUpdates: updates,
	}

	// Snapshot the state
	snap, err := s1.State().Snapshot()
	if err != nil {
		t.Fatalf("err: %v", err)
	}

	// Create the plan with a deployment
	plan := &structs.Plan{
		Job:               alloc.Job,
		Deployment:        dnew,
		DeploymentUpdates: updates,
		EvalID:            eval.ID,
	}

	require := require.New(t)
	assert := assert.New(t)

	// Apply the plan
	future, err := s1.applyPlan(plan, planRes, snap)
	require.NoError(err)

	// Verify our optimistic snapshot is updated
	ws := memdb.NewWatchSet()
	allocOut, err := snap.AllocByID(ws, alloc.ID)
	require.NoError(err)
	require.NotNil(allocOut)

	deploymentOut, err := snap.DeploymentByID(ws, plan.Deployment.ID)
	require.NoError(err)
	require.NotNil(deploymentOut)

	// Check plan does apply cleanly
	index, err := planWaitFuture(future)
	require.NoError(err)
	assert.NotEqual(0, index)

	// Lookup the allocation
	fsmState := s1.fsm.State()
	allocOut, err = fsmState.AllocByID(ws, alloc.ID)
	require.NoError(err)
	require.NotNil(allocOut)
	assert.True(allocOut.CreateTime > 0)
	assert.True(allocOut.ModifyTime > 0)
	assert.Equal(allocOut.CreateTime, allocOut.ModifyTime)

	// Verify stopped alloc diff applied cleanly
	updatedStoppedAlloc, err := fsmState.AllocByID(ws, stoppedAlloc.ID)
	require.NoError(err)
	require.NotNil(updatedStoppedAlloc)
	assert.True(updatedStoppedAlloc.ModifyTime > timestampBeforeCommit)
	assert.Equal(updatedStoppedAlloc.DesiredDescription, stoppedAllocDiff.DesiredDescription)
	assert.Equal(updatedStoppedAlloc.ClientStatus, stoppedAllocDiff.ClientStatus)
	assert.Equal(updatedStoppedAlloc.DesiredStatus, structs.AllocDesiredStatusStop)

	// Verify preempted alloc diff applied cleanly
	updatedPreemptedAlloc, err := fsmState.AllocByID(ws, preemptedAlloc.ID)
	require.NoError(err)
	require.NotNil(updatedPreemptedAlloc)
	assert.True(updatedPreemptedAlloc.ModifyTime > timestampBeforeCommit)
	assert.Equal(updatedPreemptedAlloc.DesiredDescription,
		"Preempted by alloc ID "+preemptedAllocDiff.PreemptedByAllocation)
	assert.Equal(updatedPreemptedAlloc.DesiredStatus, structs.AllocDesiredStatusEvict)

	// Lookup the new deployment
	dout, err := fsmState.DeploymentByID(ws, plan.Deployment.ID)
	require.NoError(err)
	require.NotNil(dout)

	// Lookup the updated deployment
	dout2, err := fsmState.DeploymentByID(ws, oldDeployment.ID)
	require.NoError(err)
	require.NotNil(dout2)
	assert.Equal(desiredStatus, dout2.Status)
	assert.Equal(desiredStatusDescription, dout2.StatusDescription)

	// Lookup updated eval
	evalOut, err := fsmState.EvalByID(ws, eval.ID)
	require.NoError(err)
	require.NotNil(evalOut)
	assert.Equal(index, evalOut.ModifyIndex)
}

func TestPlanApply_signAllocIdentities(t *testing.T) {
	// note: this is mutated by the method under test
	alloc := mockAlloc()
	job := alloc.Job
	taskName := job.TaskGroups[0].Tasks[0].Name // "web"
	allocs := []*structs.Allocation{alloc}

	signErr := errors.New("could not sign the thing")

	cases := []struct {
		name      string
		signer    *mockSigner
		expectErr error
		callNum   int
	}{
		{
			name: "signer error",
			signer: &mockSigner{
				nextErr: signErr,
			},
			expectErr: signErr,
			callNum:   1,
		},
		{
			name: "first signing",
			signer: &mockSigner{
				nextToken: "first-token",
				nextKeyID: "first-key",
			},
			callNum: 1,
		},
		{
			name: "second signing",
			signer: &mockSigner{
				nextToken: "dont-sign-token",
				nextKeyID: "dont-sign-key",
			},
			callNum: 0,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {

			err := signAllocIdentities(tc.signer, job, allocs, "")

			if tc.expectErr != nil {
				must.Error(t, err)
				must.ErrorIs(t, err, tc.expectErr)
			} else {
				must.NoError(t, err)
				// assert mutations happened
				must.MapLen(t, 1, allocs[0].SignedIdentities)
				// we should always keep the first signing
				must.Eq(t, "first-token", allocs[0].SignedIdentities[taskName])
				must.Eq(t, []string{"first-key"}, allocs[0].SigningKeyIDs)
			}

			must.Len(t, tc.callNum, tc.signer.calls, must.Sprint("unexpected call count"))
			if tc.callNum > 0 {
				call := tc.signer.calls[tc.callNum-1]
				must.NotNil(t, call)
				must.Eq(t, call.AllocationID, alloc.ID)
				must.Eq(t, call.Namespace, alloc.Namespace)
				must.Eq(t, call.JobID, job.ID)
				must.Eq(t, call.TaskName, taskName)
			}

		})
	}
}

// TestPlanApply_signAllocIdentities_MissingGroup signs identities for an alloc
// whose task group is not in its job. Signing must return an error naming the
// group and sign nothing.
func TestPlanApply_signAllocIdentities_MissingGroup(t *testing.T) {
	ci.Parallel(t)

	alloc := mockAlloc()
	alloc.TaskGroup = "not-in-job"
	signer := &mockSigner{nextToken: "token", nextKeyID: "key"}

	err := signAllocIdentities(signer, alloc.Job, []*structs.Allocation{alloc}, "")
	must.ErrorContains(t, err, "not-in-job")
	must.SliceEmpty(t, signer.calls)
}

// TestPlanApply_signAllocIdentities_Named signs an alloc whose task has a default
// and two named identities, with an issuer configured. The default token must
// land in SignedIdentities and each named token in SignedNamedIdentities, each
// signed claim must carry its identity's subject and audience and the issuer, and
// signing again must sign nothing.
func TestPlanApply_signAllocIdentities_Named(t *testing.T) {
	ci.Parallel(t)

	const issuer = "https://wander.example.invalid"
	alloc := mockAlloc()
	job := alloc.Job
	task := job.TaskGroups[0].Tasks[0]
	task.Identity = &structs.WorkloadIdentity{Name: "default", Audience: []string{"nomadproject.io"}}
	task.Identities = []*structs.WorkloadIdentity{
		{Name: "vault_default", Audience: []string{"vault.io"}, TTL: time.Hour},
		{Name: "reporter", Audience: []string{"reporter.example"}, TTL: 10 * time.Minute},
	}
	signer := &mockSigner{nextToken: "token", nextKeyID: "key"}

	must.NoError(t, signAllocIdentities(signer, job, []*structs.Allocation{alloc}, issuer))
	must.Eq(t, "token", alloc.SignedIdentities[task.Name])
	must.Eq(t, map[string]string{"vault_default": "token", "reporter": "token"},
		alloc.NamedIdentityTokens(structs.TaskIdentityOwner(task.Name)))
	must.Eq(t, map[string]map[string]string{task.Name: {"vault_default": "token", "reporter": "token"}},
		alloc.SignedNamedIdentities)

	subjectPrefix := strings.Join([]string{job.Region, alloc.Namespace, alloc.JobID, alloc.TaskGroup, task.Name, ""}, ":")
	audiences := map[string]jwt.ClaimStrings{}
	for _, claims := range signer.calls {
		must.Eq(t, issuer, claims.Issuer)
		must.StrHasPrefix(t, subjectPrefix, claims.Subject)
		audiences[strings.TrimPrefix(claims.Subject, subjectPrefix)] = claims.Audience
	}
	must.Eq(t, map[string]jwt.ClaimStrings{
		"default":       {"nomadproject.io"},
		"vault_default": {"vault.io"},
		"reporter":      {"reporter.example"},
	}, audiences)

	signer.calls = nil
	must.NoError(t, signAllocIdentities(signer, job, []*structs.Allocation{alloc}, issuer))
	must.SliceEmpty(t, signer.calls)
}

// TestPlanApply_signAllocIdentities_Services signs an alloc whose group has a
// Consul group service and a Consul task service with identities, and a
// Consul service whose name is interpolated at runtime. Only the first two are
// signed, each under its service owner, naming its service and no task.
func TestPlanApply_signAllocIdentities_Services(t *testing.T) {
	ci.Parallel(t)

	alloc := mockAlloc()
	job := alloc.Job
	tg := job.TaskGroups[0]
	task := tg.Tasks[0]
	consulID := func(name, service string) *structs.WorkloadIdentity {
		return &structs.WorkloadIdentity{Name: name, ServiceName: service, Audience: []string{"consul.io"}, TTL: time.Hour}
	}
	tg.Services = []*structs.Service{
		{Name: "api", PortLabel: "http", Provider: structs.ServiceProviderConsul, Identity: consulID("consul-service_api-http", "api")},
	}
	task.Services = []*structs.Service{
		{Name: "admin", PortLabel: "admin", Provider: structs.ServiceProviderConsul, Identity: consulID("consul-service_web-admin-admin", "admin")},
		{Name: "${NOMAD_META_svc}", Provider: structs.ServiceProviderConsul, Identity: consulID("consul-service_web-${NOMAD_META_svc}-", "${NOMAD_META_svc}")},
	}
	signer := &mockSigner{nextToken: "token", nextKeyID: "key"}

	must.NoError(t, signAllocIdentities(signer, job, []*structs.Allocation{alloc}, ""))
	must.Eq(t, map[string]string{"consul-service_api-http": "token"},
		alloc.NamedIdentityTokens(structs.ServiceIdentityOwner(nil, tg.Services[0])))
	must.Eq(t, map[string]string{"consul-service_web-admin-admin": "token"},
		alloc.NamedIdentityTokens(structs.ServiceIdentityOwner(task, task.Services[0])))
	must.MapLen(t, 2, alloc.SignedServiceIdentities)
	must.MapEmpty(t, alloc.SignedNamedIdentities)

	var services []string
	for _, claims := range signer.calls {
		if claims.ServiceName != "" {
			must.Eq(t, "", claims.TaskName)
			services = append(services, claims.ServiceName)
		}
	}
	must.Eq(t, []string{"api", "admin"}, services)
}

// TestPlanApply_signAllocIdentities_SigningKeyIDs signs an alloc with key A, then
// adds a named identity signed with key B and another signed with key A. The
// alloc must list keys A and B once each, in signing order.
func TestPlanApply_signAllocIdentities_SigningKeyIDs(t *testing.T) {
	ci.Parallel(t)

	alloc := mockAlloc()
	job := alloc.Job
	task := job.TaskGroups[0].Tasks[0]
	allocs := []*structs.Allocation{alloc}
	signer := &mockSigner{nextToken: "token-a", nextKeyID: "key-a"}
	must.NoError(t, signAllocIdentities(signer, job, allocs, ""))

	task.Identities = []*structs.WorkloadIdentity{{Name: "vault_default", Audience: []string{"vault.io"}, TTL: time.Hour}}
	signer.nextToken, signer.nextKeyID = "token-b", "key-b"
	must.NoError(t, signAllocIdentities(signer, job, allocs, ""))

	task.Identities = append(task.Identities, &structs.WorkloadIdentity{Name: "reporter", Audience: []string{"x"}, TTL: time.Hour})
	signer.nextToken, signer.nextKeyID = "token-c", "key-a"
	must.NoError(t, signAllocIdentities(signer, job, allocs, ""))

	must.Eq(t, []string{"key-a", "key-b"}, alloc.SigningKeyIDs)
}

func TestPlanApply_EvalPlan_Simple(t *testing.T) {
	ci.Parallel(t)
	state := testStateStore(t)
	node := mock.Node()
	state.UpsertNode(structs.MsgTypeTestSetup, 1000, node)
	snap, _ := state.Snapshot()

	alloc := mock.Alloc()
	plan := &structs.Plan{
		Job: alloc.Job,
		NodeAllocation: map[string][]*structs.Allocation{
			node.ID: {alloc},
		},
		Deployment: mock.Deployment(),
		DeploymentUpdates: []*structs.DeploymentStatusUpdate{
			{
				DeploymentID:      uuid.Generate(),
				Status:            "foo",
				StatusDescription: "bar",
			},
		},
	}

	pool := NewEvaluatePool(workerPoolSize, workerPoolBufferSize)
	defer pool.Shutdown()

	result, err := evaluatePlan(pool, snap, plan, testlog.HCLogger(t))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if result == nil {
		t.Fatalf("missing result")
	}
	if !reflect.DeepEqual(result.NodeAllocation, plan.NodeAllocation) {
		t.Fatalf("incorrect node allocations")
	}
	if !reflect.DeepEqual(result.Deployment, plan.Deployment) {
		t.Fatalf("incorrect deployment")
	}
	if !reflect.DeepEqual(result.DeploymentUpdates, plan.DeploymentUpdates) {
		t.Fatalf("incorrect deployment updates")
	}
}

func TestPlanApply_EvalPlan_Preemption(t *testing.T) {
	ci.Parallel(t)
	state := testStateStore(t)
	node := mock.Node()
	node.NodeResources = &structs.NodeResources{
		Cpu: structs.NodeCpuResources{
			CpuShares: 2000,
		},
		Memory: structs.NodeMemoryResources{
			MemoryMB: 4192,
		},
		Disk: structs.NodeDiskResources{
			DiskMB: 30 * 1024,
		},
		Networks: []*structs.NetworkResource{
			{
				Device: "eth0",
				CIDR:   "192.168.0.100/32",
				MBits:  1000,
			},
		},
	}
	state.UpsertNode(structs.MsgTypeTestSetup, 1000, node)

	preemptedAlloc := mock.Alloc()
	preemptedAlloc.NodeID = node.ID
	preemptedAlloc.AllocatedResources = &structs.AllocatedResources{
		Shared: structs.AllocatedSharedResources{
			DiskMB: 25 * 1024,
		},
		Tasks: map[string]*structs.AllocatedTaskResources{
			"web": {
				Cpu: structs.AllocatedCpuResources{
					CpuShares: 1500,
				},
				Memory: structs.AllocatedMemoryResources{
					MemoryMB: 4000,
				},
				Networks: []*structs.NetworkResource{
					{
						Device:        "eth0",
						IP:            "192.168.0.100",
						ReservedPorts: []structs.Port{{Label: "admin", Value: 5000}},
						MBits:         800,
						DynamicPorts:  []structs.Port{{Label: "http", Value: 9876}},
					},
				},
			},
		},
	}

	// Insert a preempted alloc such that the alloc will fit only after preemption
	state.UpsertAllocs(structs.MsgTypeTestSetup, 1001, []*structs.Allocation{preemptedAlloc})

	alloc := mock.Alloc()
	alloc.AllocatedResources = &structs.AllocatedResources{
		Shared: structs.AllocatedSharedResources{
			DiskMB: 24 * 1024,
		},
		Tasks: map[string]*structs.AllocatedTaskResources{
			"web": {
				Cpu: structs.AllocatedCpuResources{
					CpuShares: 1500,
				},
				Memory: structs.AllocatedMemoryResources{
					MemoryMB: 3200,
				},
				Networks: []*structs.NetworkResource{
					{
						Device:        "eth0",
						IP:            "192.168.0.100",
						ReservedPorts: []structs.Port{{Label: "admin", Value: 5000}},
						MBits:         800,
						DynamicPorts:  []structs.Port{{Label: "http", Value: 9876}},
					},
				},
			},
		},
	}
	plan := &structs.Plan{
		Job: alloc.Job,
		NodeAllocation: map[string][]*structs.Allocation{
			node.ID: {alloc},
		},
		NodePreemptions: map[string][]*structs.Allocation{
			node.ID: {preemptedAlloc},
		},
		Deployment: mock.Deployment(),
		DeploymentUpdates: []*structs.DeploymentStatusUpdate{
			{
				DeploymentID:      uuid.Generate(),
				Status:            "foo",
				StatusDescription: "bar",
			},
		},
	}
	snap, _ := state.Snapshot()

	pool := NewEvaluatePool(workerPoolSize, workerPoolBufferSize)
	defer pool.Shutdown()

	result, err := evaluatePlan(pool, snap, plan, testlog.HCLogger(t))

	require := require.New(t)
	require.NoError(err)
	require.NotNil(result)

	require.Equal(result.NodeAllocation, plan.NodeAllocation)
	require.Equal(result.Deployment, plan.Deployment)
	require.Equal(result.DeploymentUpdates, plan.DeploymentUpdates)
	require.Equal(result.NodePreemptions, plan.NodePreemptions)

}

func TestPlanApply_EvalPlan_Partial(t *testing.T) {
	ci.Parallel(t)
	state := testStateStore(t)
	node := mock.Node()
	state.UpsertNode(structs.MsgTypeTestSetup, 1000, node)
	node2 := mock.Node()
	state.UpsertNode(structs.MsgTypeTestSetup, 1001, node2)
	snap, _ := state.Snapshot()

	alloc := mock.Alloc()
	alloc2 := mock.Alloc() // Ensure alloc2 does not fit
	alloc2.AllocatedResources = structs.NodeResourcesToAllocatedResources(node2.NodeResources)

	// Create a deployment where the allocs are markeda as canaries
	d := mock.Deployment()
	d.TaskGroups["web"].PlacedCanaries = []string{alloc.ID, alloc2.ID}

	plan := &structs.Plan{
		Job: alloc.Job,
		NodeAllocation: map[string][]*structs.Allocation{
			node.ID:  {alloc},
			node2.ID: {alloc2},
		},
		Deployment: d,
	}

	pool := NewEvaluatePool(workerPoolSize, workerPoolBufferSize)
	defer pool.Shutdown()

	result, err := evaluatePlan(pool, snap, plan, testlog.HCLogger(t))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if result == nil {
		t.Fatalf("missing result")
	}

	if _, ok := result.NodeAllocation[node.ID]; !ok {
		t.Fatalf("should allow alloc")
	}
	if _, ok := result.NodeAllocation[node2.ID]; ok {
		t.Fatalf("should not allow alloc2")
	}

	// Check the deployment was updated
	if result.Deployment == nil || len(result.Deployment.TaskGroups) == 0 {
		t.Fatalf("bad: %v", result.Deployment)
	}
	placedCanaries := result.Deployment.TaskGroups["web"].PlacedCanaries
	if len(placedCanaries) != 1 || placedCanaries[0] != alloc.ID {
		t.Fatalf("bad: %v", placedCanaries)
	}

	if result.RefreshIndex != 1001 {
		t.Fatalf("bad: %d", result.RefreshIndex)
	}
}

func TestPlanApply_EvalPlan_Partial_AllAtOnce(t *testing.T) {
	ci.Parallel(t)
	state := testStateStore(t)
	node := mock.Node()
	state.UpsertNode(structs.MsgTypeTestSetup, 1000, node)
	node2 := mock.Node()
	state.UpsertNode(structs.MsgTypeTestSetup, 1001, node2)
	snap, _ := state.Snapshot()

	alloc := mock.Alloc()
	alloc2 := mock.Alloc() // Ensure alloc2 does not fit
	alloc2.AllocatedResources = structs.NodeResourcesToAllocatedResources(node2.NodeResources)
	plan := &structs.Plan{
		Job:       alloc.Job,
		AllAtOnce: true, // Require all to make progress
		NodeAllocation: map[string][]*structs.Allocation{
			node.ID:  {alloc},
			node2.ID: {alloc2},
		},
		Deployment: mock.Deployment(),
		DeploymentUpdates: []*structs.DeploymentStatusUpdate{
			{
				DeploymentID:      uuid.Generate(),
				Status:            "foo",
				StatusDescription: "bar",
			},
		},
	}

	pool := NewEvaluatePool(workerPoolSize, workerPoolBufferSize)
	defer pool.Shutdown()

	result, err := evaluatePlan(pool, snap, plan, testlog.HCLogger(t))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if result == nil {
		t.Fatalf("missing result")
	}

	if len(result.NodeAllocation) != 0 {
		t.Fatalf("should not alloc: %v", result.NodeAllocation)
	}
	if result.RefreshIndex != 1001 {
		t.Fatalf("bad: %d", result.RefreshIndex)
	}
	if result.Deployment != nil || len(result.DeploymentUpdates) != 0 {
		t.Fatalf("bad: %v", result)
	}
}

func TestPlanApply_EvalNodePlan_Simple(t *testing.T) {
	ci.Parallel(t)
	state := testStateStore(t)
	node := mock.Node()
	state.UpsertNode(structs.MsgTypeTestSetup, 1000, node)
	snap, _ := state.Snapshot()

	alloc := mock.Alloc()
	plan := &structs.Plan{
		Job: alloc.Job,
		NodeAllocation: map[string][]*structs.Allocation{
			node.ID: {alloc},
		},
	}

	fit, reason, err := evaluateNodePlan(snap, plan, node.ID)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if !fit {
		t.Fatalf("bad")
	}
	if reason != "" {
		t.Fatalf("bad")
	}
}

func TestPlanApply_EvalNodePlan_NodeNotReady(t *testing.T) {
	ci.Parallel(t)
	state := testStateStore(t)
	node := mock.Node()
	node.Status = structs.NodeStatusInit
	state.UpsertNode(structs.MsgTypeTestSetup, 1000, node)
	snap, _ := state.Snapshot()

	alloc := mock.Alloc()
	plan := &structs.Plan{
		Job: alloc.Job,
		NodeAllocation: map[string][]*structs.Allocation{
			node.ID: {alloc},
		},
	}

	fit, reason, err := evaluateNodePlan(snap, plan, node.ID)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if fit {
		t.Fatalf("bad")
	}
	if reason == "" {
		t.Fatalf("bad")
	}
}

func TestPlanApply_EvalNodePlan_NodeDrain(t *testing.T) {
	ci.Parallel(t)
	state := testStateStore(t)
	node := mock.DrainNode()
	state.UpsertNode(structs.MsgTypeTestSetup, 1000, node)
	snap, _ := state.Snapshot()

	alloc := mock.Alloc()
	plan := &structs.Plan{
		Job: alloc.Job,
		NodeAllocation: map[string][]*structs.Allocation{
			node.ID: {alloc},
		},
	}

	fit, reason, err := evaluateNodePlan(snap, plan, node.ID)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if fit {
		t.Fatalf("bad")
	}
	if reason == "" {
		t.Fatalf("bad")
	}
}

func TestPlanApply_EvalNodePlan_NodeNotExist(t *testing.T) {
	ci.Parallel(t)
	state := testStateStore(t)
	snap, _ := state.Snapshot()

	nodeID := "12345678-abcd-efab-cdef-123456789abc"
	alloc := mock.Alloc()
	plan := &structs.Plan{
		Job: alloc.Job,
		NodeAllocation: map[string][]*structs.Allocation{
			nodeID: {alloc},
		},
	}

	fit, reason, err := evaluateNodePlan(snap, plan, nodeID)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if fit {
		t.Fatalf("bad")
	}
	if reason == "" {
		t.Fatalf("bad")
	}
}

func TestPlanApply_EvalNodePlan_NodeFull(t *testing.T) {
	ci.Parallel(t)
	alloc := mock.Alloc()
	state := testStateStore(t)
	node := mock.Node()
	node.ReservedResources = nil
	alloc.NodeID = node.ID
	alloc.AllocatedResources = structs.NodeResourcesToAllocatedResources(node.NodeResources)
	state.UpsertJobSummary(999, mock.JobSummary(alloc.JobID))
	state.UpsertNode(structs.MsgTypeTestSetup, 1000, node)
	state.UpsertAllocs(structs.MsgTypeTestSetup, 1001, []*structs.Allocation{alloc})

	alloc2 := mock.Alloc()
	alloc2.NodeID = node.ID
	state.UpsertJobSummary(1200, mock.JobSummary(alloc2.JobID))

	snap, _ := state.Snapshot()
	plan := &structs.Plan{
		Job: alloc.Job,
		NodeAllocation: map[string][]*structs.Allocation{
			node.ID: {alloc2},
		},
	}

	fit, reason, err := evaluateNodePlan(snap, plan, node.ID)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if fit {
		t.Fatalf("bad")
	}
	if reason == "" {
		t.Fatalf("bad")
	}
}

// Test that we detect device oversubscription
func TestPlanApply_EvalNodePlan_NodeFull_Device(t *testing.T) {
	ci.Parallel(t)
	require := require.New(t)
	alloc := mock.Alloc()
	state := testStateStore(t)
	node := mock.NvidiaNode()
	node.ReservedResources = nil

	nvidia0 := node.NodeResources.Devices[0].Instances[0].ID

	// Have the allocation use a Nvidia device
	alloc.NodeID = node.ID
	alloc.AllocatedResources.Tasks["web"].Devices = []*structs.AllocatedDeviceResource{
		{
			Type:      "gpu",
			Vendor:    "nvidia",
			Name:      "1080ti",
			DeviceIDs: []string{nvidia0},
		},
	}

	state.UpsertJobSummary(999, mock.JobSummary(alloc.JobID))
	state.UpsertNode(structs.MsgTypeTestSetup, 1000, node)
	state.UpsertAllocs(structs.MsgTypeTestSetup, 1001, []*structs.Allocation{alloc})

	// Alloc2 tries to use the same device
	alloc2 := mock.Alloc()
	alloc2.AllocatedResources.Tasks["web"].Networks = nil
	alloc2.AllocatedResources.Tasks["web"].Devices = []*structs.AllocatedDeviceResource{
		{
			Type:      "gpu",
			Vendor:    "nvidia",
			Name:      "1080ti",
			DeviceIDs: []string{nvidia0},
		},
	}
	alloc2.NodeID = node.ID
	state.UpsertJobSummary(1200, mock.JobSummary(alloc2.JobID))

	snap, _ := state.Snapshot()
	plan := &structs.Plan{
		Job: alloc.Job,
		NodeAllocation: map[string][]*structs.Allocation{
			node.ID: {alloc2},
		},
	}

	fit, reason, err := evaluateNodePlan(snap, plan, node.ID)
	require.NoError(err)
	require.False(fit)
	require.Equal("device oversubscribed", reason)
}

func TestPlanApply_EvalNodePlan_UpdateExisting(t *testing.T) {
	ci.Parallel(t)
	alloc := mock.Alloc()
	state := testStateStore(t)
	node := mock.Node()
	node.ReservedResources = nil
	node.Reserved = nil
	alloc.NodeID = node.ID
	alloc.AllocatedResources = structs.NodeResourcesToAllocatedResources(node.NodeResources)
	state.UpsertNode(structs.MsgTypeTestSetup, 1000, node)
	state.UpsertAllocs(structs.MsgTypeTestSetup, 1001, []*structs.Allocation{alloc})
	snap, _ := state.Snapshot()

	plan := &structs.Plan{
		Job: alloc.Job,
		NodeAllocation: map[string][]*structs.Allocation{
			node.ID: {alloc},
		},
	}

	fit, reason, err := evaluateNodePlan(snap, plan, node.ID)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if !fit {
		t.Fatalf("bad")
	}
	if reason != "" {
		t.Fatalf("bad")
	}
}

func TestPlanApply_EvalNodePlan_UpdateExisting_Ineligible(t *testing.T) {
	ci.Parallel(t)
	alloc := mock.Alloc()
	state := testStateStore(t)
	node := mock.Node()
	node.ReservedResources = nil
	node.Reserved = nil
	node.SchedulingEligibility = structs.NodeSchedulingIneligible
	alloc.NodeID = node.ID
	alloc.AllocatedResources = structs.NodeResourcesToAllocatedResources(node.NodeResources)
	state.UpsertNode(structs.MsgTypeTestSetup, 1000, node)
	state.UpsertAllocs(structs.MsgTypeTestSetup, 1001, []*structs.Allocation{alloc})
	snap, _ := state.Snapshot()

	plan := &structs.Plan{
		Job: alloc.Job,
		NodeAllocation: map[string][]*structs.Allocation{
			node.ID: {alloc},
		},
	}

	fit, reason, err := evaluateNodePlan(snap, plan, node.ID)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if !fit {
		t.Fatalf("bad")
	}
	if reason != "" {
		t.Fatalf("bad")
	}
}

func TestPlanApply_EvalNodePlan_NodeFull_Evict(t *testing.T) {
	ci.Parallel(t)
	alloc := mock.Alloc()
	state := testStateStore(t)
	node := mock.Node()
	node.ReservedResources = nil
	alloc.NodeID = node.ID
	alloc.AllocatedResources = structs.NodeResourcesToAllocatedResources(node.NodeResources)
	state.UpsertNode(structs.MsgTypeTestSetup, 1000, node)
	state.UpsertAllocs(structs.MsgTypeTestSetup, 1001, []*structs.Allocation{alloc})
	snap, _ := state.Snapshot()

	allocEvict := new(structs.Allocation)
	*allocEvict = *alloc
	allocEvict.DesiredStatus = structs.AllocDesiredStatusEvict
	alloc2 := mock.Alloc()
	plan := &structs.Plan{
		Job: alloc.Job,
		NodeUpdate: map[string][]*structs.Allocation{
			node.ID: {allocEvict},
		},
		NodeAllocation: map[string][]*structs.Allocation{
			node.ID: {alloc2},
		},
	}

	fit, reason, err := evaluateNodePlan(snap, plan, node.ID)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if !fit {
		t.Fatalf("bad")
	}
	if reason != "" {
		t.Fatalf("bad")
	}
}

func TestPlanApply_EvalNodePlan_NodeFull_AllocEvict(t *testing.T) {
	ci.Parallel(t)
	alloc := mock.Alloc()
	state := testStateStore(t)
	node := mock.Node()
	node.ReservedResources = nil
	alloc.NodeID = node.ID
	alloc.DesiredStatus = structs.AllocDesiredStatusEvict
	alloc.AllocatedResources = structs.NodeResourcesToAllocatedResources(node.NodeResources)
	state.UpsertNode(structs.MsgTypeTestSetup, 1000, node)
	state.UpsertAllocs(structs.MsgTypeTestSetup, 1001, []*structs.Allocation{alloc})
	snap, _ := state.Snapshot()

	alloc2 := mock.Alloc()
	plan := &structs.Plan{
		Job: alloc.Job,
		NodeAllocation: map[string][]*structs.Allocation{
			node.ID: {alloc2},
		},
	}

	fit, reason, err := evaluateNodePlan(snap, plan, node.ID)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if !fit {
		t.Fatalf("bad")
	}
	if reason != "" {
		t.Fatalf("bad")
	}
}

func TestPlanApply_EvalNodePlan_NodeDown_EvictOnly(t *testing.T) {
	ci.Parallel(t)
	alloc := mock.Alloc()
	state := testStateStore(t)
	node := mock.Node()
	alloc.NodeID = node.ID
	alloc.AllocatedResources = structs.NodeResourcesToAllocatedResources(node.NodeResources)
	node.ReservedResources = nil
	node.Status = structs.NodeStatusDown
	state.UpsertNode(structs.MsgTypeTestSetup, 1000, node)
	state.UpsertAllocs(structs.MsgTypeTestSetup, 1001, []*structs.Allocation{alloc})
	snap, _ := state.Snapshot()

	allocEvict := new(structs.Allocation)
	*allocEvict = *alloc
	allocEvict.DesiredStatus = structs.AllocDesiredStatusEvict
	plan := &structs.Plan{
		Job: alloc.Job,
		NodeUpdate: map[string][]*structs.Allocation{
			node.ID: {allocEvict},
		},
	}

	fit, reason, err := evaluateNodePlan(snap, plan, node.ID)
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if !fit {
		t.Fatalf("bad")
	}
	if reason != "" {
		t.Fatalf("bad")
	}
}

// TestPlanApply_EvalNodePlan_Node_Disconnected tests that plans for disconnected
// nodes can only contain allocs with client status unknown.
func TestPlanApply_EvalNodePlan_Node_Disconnected(t *testing.T) {
	ci.Parallel(t)

	state := testStateStore(t)
	node := mock.Node()
	node.Status = structs.NodeStatusDisconnected
	_ = state.UpsertNode(structs.MsgTypeTestSetup, 1000, node)
	snap, _ := state.Snapshot()

	unknownAlloc := mock.Alloc()
	unknownAlloc.ClientStatus = structs.AllocClientStatusUnknown

	runningAlloc := unknownAlloc.Copy()
	runningAlloc.ClientStatus = structs.AllocClientStatusRunning

	job := unknownAlloc.Job

	type testCase struct {
		name           string
		nodeAllocs     map[string][]*structs.Allocation
		expectedFit    bool
		expectedReason string
	}

	testCases := []testCase{
		{
			name: "unknown-valid",
			nodeAllocs: map[string][]*structs.Allocation{
				node.ID: {unknownAlloc},
			},
			expectedFit:    true,
			expectedReason: "",
		},
		{
			name: "running-invalid",
			nodeAllocs: map[string][]*structs.Allocation{
				node.ID: {runningAlloc},
			},
			expectedFit:    false,
			expectedReason: "node is disconnected and contains invalid updates",
		},
		{
			name: "multiple-invalid",
			nodeAllocs: map[string][]*structs.Allocation{
				node.ID: {runningAlloc, unknownAlloc},
			},
			expectedFit:    false,
			expectedReason: "node is disconnected and contains invalid updates",
		},
		{
			name: "multiple-valid",
			nodeAllocs: map[string][]*structs.Allocation{
				node.ID: {unknownAlloc, unknownAlloc.Copy()},
			},
			expectedFit:    true,
			expectedReason: "",
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			plan := &structs.Plan{
				Job:            job,
				NodeAllocation: tc.nodeAllocs,
			}

			fit, reason, err := evaluateNodePlan(snap, plan, node.ID)
			require.NoError(t, err)
			require.Equal(t, tc.expectedFit, fit)
			require.Equal(t, tc.expectedReason, reason)
		})
	}
}

// dynamicWriterPlanFixture is a ready node with one dynamic host volume
// record, used to evaluate plans that place allocations using it.
type dynamicWriterPlanFixture struct {
	t     *testing.T
	state *state.StateStore
	node  *structs.Node
	vol   *structs.DynamicHostVolume
	job   *structs.Job
	index uint64
}

func newDynamicWriterPlanFixture(t *testing.T) *dynamicWriterPlanFixture {
	f := &dynamicWriterPlanFixture{t: t, state: testStateStore(t), index: 1000}

	id := uuid.Generate()
	f.node = mock.Node()
	f.node.ReservedResources = nil
	f.node.Reserved = nil
	f.node.HostVolumes = map[string]*structs.ClientHostVolumeConfig{
		"data-a": {Name: "data-a", Path: "/synthetic/host-path-marker", ID: id},
	}
	f.vol = &structs.DynamicHostVolume{
		ID: id, Name: "data-a", Namespace: structs.DefaultNamespace, Type: structs.VolumeTypeHost,
		NodeID: f.node.ID, PluginID: "mkdir", State: structs.DynamicHostVolumeStateReady,
		RequestedCapabilities: []*structs.DynamicHostVolumeCapability{{
			AttachmentMode: structs.DynamicHostVolumeAttachmentModeFilesystem,
			AccessMode:     structs.DynamicHostVolumeAccessModeSingleNodeSingleWriter,
		}},
	}
	f.job = mock.Job()
	f.job.TaskGroups[0].Volumes = map[string]*structs.VolumeRequest{"data": {
		Name: "data", Type: structs.VolumeTypeHost, Source: "data-a",
		AccessMode: structs.CSIVolumeAccessMode(structs.DynamicHostVolumeAccessModeSingleNodeSingleWriter),
	}}

	f.write(func(i uint64) error { return f.state.UpsertNode(structs.MsgTypeTestSetup, i, f.node) })
	f.write(func(i uint64) error { return f.state.UpsertDynamicHostVolumes(i, []*structs.DynamicHostVolume{f.vol}) })
	return f
}

func (f *dynamicWriterPlanFixture) write(fn func(index uint64) error) {
	f.index++
	must.NoError(f.t, fn(f.index))
}

// alloc returns an allocation of the fixture job on the node that fits beside
// others.
func (f *dynamicWriterPlanFixture) alloc() *structs.Allocation {
	a := mock.Alloc()
	a.Job = f.job
	a.JobID = f.job.ID
	a.NodeID = f.node.ID
	a.TaskGroup = f.job.TaskGroups[0].Name
	a.AllocatedResources = &structs.AllocatedResources{
		Tasks: map[string]*structs.AllocatedTaskResources{
			"web": {
				Cpu:    structs.AllocatedCpuResources{CpuShares: 100},
				Memory: structs.AllocatedMemoryResources{MemoryMB: 64},
			},
		},
		Shared: structs.AllocatedSharedResources{DiskMB: 10},
	}
	return a
}

// planAlloc returns an allocation shaped the way a scheduler submits a new
// placement: the job is carried by the plan, not by the allocation.
func (f *dynamicWriterPlanFixture) planAlloc() *structs.Allocation {
	a := f.alloc()
	a.Job = nil
	return a
}

// updateVolume rewrites the record from its current stored value.
func (f *dynamicWriterPlanFixture) updateVolume(mutate func(v *structs.DynamicHostVolume)) {
	current, err := f.state.DynamicHostVolumeByID(nil, f.vol.Namespace, f.vol.ID)
	must.NoError(f.t, err)
	must.NotNil(f.t, current)
	changed := current.Copy()
	mutate(changed)
	f.write(func(i uint64) error {
		return f.state.UpsertDynamicHostVolumes(i, []*structs.DynamicHostVolume{changed})
	})
}

// deleteVolume removes the record the way an operator delete would.
func (f *dynamicWriterPlanFixture) deleteVolume() {
	current, err := f.state.DynamicHostVolumeByID(nil, f.vol.Namespace, f.vol.ID)
	must.NoError(f.t, err)
	must.NotNil(f.t, current)
	f.write(func(i uint64) error {
		return f.state.DeleteDynamicHostVolumes(i, []state.DynamicHostVolumeDelete{{
			Namespace: current.Namespace, ID: current.ID, ExpectedModifyIndex: current.ModifyIndex,
		}})
	})
}

func (f *dynamicWriterPlanFixture) upsertAllocs(allocs ...*structs.Allocation) {
	f.write(func(i uint64) error { return f.state.UpsertAllocs(structs.MsgTypeTestSetup, i, allocs) })
}

func (f *dynamicWriterPlanFixture) evaluate(plan *structs.Plan) (bool, string) {
	snap, err := f.state.Snapshot()
	must.NoError(f.t, err)
	fit, reason, err := evaluateNodePlan(snap, plan, f.node.ID)
	must.NoError(f.t, err)
	return fit, reason
}

// dynamicRecheckModifyTime is the fixed time the re-check tests pass to the
// delete transition, so no test reads a clock.
const dynamicRecheckModifyTime = int64(1_700_000_000_000_000_000)

// markDeleting moves the record to deleting through the real state command.
func (f *dynamicWriterPlanFixture) markDeleting() {
	f.write(func(i uint64) error {
		return f.state.MarkDynamicHostVolumesDeleting(i,
			[]structs.DynamicHostVolumeKey{{Namespace: f.vol.Namespace, ID: f.vol.ID}}, dynamicRecheckModifyTime)
	})
	f.requireRecordState(structs.DynamicHostVolumeStateDeleting)
}

// upsertNode rewrites the node through the real node write, which derives
// the record state.
func (f *dynamicWriterPlanFixture) upsertNode(mutate func(n *structs.Node)) {
	current, err := f.state.NodeByID(nil, f.node.ID)
	must.NoError(f.t, err)
	changed := current.Copy()
	mutate(changed)
	f.write(func(i uint64) error { return f.state.UpsertNode(structs.MsgTypeTestSetup, i, changed) })
}

// nodeDown changes the node status through the real status update.
func (f *dynamicWriterPlanFixture) nodeDown() {
	f.write(func(i uint64) error {
		return f.state.UpdateNodeStatus(structs.MsgTypeTestSetup, i, f.node.ID, structs.NodeStatusDown, 0, nil)
	})
}

func (f *dynamicWriterPlanFixture) requireRecordState(want structs.DynamicHostVolumeState) {
	f.t.Helper()
	got, err := f.state.DynamicHostVolumeByID(nil, f.vol.Namespace, f.vol.ID)
	must.NoError(f.t, err)
	must.NotNil(f.t, got)
	must.Eq(f.t, want, got.State)
}

// noVolumeGroupJob returns a copy of the fixture job with a group that
// requests no volume, so a plan can carry a placement that needs none.
func (f *dynamicWriterPlanFixture) noVolumeGroupJob() (*structs.Job, string) {
	job := f.job.Copy()
	plain := job.TaskGroups[0].Copy()
	plain.Name = "plain"
	plain.Volumes = nil
	job.TaskGroups = append(job.TaskGroups, plain)
	return job, plain.Name
}

// withoutVolume returns the node as a fingerprint that no longer lists the
// dynamic volume.
func withoutVolume(n *structs.Node) { n.HostVolumes = map[string]*structs.ClientHostVolumeConfig{} }

func TestPlanApply_EvalNodePlan_DynamicHostVolumeRecheck(t *testing.T) {
	ci.Parallel(t)

	const reasonNotUsable = "dynamic host volume not usable"

	cases := []struct {
		name string
		// prepare changes the stored state after the plan is built.
		prepare func(f *dynamicWriterPlanFixture)
		fit     bool
		reason  string
	}{
		{
			name:    "volume marked deleting after the plan was built",
			prepare: func(f *dynamicWriterPlanFixture) { f.markDeleting() },
			reason:  reasonNotUsable,
		},
		{
			name: "node update no longer advertises the volume",
			prepare: func(f *dynamicWriterPlanFixture) {
				f.upsertNode(withoutVolume)
				f.requireRecordState(structs.DynamicHostVolumeStateUnavailable)
			},
			reason: reasonNotUsable,
		},
		{
			// A static volume of the same name has an empty ID and is not
			// a dynamic record, so the placement stays the inherited rule.
			name: "static volume of the same name is not affected",
			prepare: func(f *dynamicWriterPlanFixture) {
				f.deleteVolume()
				f.upsertNode(func(n *structs.Node) {
					n.HostVolumes = map[string]*structs.ClientHostVolumeConfig{
						"data-a": {Name: "data-a", Path: "/synthetic/static-path"},
					}
				})
			},
			fit: true,
		},
		{
			name: "source never advertised and with no record is static",
			prepare: func(f *dynamicWriterPlanFixture) {
				f.deleteVolume()
				f.upsertNode(withoutVolume)
			},
			fit: true,
		},
		{
			name: "unchanged volume is usable",
			prepare: func(f *dynamicWriterPlanFixture) {
				f.requireRecordState(structs.DynamicHostVolumeStateReady)
			},
			fit: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newDynamicWriterPlanFixture(t)
			plan := &structs.Plan{Job: f.job, NodeAllocation: map[string][]*structs.Allocation{f.node.ID: {f.planAlloc()}}}
			tc.prepare(f)
			fit, reason := f.evaluate(plan)
			must.Eq(t, tc.fit, fit)
			must.Eq(t, tc.reason, reason)
		})
	}
}

// A node that advertises the ID of a record held by another node cannot use
// it. No real write produces this state, so the node is built by hand.
func TestPlanApply_EvalNodePlan_DynamicHostVolumeOtherNode(t *testing.T) {
	ci.Parallel(t)

	f := newDynamicWriterPlanFixture(t)
	other := mock.Node()
	other.ReservedResources = nil
	other.Reserved = nil
	other.HostVolumes = map[string]*structs.ClientHostVolumeConfig{
		"data-a": {Name: "data-a", Path: "/synthetic/other-path", ID: f.vol.ID},
	}
	f.write(func(i uint64) error { return f.state.UpsertNode(structs.MsgTypeTestSetup, i, other) })

	placed := f.planAlloc()
	placed.NodeID = other.ID
	plan := &structs.Plan{Job: f.job, NodeAllocation: map[string][]*structs.Allocation{other.ID: {placed}}}

	snap, err := f.state.Snapshot()
	must.NoError(t, err)
	fit, reason, err := evaluateNodePlan(snap, plan, other.ID)
	must.NoError(t, err)
	must.False(t, fit)
	must.Eq(t, "dynamic host volume not usable", reason)
}

// A node that goes down is refused by the inherited node check, not by the
// volume re-check.
func TestPlanApply_EvalNodePlan_DynamicHostVolumeNodeDown(t *testing.T) {
	ci.Parallel(t)

	f := newDynamicWriterPlanFixture(t)
	plan := &structs.Plan{Job: f.job, NodeAllocation: map[string][]*structs.Allocation{f.node.ID: {f.planAlloc()}}}
	f.nodeDown()
	f.requireRecordState(structs.DynamicHostVolumeStateUnavailable)

	fit, reason := f.evaluate(plan)
	must.False(t, fit)
	must.Eq(t, "node is not ready for placements", reason)
}

// Running work keeps running: a holder already on the node is not checked
// again when the volume is deleting or unavailable.
func TestPlanApply_EvalNodePlan_DynamicHostVolumeHolderKept(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name    string
		degrade func(f *dynamicWriterPlanFixture)
	}{
		{"volume deleting", func(f *dynamicWriterPlanFixture) { f.markDeleting() }},
		{"volume unavailable", func(f *dynamicWriterPlanFixture) {
			f.upsertNode(withoutVolume)
			f.requireRecordState(structs.DynamicHostVolumeStateUnavailable)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newDynamicWriterPlanFixture(t)
			old := f.alloc()
			// The volume degrades first: marking a volume deleting is refused
			// while a live allocation holds it, so a holder of a deleting volume
			// is a record the state no longer produces by marking.
			tc.degrade(f)
			f.upsertAllocs(old)

			// The new placement needs no volume, so only a re-check of the
			// existing holder could refuse the node.
			job, plain := f.noVolumeGroupJob()
			placed := f.planAlloc()
			placed.TaskGroup = plain
			plan := &structs.Plan{Job: job, NodeAllocation: map[string][]*structs.Allocation{f.node.ID: {old, placed}}}

			fit, reason := f.evaluate(plan)
			must.True(t, fit)
			must.Eq(t, "", reason)
		})
	}
}

// Only the node whose volume is no longer usable loses its part of the plan.
func TestPlanApply_EvalPlan_DynamicHostVolumeRejectsOneNode(t *testing.T) {
	ci.Parallel(t)

	f := newDynamicWriterPlanFixture(t)
	other := mock.Node()
	other.ReservedResources = nil
	other.Reserved = nil
	f.write(func(i uint64) error { return f.state.UpsertNode(structs.MsgTypeTestSetup, i, other) })

	job, plain := f.noVolumeGroupJob()
	otherAlloc := f.planAlloc()
	otherAlloc.NodeID = other.ID
	otherAlloc.TaskGroup = plain
	plan := &structs.Plan{
		Job: job,
		NodeAllocation: map[string][]*structs.Allocation{
			f.node.ID: {f.planAlloc()},
			other.ID:  {otherAlloc},
		},
	}

	f.markDeleting()

	snap, err := f.state.Snapshot()
	must.NoError(t, err)
	pool := NewEvaluatePool(workerPoolSize, workerPoolBufferSize)
	defer pool.Shutdown()
	result, err := evaluatePlan(pool, snap, plan, testlog.HCLogger(t))
	must.NoError(t, err)

	must.MapContainsKey(t, result.NodeAllocation, other.ID)
	must.MapNotContainsKey(t, result.NodeAllocation, f.node.ID)
	must.Eq(t, []string{f.node.ID}, result.RejectedNodes)
	must.NonZero(t, result.RefreshIndex)

	fit, reason, err := evaluateNodePlan(snap, plan, f.node.ID)
	must.NoError(t, err)
	must.False(t, fit)
	must.Eq(t, "dynamic host volume not usable", reason)
}

func TestPlanApply_EvalNodePlan_DynamicHostVolumeWriter(t *testing.T) {
	ci.Parallel(t)

	const (
		reasonConflict  = "dynamic host volume writer conflict"
		reasonNotUsable = "dynamic host volume not usable"
	)

	cases := []struct {
		name string
		// run builds the snapshot contents and returns the plan.
		run    func(f *dynamicWriterPlanFixture) *structs.Plan
		fit    bool
		reason string
	}{
		{
			name: "second writer next to a snapshot writer",
			run: func(f *dynamicWriterPlanFixture) *structs.Plan {
				f.upsertAllocs(f.alloc())
				return &structs.Plan{Job: f.job, NodeAllocation: map[string][]*structs.Allocation{f.node.ID: {f.planAlloc()}}}
			},
			reason: reasonConflict,
		},
		{
			name: "two writers in one plan",
			run: func(f *dynamicWriterPlanFixture) *structs.Plan {
				return &structs.Plan{Job: f.job, NodeAllocation: map[string][]*structs.Allocation{f.node.ID: {f.planAlloc(), f.planAlloc()}}}
			},
			reason: reasonConflict,
		},
		{
			name: "writer while stopping the previous writer",
			run: func(f *dynamicWriterPlanFixture) *structs.Plan {
				old := f.alloc()
				f.upsertAllocs(old)
				stopped := old.Copy()
				stopped.DesiredStatus = structs.AllocDesiredStatusStop
				return &structs.Plan{
					Job:            f.job,
					NodeUpdate:     map[string][]*structs.Allocation{f.node.ID: {stopped}},
					NodeAllocation: map[string][]*structs.Allocation{f.node.ID: {f.alloc()}},
				}
			},
			fit: true,
		},
		{
			name: "writer while preempting the previous writer",
			run: func(f *dynamicWriterPlanFixture) *structs.Plan {
				old := f.alloc()
				f.upsertAllocs(old)
				return &structs.Plan{
					Job:             f.job,
					NodePreemptions: map[string][]*structs.Allocation{f.node.ID: {old}},
					NodeAllocation:  map[string][]*structs.Allocation{f.node.ID: {f.alloc()}},
				}
			},
			reason: reasonConflict,
		},
		{
			// The plan carries only the stub that AppendPreemptedAlloc builds,
			// with no job and no task group.
			name: "writer while preempting the previous writer through its stub",
			run: func(f *dynamicWriterPlanFixture) *structs.Plan {
				old := f.alloc()
				f.upsertAllocs(old)
				plan := &structs.Plan{
					Job:             f.job,
					NodePreemptions: map[string][]*structs.Allocation{},
					NodeAllocation:  map[string][]*structs.Allocation{f.node.ID: {f.planAlloc()}},
				}
				plan.AppendPreemptedAlloc(old, uuid.Generate())
				return plan
			},
			reason: reasonConflict,
		},
		{
			name: "writer while preempting a client-terminal writer",
			run: func(f *dynamicWriterPlanFixture) *structs.Plan {
				old := f.alloc()
				old.ClientStatus = structs.AllocClientStatusFailed
				f.upsertAllocs(old)
				plan := &structs.Plan{
					Job:             f.job,
					NodePreemptions: map[string][]*structs.Allocation{},
					NodeAllocation:  map[string][]*structs.Allocation{f.node.ID: {f.planAlloc()}},
				}
				plan.AppendPreemptedAlloc(old, uuid.Generate())
				return plan
			},
			fit: true,
		},
		{
			name: "writer next to a client-terminal writer",
			run: func(f *dynamicWriterPlanFixture) *structs.Plan {
				old := f.alloc()
				old.ClientStatus = structs.AllocClientStatusFailed
				f.upsertAllocs(old)
				return &structs.Plan{Job: f.job, NodeAllocation: map[string][]*structs.Allocation{f.node.ID: {f.alloc()}}}
			},
			fit: true,
		},
		{
			// A writer that the server stopped after the scheduler's snapshot
			// was taken still has the volume mounted until its client reports
			// it stopped. The scheduler never saw it, so the applier counts it.
			name: "writer next to a desired-stop writer that still runs",
			run: func(f *dynamicWriterPlanFixture) *structs.Plan {
				old := f.alloc()
				old.DesiredStatus = structs.AllocDesiredStatusStop
				old.ClientStatus = structs.AllocClientStatusRunning
				f.upsertAllocs(old)
				return &structs.Plan{Job: f.job, NodeAllocation: map[string][]*structs.Allocation{f.node.ID: {f.planAlloc()}}}
			},
			reason: reasonConflict,
		},
		{
			name: "writer next to an evicted writer that still runs",
			run: func(f *dynamicWriterPlanFixture) *structs.Plan {
				old := f.alloc()
				old.DesiredStatus = structs.AllocDesiredStatusEvict
				old.ClientStatus = structs.AllocClientStatusPending
				f.upsertAllocs(old)
				return &structs.Plan{Job: f.job, NodeAllocation: map[string][]*structs.Allocation{f.node.ID: {f.planAlloc()}}}
			},
			reason: reasonConflict,
		},
		{
			name: "writer next to a desired-stop writer its client reports complete",
			run: func(f *dynamicWriterPlanFixture) *structs.Plan {
				old := f.alloc()
				old.DesiredStatus = structs.AllocDesiredStatusStop
				old.ClientStatus = structs.AllocClientStatusComplete
				f.upsertAllocs(old)
				return &structs.Plan{Job: f.job, NodeAllocation: map[string][]*structs.Allocation{f.node.ID: {f.planAlloc()}}}
			},
			fit: true,
		},
		{
			name: "writer next to a client-complete writer",
			run: func(f *dynamicWriterPlanFixture) *structs.Plan {
				old := f.alloc()
				old.ClientStatus = structs.AllocClientStatusComplete
				f.upsertAllocs(old)
				return &structs.Plan{Job: f.job, NodeAllocation: map[string][]*structs.Allocation{f.node.ID: {f.planAlloc()}}}
			},
			fit: true,
		},
		{
			name: "writer next to a running writer and a desired-stop one",
			run: func(f *dynamicWriterPlanFixture) *structs.Plan {
				stopping := f.alloc()
				stopping.DesiredStatus = structs.AllocDesiredStatusStop
				stopping.ClientStatus = structs.AllocClientStatusRunning
				running := f.alloc()
				running.ClientStatus = structs.AllocClientStatusRunning
				f.upsertAllocs(stopping, running)
				return &structs.Plan{Job: f.job, NodeAllocation: map[string][]*structs.Allocation{f.node.ID: {f.planAlloc()}}}
			},
			reason: reasonConflict,
		},
		{
			name: "single writer on a free volume",
			run: func(f *dynamicWriterPlanFixture) *structs.Plan {
				return &structs.Plan{Job: f.job, NodeAllocation: map[string][]*structs.Allocation{f.node.ID: {f.alloc()}}}
			},
			fit: true,
		},
		{
			name: "volume record no longer ready",
			run: func(f *dynamicWriterPlanFixture) *structs.Plan {
				f.updateVolume(func(v *structs.DynamicHostVolume) { v.State = structs.DynamicHostVolumeStateUnavailable })
				return &structs.Plan{Job: f.job, NodeAllocation: map[string][]*structs.Allocation{f.node.ID: {f.alloc()}}}
			},
			reason: reasonNotUsable,
		},
		{
			name: "volume record removed",
			run: func(f *dynamicWriterPlanFixture) *structs.Plan {
				f.deleteVolume()
				return &structs.Plan{Job: f.job, NodeAllocation: map[string][]*structs.Allocation{f.node.ID: {f.alloc()}}}
			},
			reason: reasonNotUsable,
		},
		{
			// The record stays in the default namespace, so a lookup that
			// ignored the job's namespace would find it and let the plan fit.
			name: "job in another namespace than the record",
			run: func(f *dynamicWriterPlanFixture) *structs.Plan {
				f.write(func(i uint64) error {
					return f.state.UpsertNamespaces(i, []*structs.Namespace{{Name: "synthetic-b"}})
				})
				f.job.Namespace = "synthetic-b"
				placed := f.planAlloc()
				placed.Namespace = "synthetic-b"
				return &structs.Plan{Job: f.job, NodeAllocation: map[string][]*structs.Allocation{f.node.ID: {placed}}}
			},
			reason: reasonNotUsable,
		},
		{
			name: "capability no longer matches",
			run: func(f *dynamicWriterPlanFixture) *structs.Plan {
				f.updateVolume(func(v *structs.DynamicHostVolume) {
					v.RequestedCapabilities[0].AccessMode = structs.DynamicHostVolumeAccessModeSingleNodeReader
				})
				return &structs.Plan{Job: f.job, NodeAllocation: map[string][]*structs.Allocation{f.node.ID: {f.alloc()}}}
			},
			reason: reasonNotUsable,
		},
		{
			name: "in-place update of the holder keeps the fast path",
			run: func(f *dynamicWriterPlanFixture) *structs.Plan {
				old := f.alloc()
				// The record is gone while the allocation is live. A delete
				// refuses while a live allocation uses the volume, so the
				// record is removed first. An update of an existing
				// allocation is not re-checked.
				f.deleteVolume()
				f.upsertAllocs(old)
				return &structs.Plan{Job: f.job, NodeAllocation: map[string][]*structs.Allocation{f.node.ID: {old}}}
			},
			fit: true,
		},
		{
			name: "holder updated beside a new placement is not re-checked",
			run: func(f *dynamicWriterPlanFixture) *structs.Plan {
				old := f.alloc()
				f.deleteVolume()
				f.upsertAllocs(old)
				// The new placement belongs to a group without volumes, so
				// only a re-check of the existing holder could reject.
				job := f.job.Copy()
				plain := job.TaskGroups[0].Copy()
				plain.Name = "plain"
				plain.Volumes = nil
				job.TaskGroups = append(job.TaskGroups, plain)
				placed := f.planAlloc()
				placed.TaskGroup = plain.Name
				return &structs.Plan{Job: job, NodeAllocation: map[string][]*structs.Allocation{f.node.ID: {old, placed}}}
			},
			fit: true,
		},
		{
			name: "plan without dynamic volume requests is unaffected",
			run: func(f *dynamicWriterPlanFixture) *structs.Plan {
				f.deleteVolume()
				f.upsertAllocs(f.alloc())
				plain := mock.Job()
				a := f.alloc()
				a.Job = plain
				a.JobID = plain.ID
				a.TaskGroup = plain.TaskGroups[0].Name
				return &structs.Plan{Job: plain, NodeAllocation: map[string][]*structs.Allocation{f.node.ID: {a}}}
			},
			fit: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newDynamicWriterPlanFixture(t)
			plan := tc.run(f)
			fit, reason := f.evaluate(plan)
			must.Eq(t, tc.fit, fit)
			must.Eq(t, tc.reason, reason)
			must.StrNotContains(t, reason, "/synthetic")
			must.StrNotContains(t, reason, f.vol.ID)
		})
	}
}
