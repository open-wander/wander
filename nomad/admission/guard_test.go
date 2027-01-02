// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package admission

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/shoenig/test/must"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
)

// TestGuardedFieldsCoverTheJob fails when a field is added to structs.Job
// without a decision about whether a controller may change it. A field that is
// in neither list would otherwise be silently lost by the conversion back from
// api.Job, or silently left open to a patch.
func TestGuardedFieldsCoverTheJob(t *testing.T) {
	ci.Parallel(t)

	classified := append(append([]string{}, restoredFields...), mutableJobFields...)

	jobType := reflect.TypeOf(structs.Job{})
	for i := 0; i < jobType.NumField(); i++ {
		field := jobType.Field(i)
		if !field.IsExported() {
			continue
		}
		must.True(t, slices.Contains(classified, field.Name),
			must.Sprintf("structs.Job.%s is neither restored from the job before the patch "+
				"nor listed as something a controller may change; decide which it is",
				field.Name))
	}

	// Nothing is in both lists, or restoring it would quietly undo a change a
	// controller is allowed to make.
	for _, name := range restoredFields {
		must.False(t, slices.Contains(mutableJobFields, name),
			must.Sprintf("%s is both restored and mutable", name))
	}

	// Everything named is a real field.
	for _, name := range classified {
		_, ok := jobType.FieldByName(name)
		must.True(t, ok, must.Sprintf("structs.Job has no field %q", name))
	}
}

func TestEmptyPatch(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name  string
		patch string
		want  bool
	}{
		{name: "nothing at all", patch: "", want: true},
		{name: "an empty array", patch: "[]", want: true},
		{name: "an empty array with space", patch: "  [] \n", want: true},
		{name: "an empty string", patch: `""`, want: true},
		{name: "null", patch: "null", want: true},
		{name: "one operation", patch: `[{"op":"replace","path":"/Priority","value":9}]`, want: false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ci.Parallel(t)
			must.Eq(t, tc.want, emptyPatch([]byte(tc.patch)))
		})
	}
}

// TestApplyPatch_EmptyLeavesTheJobAlone is the reason an empty patch is checked
// before anything else: the round trip through api.Job fills in defaults the
// server does not, so a job that went through it would differ from the one the
// server built even though the controller asked for no change.
func TestApplyPatch_EmptyLeavesTheJobAlone(t *testing.T) {
	ci.Parallel(t)

	before := mock.Job()
	rctx := &RequestContext{Operation: OperationRegister}

	after, _, err := applyPatch("c", rctx, before, nil, 0)
	must.NoError(t, err)
	must.Eq(t, before, after)
	must.True(t, before == after, must.Sprint("the job was copied for an empty patch"))
}

func TestApplyPatch_Applies(t *testing.T) {
	ci.Parallel(t)

	before := mock.Job()
	before.Canonicalize()
	rctx := &RequestContext{Operation: OperationRegister}

	patch := []byte(`[
		{"op":"replace","path":"/Priority","value":99},
		{"op":"add","path":"/Meta","value":{"owner":"platform"}}
	]`)
	after, _, err := applyPatch("c", rctx, before, patch, 0)
	must.NoError(t, err)
	must.Eq(t, 99, after.Priority)
	must.Eq(t, "platform", after.Meta["owner"])

	// The job it was given is untouched, so a refusal later leaves nothing
	// half-changed.
	must.Eq(t, 50, before.Priority)
}

// TestApplyPatch_RestoresWhatTheConversionDrops checks that the fields api.Job
// does not carry survive a patch. Without this a controller that changed a
// label would wipe the job's version and indexes.
func TestApplyPatch_RestoresWhatTheConversionDrops(t *testing.T) {
	ci.Parallel(t)

	before := mock.Job()
	before.Canonicalize()
	before.Version = 7
	before.Stable = true
	before.Status = structs.JobStatusRunning
	before.StatusDescription = "running"
	before.CreateIndex = 11
	before.ModifyIndex = 12
	before.JobModifyIndex = 12
	before.SubmitTime = 1234
	before.ParentID = "a-parent"
	before.Dispatched = true
	before.DispatchIdempotencyToken = "a-token"
	before.NomadTokenID = "an-accessor"
	before.ConsulNamespace = "a-consul-namespace"
	before.VaultToken = "a-vault-token"
	before.ConsulToken = "a-consul-token"

	rctx := &RequestContext{Operation: OperationRegister}
	after, _, err := applyPatch("c", rctx, before,
		[]byte(`[{"op":"replace","path":"/Priority","value":42}]`), 0)
	must.NoError(t, err)

	must.Eq(t, 42, after.Priority)
	for _, name := range restoredFields {
		was := reflect.ValueOf(before).Elem().FieldByName(name).Interface()
		is := reflect.ValueOf(after).Elem().FieldByName(name).Interface()
		must.Eq(t, was, is, must.Sprintf("%s was not restored", name))
	}
}

