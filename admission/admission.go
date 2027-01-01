// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Admission Protocol
//
// Project: Wander
//
// The protocol a Wander server speaks to an external admission controller:
// wander.admission.v1. It ships as its own Go module so that a controller can
// implement the protocol without depending on the server, and so that the
// protocol can be versioned on its own.
// -------------------------------------------------------------------------------

// Package admission holds the wander.admission.v1 protocol: the generated gRPC
// bindings under proto, the handshake a server uses to launch a controller as
// a plugin binary, and the names the protocol uses for roles, operations and
// object kinds.
package admission

import "slices"

// ProtocolVersion1 is the only version of this protocol that is defined. A
// controller reports every version it speaks in its Describe response, and a
// server refuses a controller with no version in common.
const ProtocolVersion1 uint32 = 1

// Roles a controller may report. A server ignores a role it does not know,
// with a warning, so a later version of this protocol can add one without
// changing how controllers start.
const (
	// RoleMutate means the server calls Mutate on the controller.
	RoleMutate = "mutate"

	// RoleValidate means the server calls Validate on the controller.
	RoleValidate = "validate"
)

// Operations a controller may report. An empty list means every operation.
const (
	// OperationRegister is a job submission.
	OperationRegister = "register"

	// OperationRevert is a revert to a stored job version. It registers the
	// restored version, so the controllers of the day apply to it. A
	// controller that must never block a rollback leaves this operation out.
	OperationRevert = "revert"

	// OperationPlan and OperationValidate are dry runs that write nothing.
	OperationPlan     = "plan"
	OperationValidate = "validate"

	// OperationScale is a count change, and OperationDispatch an instance of
	// a parameterized job. Only validating controllers are called for these.
	OperationScale    = "scale"
	OperationDispatch = "dispatch"
)

// ObjectKindJob is the only object kind this version of the protocol defines.
// The protocol leaves room for other kinds, so a controller that handles only
// jobs should say so rather than assume.
const ObjectKindJob = "job"

// Operations is every operation this version of the protocol defines, in
// pipeline order of likelihood rather than alphabetically, so that a
// controller author reading it sees the common paths first.
var Operations = []string{
	OperationRegister,
	OperationRevert,
	OperationPlan,
	OperationValidate,
	OperationScale,
	OperationDispatch,
}

// Roles is every role this version of the protocol defines.
var Roles = []string{RoleMutate, RoleValidate}

// WantsOperation reports whether a controller that reported the given
// operations wants to be called for op. An empty list means every operation,
// which is how a controller says it has no preference.
func WantsOperation(reported []string, op string) bool {
	return len(reported) == 0 || slices.Contains(reported, op)
}

// OperationCallsMutate reports whether a server calls Mutate for an operation.
// Scale changes a count and dispatch creates a child of a job the server has
// already admitted, so a server runs only validators for those two: there is no
// submitted job for a controller to rewrite. A controller that holds the mutate
// role is still never asked to mutate them.
func OperationCallsMutate(operation string) bool {
	switch operation {
	case OperationScale, OperationDispatch:
		return false
	}
	return true
}

// WantsObjectKind reports whether a controller that reported the given object
// kinds handles kind. An empty list means jobs, the only kind defined.
func WantsObjectKind(reported []string, kind string) bool {
	if len(reported) == 0 {
		return kind == ObjectKindJob
	}
	return slices.Contains(reported, kind)
}

// HasRole reports whether a controller reported the given role.
func HasRole(reported []string, role string) bool {
	return slices.Contains(reported, role)
}

// NegotiateProtocolVersion returns the highest version both sides speak, and
// false when there is none. A server treats no common version as a
// configuration error: the controller never sees a job.
func NegotiateProtocolVersion(server, controller []uint32) (uint32, bool) {
	var best uint32
	var found bool
	for _, s := range server {
		for _, c := range controller {
			if s == c && s >= best {
				best, found = s, true
			}
		}
	}
	return best, found
}
