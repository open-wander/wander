// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package admission

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/shoenig/test/must"

	protocol "github.com/open-wander/wander/admission"
	"github.com/open-wander/wander/admission/proto"
	api "github.com/open-wander/wander/api"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/nomad/structs/config"
)

func patching(patch string, warnings ...string) func(context.Context, *proto.MutateRequest) (*proto.MutateResponse, error) {
	return func(context.Context, *proto.MutateRequest) (*proto.MutateResponse, error) {
		return &proto.MutateResponse{Patch: []byte(patch), Warnings: warnings}, nil
	}
}

func refusing(code, message string) func(context.Context, *proto.ValidateRequest) (*proto.ValidateResponse, error) {
	return func(context.Context, *proto.ValidateRequest) (*proto.ValidateResponse, error) {
		return &proto.ValidateResponse{
			Violations: []*proto.Violation{{Code: code, Message: message}},
		}, nil
	}
}

func failing(err error) func(context.Context, *proto.MutateRequest) (*proto.MutateResponse, error) {
	return func(context.Context, *proto.MutateRequest) (*proto.MutateResponse, error) {
		return nil, err
	}
}

func registerContext() *RequestContext {
	return &RequestContext{
		RequestID:    "a-request",
		Operation:    OperationRegister,
		Namespace:    structs.DefaultNamespace,
		Region:       "global",
		ACLsDisabled: true,
	}
}

func TestStage_Disabled(t *testing.T) {
	ci.Parallel(t)

	var stage *Stage
	must.False(t, stage.Enabled())

	stage = TestStage(testLogger(t))
	must.False(t, stage.Enabled())

	job := mock.Job()
	out, warnings, err := stage.Mutate(registerContext(), job)
	must.NoError(t, err)
	must.SliceEmpty(t, warnings)
	must.True(t, out == job)

	warnings, err = stage.Validate(registerContext(), job)
	must.NoError(t, err)
	must.SliceEmpty(t, warnings)
}

// TestStage_MutatorsRunInOrder checks that each controller sees the job as the
// one before it left it, which is what lets an operator reason about a chain.
func TestStage_MutatorsRunInOrder(t *testing.T) {
	ci.Parallel(t)

	first := &TestController{
		ControllerName: "first",
		Roles:          []string{protocol.RoleMutate},
		MutateFunc:     patching(`[{"op":"add","path":"/Meta","value":{"order":"first"}}]`),
	}
	second := &TestController{
		ControllerName: "second",
		Roles:          []string{protocol.RoleMutate},
		MutateFunc: func(_ context.Context, req *proto.MutateRequest) (*proto.MutateResponse, error) {
			var job api.Job
			if err := json.Unmarshal(req.GetAdmission().GetJobJson(), &job); err != nil {
				return nil, err
			}
			// It must see what the first controller did.
			if job.Meta["order"] != "first" {
				return nil, errors.New("the second controller did not see the first one's change")
			}
			return &proto.MutateResponse{
				Patch: []byte(`[{"op":"replace","path":"/Meta/order","value":"second"}]`),
			}, nil
		},
	}

	stage := TestStage(testLogger(t), first, second)
	must.True(t, stage.Enabled())

	job := mock.Job()
	job.Canonicalize()
	out, warnings, err := stage.Mutate(registerContext(), job)
	must.NoError(t, err)
	must.SliceEmpty(t, warnings)
	must.Eq(t, "second", out.Meta["order"])
	must.Eq(t, 1, first.Mutations)
	must.Eq(t, 1, second.Mutations)
}

