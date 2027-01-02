// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package nomad

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	msgpackrpc "github.com/hashicorp/net-rpc-msgpackrpc"
	"github.com/shoenig/test/must"

	"github.com/open-wander/wander/acl"
	protocol "github.com/open-wander/wander/admission"
	"github.com/open-wander/wander/admission/proto"
	"github.com/open-wander/wander/api"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/helper/pointer"
	"github.com/open-wander/wander/helper/testlog"
	"github.com/open-wander/wander/helper/uuid"
	"github.com/open-wander/wander/nomad/admission"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/testutil"
)

// recordingMutator remembers the request every admission it took part in was
// for, and leaves the job alone.
type recordingMutator struct {
	contexts []*admission.RequestContext
}

func (*recordingMutator) Name() string { return "recording-mutator" }

func (r *recordingMutator) Mutate(rctx *admission.RequestContext, job *structs.Job) (*structs.Job, []error, error) {
	r.contexts = append(r.contexts, rctx)
	return job, nil, nil
}

func (r *recordingMutator) last() *admission.RequestContext {
	if len(r.contexts) == 0 {
		return nil
	}
	return r.contexts[len(r.contexts)-1]
}

// countRecordingMutator remembers the counts of the job it was handed, which is
// how a test sees whether preserved counts reached the controllers.
type countRecordingMutator struct {
	counts []int
}

func (*countRecordingMutator) Name() string { return "count-recording-mutator" }

func (r *countRecordingMutator) Mutate(_ *admission.RequestContext, job *structs.Job) (*structs.Job, []error, error) {
	for _, tg := range job.TaskGroups {
		r.counts = append(r.counts, tg.Count)
	}
	return job, nil, nil
}

// jobBumpingMutator writes a new version of the job while admission is running,
// standing in for another submission landing at the same time.
type jobBumpingMutator struct {
	srv   *Server
	job   *structs.Job
	index uint64
}

func (*jobBumpingMutator) Name() string { return "job-bumping-mutator" }

func (m *jobBumpingMutator) Mutate(_ *admission.RequestContext, job *structs.Job) (*structs.Job, []error, error) {
	other := m.job.Copy()
	other.Meta = map[string]string{"someone": "else"}
	if err := m.srv.State().UpsertJob(structs.MsgTypeTestSetup, m.index, nil, other); err != nil {
		return nil, nil, err
	}
	return job, nil, nil
}

// TestJobEndpoint_Register_RequestContext checks what a controller is told
// about a submission.
func TestJobEndpoint_Register_RequestContext(t *testing.T) {
	ci.Parallel(t)

	s, cleanup := TestServer(t, func(c *Config) { c.NumSchedulers = 0 })
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)

	recorder := &recordingMutator{}
	j := NewJobEndpoints(s, nil)
	j.mutators = append(j.mutators, recorder)

	job := mock.Job()
	req := &structs.JobRegisterRequest{
		Job: job,
		WriteRequest: structs.WriteRequest{
			Region:    s.Region(),
			Namespace: job.Namespace,
		},
	}
	var resp structs.JobRegisterResponse
	must.NoError(t, j.Register(req, &resp))

	rctx := recorder.last()
	must.NotNil(t, rctx)
	must.Eq(t, admission.OperationRegister, rctx.Operation)
	must.Eq(t, job.Namespace, rctx.Namespace)
	must.Eq(t, s.Region(), rctx.Region)
	must.False(t, rctx.DryRun)
	must.False(t, rctx.PolicyOverride)
	must.NotEq(t, "", rctx.RequestID)
	must.True(t, rctx.ACLsDisabled)
}

// TestJobEndpoint_Revert_RequestContext checks that a rollback is admitted as
// a revert and not as an ordinary submission, so that a controller can be
// configured to stay out of rollbacks.
func TestJobEndpoint_Revert_RequestContext(t *testing.T) {
	ci.Parallel(t)

	s, cleanup := TestServer(t, func(c *Config) { c.NumSchedulers = 0 })
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)

	recorder := &recordingMutator{}
	j := NewJobEndpoints(s, nil)
	j.mutators = append(j.mutators, recorder)

	job := mock.Job()
	write := structs.WriteRequest{Region: s.Region(), Namespace: job.Namespace}

	var resp structs.JobRegisterResponse
	must.NoError(t, j.Register(&structs.JobRegisterRequest{Job: job, WriteRequest: write}, &resp))

	updated := job.Copy()
	updated.Meta = map[string]string{"version": "two"}
	must.NoError(t, j.Register(&structs.JobRegisterRequest{Job: updated, WriteRequest: write}, &resp))
	must.Eq(t, admission.OperationRegister, recorder.last().Operation)

	var revertResp structs.JobRegisterResponse
	must.NoError(t, j.Revert(&structs.JobRevertRequest{
		JobID:        job.ID,
		JobVersion:   0,
		WriteRequest: write,
	}, &revertResp))

	must.Eq(t, admission.OperationRevert, recorder.last().Operation)
}

// TestJobEndpoint_Plan_RequestContext checks that a plan is marked as writing
// nothing.
func TestJobEndpoint_Plan_RequestContext(t *testing.T) {
	ci.Parallel(t)

	s, cleanup := TestServer(t, func(c *Config) { c.NumSchedulers = 0 })
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)

	recorder := &recordingMutator{}
	j := NewJobEndpoints(s, nil)
	j.mutators = append(j.mutators, recorder)

	job := mock.Job()
	var resp structs.JobPlanResponse
	must.NoError(t, j.Plan(&structs.JobPlanRequest{
		Job:          job,
		Diff:         true,
		WriteRequest: structs.WriteRequest{Region: s.Region(), Namespace: job.Namespace},
	}, &resp))

	rctx := recorder.last()
	must.NotNil(t, rctx)
	must.Eq(t, admission.OperationPlan, rctx.Operation)
	must.True(t, rctx.DryRun)
}

// TestJobEndpoint_Validate_RequestContext checks the same for a validation,
// which also writes nothing.
func TestJobEndpoint_Validate_RequestContext(t *testing.T) {
	ci.Parallel(t)

	s, cleanup := TestServer(t, func(c *Config) { c.NumSchedulers = 0 })
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)

	recorder := &recordingMutator{}
	j := NewJobEndpoints(s, nil)
	j.mutators = append(j.mutators, recorder)

	job := mock.Job()
	var resp structs.JobValidateResponse
	must.NoError(t, j.Validate(&structs.JobValidateRequest{
		Job:          job,
		WriteRequest: structs.WriteRequest{Region: s.Region(), Namespace: job.Namespace},
	}, &resp))

	rctx := recorder.last()
	must.NotNil(t, rctx)
	must.Eq(t, admission.OperationValidate, rctx.Operation)
	must.True(t, rctx.DryRun)
}

