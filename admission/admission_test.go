// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package admission

import (
	"slices"
	"testing"
)

func TestWantsOperation(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		reported []string
		op       string
		want     bool
	}{
		{"an empty list means every operation", nil, OperationScale, true},
		{"an empty slice means every operation", []string{}, OperationDispatch, true},
		{"a listed operation is wanted", []string{OperationRegister, OperationPlan}, OperationPlan, true},
		{"an operation left out is not wanted", []string{OperationRegister}, OperationScale, false},
		{"an unknown operation is not wanted", []string{OperationRegister}, "deregister", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := WantsOperation(tc.reported, tc.op); got != tc.want {
				t.Fatalf("WantsOperation(%v, %q) = %v, want %v", tc.reported, tc.op, got, tc.want)
			}
		})
	}
}

func TestWantsObjectKind(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		reported []string
		kind     string
		want     bool
	}{
		{"an empty list means jobs", nil, ObjectKindJob, true},
		{"an empty list means jobs and nothing else", nil, "namespace", false},
		{"a listed kind is handled", []string{ObjectKindJob}, ObjectKindJob, true},
		{"a kind left out is not handled", []string{"namespace"}, ObjectKindJob, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := WantsObjectKind(tc.reported, tc.kind); got != tc.want {
				t.Fatalf("WantsObjectKind(%v, %q) = %v, want %v", tc.reported, tc.kind, got, tc.want)
			}
		})
	}
}

func TestHasRole(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name     string
		reported []string
		role     string
		want     bool
	}{
		{"no role reported", nil, RoleMutate, false},
		{"both roles reported", []string{RoleMutate, RoleValidate}, RoleValidate, true},
		{"one role reported", []string{RoleValidate}, RoleMutate, false},
		{"an unknown role does not stand in for a known one", []string{"observe"}, RoleMutate, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if got := HasRole(tc.reported, tc.role); got != tc.want {
				t.Fatalf("HasRole(%v, %q) = %v, want %v", tc.reported, tc.role, got, tc.want)
			}
		})
	}
}

func TestNegotiateProtocolVersion(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name       string
		server     []uint32
		controller []uint32
		want       uint32
		wantOK     bool
	}{
		{"one version in common", []uint32{1}, []uint32{1}, 1, true},
		{"the highest version in common wins", []uint32{1, 2, 3}, []uint32{2, 3, 9}, 3, true},
		{"a controller ahead of the server", []uint32{1}, []uint32{2, 3}, 0, false},
		{"a controller behind the server", []uint32{3}, []uint32{1, 2}, 0, false},
		{"a controller that reports nothing", []uint32{1}, nil, 0, false},
		{"a server that speaks nothing", nil, []uint32{1}, 0, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got, ok := NegotiateProtocolVersion(tc.server, tc.controller)
			if ok != tc.wantOK || got != tc.want {
				t.Fatalf("NegotiateProtocolVersion(%v, %v) = %d, %v; want %d, %v",
					tc.server, tc.controller, got, ok, tc.want, tc.wantOK)
			}
		})
	}
}

// TestOperationsAndRolesAreComplete fails when a constant is added without
// being listed, because the conformance kit checks a controller's report
// against these lists and would otherwise call a new operation unknown.
func TestOperationsAndRolesAreComplete(t *testing.T) {
	t.Parallel()

	for _, op := range []string{
		OperationRegister, OperationRevert, OperationPlan,
		OperationValidate, OperationScale, OperationDispatch,
	} {
		if !slices.Contains(Operations, op) {
			t.Errorf("operation %q is not in Operations", op)
		}
	}
	if len(Operations) != 6 {
		t.Errorf("Operations holds %d entries; add any new operation to this test too", len(Operations))
	}

	for _, role := range []string{RoleMutate, RoleValidate} {
		if !slices.Contains(Roles, role) {
			t.Errorf("role %q is not in Roles", role)
		}
	}
	if len(Roles) != 2 {
		t.Errorf("Roles holds %d entries; add any new role to this test too", len(Roles))
	}
}