// TestStage_RequestDescribesTheJobAndTheCaller covers what a controller is
// told, which is the whole of its input.
func TestStage_RequestDescribesTheJobAndTheCaller(t *testing.T) {
	ci.Parallel(t)

	controller := &TestController{ControllerName: "nosy"}
	stage := TestStage(testLogger(t), controller)

	existing := mock.Job()
	existing.Canonicalize()
	existing.Priority = 11

	job := mock.Job()
	job.Canonicalize()

	rctx := registerContext()
	rctx.ACLsDisabled = false
	rctx.PolicyOverride = true
	rctx.ExistingJob = existing
	rctx.Identity = &structs.AuthenticatedIdentity{ACLToken: &structs.ACLToken{
		AccessorID: "an-accessor",
		Name:       "deployer",
		Type:       structs.ACLClientToken,
		Policies:   []string{"deploy"},
		Roles:      []*structs.ACLTokenRoleLink{{ID: "a-role-id", Name: "release-engineer"}},
	}}

	_, _, err := stage.Mutate(rctx, job)
	must.NoError(t, err)

	request := controller.LastRequest
	must.NotNil(t, request)
	must.Eq(t, "a-request", request.GetRequestId())
	must.Eq(t, protocol.ObjectKindJob, request.GetObjectKind())
	must.Eq(t, OperationRegister, request.GetOperation())

	var sent api.Job
	must.NoError(t, json.Unmarshal(request.GetJobJson(), &sent))
	must.Eq(t, job.ID, *sent.ID)

	var before api.Job
	must.NoError(t, json.Unmarshal(request.GetExistingJobJson(), &before))
	must.Eq(t, 11, *before.Priority)

	context := request.GetContext()
	must.Eq(t, structs.DefaultNamespace, context.GetNamespace())
	must.Eq(t, "global", context.GetRegion())
	must.False(t, context.GetDryRun())
	must.True(t, context.GetPolicyOverride())

	token := context.GetAclToken()
	must.NotNil(t, token)
	must.Eq(t, "an-accessor", token.GetAccessorId())
	must.Eq(t, "deployer", token.GetName())
	must.Eq(t, []string{"deploy"}, token.GetPolicies())
	must.Eq(t, []string{"release-engineer"}, token.GetRoles())

	// A controller is never told a secret: no secret ID, and the caller's job
	// tokens are taken out of what it is sent.
	must.StrNotContains(t, request.String(), token.GetAccessorId()+"-secret")
}

func TestStage_IdentityKinds(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name  string
		setup func(*RequestContext)
		check func(*testing.T, *proto.RequestContext)
	}{
		{
			name:  "acls are disabled",
			setup: func(r *RequestContext) { r.ACLsDisabled = true },
			check: func(t *testing.T, c *proto.RequestContext) {
				must.NotNil(t, c.GetAclDisabled())
			},
		},
		{
			name: "an acl token",
			setup: func(r *RequestContext) {
				r.Identity = &structs.AuthenticatedIdentity{
					ACLToken: &structs.ACLToken{AccessorID: "an-accessor"},
				}
			},
			check: func(t *testing.T, c *proto.RequestContext) {
				must.Eq(t, "an-accessor", c.GetAclToken().GetAccessorId())
			},
		},
		{
			name: "a workload identity",
			setup: func(r *RequestContext) {
				r.Identity = &structs.AuthenticatedIdentity{
					Claims: &structs.IdentityClaims{
						Namespace:    "default",
						JobID:        "a-job",
						AllocationID: "an-alloc",
						TaskName:     "a-task",
					},
				}
				r.IdentityPolicies = []string{"scale-web"}
			},
			check: func(t *testing.T, c *proto.RequestContext) {
				must.Eq(t, "default", c.GetWorkload().GetNamespace())
				must.Eq(t, "a-job", c.GetWorkload().GetJobId())
				must.Eq(t, "an-alloc", c.GetWorkload().GetAllocId())
				must.Eq(t, "a-task", c.GetWorkload().GetTaskName())
				must.Eq(t, []string{"scale-web"}, c.GetWorkload().GetPolicies())
			},
		},
		{
			name:  "nobody at all",
			setup: func(*RequestContext) {},
			check: func(t *testing.T, c *proto.RequestContext) {
				must.NotNil(t, c.GetAnonymous())
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ci.Parallel(t)

			controller := &TestController{ControllerName: "nosy"}
			stage := TestStage(testLogger(t), controller)

			rctx := registerContext()
			rctx.ACLsDisabled = false
			tc.setup(rctx)

			_, _, err := stage.Mutate(rctx, mock.Job())
			must.NoError(t, err)
			tc.check(t, controller.LastRequest.GetContext())
		})
	}
}

