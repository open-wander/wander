// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package admission

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/shoenig/test/must"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/structs"
)

// stablePathOf is the path a record holds for a field a patch addressed, which
// is what the change list resolves it to.
func stablePathOf(t *testing.T, path string, document any) string {
	t.Helper()

	encoded, err := json.Marshal(document)
	must.NoError(t, err)

	changes := patchChanges([]patchOperation{{Op: "replace", Path: path}}, encoded, nil)
	must.Len(t, 1, changes)
	return changes[0].Path
}

// TestStablePath checks the grammar the record promises: a list entry that has
// a name is addressed by it, so that two records of the same field agree even
// after the job's groups were reordered, and one that has none keeps its
// position with a fingerprint of its content.
func TestStablePath(t *testing.T) {
	ci.Parallel(t)

	document := map[string]any{
		"ID": "web",
		"TaskGroups": []any{
			map[string]any{
				"Name": "cache",
				"Tasks": []any{
					map[string]any{"Name": "redis", "Env": map[string]any{"PORT": "6379"}},
				},
				"Networks": []any{
					map[string]any{"Mode": "bridge"},
				},
			},
			map[string]any{"Name": "a/b"},
		},
	}

	cases := []struct {
		name string
		path string
		want string
	}{
		{
			name: "a group by name",
			path: "/TaskGroups/0/Count",
			want: "/TaskGroups/cache/Count",
		},
		{
			name: "a task by name",
			path: "/TaskGroups/0/Tasks/0/Env/PORT",
			want: "/TaskGroups/cache/Tasks/redis/Env/PORT",
		},
		{
			name: "a name with a slash in it is escaped",
			path: "/TaskGroups/1/Count",
			want: "/TaskGroups/a~1b/Count",
		},
		{
			name: "a plain field is left alone",
			path: "/Meta/owner",
			want: "/Meta/owner",
		},
		{
			name: "a path that does not resolve is kept as it came",
			path: "/TaskGroups/9/Count",
			want: "/TaskGroups/9/Count",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ci.Parallel(t)
			must.Eq(t, tc.want, stablePathOf(t, tc.path, document))
			must.NoError(t, structs.ValidateAdmissionPath(stablePathOf(t, tc.path, document)))
		})
	}

	// An unnamed entry keeps its position and gains a fingerprint, so that two
	// records can tell one network block from another.
	network := stablePathOf(t, "/TaskGroups/0/Networks/0/Mode", document)
	must.StrHasPrefix(t, "/TaskGroups/cache/Networks/0.", network)
	must.StrHasSuffix(t, "/Mode", network)
	must.NoError(t, structs.ValidateAdmissionPath(network))

	// The fingerprint is of the content, so the same block in another job
	// fingerprints the same and a different one does not.
	same := map[string]any{"TaskGroups": []any{map[string]any{
		"Name":     "cache",
		"Networks": []any{map[string]any{"Mode": "bridge"}},
	}}}
	must.Eq(t, network, stablePathOf(t, "/TaskGroups/0/Networks/0/Mode", same))

	other := map[string]any{"TaskGroups": []any{map[string]any{
		"Name":     "cache",
		"Networks": []any{map[string]any{"Mode": "host"}},
	}}}
	must.NotEq(t, network, stablePathOf(t, "/TaskGroups/0/Networks/0/Mode", other))
}

// TestStablePath_Reordered is the point of the grammar: the same field in the
// same job addresses the same path whichever order the groups were submitted
// in.
func TestStablePath_Reordered(t *testing.T) {
	ci.Parallel(t)

	first := map[string]any{"TaskGroups": []any{
		map[string]any{"Name": "web"},
		map[string]any{"Name": "cache"},
	}}
	second := map[string]any{"TaskGroups": []any{
		map[string]any{"Name": "cache"},
		map[string]any{"Name": "web"},
	}}

	must.Eq(t,
		stablePathOf(t, "/TaskGroups/1/Count", first),
		stablePathOf(t, "/TaskGroups/0/Count", second))
}

func TestPatchChanges(t *testing.T) {
	ci.Parallel(t)

	before := []byte(`{"TaskGroups":[{"Name":"web","Count":1}]}`)
	after := []byte(`{"Meta":{"owner":"platform"},"TaskGroups":[{"Name":"web","Count":2}]}`)

	changes := patchChanges([]patchOperation{
		{Op: "add", Path: "/Meta/owner"},
		{Op: "replace", Path: "/TaskGroups/0/Count"},
		// The same field twice is reported once.
		{Op: "replace", Path: "/TaskGroups/0/Count"},
	}, after, before)

	must.Eq(t, []structs.AdmissionChange{
		{Path: "/Meta/owner", Kind: structs.AdmissionChangeAdded},
		{Path: "/TaskGroups/web/Count", Kind: structs.AdmissionChangeChanged},
	}, changes)
	must.Nil(t, patchChanges(nil, after, before))
}