// TestJobEndpoint_Validate_MissingJob covers a request with no job at all,
// which used to be a nil dereference in the namespace check.
func TestJobEndpoint_Validate_MissingJob(t *testing.T) {
	ci.Parallel(t)

	s, cleanup := TestServer(t, func(c *Config) { c.NumSchedulers = 0 })
	defer cleanup()
	codec := rpcClient(t, s)
	testutil.WaitForLeader(t, s.RPC)

	var resp structs.JobValidateResponse
	err := msgpackrpc.CallWithCodec(codec, "Job.Validate", &structs.JobValidateRequest{
		WriteRequest: structs.WriteRequest{Region: s.Region(), Namespace: structs.DefaultNamespace},
	}, &resp)
	must.ErrorContains(t, err, "missing job for validation")

	code, _, ok := structs.CodeFromRPCCodedErr(err)
	must.True(t, ok)
	must.Eq(t, http.StatusBadRequest, code)
}

// TestJobEndpoint_Register_PreserveCountsReachesTheControllers checks that the
// counts a caller asked to keep are on the job the controllers and the
// validators see, rather than the counts the caller submitted and the server
// was always going to throw away.
func TestJobEndpoint_Register_PreserveCountsReachesTheControllers(t *testing.T) {
	ci.Parallel(t)

	s, cleanup := TestServer(t, func(c *Config) { c.NumSchedulers = 0 })
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)

	stored := mock.Job()
	stored.TaskGroups[0].Count = 3
	must.NoError(t, s.State().UpsertJob(structs.MsgTypeTestSetup, 100, nil, stored))

	recorder := &countRecordingMutator{}
	j := NewJobEndpoints(s, nil)
	j.mutators = append([]jobMutator{recorder}, j.mutators...)

	submitted := stored.Copy()
	submitted.TaskGroups[0].Count = 11
	var resp structs.JobRegisterResponse
	must.NoError(t, j.Register(&structs.JobRegisterRequest{
		Job:            submitted,
		PreserveCounts: true,
		WriteRequest:   structs.WriteRequest{Region: s.Region(), Namespace: stored.Namespace},
	}, &resp))

	must.Eq(t, []int{3}, recorder.counts)

	out, err := s.State().JobByID(nil, stored.Namespace, stored.ID)
	must.NoError(t, err)
	must.Eq(t, 3, out.TaskGroups[0].Count)
}

// TestJobEndpoint_Register_PreserveCountsIsValidated is the behaviour change
// that comes with preserving counts first: a count outside the group's scaling
// policy is now judged on the count that will be stored. A caller whose job
// file is out of date no longer has the submission refused for a count the
// server was going to discard.
func TestJobEndpoint_Register_PreserveCountsIsValidated(t *testing.T) {
	ci.Parallel(t)

	s, cleanup := TestServer(t, func(c *Config) { c.NumSchedulers = 0 })
	defer cleanup()
	codec := rpcClient(t, s)
	testutil.WaitForLeader(t, s.RPC)

	stored := mock.Job()
	stored.TaskGroups[0].Count = 3
	stored.TaskGroups[0].Scaling = (&structs.ScalingPolicy{
		Type:    structs.ScalingPolicyTypeHorizontal,
		Min:     1,
		Max:     5,
		Enabled: true,
	}).TargetTaskGroup(stored, stored.TaskGroups[0])
	write := structs.WriteRequest{Region: s.Region(), Namespace: stored.Namespace}

	var resp structs.JobRegisterResponse
	must.NoError(t, msgpackrpc.CallWithCodec(codec, "Job.Register",
		&structs.JobRegisterRequest{Job: stored, WriteRequest: write}, &resp))

	submitted := stored.Copy()
	submitted.TaskGroups[0].Count = 11

	// Without preserved counts the submitted count is the one that would be
	// stored, and it is refused.
	var refused structs.JobRegisterResponse
	err := msgpackrpc.CallWithCodec(codec, "Job.Register",
		&structs.JobRegisterRequest{Job: submitted.Copy(), WriteRequest: write}, &refused)
	must.ErrorContains(t, err, "must not be greater than maximum count in scaling policy")

	// With preserved counts the stored count is the one that is judged.
	var accepted structs.JobRegisterResponse
	must.NoError(t, msgpackrpc.CallWithCodec(codec, "Job.Register", &structs.JobRegisterRequest{
		Job:            submitted.Copy(),
		PreserveCounts: true,
		WriteRequest:   write,
	}, &accepted))

	out, err := s.State().JobByID(nil, stored.Namespace, stored.ID)
	must.NoError(t, err)
	must.Eq(t, 3, out.TaskGroups[0].Count)
}

// TestJobEndpoint_Register_PreserveCountsConflict covers another submission
// landing while the controllers were running: the counts this request would
// write come from a version that has since been replaced, so it is refused
// rather than quietly scaling the job back.
func TestJobEndpoint_Register_PreserveCountsConflict(t *testing.T) {
	ci.Parallel(t)

	s, cleanup := TestServer(t, func(c *Config) { c.NumSchedulers = 0 })
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)

	stored := mock.Job()
	stored.TaskGroups[0].Count = 3
	must.NoError(t, s.State().UpsertJob(structs.MsgTypeTestSetup, 100, nil, stored))

	j := NewJobEndpoints(s, nil)
	j.mutators = append(j.mutators, &jobBumpingMutator{srv: s, job: stored, index: 200})

	submitted := stored.Copy()
	submitted.TaskGroups[0].Count = 11
	var resp structs.JobRegisterResponse
	err := j.Register(&structs.JobRegisterRequest{
		Job:            submitted,
		PreserveCounts: true,
		WriteRequest:   structs.WriteRequest{Region: s.Region(), Namespace: stored.Namespace},
	}, &resp)

	must.ErrorContains(t, err, "was updated while it was being admitted")
	code, _, ok := structs.CodeFromRPCCodedErr(err)
	must.True(t, ok)
	must.Eq(t, http.StatusConflict, code)
}

// TestJobEndpoint_Register_NoConflictWithoutPreserveCounts checks that a
// submission that did not ask to preserve counts is not held to the stricter
// rule: it carries its own counts and does not care what happened meanwhile.
func TestJobEndpoint_Register_NoConflictWithoutPreserveCounts(t *testing.T) {
	ci.Parallel(t)

	s, cleanup := TestServer(t, func(c *Config) { c.NumSchedulers = 0 })
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)

	stored := mock.Job()
	must.NoError(t, s.State().UpsertJob(structs.MsgTypeTestSetup, 100, nil, stored))

	j := NewJobEndpoints(s, nil)
	j.mutators = append(j.mutators, &jobBumpingMutator{srv: s, job: stored, index: 200})

	var resp structs.JobRegisterResponse
	must.NoError(t, j.Register(&structs.JobRegisterRequest{
		Job:          stored.Copy(),
		WriteRequest: structs.WriteRequest{Region: s.Region(), Namespace: stored.Namespace},
	}, &resp))
}