func TestApplyPatch_Refusals(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name      string
		operation string
		patch     string
		want      string
	}{
		{
			name:  "the job id",
			patch: `[{"op":"replace","path":"/ID","value":"another-job"}]`,
			want:  "changes ID",
		},
		{
			name:  "the job id in another case",
			patch: `[{"op":"replace","path":"/id","value":"another-job"}]`,
			want:  "changes ID",
		},
		{
			name:  "the namespace",
			patch: `[{"op":"replace","path":"/Namespace","value":"elsewhere"}]`,
			want:  "changes Namespace",
		},
		{
			name:  "the region",
			patch: `[{"op":"replace","path":"/Region","value":"far-away"}]`,
			want:  "changes Region",
		},
		{
			name:  "a nested path under a guarded field",
			patch: `[{"op":"add","path":"/Meta/x","value":"y"},{"op":"remove","path":"/Version"}]`,
			want:  "changes Version",
		},
		{
			name:  "the whole document",
			patch: `[{"op":"replace","path":"","value":{}}]`,
			want:  "addresses the whole job",
		},
		{
			name:  "the document root",
			patch: `[{"op":"replace","path":"/","value":{}}]`,
			want:  "addresses the whole job",
		},
		{
			name:  "moving out of a guarded field",
			patch: `[{"op":"move","from":"/ID","path":"/Name"}]`,
			want:  "changes ID",
		},
		{
			name:  "copying out of a guarded field",
			patch: `[{"op":"copy","from":"/NomadTokenID","path":"/Name"}]`,
			want:  "changes NomadTokenID",
		},
		{
			name:  "an operation that is not in the standard",
			patch: `[{"op":"transmogrify","path":"/Name","value":"x"}]`,
			want:  "not an RFC 6902 operation",
		},
		{
			name:  "a path that is not a pointer",
			patch: `[{"op":"replace","path":"Name","value":"x"}]`,
			want:  "not a JSON pointer",
		},
		{
			name:  "a patch that is not a patch",
			patch: `{"op":"replace"}`,
			want:  "not an RFC 6902 document",
		},
		{
			name:      "the payload on a dispatch",
			operation: OperationDispatch,
			patch:     `[{"op":"replace","path":"/Payload","value":"c3B1cmlvdXM="}]`,
			want:      "changes Payload",
		},
		{
			name:      "the dispatch meta on a dispatch",
			operation: OperationDispatch,
			patch:     `[{"op":"add","path":"/Meta/injected","value":"y"}]`,
			want:      "changes Meta",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ci.Parallel(t)

			operation := tc.operation
			if operation == "" {
				operation = OperationRegister
			}
			before := mock.Job()
			before.Canonicalize()

			after, _, err := applyPatch("naughty", &RequestContext{Operation: operation},
				before, []byte(tc.patch), 0)
			must.Nil(t, after)

			var admissionErr *Error
			must.True(t, errors.As(err, &admissionErr))
			must.Len(t, 1, admissionErr.Violations)
			must.Eq(t, "naughty", admissionErr.Violations[0].Controller)
			must.Eq(t, CodePatchRefused, admissionErr.Violations[0].Code)
			must.StrContains(t, admissionErr.Error(), tc.want)
			must.Eq(t, 400, admissionErr.StatusCode())
		})
	}
}