// TestPatchChanges_AddOverAnExistingFieldIsAChange checks that the kind comes
// from the job rather than from the patch: RFC 6902 "add" over a field that is
// already there replaces it, and an operator needs to know which happened.
func TestPatchChanges_AddOverAnExistingFieldIsAChange(t *testing.T) {
	ci.Parallel(t)

	before := []byte(`{"Meta":{"owner":"nobody"}}`)
	after := []byte(`{"Meta":{"owner":"platform"}}`)

	changes := patchChanges([]patchOperation{
		{Op: "add", Path: "/Meta/owner"},
	}, after, before)
	must.Eq(t, []structs.AdmissionChange{
		{Path: "/Meta/owner", Kind: structs.AdmissionChangeChanged},
	}, changes)
}

// TestPatchChanges_Removed checks that a removed field is still named: it is
// gone from the patched job, so the path only resolves against the original.
func TestPatchChanges_Removed(t *testing.T) {
	ci.Parallel(t)

	before := []byte(`{"TaskGroups":[{"Name":"web","Meta":{"tier":"gold"}}]}`)
	after := []byte(`{"TaskGroups":[{"Name":"web","Meta":{}}]}`)

	changes := patchChanges([]patchOperation{
		{Op: "remove", Path: "/TaskGroups/0/Meta/tier"},
	}, after, before)
	must.Eq(t, []structs.AdmissionChange{
		{Path: "/TaskGroups/web/Meta/tier", Kind: structs.AdmissionChangeRemoved},
	}, changes)
}

// TestPatchChanges_Appended checks the RFC 6902 append token: in the patched
// job the appended entry is the last one, which is how it gets its name.
func TestPatchChanges_Appended(t *testing.T) {
	ci.Parallel(t)

	before := []byte(`{"TaskGroups":[{"Name":"web"}]}`)
	after := []byte(`{"TaskGroups":[{"Name":"web"},{"Name":"sidecar"}]}`)

	changes := patchChanges([]patchOperation{
		{Op: "add", Path: "/TaskGroups/-"},
	}, after, before)
	must.Eq(t, []structs.AdmissionChange{
		{Path: "/TaskGroups/sidecar", Kind: structs.AdmissionChangeAdded},
	}, changes)
}

// TestPatchChanges_MoveNamesBothEnds checks that a move is recorded as having
// added the field it went to and removed the one it came from.
func TestPatchChanges_MoveNamesBothEnds(t *testing.T) {
	ci.Parallel(t)

	before := []byte(`{"Meta":{"old":"x"}}`)
	after := []byte(`{"Meta":{"new":"x"}}`)

	changes := patchChanges([]patchOperation{
		{Op: "move", Path: "/Meta/new", From: "/Meta/old"},
	}, after, before)
	must.Eq(t, []structs.AdmissionChange{
		{Path: "/Meta/new", Kind: structs.AdmissionChangeAdded},
		{Path: "/Meta/old", Kind: structs.AdmissionChangeRemoved},
	}, changes)
}

// TestPatchChanges_CopyLeavesItsSourceAlone is the difference between a copy
// and a move: a copy reads a field and leaves it exactly as it was, so the
// field it read is not one this patch changed.
func TestPatchChanges_CopyLeavesItsSourceAlone(t *testing.T) {
	ci.Parallel(t)

	before := []byte(`{"Meta":{"owner":"platform"}}`)
	after := []byte(`{"Meta":{"owner":"platform","team":"platform"}}`)

	changes := patchChanges([]patchOperation{
		{Op: "copy", Path: "/Meta/team", From: "/Meta/owner"},
	}, after, before)
	must.Eq(t, []structs.AdmissionChange{
		{Path: "/Meta/team", Kind: structs.AdmissionChangeAdded},
	}, changes)
}

// TestPatchChanges_TestChangesNothing covers RFC 6902's "test", which asserts
// what a document holds and changes none of it. A controller that only
// asserted has not mutated the job, and the field it asserted about was not
// changed by anyone.
func TestPatchChanges_TestChangesNothing(t *testing.T) {
	ci.Parallel(t)

	document := []byte(`{"Meta":{"owner":"platform"}}`)

	must.SliceEmpty(t, patchChanges([]patchOperation{
		{Op: "test", Path: "/Meta/owner"},
	}, document, document))

	// Alongside a real change, only the real change is recorded.
	after := []byte(`{"Meta":{"owner":"platform","team":"infra"}}`)
	must.Eq(t, []structs.AdmissionChange{
		{Path: "/Meta/team", Kind: structs.AdmissionChangeAdded},
	}, patchChanges([]patchOperation{
		{Op: "test", Path: "/Meta/owner"},
		{Op: "add", Path: "/Meta/team"},
	}, after, document))
}

// TestPatchChanges_NullIsAValue checks that a field explicitly set to null is
// reported as present rather than as absent, because a JSON null is a value a
// job field can hold.
func TestPatchChanges_NullIsAValue(t *testing.T) {
	ci.Parallel(t)

	before := []byte(`{"Meta":{"owner":null}}`)
	after := []byte(`{"Meta":{"owner":"platform"}}`)

	changes := patchChanges([]patchOperation{
		{Op: "replace", Path: "/Meta/owner"},
	}, after, before)
	must.Eq(t, []structs.AdmissionChange{
		{Path: "/Meta/owner", Kind: structs.AdmissionChangeChanged},
	}, changes)
}

