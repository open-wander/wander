// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package nomad

import (
	"net/http"
	"testing"

	msgpackrpc "github.com/hashicorp/net-rpc-msgpackrpc"
	"github.com/shoenig/test/must"

	"github.com/open-wander/wander/acl"
	"github.com/open-wander/wander/ci"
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