// TestApplyPatch_MetaIsFreeOutsideDispatch checks that the dispatch-only
// guards really are dispatch-only: a controller labelling a job it is admitting
// is the ordinary case.
func TestApplyPatch_MetaIsFreeOutsideDispatch(t *testing.T) {
	ci.Parallel(t)

	before := mock.Job()
	before.Canonicalize()
	after, _, err := applyPatch("c", &RequestContext{Operation: OperationRegister}, before,
		[]byte(`[{"op":"add","path":"/Meta","value":{"owner":"platform"}}]`), 0)
	must.NoError(t, err)
	must.Eq(t, "platform", after.Meta["owner"])
}

func TestApplyPatch_TooManyOperations(t *testing.T) {
	ci.Parallel(t)

	operations := make([]string, 0, maxPatchOperations+1)
	for i := 0; i <= maxPatchOperations; i++ {
		operations = append(operations,
			fmt.Sprintf(`{"op":"add","path":"/Meta/k%d","value":"v"}`, i))
	}
	patch := []byte("[" + strings.Join(operations, ",") + "]")

	before := mock.Job()
	before.Canonicalize()
	_, _, err := applyPatch("c", &RequestContext{Operation: OperationRegister}, before, patch, 0)
	must.ErrorContains(t, err, "above the limit of")
}

func TestApplyPatch_PatchedJobTooLarge(t *testing.T) {
	ci.Parallel(t)

	before := mock.Job()
	before.Canonicalize()
	patch := []byte(`[{"op":"add","path":"/Meta","value":{"owner":"platform"}}]`)

	_, _, err := applyPatch("c", &RequestContext{Operation: OperationRegister}, before, patch, 16)
	must.ErrorContains(t, err, "above the controller's max_message_size")
}

// TestApplyPatch_CopyCannotGrowTheDocument covers the amplification a "copy"
// allows: copying an object into itself doubles the document each time, so a
// handful of operations well inside the limit on their number could otherwise
// exhaust the server's memory before the size of the result was looked at.
func TestApplyPatch_CopyCannotGrowTheDocument(t *testing.T) {
	ci.Parallel(t)

	before := mock.Job()
	before.Meta = map[string]string{"owner": "platform"}
	before.Canonicalize()

	operations := []string{`{"op":"add","path":"/Meta/seed","value":"` + strings.Repeat("x", 512) + `"}`}
	for range 40 {
		operations = append(operations, `{"op":"copy","from":"/Meta","path":"/TaskGroups/0/Meta"}`)
		operations = append(operations, `{"op":"copy","from":"/TaskGroups/0/Meta","path":"/Meta/nested"}`)
	}
	patch := []byte("[" + strings.Join(operations, ",") + "]")

	// The limit is above the size of the patch, so the patch itself is not what
	// stops this: the growth is.
	must.Less(t, 16384, len(patch))
	_, _, err := applyPatch("c", &RequestContext{Operation: OperationRegister}, before, patch, 16384)
	must.ErrorContains(t, err, "the patch cannot be applied")
	must.ErrorContains(t, err, "copy")
}

// TestApplyPatch_PatchItselfTooLarge bounds what a controller sends back, which
// is what bounds the growth an "add" or a "replace" can cause.
func TestApplyPatch_PatchItselfTooLarge(t *testing.T) {
	ci.Parallel(t)

	before := mock.Job()
	before.Canonicalize()
	patch := []byte(`[{"op":"add","path":"/Meta","value":{"owner":"` + strings.Repeat("p", 2048) + `"}}]`)

	_, _, err := applyPatch("c", &RequestContext{Operation: OperationRegister}, before, patch, 1024)
	must.ErrorContains(t, err, "the patch is")
	must.ErrorContains(t, err, "above the controller's max_message_size")
}

// TestApplyPatch_OperationKeys covers the gap between the check and the
// application: encoding/json matches a key without regard to case and keeps the
// last of a repeat, while the library that applies the patch reads the exact
// lower-case keys and keeps the first. An operation that carries both spellings
// would be checked against one path and applied to another.
func TestApplyPatch_OperationKeys(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name  string
		patch string
		err   string
	}{
		{
			name:  "a key in another case",
			patch: `[{"op":"add","PATH":"/ID","path":"/Meta/k","value":"v"}]`,
			err:   `carries "PATH"`,
		},
		{
			name:  "the path twice",
			patch: `[{"op":"add","path":"/ID","path":"/Meta/k","value":"v"}]`,
			err:   `carries "path" twice`,
		},
		{
			name:  "an operation in another case",
			patch: `[{"OP":"add","path":"/Meta/k","value":"v"}]`,
			err:   `carries "OP"`,
		},
		{
			name:  "a member that is not an operation member",
			patch: `[{"op":"add","path":"/Meta/k","value":"v","comment":"why"}]`,
			err:   `carries "comment"`,
		},
		{
			name:  "an operation that is not an object",
			patch: `["add"]`,
			err:   "is not an object",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ci.Parallel(t)

			before := mock.Job()
			before.Canonicalize()
			id := before.ID

			after, _, err := applyPatch("c", &RequestContext{Operation: OperationRegister},
				before, []byte(tc.patch), 0)
			must.ErrorContains(t, err, tc.err)
			must.Nil(t, after)
			// The job is untouched, whichever spelling the controller used.
			must.Eq(t, id, before.ID)
		})
	}
}