// TestJobEndpoint_Plan_NamespaceMismatch checks that a plan of a job claiming
// another namespace is refused, as a register of it has always been.
func TestJobEndpoint_Plan_NamespaceMismatch(t *testing.T) {
	ci.Parallel(t)

	s, cleanup := TestServer(t, func(c *Config) { c.NumSchedulers = 0 })
	defer cleanup()
	codec := rpcClient(t, s)
	testutil.WaitForLeader(t, s.RPC)

	job := mock.Job()
	job.Namespace = "somewhere-else"
	var resp structs.JobPlanResponse
	err := msgpackrpc.CallWithCodec(codec, "Job.Plan", &structs.JobPlanRequest{
		Job:          job,
		Diff:         true,
		WriteRequest: structs.WriteRequest{Region: s.Region(), Namespace: structs.DefaultNamespace},
	}, &resp)
	must.ErrorContains(t, err, "mismatched request namespace")
}

// TestJobEndpoint_Plan_ValidatesTheUpdate checks that a plan of a change the
// server would refuse to register is refused too, rather than showing a diff
// for something that cannot happen.
func TestJobEndpoint_Plan_ValidatesTheUpdate(t *testing.T) {
	ci.Parallel(t)

	s, cleanup := TestServer(t, func(c *Config) { c.NumSchedulers = 0 })
	defer cleanup()
	codec := rpcClient(t, s)
	testutil.WaitForLeader(t, s.RPC)

	stored := mock.Job()
	write := structs.WriteRequest{Region: s.Region(), Namespace: stored.Namespace}
	var resp structs.JobRegisterResponse
	must.NoError(t, msgpackrpc.CallWithCodec(codec, "Job.Register",
		&structs.JobRegisterRequest{Job: stored, WriteRequest: write}, &resp))

	batch := mock.BatchJob()
	batch.ID = stored.ID
	batch.Name = stored.Name
	batch.Namespace = stored.Namespace

	var planResp structs.JobPlanResponse
	err := msgpackrpc.CallWithCodec(codec, "Job.Plan", &structs.JobPlanRequest{
		Job:          batch,
		Diff:         true,
		WriteRequest: write,
	}, &planResp)
	must.ErrorContains(t, err, "cannot update job from type")
}

// TestJobEndpoint_Scale_PolicyOverrideNeedsPermission covers a scale request
// that sets PolicyOverride: the flag is carried through to the registration
// the scale commits, so the capability for it is checked as Register does.
func TestJobEndpoint_Scale_PolicyOverrideNeedsPermission(t *testing.T) {
	ci.Parallel(t)

	s, root, cleanup := TestACLServer(t, nil)
	defer cleanup()
	codec := rpcClient(t, s)
	testutil.WaitForLeader(t, s.RPC)
	state := s.fsm.State()

	job := mock.Job()
	must.NoError(t, state.UpsertJob(structs.MsgTypeTestSetup, 1000, nil, job))

	count := int64(2)
	scale := func(token string) error {
		var resp structs.JobRegisterResponse
		return msgpackrpc.CallWithCodec(codec, "Job.Scale", &structs.JobScaleRequest{
			JobID:          job.ID,
			Target:         map[string]string{structs.ScalingTargetGroup: job.TaskGroups[0].Name},
			Count:          &count,
			Message:        "because of the load",
			PolicyOverride: true,
			WriteRequest: structs.WriteRequest{
				Region:    "global",
				Namespace: job.Namespace,
				AuthToken: token,
			},
		}, &resp)
	}

	// A token that may scale but may not override policy is refused.
	scaleOnly := mock.CreatePolicyAndToken(t, state, 1001, "test-scale-only",
		mock.NamespacePolicy(structs.DefaultNamespace, "", []string{acl.NamespaceCapabilityScaleJob}))
	must.ErrorContains(t, scale(scaleOnly.SecretID), "Permission denied")

	// A token that holds the capability is not.
	allowed := mock.CreatePolicyAndToken(t, state, 1003, "test-scale-override",
		mock.NamespacePolicy(structs.DefaultNamespace, "", []string{
			acl.NamespaceCapabilityScaleJob,
			acl.NamespaceCapabilityPolicyOverride,
		}))
	must.NoError(t, scale(allowed.SecretID))

	// As is a management token.
	must.NoError(t, scale(root.SecretID))
}

// TestJobEndpoint_Register_PolicyOverrideIsSettledFirst checks that a caller
// who may not override policy is refused before any controller is asked about
// the job, so that a controller is never consulted about a submission that was
// never going to be accepted and can trust the flag it is given.
func TestJobEndpoint_Register_PolicyOverrideIsSettledFirst(t *testing.T) {
	ci.Parallel(t)

	s, root, cleanup := TestACLServer(t, nil)
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)
	state := s.fsm.State()

	recorder := &recordingMutator{}
	j := NewJobEndpoints(s, nil)
	j.mutators = append(j.mutators, recorder)

	job := mock.Job()
	submitOnly := mock.CreatePolicyAndToken(t, state, 1001, "test-submit-only",
		mock.NamespacePolicy(structs.DefaultNamespace, "", []string{acl.NamespaceCapabilitySubmitJob}))

	register := func(token string, override bool) error {
		var resp structs.JobRegisterResponse
		return j.Register(&structs.JobRegisterRequest{
			Job:            job.Copy(),
			PolicyOverride: override,
			WriteRequest: structs.WriteRequest{
				Region:    s.Region(),
				Namespace: job.Namespace,
				AuthToken: token,
			},
		}, &resp)
	}

	must.ErrorContains(t, register(submitOnly.SecretID, true), "Permission denied")
	must.SliceEmpty(t, recorder.contexts)

	// A caller who holds it has the flag passed on to the controllers, which
	// may therefore treat it as granted.
	must.NoError(t, register(root.SecretID, true))
	must.Len(t, 1, recorder.contexts)
	must.True(t, recorder.last().PolicyOverride)
	must.False(t, recorder.last().ACLsDisabled)
	must.NotNil(t, recorder.last().Identity)
}

