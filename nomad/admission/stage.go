// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// External Admission Stage
//
// Project: Wander
//
// The step in the job admission pipeline where the operator's own controllers
// run. It satisfies the same interfaces as the built-in hooks, so the pipeline
// does not know the difference, and it is one step rather than one per
// controller because a timeout, a patch and a record belong to the whole
// admission rather than to each controller in turn.
// -------------------------------------------------------------------------------

package admission

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	hclog "github.com/hashicorp/go-hclog"

	protocol "github.com/open-wander/wander/admission"
	"github.com/open-wander/wander/admission/proto"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/nomad/structs/config"
)

// client is what the stage needs of a controller. The running controllers
// satisfy it; so does the one a test supplies, which is how the pipeline can
// be exercised without a plugin process.
type client interface {
	Name() string
	FailurePolicy() string
	SkipsNamespace(namespace string) bool
	Wants(role, operation, kind string) bool
	MaxMessageSize() int64
	Mutate(ctx context.Context, req *proto.MutateRequest) (*proto.MutateResponse, error)
	Validate(ctx context.Context, req *proto.ValidateRequest) (*proto.ValidateResponse, error)
}

// source is where a stage gets its controllers from.
type source interface {
	Enabled() bool
	TotalTimeout() time.Duration
	clients() []client
}

// Stage runs the configured controllers for one admission. It is the external
// half of the pipeline, and does nothing at all when no controller is
// configured.
type Stage struct {
	src    source
	logger hclog.Logger
}

// NewStage returns the external stage for a manager. A nil manager, or one
// with no controller configured, gives a stage that changes nothing.
func NewStage(manager *Manager, logger hclog.Logger) *Stage {
	return newStage(manager, logger)
}

func newStage(src source, logger hclog.Logger) *Stage {
	if logger == nil {
		logger = hclog.NewNullLogger()
	}
	return &Stage{src: src, logger: logger.Named("admission")}
}

// Name is how the stage appears in the pipeline's log lines.
func (s *Stage) Name() string { return "external-controllers" }

// Enabled reports whether any controller is configured.
func (s *Stage) Enabled() bool {
	return s != nil && s.src != nil && s.src.Enabled()
}

// Mutate asks each configured mutating controller for a patch and applies it.
//
// The controllers run in the order their blocks appear in the configuration,
// each seeing the job as the one before it left it, so that an operator can
// reason about what happens in what order.
func (s *Stage) Mutate(rctx *RequestContext, job *structs.Job) (*structs.Job, []error, error) {
	controllers, warnings, ok := s.selected(rctx, protocol.RoleMutate)
	if !ok {
		return job, warnings, nil
	}

	ctx, cancel := rctx.withDeadline(s.src.TotalTimeout())
	defer cancel()

	for _, c := range controllers {
		request, err := s.buildRequest(rctx, job)
		if err != nil {
			return nil, nil, err
		}

		entry := rctx.controllerRecord(c.Name(), c.FailurePolicy())

		message := &proto.MutateRequest{Admission: request}
		if err := checkRequestSize(c.Name(), message, c.MaxMessageSize()); err != nil {
			// Nothing was sent, so there is no call to time: the job was
			// refused on the controller's behalf.
			entry.Result = structs.AdmissionResultRejected
			emitRejection(rctx.Operation, 1)
			return nil, nil, err
		}

		started := time.Now()
		resp, err := c.Mutate(ctx, message)
		took := time.Since(started)
		entry.Duration += took

		if err != nil {
			entry.Result = structs.AdmissionResultFailed
			emitCall(c.Name(), rctx.Operation, "mutate", structs.AdmissionResultFailed, took)

			if c.FailurePolicy() == config.AdmissionFailurePolicyIgnore {
				emitSkip(c.Name(), rctx.Operation, "failure_policy")
				s.logger.Warn("ignoring a mutating controller that could not be asked",
					"controller", c.Name(), "request_id", rctx.GetRequestID(), "error", err)
				warnings = append(warnings, fmt.Errorf(
					"admission controller %q did not answer and its failure policy is to ignore it: %w",
					c.Name(), err))
				continue
			}
			return nil, nil, &Error{Failures: []ControllerFailure{{
				Controller: c.Name(), Operation: "mutate", Err: err,
			}}}
		}

		warnings = append(warnings, controllerWarnings(c.Name(), resp.GetWarnings())...)

		patched, changes, err := applyPatch(c.Name(), rctx, job, resp.GetPatch(), c.MaxMessageSize())
		if err != nil {
			// A refused patch is not subject to the failure policy. The
			// controller did answer; what it asked for is not allowed, and
			// letting the job through would mean admitting a job the operator's
			// own rules were meant to have shaped.
			entry.Result = structs.AdmissionResultRejected
			emitCall(c.Name(), rctx.Operation, "mutate", structs.AdmissionResultRejected, took)
			emitRejection(rctx.Operation, 1)
			return nil, nil, err
		}

		if len(changes) > 0 {
			entry.Result = structs.AdmissionResultMutated
			entry.Changes = append(entry.Changes, changes...)
		}
		emitCall(c.Name(), rctx.Operation, "mutate", entry.Result, took)
		job = patched
	}

	return job, warnings, nil
}

