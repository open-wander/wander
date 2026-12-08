// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Workload Identity Upgrade Tests
//
// Project: Wander
//
// Covers the forms Wander 0.2.x sends and stores identity tokens in, so servers
// and clients of mixed versions keep reading each other's tokens during a
// rolling upgrade.
// -------------------------------------------------------------------------------

package structs

import (
	"testing"

	"github.com/hashicorp/go-msgpack/codec"
	"github.com/open-wander/wander/ci"
	"github.com/shoenig/test/must"
)

// -------------------------------------------------------------------------
// WANDER 0.2.3 FORMS
// -------------------------------------------------------------------------

// The types below mirror how Wander 0.2.3 declared the identity fields, so the
// tests encode and decode what a 0.2.x server or client sends and stores. They
// leave out WriteRequest and WriteMeta: embedding either would promote its
// generated codec methods, which encode and decode only that type's fields.

type wander023IdentityRef struct {
	TaskName     string
	IdentityName string
}

// wander023SignedIdentity is flat because the codec inlines the ref 0.2.3
// embedded in it.
type wander023SignedIdentity struct {
	TaskName     string
	IdentityName string
	Token        string
}

type wander023RenewRequest struct {
	NodeID     string
	SecretID   string
	AllocID    string
	Identities []*wander023IdentityRef
}

type wander023RenewResponse struct {
	Tokens []*wander023SignedIdentity
	Error  *RecoverableError
}

type wander023Allocation struct {
	ID                    string
	SignedNamedIdentities map[string]map[string]string
}

// roundTrip encodes in with the msgpack handle servers and clients use, and
// decodes the bytes into out.
func roundTrip(t *testing.T, in, out any) {
	t.Helper()
	var buf []byte
	must.NoError(t, codec.NewEncoderBytes(&buf, MsgpackHandle).Encode(in))
	must.NoError(t, codec.NewDecoderBytes(buf, MsgpackHandle).Decode(out))
}

// -------------------------------------------------------------------------
// REFS
// -------------------------------------------------------------------------

// TestWorkloadIdentityRef_Canonicalize checks that a task ref names its task in
// both fields, so 0.2.x peers, which read TaskName, and current ones, which read
// Owner, agree on it.
func TestWorkloadIdentityRef_Canonicalize(t *testing.T) {
	ci.Parallel(t)

	service := WorkloadIdentityOwner{Kind: WorkloadIdentityOwnerService, Name: "web/api/http"}
	web := TaskIdentityOwner("web")

	cases := []struct {
		name string
		in   WorkloadIdentityRef
		want WorkloadIdentityRef
	}{
		{
			name: "task name only, as 0.2.x sends it",
			in:   WorkloadIdentityRef{TaskName: "web", IdentityName: "example"},
			want: WorkloadIdentityRef{Owner: web, TaskName: "web", IdentityName: "example"},
		},
		{
			name: "task owner only",
			in:   WorkloadIdentityRef{Owner: web, IdentityName: "example"},
			want: WorkloadIdentityRef{Owner: web, TaskName: "web", IdentityName: "example"},
		},
		{
			name: "owner wins over a different task name",
			in:   WorkloadIdentityRef{Owner: web, TaskName: "side", IdentityName: "example"},
			want: WorkloadIdentityRef{Owner: web, TaskName: "web", IdentityName: "example"},
		},
		{
			name: "service owner carries no task name",
			in:   WorkloadIdentityRef{Owner: service, TaskName: "web", IdentityName: "consul-service_web-api-http"},
			want: WorkloadIdentityRef{Owner: service, IdentityName: "consul-service_web-api-http"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ref := tc.in
			ref.Canonicalize()
			must.Eq(t, tc.want, ref)
		})
	}
}

// -------------------------------------------------------------------------
// RENEWAL
// -------------------------------------------------------------------------