// TestJobEndpoint_Register_DisabledRegistrationsStopFirst checks that a
// submission refused because registrations are disabled never reaches a
// controller.
func TestJobEndpoint_Register_DisabledRegistrationsStopFirst(t *testing.T) {
	ci.Parallel(t)

	s, _, cleanup := TestACLServer(t, nil)
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)
	state := s.fsm.State()

	cfg := structs.SchedulerConfiguration{PauseEvalBroker: false, RejectJobRegistration: true}
	must.NoError(t, state.SchedulerSetConfig(1000, &cfg))

	recorder := &recordingMutator{}
	j := NewJobEndpoints(s, nil)
	j.mutators = append(j.mutators, recorder)

	job := mock.Job()
	submitOnly := mock.CreatePolicyAndToken(t, state, 1001, "test-submit",
		mock.NamespacePolicy(structs.DefaultNamespace, "", []string{acl.NamespaceCapabilitySubmitJob}))

	var resp structs.JobRegisterResponse
	err := j.Register(&structs.JobRegisterRequest{
		Job: job,
		WriteRequest: structs.WriteRequest{
			Region:    s.Region(),
			Namespace: job.Namespace,
			AuthToken: submitOnly.SecretID,
		},
	}, &resp)

	must.ErrorIs(t, err, structs.ErrJobRegistrationDisabled)
	must.SliceEmpty(t, recorder.contexts)
}

// withExternalControllers replaces the endpoint's external stage with one that
// runs the given controllers in process. The transport is covered in the
// admission package; what matters here is where the stage sits in the
// pipeline, what the guards do and what the caller is told.
// TestJobEndpoint_RequestContext_WorkloadPolicies checks that a controller is
// told what a workload identity may do and not only which workload it is. The
// policies are attached to the workload's job, so they have to be read from
// state, which only happens when a controller is there to be told.
func TestJobEndpoint_RequestContext_WorkloadPolicies(t *testing.T) {
	ci.Parallel(t)

	s, cleanup := TestServer(t, func(c *Config) { c.NumSchedulers = 0 })
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)

	alloc := mock.Alloc()
	must.NoError(t, s.State().UpsertJob(structs.MsgTypeTestSetup, 10, nil, alloc.Job))
	must.NoError(t, s.State().UpsertAllocs(structs.MsgTypeTestSetup, 11,
		[]*structs.Allocation{alloc}))

	policy := mock.ACLPolicy()
	policy.JobACL = &structs.JobACL{Namespace: alloc.Namespace, JobID: alloc.Job.ID}
	policy.SetHash()
	must.NoError(t, s.State().UpsertACLPolicies(structs.MsgTypeTestSetup, 12,
		[]*structs.ACLPolicy{policy}))

	job := mock.Job()
	args := &structs.JobRegisterRequest{
		Job: job,
		WriteRequest: structs.WriteRequest{
			Region:    s.Region(),
			Namespace: job.Namespace,
		},
	}
	args.SetIdentity(&structs.AuthenticatedIdentity{
		Claims: &structs.IdentityClaims{
			Namespace:    alloc.Namespace,
			JobID:        alloc.Job.ID,
			AllocationID: alloc.ID,
			TaskName:     alloc.Job.TaskGroups[0].Tasks[0].Name,
		},
	})

	j := NewJobEndpoints(s, nil)

	// With no controller configured there is nobody to tell, so the state read
	// does not happen at all.
	rctx, err := j.requestContext(args, admission.OperationRegister, false, false)
	must.NoError(t, err)
	must.SliceEmpty(t, rctx.IdentityPolicies)

	withExternalControllers(t, j, mutatingController("one", ""))
	rctx, err = j.requestContext(args, admission.OperationRegister, false, false)
	must.NoError(t, err)
	must.Eq(t, []string{policy.Name}, rctx.IdentityPolicies)
}

// TestJobEndpoint_RequestContext_WorkloadPoliciesFailClosed checks that a
// workload whose policies cannot be read is not described to a controller as
// holding none, which a controller could read as an unprivileged caller.
func TestJobEndpoint_RequestContext_WorkloadPoliciesFailClosed(t *testing.T) {
	ci.Parallel(t)

	s, cleanup := TestServer(t, func(c *Config) { c.NumSchedulers = 0 })
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)

	job := mock.Job()
	args := &structs.JobRegisterRequest{
		Job: job,
		WriteRequest: structs.WriteRequest{
			Region:    s.Region(),
			Namespace: job.Namespace,
		},
	}
	args.SetIdentity(&structs.AuthenticatedIdentity{
		Claims: &structs.IdentityClaims{
			Namespace:    job.Namespace,
			JobID:        "gone",
			AllocationID: "6b2b4b2a-0000-0000-0000-000000000000",
			TaskName:     "web",
		},
	})

	j := NewJobEndpoints(s, nil)
	withExternalControllers(t, j, mutatingController("one", ""))

	_, err := j.requestContext(args, admission.OperationRegister, false, false)
	must.ErrorContains(t, err, "allocation does not exist")
}

func withExternalControllers(t *testing.T, j *Job, controllers ...*admission.TestController) {
	t.Helper()

	stage := admission.TestStage(testlog.HCLogger(t), controllers...)
	for i, mutator := range j.mutators {
		if mutator == j.external {
			j.mutators[i] = stage
		}
	}
	j.external = stage
}

func mutatingController(name, patch string, warnings ...string) *admission.TestController {
	return &admission.TestController{
		ControllerName: name,
		Roles:          []string{protocol.RoleMutate},
		MutateFunc: func(context.Context, *proto.MutateRequest) (*proto.MutateResponse, error) {
			return &proto.MutateResponse{Patch: []byte(patch), Warnings: warnings}, nil
		},
	}
}

func refusingController(name, code, message string) *admission.TestController {
	return &admission.TestController{
		ControllerName: name,
		Roles:          []string{protocol.RoleValidate},
		ValidateFunc: func(context.Context, *proto.ValidateRequest) (*proto.ValidateResponse, error) {
			return &proto.ValidateResponse{
				Violations: []*proto.Violation{{Code: code, Message: message}},
			}, nil
		},
	}
}

// TestJobEndpoint_Register_ControllerMutatesTheJob checks that what a
// controller asked for is what gets stored, and that the caller is told what
// the controller had to say.
func TestJobEndpoint_Register_ControllerMutatesTheJob(t *testing.T) {
	ci.Parallel(t)

	s, cleanup := TestServer(t, func(c *Config) { c.NumSchedulers = 0 })
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)

	j := NewJobEndpoints(s, nil)
	withExternalControllers(t, j, mutatingController("labeller",
		`[{"op":"add","path":"/Meta/owner","value":"platform"}]`,
		"the image tag is not pinned"))

	job := mock.Job()
	var resp structs.JobRegisterResponse
	must.NoError(t, j.Register(&structs.JobRegisterRequest{
		Job:          job,
		WriteRequest: structs.WriteRequest{Region: s.Region(), Namespace: job.Namespace},
	}, &resp))

	must.StrContains(t, resp.Warnings, "labeller: the image tag is not pinned")

	out, err := s.State().JobByID(nil, job.Namespace, job.ID)
	must.NoError(t, err)
	must.Eq(t, "platform", out.Meta["owner"])
}