// Validate asks each configured validating controller to accept or refuse the
// job. Every controller is asked even once one has refused, so that a caller
// is told everything that is wrong rather than one thing at a time.
func (s *Stage) Validate(rctx *RequestContext, job *structs.Job) ([]error, error) {
	controllers, warnings, ok := s.selected(rctx, protocol.RoleValidate)
	if !ok {
		return warnings, nil
	}

	ctx, cancel := rctx.withDeadline(s.src.TotalTimeout())
	defer cancel()

	request, err := s.buildRequest(rctx, job)
	if err != nil {
		return nil, err
	}
	message := &proto.ValidateRequest{Admission: request}

	refusal := &Error{}
	refusers := 0
	for _, c := range controllers {
		entry := rctx.controllerRecord(c.Name(), c.FailurePolicy())

		if err := checkRequestSize(c.Name(), message, c.MaxMessageSize()); err != nil {
			// As in Mutate: nothing was sent, so there is no call to time.
			entry.Result = structs.AdmissionResultRejected
			emitRejection(rctx.Operation, 1)
			return nil, err
		}

		started := time.Now()
		resp, err := c.Validate(ctx, message)
		took := time.Since(started)
		entry.Duration += took

		if err != nil {
			entry.Result = structs.AdmissionResultFailed
			emitCall(c.Name(), rctx.Operation, "validate", structs.AdmissionResultFailed, took)

			if c.FailurePolicy() == config.AdmissionFailurePolicyIgnore {
				emitSkip(c.Name(), rctx.Operation, "failure_policy")
				s.logger.Warn("ignoring a validating controller that could not be asked",
					"controller", c.Name(), "request_id", rctx.GetRequestID(), "error", err)
				warnings = append(warnings, fmt.Errorf(
					"admission controller %q did not answer and its failure policy is to ignore it: %w",
					c.Name(), err))
				continue
			}
			refusal.Failures = append(refusal.Failures, ControllerFailure{
				Controller: c.Name(), Operation: "validate", Err: err,
			})
			continue
		}

		warnings = append(warnings, controllerWarnings(c.Name(), resp.GetWarnings())...)
		for _, v := range resp.GetViolations() {
			code := sanitizeLog(v.GetCode())
			refusal.Violations = append(refusal.Violations, Violation{
				Controller: c.Name(),
				Code:       code,
				Message:    sanitizeLog(v.GetMessage()),
			})
			entry.Violations = append(entry.Violations, code)
		}

		// The metric describes this call, while the record's entry describes
		// everything the controller did: a controller that both mutates and
		// validates has one entry for two calls, and a validate that found
		// nothing wrong must not be counted as the mutation the same
		// controller made a moment earlier.
		result := structs.AdmissionResultPassed
		if len(resp.GetViolations()) > 0 {
			result = structs.AdmissionResultRejected
			entry.Result = structs.AdmissionResultRejected
			refusers++
		}
		emitCall(c.Name(), rctx.Operation, "validate", result, took)
	}

	if refusal.Empty() {
		return warnings, nil
	}
	if refusers > 0 {
		emitRejection(rctx.Operation, refusers)
	}
	return warnings, refusal
}

// selected is the controllers that take part in this request, in configuration
// order, with a warning for each one that was skipped for a reason the caller
// should know about. The third return value is false when there is nothing to
// do at all.
func (s *Stage) selected(rctx *RequestContext, role string) ([]client, []error, bool) {
	if s == nil || rctx == nil {
		return nil, nil, false
	}
	if s.src == nil {
		return nil, nil, false
	}
	controllers := s.src.clients()
	if len(controllers) == 0 {
		return nil, nil, false
	}

	if rctx.ControllersSkipped != "" {
		// Said once per request rather than once per half of it.
		if role == protocol.RoleValidate {
			return nil, []error{errors.New(rctx.ControllersSkipped)}, false
		}
		return nil, nil, false
	}

	var (
		selected []client
		warnings []error
	)
	for _, c := range controllers {
		if !c.Wants(role, rctx.Operation, protocol.ObjectKindJob) {
			continue
		}
		if c.SkipsNamespace(rctx.Namespace) {
			// Worth a warning: an operator who put a namespace in
			// skip_namespaces to get out of trouble should see that it is still
			// in force once the trouble is over. It is recorded too, so that a
			// job admitted during the trouble says so afterwards.
			warnings = append(warnings, fmt.Errorf(
				"admission controller %q does not apply to namespace %q",
				c.Name(), rctx.Namespace))
			rctx.controllerRecord(c.Name(), c.FailurePolicy()).Result =
				structs.AdmissionResultSkipped
			emitSkip(c.Name(), rctx.Operation, "namespace")
			continue
		}
		selected = append(selected, c)
	}

	return selected, warnings, len(selected) > 0
}