func TestStage_ValidateCollectsEveryViolation(t *testing.T) {
	ci.Parallel(t)

	first := &TestController{
		ControllerName: "images",
		Roles:          []string{protocol.RoleValidate},
		ValidateFunc:   refusing("image.untrusted", "the image is not from the company registry"),
	}
	second := &TestController{
		ControllerName: "labels",
		Roles:          []string{protocol.RoleValidate},
		ValidateFunc:   refusing("meta.owner_missing", "the job has no owner"),
	}
	stage := TestStage(testLogger(t), first, second)

	_, err := stage.Validate(registerContext(), mock.Job())

	var admissionErr *Error
	must.True(t, errors.As(err, &admissionErr))
	must.Len(t, 2, admissionErr.Violations)
	must.Eq(t, 400, admissionErr.StatusCode())
	must.StrContains(t, admissionErr.Error(), "image.untrusted")
	must.StrContains(t, admissionErr.Error(), "meta.owner_missing")

	// Every controller was asked, so a caller is told everything at once.
	must.Eq(t, 1, first.Validations)
	must.Eq(t, 1, second.Validations)
}

func TestStage_FailurePolicy(t *testing.T) {
	ci.Parallel(t)

	unreachable := errors.New("the plugin is not running")

	t.Run("fail stops a mutation", func(t *testing.T) {
		ci.Parallel(t)

		controller := &TestController{
			ControllerName: "broken",
			Roles:          []string{protocol.RoleMutate},
			MutateFunc:     failing(unreachable),
		}
		after := &TestController{
			ControllerName: "after",
			Roles:          []string{protocol.RoleMutate},
			MutateFunc:     patching(`[{"op":"add","path":"/Meta","value":{"ran":"yes"}}]`),
		}
		stage := TestStage(testLogger(t), controller, after)

		out, _, err := stage.Mutate(registerContext(), mock.Job())
		must.Nil(t, out)

		var admissionErr *Error
		must.True(t, errors.As(err, &admissionErr))
		must.Len(t, 1, admissionErr.Failures)
		must.Eq(t, "broken", admissionErr.Failures[0].Controller)
		must.Eq(t, 500, admissionErr.StatusCode())
		must.ErrorIs(t, err, unreachable)

		// The pipeline stopped, so nothing after it ran.
		must.Eq(t, 0, after.Mutations)
	})

	t.Run("ignore warns and carries on", func(t *testing.T) {
		ci.Parallel(t)

		controller := &TestController{
			ControllerName: "broken",
			Policy:         config.AdmissionFailurePolicyIgnore,
			Roles:          []string{protocol.RoleMutate},
			MutateFunc:     failing(unreachable),
		}
		after := &TestController{
			ControllerName: "after",
			Roles:          []string{protocol.RoleMutate},
			MutateFunc:     patching(`[{"op":"add","path":"/Meta","value":{"ran":"yes"}}]`),
		}
		stage := TestStage(testLogger(t), controller, after)

		job := mock.Job()
		job.Canonicalize()
		out, warnings, err := stage.Mutate(registerContext(), job)
		must.NoError(t, err)
		must.Eq(t, "yes", out.Meta["ran"])
		must.Len(t, 1, warnings)
		must.StrContains(t, warnings[0].Error(), `admission controller "broken"`)
		must.StrContains(t, warnings[0].Error(), "ignore")
	})

	t.Run("fail on a validator is a server error", func(t *testing.T) {
		ci.Parallel(t)

		controller := &TestController{
			ControllerName: "broken",
			Roles:          []string{protocol.RoleValidate},
			ValidateFunc: func(context.Context, *proto.ValidateRequest) (*proto.ValidateResponse, error) {
				return nil, unreachable
			},
		}
		other := &TestController{
			ControllerName: "strict",
			Roles:          []string{protocol.RoleValidate},
			ValidateFunc:   refusing("nope", "no"),
		}
		stage := TestStage(testLogger(t), controller, other)

		_, err := stage.Validate(registerContext(), mock.Job())

		var admissionErr *Error
		must.True(t, errors.As(err, &admissionErr))
		must.Len(t, 1, admissionErr.Failures)
		must.Len(t, 1, admissionErr.Violations)

		// A controller that could not be asked is the operator's problem, so it
		// is a server error however many violations came with it.
		must.Eq(t, 500, admissionErr.StatusCode())

		// The other validators still ran, so an operator sees the whole picture.
		must.Eq(t, 1, other.Validations)
	})

	t.Run("ignore on a validator counts as no violations", func(t *testing.T) {
		ci.Parallel(t)

		controller := &TestController{
			ControllerName: "broken",
			Policy:         config.AdmissionFailurePolicyIgnore,
			Roles:          []string{protocol.RoleValidate},
			ValidateFunc: func(context.Context, *proto.ValidateRequest) (*proto.ValidateResponse, error) {
				return nil, unreachable
			},
		}
		stage := TestStage(testLogger(t), controller)

		warnings, err := stage.Validate(registerContext(), mock.Job())
		must.NoError(t, err)
		must.Len(t, 1, warnings)
	})
}