// TestJobEndpoint_Register_BuiltInMutatorsRunAfterControllers checks the point
// of putting the controllers early: a group a controller added still gets the
// implicit identities, constraints and canonicalisation that Wander itself
// needs, so a controller cannot leave the server with a job it cannot schedule.
func TestJobEndpoint_Register_BuiltInMutatorsRunAfterControllers(t *testing.T) {
	ci.Parallel(t)

	s, cleanup := TestServer(t, func(c *Config) { c.NumSchedulers = 0 })
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)

	j := NewJobEndpoints(s, nil)
	// A service with no provider set: the canonicalizer fills it in, and the
	// implied-constraints hook adds the constraint that service needs.
	withExternalControllers(t, j, mutatingController("services", `[
		{"op":"add","path":"/TaskGroups/0/Services","value":[
			{"Name":"added-by-a-controller","PortLabel":"http"}
		]}
	]`))

	job := mock.Job()
	var resp structs.JobRegisterResponse
	must.NoError(t, j.Register(&structs.JobRegisterRequest{
		Job:          job,
		WriteRequest: structs.WriteRequest{Region: s.Region(), Namespace: job.Namespace},
	}, &resp))

	out, err := s.State().JobByID(nil, job.Namespace, job.ID)
	must.NoError(t, err)
	must.SliceLen(t, 1, out.TaskGroups[0].Services)
	service := out.TaskGroups[0].Services[0]
	must.Eq(t, "added-by-a-controller", service.Name)

	// The canonicalizer ran over the controller's work.
	must.NotEq(t, "", service.Provider)
	must.NotEq(t, "", service.AddressMode)
	must.NotEq(t, "", service.OnUpdate)
}

// TestJobEndpoint_Register_ControllerRefusesTheJob checks that a refusal is
// answered as the caller's problem, with every reason at once.
func TestJobEndpoint_Register_ControllerRefusesTheJob(t *testing.T) {
	ci.Parallel(t)

	s, cleanup := TestServer(t, func(c *Config) { c.NumSchedulers = 0 })
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)

	j := NewJobEndpoints(s, nil)
	withExternalControllers(t, j,
		refusingController("images", "image.untrusted", "the image is not from the company registry"),
		refusingController("labels", "meta.owner_missing", "the job has no owner"))

	job := mock.Job()
	var resp structs.JobRegisterResponse
	err := j.Register(&structs.JobRegisterRequest{
		Job:          job,
		WriteRequest: structs.WriteRequest{Region: s.Region(), Namespace: job.Namespace},
	}, &resp)

	must.ErrorContains(t, err, "image.untrusted")
	must.ErrorContains(t, err, "meta.owner_missing")

	code, _, ok := structs.CodeFromRPCCodedErr(err)
	must.True(t, ok)
	must.Eq(t, http.StatusBadRequest, code)

	// Nothing was written.
	out, lookupErr := s.State().JobByID(nil, job.Namespace, job.ID)
	must.NoError(t, lookupErr)
	must.Nil(t, out)
}

// TestJobEndpoint_Register_ControllerUnavailable checks that a controller that
// cannot be asked is answered as the operator's problem rather than the
// caller's, and names the controller.
func TestJobEndpoint_Register_ControllerUnavailable(t *testing.T) {
	ci.Parallel(t)

	s, cleanup := TestServer(t, func(c *Config) { c.NumSchedulers = 0 })
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)

	j := NewJobEndpoints(s, nil)
	withExternalControllers(t, j, &admission.TestController{
		ControllerName: "broken",
		Roles:          []string{protocol.RoleMutate},
		MutateFunc: func(context.Context, *proto.MutateRequest) (*proto.MutateResponse, error) {
			return nil, errors.New("the controller is not running")
		},
	})

	job := mock.Job()
	var resp structs.JobRegisterResponse
	err := j.Register(&structs.JobRegisterRequest{
		Job:          job,
		WriteRequest: structs.WriteRequest{Region: s.Region(), Namespace: job.Namespace},
	}, &resp)

	must.ErrorContains(t, err, "broken")
	code, _, ok := structs.CodeFromRPCCodedErr(err)
	must.True(t, ok)
	must.Eq(t, http.StatusInternalServerError, code)
}

// TestJobEndpoint_Register_ControllerCannotChangeTheJobsIdentity is the guard
// seen from the endpoint: a controller that tries to move a job to another
// namespace has the submission refused, and nothing is written anywhere.
func TestJobEndpoint_Register_ControllerCannotChangeTheJobsIdentity(t *testing.T) {
	ci.Parallel(t)

	s, cleanup := TestServer(t, func(c *Config) { c.NumSchedulers = 0 })
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)

	cases := []struct {
		name  string
		patch string
		want  string
	}{
		{
			name:  "the namespace",
			patch: `[{"op":"replace","path":"/Namespace","value":"elsewhere"}]`,
			want:  "changes Namespace",
		},
		{
			name:  "the job id",
			patch: `[{"op":"replace","path":"/ID","value":"someone-elses-job"}]`,
			want:  "changes ID",
		},
		{
			name:  "the whole document",
			patch: `[{"op":"replace","path":"","value":{}}]`,
			want:  "addresses the whole job",
		},
		{
			name:  "moving the job id somewhere else",
			patch: `[{"op":"move","from":"/ID","path":"/Name"}]`,
			want:  "changes ID",
		},
		{
			name:  "leaving a null task group",
			patch: `[{"op":"add","path":"/TaskGroups/0","value":null}]`,
			want:  "is null",
		},
	}

	for _, tc := range cases {
		// Not parallel: the subtests share the server above, which the parent
		// tears down as soon as it returns.
		t.Run(tc.name, func(t *testing.T) {
			j := NewJobEndpoints(s, nil)
			withExternalControllers(t, j, mutatingController("naughty", tc.patch))

			job := mock.Job()
			job.ID = uuid.Generate()
			var resp structs.JobRegisterResponse
			err := j.Register(&structs.JobRegisterRequest{
				Job:          job,
				WriteRequest: structs.WriteRequest{Region: s.Region(), Namespace: job.Namespace},
			}, &resp)

			must.ErrorContains(t, err, tc.want)
			code, _, ok := structs.CodeFromRPCCodedErr(err)
			must.True(t, ok)
			must.Eq(t, http.StatusBadRequest, code)

			out, lookupErr := s.State().JobByID(nil, job.Namespace, job.ID)
			must.NoError(t, lookupErr)
			must.Nil(t, out)
		})
	}
}