// buildRequest is what a controller is told about the job and the request.
func (s *Stage) buildRequest(rctx *RequestContext, job *structs.Job) (*proto.AdmissionRequest, error) {
	jobBytes, err := jobJSON(job)
	if err != nil {
		return nil, fmt.Errorf("admission: cannot encode the job: %w", err)
	}

	var existingBytes []byte
	if rctx.ExistingJob != nil {
		existingBytes, err = jobJSON(rctx.ExistingJob)
		if err != nil {
			return nil, fmt.Errorf("admission: cannot encode the stored job: %w", err)
		}
	}

	request := &proto.AdmissionRequest{
		RequestId:       rctx.RequestID,
		ObjectKind:      protocol.ObjectKindJob,
		Operation:       rctx.Operation,
		JobJson:         jobBytes,
		ExistingJobJson: existingBytes,
		Context:         requestContextMessage(rctx),
	}

	if rctx.Scale != nil {
		scale := &proto.ScaleDetails{
			Message: rctx.Scale.Message,
			Error:   rctx.Scale.Error,
		}
		if rctx.Scale.Group != "" {
			change := &proto.GroupCountChange{
				Group:         rctx.Scale.Group,
				PreviousCount: rctx.Scale.PreviousCount,
			}
			if rctx.Scale.Count != nil {
				change.Count = *rctx.Scale.Count
			} else {
				change.Count = rctx.Scale.PreviousCount
			}
			scale.Groups = []*proto.GroupCountChange{change}
		}
		if len(rctx.Scale.Meta) > 0 {
			meta, err := json.Marshal(rctx.Scale.Meta)
			if err != nil {
				return nil, fmt.Errorf("admission: cannot encode the scaling meta: %w", err)
			}
			scale.MetaJson = meta
		}
		request.Scale = scale
	}

	if rctx.Dispatch != nil {
		request.Dispatch = &proto.DispatchDetails{
			ParentJobId: rctx.Dispatch.ParentJobID,
			Meta:        rctx.Dispatch.Meta,
			PayloadSize: int64(rctx.Dispatch.PayloadSize),
		}
	}

	return request, nil
}

// requestContextMessage is who is asking and what for. It never carries a
// secret: an accessor ID identifies a token without being one, and a workload
// identity is described by what it is rather than by its JWT.
func requestContextMessage(rctx *RequestContext) *proto.RequestContext {
	message := &proto.RequestContext{
		Namespace:      rctx.Namespace,
		Region:         rctx.Region,
		DryRun:         rctx.DryRun,
		PolicyOverride: rctx.PolicyOverride,
	}

	switch {
	case rctx.ACLsDisabled:
		message.Identity = &proto.RequestContext_AclDisabled{
			AclDisabled: &proto.AclDisabledIdentity{},
		}
	case rctx.Identity.GetACLToken() != nil:
		token := rctx.Identity.GetACLToken()
		message.Identity = &proto.RequestContext_AclToken{
			AclToken: &proto.AclTokenIdentity{
				AccessorId: token.AccessorID,
				Name:       token.Name,
				Type:       token.Type,
				Policies:   token.Policies,
				Roles:      aclRoleNames(token),
			},
		}
	case rctx.Identity.GetClaims() != nil:
		claims := rctx.Identity.GetClaims()
		message.Identity = &proto.RequestContext_Workload{
			Workload: &proto.WorkloadIdentity{
				Namespace: claims.Namespace,
				JobId:     claims.JobID,
				AllocId:   claims.AllocationID,
				TaskName:  claims.TaskName,
				Policies:  rctx.IdentityPolicies,
			},
		}
	default:
		message.Identity = &proto.RequestContext_Anonymous{
			Anonymous: &proto.AnonymousIdentity{},
		}
	}

	return message
}

// aclRoleNames is the names of the roles a token holds. The link's ID is of no
// use to a controller, which reasons about what a caller may do.
func aclRoleNames(token *structs.ACLToken) []string {
	names := make([]string, 0, len(token.Roles))
	for _, role := range token.Roles {
		names = append(names, role.Name)
	}
	return names
}

// controllerWarnings turns what a controller said into warnings the caller
// sees, each naming the controller so an operator knows who to ask.
func controllerWarnings(controller string, warnings []string) []error {
	out := make([]error, 0, len(warnings))
	for _, w := range warnings {
		cleaned := sanitizeLog(w)
		if cleaned == "" {
			continue
		}
		out = append(out, fmt.Errorf("%s: %s", controller, cleaned))
	}
	return out
}