// TestRenewWorkloadIdentitiesRequest_FromWander023 decodes a renewal request
// as a 0.2.x client sends it to an upgraded server.
func TestRenewWorkloadIdentitiesRequest_FromWander023(t *testing.T) {
	ci.Parallel(t)

	old := &wander023RenewRequest{
		NodeID:  "node",
		AllocID: "alloc",
		Identities: []*wander023IdentityRef{
			{TaskName: "web", IdentityName: "example"},
			{TaskName: "side", IdentityName: "vault_default"},
		},
	}

	var req RenewWorkloadIdentitiesRequest
	roundTrip(t, old, &req)

	must.Eq(t, "alloc", req.AllocID)
	must.Len(t, 2, req.Identities)
	for _, ref := range req.Identities {
		ref.Canonicalize()
	}
	must.Eq(t, WorkloadIdentityRef{Owner: TaskIdentityOwner("web"), TaskName: "web", IdentityName: "example"}, *req.Identities[0])
	must.Eq(t, WorkloadIdentityRef{Owner: TaskIdentityOwner("side"), TaskName: "side", IdentityName: "vault_default"}, *req.Identities[1])
}

// TestRenewWorkloadIdentitiesResponse_ToWander023 encodes a renewal response
// and decodes it as a 0.2.x client reads it.
func TestRenewWorkloadIdentitiesResponse_ToWander023(t *testing.T) {
	ci.Parallel(t)

	ref := WorkloadIdentityRef{Owner: TaskIdentityOwner("web"), IdentityName: "example"}
	ref.Canonicalize()
	resp := &RenewWorkloadIdentitiesResponse{
		Tokens: []*SignedWorkloadIdentity{{WorkloadIdentityRef: ref, Token: "jwt"}},
	}

	var old wander023RenewResponse
	roundTrip(t, resp, &old)

	must.Len(t, 1, old.Tokens)
	must.Eq(t, wander023SignedIdentity{TaskName: "web", IdentityName: "example", Token: "jwt"}, *old.Tokens[0])
}

// -------------------------------------------------------------------------
// ALLOCATIONS
// -------------------------------------------------------------------------

// TestAllocation_SignedIdentities_ToWander023 encodes an alloc holding task and
// service tokens. A 0.2.x server or client reads the task tokens as before and
// skips the service tokens; a current one reads both.
func TestAllocation_SignedIdentities_ToWander023(t *testing.T) {
	ci.Parallel(t)

	service := WorkloadIdentityRef{
		Owner:        WorkloadIdentityOwner{Kind: WorkloadIdentityOwnerService, Name: "web/api/http"},
		IdentityName: "consul-service_web-api-http",
	}

	alloc := &Allocation{ID: "alloc"}
	alloc.SetNamedIdentityToken(WorkloadIdentityRef{Owner: TaskIdentityOwner("web"), IdentityName: "example"}, "web-example")
	alloc.SetNamedIdentityToken(WorkloadIdentityRef{Owner: TaskIdentityOwner("web"), IdentityName: "vault_default"}, "web-vault")
	alloc.SetNamedIdentityToken(WorkloadIdentityRef{Owner: TaskIdentityOwner("side"), IdentityName: "example"}, "side-example")
	alloc.SetNamedIdentityToken(service, "service")

	t.Run("0.2.x", func(t *testing.T) {
		var old wander023Allocation
		roundTrip(t, alloc, &old)
		must.Eq(t, map[string]map[string]string{
			"web":  {"example": "web-example", "vault_default": "web-vault"},
			"side": {"example": "side-example"},
		}, old.SignedNamedIdentities)
	})

	t.Run("current", func(t *testing.T) {
		var out Allocation
		roundTrip(t, alloc, &out)
		must.Eq(t, "web-vault", out.NamedIdentityToken(WorkloadIdentityRef{Owner: TaskIdentityOwner("web"), IdentityName: "vault_default"}))
		must.Eq(t, "service", out.NamedIdentityToken(service))
	})
}