// TestJobEndpoint_Register_EmptyPatchChangesNothing checks that a controller
// that asks for no change leaves the job exactly as the server built it. The
// round trip through api.Job is not lossless, so a job that went through it
// would differ even though nothing was asked for.
func TestJobEndpoint_Register_EmptyPatchChangesNothing(t *testing.T) {
	ci.Parallel(t)

	s, cleanup := TestServer(t, func(c *Config) { c.NumSchedulers = 0 })
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)

	job := mock.Job()
	write := structs.WriteRequest{Region: s.Region(), Namespace: job.Namespace}

	plain := NewJobEndpoints(s, nil)
	var first structs.JobRegisterResponse
	must.NoError(t, plain.Register(&structs.JobRegisterRequest{Job: job.Copy(), WriteRequest: write}, &first))

	stored, err := s.State().JobByID(nil, job.Namespace, job.ID)
	must.NoError(t, err)

	// Submitting the same job again through a controller that asks for nothing
	// must leave the specification unchanged, so no new version is written.
	withController := NewJobEndpoints(s, nil)
	withExternalControllers(t, withController, mutatingController("quiet", `[]`))

	var second structs.JobRegisterResponse
	must.NoError(t, withController.Register(
		&structs.JobRegisterRequest{Job: job.Copy(), WriteRequest: write}, &second))

	after, err := s.State().JobByID(nil, job.Namespace, job.ID)
	must.NoError(t, err)
	must.Eq(t, stored.Version, after.Version,
		must.Sprint("an empty patch wrote a new job version"))
	must.False(t, stored.SpecChanged(after))
}

// TestJobEndpoint_Register_BuiltInValidationComesFirst checks that the
// operator's controllers are not asked about a job Wander itself will not
// accept: a controller would otherwise be blamed for a job that was invalid to
// begin with.
func TestJobEndpoint_Register_BuiltInValidationComesFirst(t *testing.T) {
	ci.Parallel(t)

	s, cleanup := TestServer(t, func(c *Config) { c.NumSchedulers = 0 })
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)

	controller := refusingController("strict", "nope", "no")
	j := NewJobEndpoints(s, nil)
	withExternalControllers(t, j, controller)

	job := mock.Job()
	job.TaskGroups[0].Tasks[0].Driver = ""

	var resp structs.JobRegisterResponse
	err := j.Register(&structs.JobRegisterRequest{
		Job:          job,
		WriteRequest: structs.WriteRequest{Region: s.Region(), Namespace: job.Namespace},
	}, &resp)

	must.ErrorContains(t, err, "driver")
	must.StrNotContains(t, err.Error(), "nope")
	must.Eq(t, 0, controller.Validations)
}

// TestJobEndpoint_Validate_ControllersNeedSubmitJob checks that a caller who
// may read a job but not submit it is not told the operator's rules, and is
// told that they were not applied.
func TestJobEndpoint_Validate_ControllersNeedSubmitJob(t *testing.T) {
	ci.Parallel(t)

	s, root, cleanup := TestACLServer(t, nil)
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)
	state := s.fsm.State()

	controller := refusingController("strict", "nope", "the job is not allowed")
	j := NewJobEndpoints(s, nil)
	withExternalControllers(t, j, controller)

	job := mock.Job()
	readOnly := mock.CreatePolicyAndToken(t, state, 1001, "test-read-only",
		mock.NamespacePolicy(structs.DefaultNamespace, "", []string{acl.NamespaceCapabilityReadJob}))

	var readResp structs.JobValidateResponse
	must.NoError(t, j.Validate(&structs.JobValidateRequest{
		Job: job.Copy(),
		WriteRequest: structs.WriteRequest{
			Region: s.Region(), Namespace: job.Namespace, AuthToken: readOnly.SecretID,
		},
	}, &readResp))

	must.Eq(t, 0, controller.Validations)
	must.SliceEmpty(t, readResp.ValidationErrors)
	must.StrContains(t, readResp.Warnings, "may read jobs but not submit them")

	// A caller who may submit is told what the controllers think.
	var submitResp structs.JobValidateResponse
	must.NoError(t, j.Validate(&structs.JobValidateRequest{
		Job: job.Copy(),
		WriteRequest: structs.WriteRequest{
			Region: s.Region(), Namespace: job.Namespace, AuthToken: root.SecretID,
		},
	}, &submitResp))

	must.Eq(t, 1, controller.Validations)
	must.SliceContainsSubset(t, submitResp.ValidationErrors,
		[]string{"strict: nope: the job is not allowed"})
}

// TestJobEndpoint_Validate_ControllerUnavailableIsAnError checks that
// Job.Validate keeps its shape for a refusal but answers a controller that
// could not be asked as an error on the request: a clean validation result
// would otherwise mean the rules had been applied when they had not.
func TestJobEndpoint_Validate_ControllerUnavailableIsAnError(t *testing.T) {
	ci.Parallel(t)

	s, cleanup := TestServer(t, func(c *Config) { c.NumSchedulers = 0 })
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)

	j := NewJobEndpoints(s, nil)
	withExternalControllers(t, j, &admission.TestController{
		ControllerName: "broken",
		Roles:          []string{protocol.RoleValidate},
		ValidateFunc: func(context.Context, *proto.ValidateRequest) (*proto.ValidateResponse, error) {
			return nil, errors.New("the controller is not running")
		},
	})

	job := mock.Job()
	var resp structs.JobValidateResponse
	err := j.Validate(&structs.JobValidateRequest{
		Job:          job,
		WriteRequest: structs.WriteRequest{Region: s.Region(), Namespace: job.Namespace},
	}, &resp)

	must.ErrorContains(t, err, "broken")
	code, _, ok := structs.CodeFromRPCCodedErr(err)
	must.True(t, ok)
	must.Eq(t, http.StatusInternalServerError, code)
}

// TestJobEndpoint_Plan_ControllersRunOnADryRun checks that a plan is answered
// by the same rules as the submission it stands for, so an operator is not
// surprised at submission time.
func TestJobEndpoint_Plan_ControllersRunOnADryRun(t *testing.T) {
	ci.Parallel(t)

	s, cleanup := TestServer(t, func(c *Config) { c.NumSchedulers = 0 })
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)

	controller := refusingController("strict", "nope", "the job is not allowed")
	j := NewJobEndpoints(s, nil)
	withExternalControllers(t, j, controller)

	job := mock.Job()
	var resp structs.JobPlanResponse
	err := j.Plan(&structs.JobPlanRequest{
		Job:          job,
		Diff:         true,
		WriteRequest: structs.WriteRequest{Region: s.Region(), Namespace: job.Namespace},
	}, &resp)

	must.ErrorContains(t, err, "nope")
	must.Eq(t, 1, controller.Validations)
	must.True(t, controller.LastRequest.GetContext().GetDryRun())
}