// TestStage_GuardIsNotSubjectToTheFailurePolicy checks that a controller
// cannot have a refused patch treated as a hiccup by setting its policy to
// ignore: the controller answered, and what it asked for is not allowed.
func TestStage_GuardIsNotSubjectToTheFailurePolicy(t *testing.T) {
	ci.Parallel(t)

	controller := &TestController{
		ControllerName: "naughty",
		Policy:         config.AdmissionFailurePolicyIgnore,
		Roles:          []string{protocol.RoleMutate},
		MutateFunc:     patching(`[{"op":"replace","path":"/Namespace","value":"elsewhere"}]`),
	}
	stage := TestStage(testLogger(t), controller)

	out, _, err := stage.Mutate(registerContext(), mock.Job())
	must.Nil(t, out)
	must.ErrorContains(t, err, "changes Namespace")
}

// TestStage_JobTooLargeToSendIsRefused covers a job that does not fit in one
// message to the controller. gRPC would refuse it on the way out, which looks
// like a controller that could not be asked, and a failure policy of "ignore"
// would then let the job through with the operator's rules never applied. The
// refusal has to happen before the call, under either policy.
func TestStage_JobTooLargeToSendIsRefused(t *testing.T) {
	ci.Parallel(t)

	for _, policy := range []string{
		config.AdmissionFailurePolicyFail,
		config.AdmissionFailurePolicyIgnore,
	} {
		t.Run(policy, func(t *testing.T) {
			ci.Parallel(t)

			mutator := &TestController{
				ControllerName: "mutator",
				Policy:         policy,
				Roles:          []string{protocol.RoleMutate},
				MessageSize:    64,
				MutateFunc:     patching(`[{"op":"add","path":"/Meta/patched","value":"yes"}]`),
			}
			validator := &TestController{
				ControllerName: "validator",
				Policy:         policy,
				Roles:          []string{protocol.RoleValidate},
				MessageSize:    64,
			}

			stage := TestStage(testLogger(t), mutator)
			out, _, err := stage.Mutate(registerContext(), mock.Job())
			must.Nil(t, out)
			must.ErrorContains(t, err, "above the max_message_size")
			must.ErrorContains(t, err, CodeJobTooLarge)
			must.Zero(t, mutator.Mutations, must.Sprint("the job was sent anyway"))

			stage = TestStage(testLogger(t), validator)
			_, err = stage.Validate(registerContext(), mock.Job())
			must.ErrorContains(t, err, "above the max_message_size")
			must.Zero(t, validator.Validations, must.Sprint("the job was sent anyway"))
		})
	}
}

// TestStage_AJobThatFitsIsSent is the other half: the limit is the message's
// own size and an ordinary job is nowhere near it.
func TestStage_AJobThatFitsIsSent(t *testing.T) {
	ci.Parallel(t)

	controller := &TestController{
		ControllerName: "mutator",
		Roles:          []string{protocol.RoleMutate},
		MessageSize:    1 << 20,
		MutateFunc:     patching(`[{"op":"add","path":"/Meta/patched","value":"yes"}]`),
	}
	stage := TestStage(testLogger(t), controller)

	out, _, err := stage.Mutate(registerContext(), mock.Job())
	must.NoError(t, err)
	must.Eq(t, "yes", out.Meta["patched"])
}