// TestApplyPatch_PatchedJobIsNotAJob covers a patch that applies cleanly to the
// JSON but leaves something that is not a job: a null task group used to be a
// nil dereference deeper in the server.
func TestApplyPatch_PatchedJobIsNotAJob(t *testing.T) {
	ci.Parallel(t)

	before := mock.Job()
	before.Canonicalize()

	cases := []struct {
		name  string
		patch string
		want  string
	}{
		{
			name:  "a null task group",
			patch: `[{"op":"add","path":"/TaskGroups/0","value":null}]`,
			want:  "is null",
		},
		{
			name:  "a null task",
			patch: `[{"op":"add","path":"/TaskGroups/0/Tasks/0","value":null}]`,
			want:  "is null",
		},
		{
			name:  "a job that is not an object",
			patch: `[{"op":"replace","path":"/TaskGroups","value":"not a list"}]`,
			want:  "not a job any more",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ci.Parallel(t)
			_, _, err := applyPatch("c", &RequestContext{Operation: OperationRegister},
				before, []byte(tc.patch), 0)
			must.ErrorContains(t, err, tc.want)
		})
	}
}

// TestApplyPatch_TokensAreNotVisibleOrSettable checks both halves of how a
// controller is kept away from the caller's secrets: it is not told them, and
// it cannot put them back.
func TestApplyPatch_TokensAreNotVisibleOrSettable(t *testing.T) {
	ci.Parallel(t)

	before := mock.Job()
	before.Canonicalize()
	before.VaultToken = "s.averysecrettoken"
	before.ConsulToken = "a-consul-token"

	sent, err := jobJSON(before)
	must.NoError(t, err)
	must.StrNotContains(t, string(sent), "averysecrettoken")
	must.StrNotContains(t, string(sent), "a-consul-token")

	var decoded map[string]any
	must.NoError(t, json.Unmarshal(sent, &decoded))
	must.Eq(t, "", decoded["VaultToken"])

	// The path check refuses a patch that names them, and the comparison after
	// decoding catches anything that gets past it.
	_, _, err = applyPatch("c", &RequestContext{Operation: OperationRegister}, before,
		[]byte(`[{"op":"replace","path":"/VaultToken","value":"s.mine"}]`), 0)
	must.ErrorContains(t, err, "changes VaultToken")

	// A patch that changes nothing guarded leaves the tokens as they were.
	after, _, err := applyPatch("c", &RequestContext{Operation: OperationRegister}, before,
		[]byte(`[{"op":"replace","path":"/Priority","value":11}]`), 0)
	must.NoError(t, err)
	must.Eq(t, "s.averysecrettoken", after.VaultToken)
	must.Eq(t, "a-consul-token", after.ConsulToken)
}

// TestCompareGuardedFields_CatchesAChange is the braces to the path check's
// belt: whatever a patch did, a guarded field that came back different is
// refused.
func TestCompareGuardedFields_CatchesAChange(t *testing.T) {
	ci.Parallel(t)

	before := mock.Job()
	after := before.Copy()
	must.NoError(t, compareGuardedFields("c", OperationRegister, before, after))

	after.Namespace = "elsewhere"
	must.ErrorContains(t,
		compareGuardedFields("c", OperationRegister, before, after),
		"changed Namespace")

	after = before.Copy()
	after.VaultToken = "s.put-back"
	must.ErrorContains(t,
		compareGuardedFields("c", OperationRegister, before, after),
		"set VaultToken")
}