func TestRequestContext_Record(t *testing.T) {
	ci.Parallel(t)

	// An admission that asked nobody leaves no record at all.
	rctx := &RequestContext{RequestID: "r1", Operation: OperationRegister, Namespace: "default"}
	must.False(t, rctx.Recorded())
	must.Nil(t, rctx.Record("fp", "web"))

	// A controller asked twice, once per role, appears once.
	entry := rctx.controllerRecord("labeller", "fail")
	entry.Result = structs.AdmissionResultMutated
	entry.Changes = []structs.AdmissionChange{{
		Path: "/Meta/owner", Kind: structs.AdmissionChangeAdded,
	}}
	again := rctx.controllerRecord("labeller", "fail")
	must.Eq(t, entry, again)

	rctx.controllerRecord("auditor", "ignore").Result = structs.AdmissionResultPassed

	must.True(t, rctx.Recorded())
	record := rctx.Record("a1b2c3d4", "web")
	must.Eq(t, "r1", record.RequestID)
	must.Eq(t, "default", record.Namespace)
	must.Eq(t, OperationRegister, record.Operation)
	must.Eq(t, "a1b2c3d4", record.Fingerprint)
	must.Eq(t, []string{"labeller", "auditor"}, record.ControllerNames())
	must.True(t, record.Changed())
	must.Greater(t, 0, int64(record.Duration))

	must.Eq(t, "web", record.JobID)

	// Validate is what the state store will apply, so the built record has to
	// pass it as it stands.
	must.NoError(t, record.Validate())
}

func TestRequestContext_Caller(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name string
		rctx *RequestContext
		want *structs.AdmissionCaller
	}{
		{
			name: "acls are off",
			rctx: &RequestContext{ACLsDisabled: true},
			want: &structs.AdmissionCaller{Kind: structs.AdmissionCallerACLDisabled},
		},
		{
			// Which token it was is not recorded. A record is readable with
			// read-job on its namespace, and whoever may read a job is not
			// necessarily allowed to know who submitted it; the accessor ID
			// goes to the server log instead.
			name: "an acl token",
			rctx: &RequestContext{Identity: &structs.AuthenticatedIdentity{
				ACLToken: &structs.ACLToken{AccessorID: "accessor", Name: "ci", SecretID: "secret"},
			}},
			want: &structs.AdmissionCaller{Kind: structs.AdmissionCallerACLToken},
		},
		{
			// The workload's own namespace, which is not necessarily the one
			// the record is in: a workload may hold permission to act in
			// another namespace than the one it runs in.
			name: "a workload",
			rctx: &RequestContext{
				Namespace: "production",
				Identity: &structs.AuthenticatedIdentity{
					Claims: &structs.IdentityClaims{
						Namespace: "ci", JobID: "web",
						AllocationID: "alloc", TaskName: "redis",
					},
				},
			},
			want: &structs.AdmissionCaller{
				Kind:      structs.AdmissionCallerWorkload,
				Namespace: "ci",
				JobID:     "web",
				AllocID:   "alloc",
				TaskName:  "redis",
			},
		},
		{
			name: "nobody",
			rctx: &RequestContext{},
			want: &structs.AdmissionCaller{Kind: structs.AdmissionCallerAnonymous},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ci.Parallel(t)

			caller := tc.rctx.caller()
			must.Eq(t, tc.want, caller)
			// Whatever the case, nothing that identifies the token, and so
			// nothing that could be used to authenticate either.
			must.StrNotContains(t, fmt.Sprintf("%+v", caller), "accessor")
			must.StrNotContains(t, fmt.Sprintf("%+v", caller), "secret")
		})
	}
}

// TestStablePath_NotAPointer checks that a path the grammar does not accept is
// left alone rather than guessed at. Nothing in the pipeline produces one — the
// guard refuses a patch whose path is not a pointer — and the record drops what
// it cannot address, so a malformed path never reaches the state store.
func TestStablePath_NotAPointer(t *testing.T) {
	ci.Parallel(t)

	// A path that is not a pointer is not recorded at all.
	must.SliceEmpty(t, patchChanges(
		[]patchOperation{{Op: "replace", Path: "Meta.owner"}}, []byte(`{}`), nil))

	// Were one to reach a record all the same, it is dropped and counted.

	record := &structs.JobAdmissionRecord{
		RequestID: "r1", Namespace: "default", JobID: "web", Operation: OperationRegister,
		Controllers: []*structs.AdmissionControllerRecord{{
			Name:   "c",
			Result: structs.AdmissionResultMutated,
			Changes: []structs.AdmissionChange{
				{Path: "Meta.owner", Kind: structs.AdmissionChangeAdded},
				{Path: "/Meta/owner", Kind: structs.AdmissionChangeAdded},
			},
		}},
	}
	record.Cap()
	must.Eq(t, []structs.AdmissionChange{
		{Path: "/Meta/owner", Kind: structs.AdmissionChangeAdded},
	}, record.Controllers[0].Changes)
	must.Eq(t, 1, record.Controllers[0].ChangesDropped)
	must.NoError(t, record.Validate())
}