func TestStage_SkipsNamespaces(t *testing.T) {
	ci.Parallel(t)

	controller := &TestController{
		ControllerName: "strict",
		Skip:           []string{structs.DefaultNamespace},
		MutateFunc:     patching(`[{"op":"add","path":"/Meta","value":{"ran":"yes"}}]`),
		ValidateFunc:   refusing("nope", "no"),
	}
	stage := TestStage(testLogger(t), controller)

	job := mock.Job()
	job.Canonicalize()
	out, warnings, err := stage.Mutate(registerContext(), job)
	must.NoError(t, err)
	must.Eq(t, "", out.Meta["ran"])
	must.Len(t, 1, warnings)
	must.StrContains(t, warnings[0].Error(), "does not apply to namespace")

	// The warning is there for the validate half too, so an operator who
	// skipped a namespace to get out of trouble sees that it is still skipped.
	warnings, err = stage.Validate(registerContext(), job)
	must.NoError(t, err)
	must.Len(t, 1, warnings)
	must.Eq(t, 0, controller.Validations)
}

func TestStage_SkipsOperationsAndRoles(t *testing.T) {
	ci.Parallel(t)

	validateOnly := &TestController{
		ControllerName: "validate-only",
		Roles:          []string{protocol.RoleValidate},
		MutateFunc:     patching(`[{"op":"add","path":"/Meta","value":{"ran":"yes"}}]`),
	}
	registerOnly := &TestController{
		ControllerName: "register-only",
		Operations:     []string{OperationRegister},
		ValidateFunc:   refusing("nope", "no"),
	}
	stage := TestStage(testLogger(t), validateOnly, registerOnly)

	job := mock.Job()
	job.Canonicalize()

	// A controller that only validates is not asked to mutate.
	out, _, err := stage.Mutate(registerContext(), job)
	must.NoError(t, err)
	must.Eq(t, "", out.Meta["ran"])
	must.Eq(t, 0, validateOnly.Mutations)

	// A controller that only takes registers is not asked about a revert.
	revert := registerContext()
	revert.Operation = OperationRevert
	_, err = stage.Validate(revert, job)
	must.NoError(t, err)
	must.Eq(t, 0, registerOnly.Validations)

	_, err = stage.Validate(registerContext(), job)
	must.ErrorContains(t, err, "nope")
}

// TestStage_ControllersSkipped covers a request that the controllers are kept
// out of altogether, which Job.Validate does for a caller who may read a job
// but not submit it. The answer says so rather than looking clean.
func TestStage_ControllersSkipped(t *testing.T) {
	ci.Parallel(t)

	controller := &TestController{
		ControllerName: "strict",
		MutateFunc:     patching(`[{"op":"add","path":"/Meta","value":{"ran":"yes"}}]`),
		ValidateFunc:   refusing("nope", "no"),
	}
	stage := TestStage(testLogger(t), controller)

	rctx := registerContext()
	rctx.ControllersSkipped = "they were not run because of the token"

	job := mock.Job()
	job.Canonicalize()
	out, _, err := stage.Mutate(rctx, job)
	must.NoError(t, err)
	must.Eq(t, "", out.Meta["ran"])

	warnings, err := stage.Validate(rctx, job)
	must.NoError(t, err)
	must.Len(t, 1, warnings)
	must.StrContains(t, warnings[0].Error(), "not run because of the token")
	must.Eq(t, 0, controller.Mutations)
	must.Eq(t, 0, controller.Validations)
}

