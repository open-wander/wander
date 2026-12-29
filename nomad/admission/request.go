// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package admission

import (
	"context"
	"time"

	"github.com/open-wander/wander/admission"
	"github.com/open-wander/wander/nomad/structs"
)

// The operations a job can be admitted for. They are the protocol's own names,
// so that what a controller is told and what the server logs and records agree.
const (
	OperationRegister = admission.OperationRegister
	OperationRevert   = admission.OperationRevert
	OperationPlan     = admission.OperationPlan
	OperationValidate = admission.OperationValidate
	OperationScale    = admission.OperationScale
	OperationDispatch = admission.OperationDispatch
)

// RequestContext is what a job is being admitted for: which operation, in
// which namespace and region, on whose behalf, and whether anything will be
// written.
//
// It is handed to every mutator and validator, built-in and external alike.
// The built-in hooks ignore it; it exists because an external controller
// cannot make a sound decision about a job without knowing who asked and what
// for, and because the operation must come from the server rather than from a
// field of the request a caller controls.
type RequestContext struct {
	// RequestID identifies one admission, from the first mutator to the last
	// validator. It ties the log lines, the metrics and the audit record of a
	// single submission together.
	RequestID string

	// Operation is what the caller asked for: one of the Operation constants.
	// It is set by the endpoint that is running, never read from the request.
	Operation string

	// Namespace and Region are the request's, which for a register is also the
	// job's: the endpoint refuses a mismatch before admission runs.
	Namespace string
	Region    string

	// DryRun is set for an operation that writes nothing, so a controller can
	// tell a plan from a submission.
	DryRun bool

	// PolicyOverride is the caller's request to be let through a soft policy
	// failure. It is only ever set once the caller has been found to hold the
	// capability for it, so a controller can treat it as granted.
	PolicyOverride bool

	// Identity is who authenticated, and is nil when ACLs are disabled.
	Identity *structs.AuthenticatedIdentity

	// IdentityPolicies is the names of the policies a workload identity
	// resolves to. A controller is told what the caller may do and not only
	// who it is, and for a workload identity the policies attached to its job
	// are the only answer to that. An ACL token carries its own policy names,
	// so this is empty for one.
	IdentityPolicies []string

	// ACLsDisabled distinguishes a cluster that does not use ACLs from a
	// request that arrived without a token, which are very different things to
	// a controller deciding what to allow.
	ACLsDisabled bool

	// ExistingJob is the stored version this request would replace, and nil
	// for a job that does not exist yet. A controller is given it so that it
	// can judge a change rather than only the job in front of it.
	ExistingJob *structs.Job

	// Scale and Dispatch carry what is particular to those operations, and are
	// nil for every other one.
	Scale    *ScaleDetails
	Dispatch *DispatchDetails

	// ControllersSkipped, when it is not empty, means the external controllers
	// are not asked about this request at all, and says why. Job.Validate sets
	// it for a caller who may read a job but not submit it: the controllers
	// are an operator's rules, and running them for a caller who could not
	// submit the job anyway tells that caller about the rules for nothing.
	ControllersSkipped string

	// deadline bounds one whole admission, mutators and validators together.
	// It is set the first time a stage asks for it, so that the bound is on
	// the admission rather than on each half of it.
	deadline time.Time

	// started is when the first controller was asked, and results is what each
	// one did, in the order they were first asked. They accumulate across the
	// mutating and validating halves, because the audit record describes one
	// admission rather than one call.
	started time.Time
	results []*structs.AdmissionControllerRecord
}

// ScaleDetails is what a scale request asked for, as the controllers see it.
type ScaleDetails struct {
	Group         string
	PreviousCount int64
	Count         *int64
	Message       string
	Error         bool
	Meta          map[string]any
}

// DispatchDetails is what a dispatch asked for.
type DispatchDetails struct {
	ParentJobID string
	Meta        map[string]string
	PayloadSize int
}

// withDeadline returns a context bounded by the remaining time for this whole
// admission.
func (r *RequestContext) withDeadline(total time.Duration) (context.Context, context.CancelFunc) {
	if r.deadline.IsZero() {
		r.deadline = time.Now().Add(total)
	}
	return context.WithDeadline(context.Background(), r.deadline)
}

// GetOperation is the operation, or the empty string for a nil context.
func (r *RequestContext) GetOperation() string {
	if r == nil {
		return ""
	}
	return r.Operation
}

// GetNamespace is the request's namespace, or the empty string for a nil
// context.
func (r *RequestContext) GetNamespace() string {
	if r == nil {
		return ""
	}
	return r.Namespace
}

// GetRequestID is the request identifier, or the empty string for a nil
// context.
func (r *RequestContext) GetRequestID() string {
	if r == nil {
		return ""
	}
	return r.RequestID
}

// IsDryRun reports whether the operation writes nothing.
func (r *RequestContext) IsDryRun() bool {
	return r != nil && r.DryRun
}