// warningController takes every operation and only ever has advice.
func warningController(name string, warnings ...string) *admission.TestController {
	return &admission.TestController{
		ControllerName: name,
		Roles:          []string{protocol.RoleValidate},
		ValidateFunc: func(context.Context, *proto.ValidateRequest) (*proto.ValidateResponse, error) {
			return &proto.ValidateResponse{Warnings: warnings}, nil
		},
	}
}

// scalableJob is a job in the state store with a group that can be scaled.
func scalableJob(t *testing.T, s *Server) *structs.Job {
	t.Helper()

	job := mock.Job()
	must.NoError(t, s.State().UpsertJob(structs.MsgTypeTestSetup, 1000, nil, job))
	return job
}

// scaleRequest asks for a count on the job's first group, or for none at all
// when count is nil.
func scaleRequest(s *Server, job *structs.Job, count *int64) *structs.JobScaleRequest {
	return &structs.JobScaleRequest{
		JobID:  job.ID,
		Target: map[string]string{structs.ScalingTargetGroup: job.TaskGroups[0].Name},
		Count:  count,
		Meta:   map[string]any{"why": "the queue grew"},
		WriteRequest: structs.WriteRequest{
			Region:    s.Region(),
			Namespace: job.Namespace,
		},
	}
}

// TestJobEndpoint_Scale_ControllersSeeTheCandidate checks that a controller is
// shown the job with the new count on it, told what the scale asked for, and
// that its advice reaches the caller.
func TestJobEndpoint_Scale_ControllersSeeTheCandidate(t *testing.T) {
	ci.Parallel(t)

	s, cleanup := TestServer(t, func(c *Config) { c.NumSchedulers = 0 })
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)

	j := NewJobEndpoints(s, nil)
	controller := warningController("quota", "the group is close to its quota")
	withExternalControllers(t, j, controller)

	job := scalableJob(t, s)
	previous := int64(job.TaskGroups[0].Count)

	var resp structs.JobRegisterResponse
	must.NoError(t, j.Scale(scaleRequest(s, job, pointer.Of(previous+3)), &resp))

	must.Eq(t, 1, controller.Validations)
	must.StrContains(t, resp.Warnings, "quota: the group is close to its quota")

	request := controller.LastRequest
	must.Eq(t, protocol.OperationScale, request.GetOperation())

	// The job the controller saw carries the count the scale asked for, not
	// the one the cluster is running.
	var seen api.Job
	must.NoError(t, json.Unmarshal(request.GetJobJson(), &seen))
	must.Eq(t, int(previous+3), *seen.TaskGroups[0].Count)

	// The stored version is sent alongside, so a controller can tell which way
	// the count moved without trusting the details alone.
	var stored api.Job
	must.NoError(t, json.Unmarshal(request.GetExistingJobJson(), &stored))
	must.Eq(t, int(previous), *stored.TaskGroups[0].Count)

	groups := request.GetScale().GetGroups()
	must.SliceLen(t, 1, groups)
	must.Eq(t, job.TaskGroups[0].Name, groups[0].GetGroup())
	must.Eq(t, previous, groups[0].GetPreviousCount())
	must.Eq(t, previous+3, groups[0].GetCount())
	must.StrContains(t, string(request.GetScale().GetMetaJson()), "the queue grew")

	// And the scale went through.
	out, err := s.State().JobByID(nil, job.Namespace, job.ID)
	must.NoError(t, err)
	must.Eq(t, int(previous+3), out.TaskGroups[0].Count)
}

// TestJobEndpoint_Scale_ControllerRefusesTheScale checks that a refusal stops
// the scale before it reaches Raft.
func TestJobEndpoint_Scale_ControllerRefusesTheScale(t *testing.T) {
	ci.Parallel(t)

	s, cleanup := TestServer(t, func(c *Config) { c.NumSchedulers = 0 })
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)

	j := NewJobEndpoints(s, nil)
	withExternalControllers(t, j,
		refusingController("hours", "org.no_scaling_at_night", "not outside office hours"))

	job := scalableJob(t, s)
	previous := job.TaskGroups[0].Count

	var resp structs.JobRegisterResponse
	err := j.Scale(scaleRequest(s, job, pointer.Of(int64(previous+1))), &resp)
	must.ErrorContains(t, err, "org.no_scaling_at_night")
	must.ErrorContains(t, err, "not outside office hours")

	code, _, ok := structs.CodeFromRPCCodedErr(err)
	must.True(t, ok)
	must.Eq(t, http.StatusBadRequest, code)

	out, err := s.State().JobByID(nil, job.Namespace, job.ID)
	must.NoError(t, err)
	must.Eq(t, previous, out.TaskGroups[0].Count)
}

// TestJobEndpoint_Scale_NoCountSkipsTheControllers checks that a scale request
// that only records an event does not ask anybody: there is no candidate job
// to show, because nothing about the job changes.
func TestJobEndpoint_Scale_NoCountSkipsTheControllers(t *testing.T) {
	ci.Parallel(t)

	s, cleanup := TestServer(t, func(c *Config) { c.NumSchedulers = 0 })
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)

	j := NewJobEndpoints(s, nil)
	controller := refusingController("hours", "org.refused", "never")
	withExternalControllers(t, j, controller)

	job := scalableJob(t, s)

	var resp structs.JobRegisterResponse
	must.NoError(t, j.Scale(scaleRequest(s, job, nil), &resp))
	must.Eq(t, 0, controller.Validations)
	must.Eq(t, "", resp.Warnings)
}

// TestJobEndpoint_Scale_MutatorsAreNotRun checks that a controller holding
// only the mutate role is left out of a scale: the count is the only thing the
// request asked to change, and a patch here would change a stored job behind
// the operator's back.
func TestJobEndpoint_Scale_MutatorsAreNotRun(t *testing.T) {
	ci.Parallel(t)

	s, cleanup := TestServer(t, func(c *Config) { c.NumSchedulers = 0 })
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)

	j := NewJobEndpoints(s, nil)
	controller := mutatingController("labeller",
		`[{"op":"add","path":"/Meta/patched","value":"yes"}]`)
	withExternalControllers(t, j, controller)

	job := scalableJob(t, s)
	previous := job.TaskGroups[0].Count

	var resp structs.JobRegisterResponse
	must.NoError(t, j.Scale(scaleRequest(s, job, pointer.Of(int64(previous+1))), &resp))

	must.Eq(t, 0, controller.Mutations)
	out, err := s.State().JobByID(nil, job.Namespace, job.ID)
	must.NoError(t, err)
	must.Eq(t, "", out.Meta["patched"])
}