// TestStage_TotalTimeoutBoundsTheWholeAdmission checks that the bound is on one
// admission rather than on each call, so a chain of slow controllers cannot
// hold a submission open for the sum of their timeouts.
func TestStage_TotalTimeoutBoundsTheWholeAdmission(t *testing.T) {
	ci.Parallel(t)

	slow := func(_ context.Context, _ *proto.MutateRequest) (*proto.MutateResponse, error) {
		return &proto.MutateResponse{}, nil
	}
	controller := &TestController{
		ControllerName: "slow",
		Roles:          []string{protocol.RoleMutate},
		MutateFunc:     slow,
	}
	validator := &TestController{
		ControllerName: "after",
		Roles:          []string{protocol.RoleValidate},
		ValidateFunc: func(ctx context.Context, _ *proto.ValidateRequest) (*proto.ValidateResponse, error) {
			// By now the admission's own deadline has passed, which is what a
			// controller sees when the pipeline has run out of time.
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			return &proto.ValidateResponse{}, nil
		},
	}
	stage := TestStageWithTimeout(testLogger(t), 50*time.Millisecond, controller, validator)

	rctx := registerContext()
	job := mock.Job()
	job.Canonicalize()

	_, _, err := stage.Mutate(rctx, job)
	must.NoError(t, err)

	time.Sleep(80 * time.Millisecond)

	_, err = stage.Validate(rctx, job)
	must.ErrorContains(t, err, "deadline")
}

func TestStage_WarningsNameTheController(t *testing.T) {
	ci.Parallel(t)

	controller := &TestController{
		ControllerName: "chatty",
		MutateFunc:     patching(`[]`, "the image tag is not pinned", "  ", "a second thing\nwith a newline"),
	}
	stage := TestStage(testLogger(t), controller)

	_, warnings, err := stage.Mutate(registerContext(), mock.Job())
	must.NoError(t, err)
	must.Len(t, 2, warnings)
	must.Eq(t, "chatty: the image tag is not pinned", warnings[0].Error())
	must.Eq(t, "chatty: a second thing with a newline", warnings[1].Error())
}

// TestStage_TheDispatchPayloadIsNeverSent covers what a controller is given for
// a dispatched child. The payload is whatever the dispatcher sent, as likely to
// be a secret as a template's data, and the protocol carries its size instead.
func TestStage_TheDispatchPayloadIsNeverSent(t *testing.T) {
	ci.Parallel(t)

	controller := &TestController{ControllerName: "nosy"}
	stage := TestStage(testLogger(t), controller)

	const secret = "a-dispatch-payload-nobody-else-may-read"

	parent := mock.Job()
	parent.Canonicalize()
	parent.Payload = []byte(secret)

	child := mock.Job()
	child.Canonicalize()
	child.Dispatched = true
	child.ParentID = parent.ID
	child.Payload = []byte(secret)

	rctx := registerContext()
	rctx.Operation = OperationDispatch
	rctx.ExistingJob = parent
	rctx.Dispatch = &DispatchDetails{
		ParentJobID: parent.ID,
		PayloadSize: len(secret),
	}

	_, err := stage.Validate(rctx, child)
	must.NoError(t, err)

	request := controller.LastRequest
	must.NotNil(t, request)

	// Neither the child nor the version it is compared against carries it.
	must.StrNotContains(t, string(request.GetJobJson()), secret)
	must.StrNotContains(t, string(request.GetExistingJobJson()), secret)
	must.StrNotContains(t, request.String(), secret)

	var sent api.Job
	must.NoError(t, json.Unmarshal(request.GetJobJson(), &sent))
	must.SliceEmpty(t, sent.Payload)

	// The size is what a rule about payloads has to work from.
	must.Eq(t, int64(len(secret)), request.GetDispatch().GetPayloadSize())
	must.Eq(t, parent.ID, request.GetDispatch().GetParentJobId())

	// The job the server goes on to write still has its payload.
	must.Eq(t, []byte(secret), child.Payload)
}

// TestApplyPatch_ThePayloadSurvivesAPatch covers the other half: the payload is
// taken out of the document a patch applies to, so it has to be put back, or a
// mutated dispatch child would be written without the data it was dispatched
// with.
func TestApplyPatch_ThePayloadSurvivesAPatch(t *testing.T) {
	ci.Parallel(t)

	const secret = "a-dispatch-payload-nobody-else-may-read"

	before := mock.Job()
	before.Canonicalize()
	before.Payload = []byte(secret)

	after, _, err := applyPatch("c", registerContext(), before,
		[]byte(`[{"op":"add","path":"/Meta","value":{"owner":"platform"}}]`), 0)
	must.NoError(t, err)
	must.Eq(t, []byte(secret), after.Payload)
	must.Eq(t, "platform", after.Meta["owner"])
}
