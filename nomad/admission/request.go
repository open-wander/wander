// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package admission

import (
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

	// ACLsDisabled distinguishes a cluster that does not use ACLs from a
	// request that arrived without a token, which are very different things to
	// a controller deciding what to allow.
	ACLsDisabled bool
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