// TestJobEndpoint_Scale_OperationIsHonoured checks that a controller that did
// not list scale among its operations is not asked about one.
func TestJobEndpoint_Scale_OperationIsHonoured(t *testing.T) {
	ci.Parallel(t)

	s, cleanup := TestServer(t, func(c *Config) { c.NumSchedulers = 0 })
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)

	j := NewJobEndpoints(s, nil)
	controller := refusingController("registers-only", "org.refused", "never")
	controller.Operations = []string{protocol.OperationRegister}
	withExternalControllers(t, j, controller)

	job := scalableJob(t, s)
	previous := job.TaskGroups[0].Count

	var resp structs.JobRegisterResponse
	must.NoError(t, j.Scale(scaleRequest(s, job, pointer.Of(int64(previous+1))), &resp))
	must.Eq(t, 0, controller.Validations)
}

// parameterizedJob is a dispatchable job in the state store.
func parameterizedJob(t *testing.T, s *Server) *structs.Job {
	t.Helper()

	job := mock.BatchJob()
	job.ParameterizedJob = &structs.ParameterizedJobConfig{
		Payload:      structs.DispatchPayloadOptional,
		MetaOptional: []string{"owner"},
	}
	must.NoError(t, s.State().UpsertJob(structs.MsgTypeTestSetup, 1000, nil, job))
	return job
}

// TestJobEndpoint_Dispatch_ControllersSeeTheChild checks that a controller is
// shown the child job as Wander derived it, with the dispatch details beside
// it, and that its advice reaches the caller.
func TestJobEndpoint_Dispatch_ControllersSeeTheChild(t *testing.T) {
	ci.Parallel(t)

	s, cleanup := TestServer(t, func(c *Config) { c.NumSchedulers = 0 })
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)

	j := NewJobEndpoints(s, nil)
	controller := warningController("payloads", "the payload is larger than usual")
	withExternalControllers(t, j, controller)

	parent := parameterizedJob(t, s)
	payload := []byte("the input data")

	var resp structs.JobDispatchResponse
	must.NoError(t, j.Dispatch(&structs.JobDispatchRequest{
		JobID:   parent.ID,
		Payload: payload,
		Meta:    map[string]string{"owner": "platform"},
		WriteRequest: structs.WriteRequest{
			Region:    s.Region(),
			Namespace: parent.Namespace,
		},
	}, &resp))

	must.Eq(t, 1, controller.Validations)
	must.StrContains(t, resp.Warnings, "payloads: the payload is larger than usual")

	request := controller.LastRequest
	must.Eq(t, protocol.OperationDispatch, request.GetOperation())
	must.Eq(t, parent.ID, request.GetDispatch().GetParentJobId())
	must.Eq(t, int64(len(payload)), request.GetDispatch().GetPayloadSize())
	must.Eq(t, "platform", request.GetDispatch().GetMeta()["owner"])

	// The child has already been given its own identity and its parent's meta
	// when the controller sees it, so a controller reads the job the cluster
	// would actually run.
	var seen api.Job
	must.NoError(t, json.Unmarshal(request.GetJobJson(), &seen))
	must.Eq(t, resp.DispatchedJobID, *seen.ID)
	must.Eq(t, parent.ID, *seen.ParentID)
	must.Eq(t, "platform", seen.Meta["owner"])

	// The child has no previous version of its own.
	must.SliceEmpty(t, request.GetExistingJobJson())
}

// TestJobEndpoint_Dispatch_ControllerRefusesTheChild checks that a refusal
// stops the dispatch before it reaches Raft.
func TestJobEndpoint_Dispatch_ControllerRefusesTheChild(t *testing.T) {
	ci.Parallel(t)

	s, cleanup := TestServer(t, func(c *Config) { c.NumSchedulers = 0 })
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)

	j := NewJobEndpoints(s, nil)
	withExternalControllers(t, j,
		refusingController("meta", "org.owner_required", "every child needs an owner"))

	parent := parameterizedJob(t, s)

	var resp structs.JobDispatchResponse
	err := j.Dispatch(&structs.JobDispatchRequest{
		JobID: parent.ID,
		WriteRequest: structs.WriteRequest{
			Region:    s.Region(),
			Namespace: parent.Namespace,
		},
	}, &resp)
	must.ErrorContains(t, err, "org.owner_required")

	code, _, ok := structs.CodeFromRPCCodedErr(err)
	must.True(t, ok)
	must.Eq(t, http.StatusBadRequest, code)
	must.Eq(t, "", resp.DispatchedJobID)

	// No child was written.
	children, err := s.State().JobsByIDPrefix(nil, parent.Namespace, parent.ID)
	must.NoError(t, err)
	for raw := children.Next(); raw != nil; raw = children.Next() {
		must.Eq(t, "", raw.(*structs.Job).ParentID)
	}
}

// TestJobEndpoint_Dispatch_MutatorsAreNotRun checks that a controller holding
// only the mutate role is left out of a dispatch: a patch on a child could not
// be told apart from one on the parent that was already admitted.
func TestJobEndpoint_Dispatch_MutatorsAreNotRun(t *testing.T) {
	ci.Parallel(t)

	s, cleanup := TestServer(t, func(c *Config) { c.NumSchedulers = 0 })
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)

	j := NewJobEndpoints(s, nil)
	controller := mutatingController("labeller",
		`[{"op":"add","path":"/Meta/patched","value":"yes"}]`)
	withExternalControllers(t, j, controller)

	parent := parameterizedJob(t, s)

	var resp structs.JobDispatchResponse
	must.NoError(t, j.Dispatch(&structs.JobDispatchRequest{
		JobID: parent.ID,
		WriteRequest: structs.WriteRequest{
			Region:    s.Region(),
			Namespace: parent.Namespace,
		},
	}, &resp))

	must.Eq(t, 0, controller.Mutations)
	out, err := s.State().JobByID(nil, parent.Namespace, resp.DispatchedJobID)
	must.NoError(t, err)
	must.Eq(t, "", out.Meta["patched"])
}

// TestJobEndpoint_Dispatch_OperationIsHonoured checks that a controller that
// did not list dispatch among its operations is not asked about one.
func TestJobEndpoint_Dispatch_OperationIsHonoured(t *testing.T) {
	ci.Parallel(t)

	s, cleanup := TestServer(t, func(c *Config) { c.NumSchedulers = 0 })
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)

	j := NewJobEndpoints(s, nil)
	controller := refusingController("registers-only", "org.refused", "never")
	controller.Operations = []string{protocol.OperationRegister}
	withExternalControllers(t, j, controller)

	parent := parameterizedJob(t, s)

	var resp structs.JobDispatchResponse
	must.NoError(t, j.Dispatch(&structs.JobDispatchRequest{
		JobID: parent.ID,
		WriteRequest: structs.WriteRequest{
			Region:    s.Region(),
			Namespace: parent.Namespace,
		},
	}, &resp))
	must.Eq(t, 0, controller.Validations)
	must.NotEq(t, "", resp.DispatchedJobID)
}
