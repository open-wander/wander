// Copyright (c) The Wander Authors
// SPDX-License-Identifier: MPL-2.0

package nomad

import (
	"bytes"
	"reflect"
	"testing"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/shoenig/test/must"
)

func TestWithoutAuthToken(t *testing.T) {
	ci.Parallel(t)

	const secret = "5b1f9a1e-caller-secret"
	write := func(token string) structs.WriteRequest {
		return structs.WriteRequest{Region: "global", Namespace: "default", AuthToken: token}
	}
	job := mock.Job()
	node := mock.Node()
	eval := mock.Eval()
	policy := mock.ACLPolicy()
	variable := mock.VariableEncrypted()

	// Each case builds the same request with whichever token it is given.
	cases := map[string]func(token string) any{
		"job register pointer": func(token string) any {
			return &structs.JobRegisterRequest{Job: job, WriteRequest: write(token)}
		},
		"job register value": func(token string) any {
			return structs.JobRegisterRequest{Job: job, WriteRequest: write(token)}
		},
		"node status pointer": func(token string) any {
			return &structs.NodeUpdateStatusRequest{NodeID: node.ID, Status: "ready", WriteRequest: write(token)}
		},
		"node status value": func(token string) any {
			return structs.NodeUpdateStatusRequest{NodeID: node.ID, Status: "ready", WriteRequest: write(token)}
		},
		"eval update pointer": func(token string) any {
			return &structs.EvalUpdateRequest{Evals: []*structs.Evaluation{eval}, WriteRequest: write(token)}
		},
		"eval update value": func(token string) any {
			return structs.EvalUpdateRequest{Evals: []*structs.Evaluation{eval}, WriteRequest: write(token)}
		},
		"acl policy pointer": func(token string) any {
			return &structs.ACLPolicyUpsertRequest{Policies: []*structs.ACLPolicy{policy}, WriteRequest: write(token)}
		},
		"acl policy value": func(token string) any {
			return structs.ACLPolicyUpsertRequest{Policies: []*structs.ACLPolicy{policy}, WriteRequest: write(token)}
		},
		"variable apply pointer": func(token string) any {
			return &structs.VarApplyStateRequest{Op: structs.VarOpSet, Var: variable, WriteRequest: write(token)}
		},
		"variable apply value": func(token string) any {
			return structs.VarApplyStateRequest{Op: structs.VarOpSet, Var: variable, WriteRequest: write(token)}
		},
		"drain with accessor pointer": func(token string) any {
			return &structs.NodeUpdateDrainRequest{NodeID: node.ID, AccessorID: "accessor", WriteRequest: write(token)}
		},
		"drain with accessor value": func(token string) any {
			return structs.NodeUpdateDrainRequest{NodeID: node.ID, AccessorID: "accessor", WriteRequest: write(token)}
		},
		"plan results with nested write request": func(token string) any {
			return &structs.ApplyPlanResultsRequest{
				AllocUpdateRequest: structs.AllocUpdateRequest{Job: job, WriteRequest: write(token)},
				EvalID:             eval.ID,
			}
		},
	}

	for name, build := range cases {
		t.Run(name, func(t *testing.T) {
			msg := build(secret)
			stripped := withoutAuthToken(msg)
			buf, err := structs.Encode(structs.JobRegisterRequestType, stripped)
			must.NoError(t, err)
			must.False(t, bytes.Contains(buf, []byte(secret)))

			// A value stays a value, and the caller's request is left as it was
			must.Eq(t, reflect.ValueOf(msg).Kind(), reflect.ValueOf(stripped).Kind())
			must.Eq(t, secret, reflect.Indirect(reflect.ValueOf(msg)).FieldByName("AuthToken").String())

			// Apart from the token the entry reads back as the original would
			want, err := structs.Encode(structs.JobRegisterRequestType, build(""))
			must.NoError(t, err)
			typ := reflect.Indirect(reflect.ValueOf(msg)).Type()
			gotReq, wantReq := reflect.New(typ).Interface(), reflect.New(typ).Interface()
			must.NoError(t, structs.Decode(buf[1:], gotReq))
			must.NoError(t, structs.Decode(want[1:], wantReq))
			must.Eq(t, wantReq, gotReq)
			must.Eq(t, len(want), len(buf))
		})
	}
}

func TestWithoutAuthToken_Unchanged(t *testing.T) {
	ci.Parallel(t)

	drain := structs.NodeUpdateDrainRequest{
		NodeID:       "node",
		WriteRequest: structs.WriteRequest{AuthToken: "drain-secret"},
	}
	noToken := &structs.JobRegisterRequest{}
	var nilRequest *structs.JobRegisterRequest
	noField := &structs.KeyringRequest{Key: "key"}
	text := "text"

	cases := map[string]any{
		"drain without accessor pointer": &drain,
		"drain without accessor value":   drain,
		"empty token":                    noToken,
		"nil pointer":                    nilRequest,
		"nil":                            nil,
		"struct without field":           noField,
		"not a struct":                   text,
		"pointer to string":              &text,
	}

	for name, msg := range cases {
		t.Run(name, func(t *testing.T) {
			got := withoutAuthToken(msg)
			// Pointers must be the very same one, not an equal copy
			must.True(t, reflect.DeepEqual(msg, got))
			if v := reflect.ValueOf(msg); v.Kind() == reflect.Pointer {
				must.Eq(t, v.Pointer(), reflect.ValueOf(got).Pointer())
			}
		})
	}
}
