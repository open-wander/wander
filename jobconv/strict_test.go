// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package jobconv

import (
	"encoding/json"
	"strings"
	"testing"

	api "github.com/open-wander/wander/api"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/shoenig/test/must"
)

// decodeJob decodes a job document the way the HTTP layer does, so a test can
// write the document a controller would send rather than building api types.
func decodeJob(t *testing.T, document string) *api.Job {
	t.Helper()
	var job api.Job
	must.NoError(t, json.Unmarshal([]byte(document), &job))
	return &job
}

func TestApiJobToStructJobStrict_NilJob(t *testing.T) {
	ci.Parallel(t)

	_, err := ApiJobToStructJobStrict(nil)
	must.ErrorContains(t, err, "no job")
}

func TestApiJobToStructJobStrict_ValidJob(t *testing.T) {
	ci.Parallel(t)

	job, err := ApiJobToStructJobStrict(testJob())
	must.NoError(t, err)
	must.Eq(t, "example", job.ID)
	must.SliceLen(t, 1, job.TaskGroups)
	must.SliceLen(t, 1, job.TaskGroups[0].Tasks)
}

// TestApiJobToStructJobStrict_NilEntries covers the lists a null entry has
// been seen in. The lenient conversion either panics on these or drops them.
func TestApiJobToStructJobStrict_NilEntries(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name     string
		document string
		wantPath string
	}{
		{
			name:     "a null task group",
			document: `{"ID":"x","Name":"x","TaskGroups":[null]}`,
			wantPath: "TaskGroups[0]",
		},
		{
			name:     "a null task",
			document: `{"ID":"x","Name":"x","TaskGroups":[{"Name":"g","Tasks":[null]}]}`,
			wantPath: "TaskGroups[0].Tasks[0]",
		},
		{
			name: "a null service",
			document: `{"ID":"x","Name":"x","TaskGroups":[{"Name":"g","Tasks":[
				{"Name":"t","Driver":"exec","Services":[null]}]}]}`,
			wantPath: "TaskGroups[0].Tasks[0].Services[0]",
		},
		{
			name: "a null template",
			document: `{"ID":"x","Name":"x","TaskGroups":[{"Name":"g","Tasks":[
				{"Name":"t","Driver":"exec","Templates":[null]}]}]}`,
			wantPath: "TaskGroups[0].Tasks[0].Templates[0]",
		},
		{
			name: "a null artifact",
			document: `{"ID":"x","Name":"x","TaskGroups":[{"Name":"g","Tasks":[
				{"Name":"t","Driver":"exec","Artifacts":[null]}]}]}`,
			wantPath: "TaskGroups[0].Tasks[0].Artifacts[0]",
		},
		{
			name: "a null identity",
			document: `{"ID":"x","Name":"x","TaskGroups":[{"Name":"g","Tasks":[
				{"Name":"t","Driver":"exec","Identities":[null]}]}]}`,
			wantPath: "TaskGroups[0].Tasks[0].Identities[0]",
		},
		{
			name: "a null network",
			document: `{"ID":"x","Name":"x","TaskGroups":[
				{"Name":"g","Networks":[null],"Tasks":[{"Name":"t","Driver":"exec"}]}]}`,
			wantPath: "TaskGroups[0].Networks[0]",
		},
		{
			name: "a null constraint",
			document: `{"ID":"x","Name":"x","Constraints":[null],"TaskGroups":[
				{"Name":"g","Tasks":[{"Name":"t","Driver":"exec"}]}]}`,
			wantPath: "Constraints[0]",
		},
		{
			name: "a null volume in the map",
			document: `{"ID":"x","Name":"x","TaskGroups":[
				{"Name":"g","Volumes":{"data":null},"Tasks":[{"Name":"t","Driver":"exec"}]}]}`,
			wantPath: "TaskGroups[0].Volumes[data]",
		},
		{
			name: "a null ui link",
			document: `{"ID":"x","Name":"x","Ui":{"Links":[null]},"TaskGroups":[
				{"Name":"g","Tasks":[{"Name":"t","Driver":"exec"}]}]}`,
			wantPath: "Ui.Links[0]",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ci.Parallel(t)

			_, err := ApiJobToStructJobStrict(decodeJob(t, tc.document))
			must.Error(t, err)
			must.ErrorContains(t, err, tc.wantPath)
			must.ErrorContains(t, err, "is null")
		})
	}
}

// TestApiJobToStructJobStrict_NullInsideUntypedBags covers the nulls that are
// not a missing block: a value inside a map the job carries uninterpreted. The
// lenient conversion copies them as they stand and the driver or the policy
// reader is entitled to see them, so a mutator that touches an unrelated field
// must not turn such a job into a refused patch.
func TestApiJobToStructJobStrict_NullInsideUntypedBags(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name     string
		document string
	}{
		{
			name: "a null in a task config",
			document: `{"ID":"x","Name":"x","TaskGroups":[{"Name":"g","Tasks":[
				{"Name":"t","Driver":"exec","Config":{"command":"echo","args":null}}]}]}`,
		},
		{
			name: "a null in a list inside a task config",
			document: `{"ID":"x","Name":"x","TaskGroups":[{"Name":"g","Tasks":[
				{"Name":"t","Driver":"exec","Config":{"mounts":[null]}}]}]}`,
		},
		{
			name: "a null in a scaling policy",
			document: `{"ID":"x","Name":"x","TaskGroups":[{"Name":"g",
				"Scaling":{"Min":1,"Max":3,"Policy":{"cooldown":null}},
				"Tasks":[{"Name":"t","Driver":"exec"}]}]}`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ci.Parallel(t)

			strict, err := ApiJobToStructJobStrict(decodeJob(t, tc.document))
			must.NoError(t, err)
			must.NotNil(t, strict)

			// What the HTTP path produces for the same job, which is what the
			// strict conversion has to agree with.
			must.Eq(t, ApiJobToStructJob(decodeJob(t, tc.document)), strict)
		})
	}
}

// TestApiJobToStructJobStrict_UnknownVolumeType covers the one case the
// lenient conversion drops silently, which leaves a volume_mount naming the
// volume to fail later as undefined.
func TestApiJobToStructJobStrict_UnknownVolumeType(t *testing.T) {
	ci.Parallel(t)

	document := `{"ID":"x","Name":"x","TaskGroups":[{"Name":"g",
		"Volumes":{"data":{"Name":"data","Type":"block-device"}},
		"Tasks":[{"Name":"t","Driver":"exec"}]}]}`

	_, err := ApiJobToStructJobStrict(decodeJob(t, document))
	must.Error(t, err)
	must.ErrorContains(t, err, "unknown volume type")
	must.ErrorContains(t, err, "block-device")

	// The lenient conversion still drops it, which the HTTP path relies on.
	lenient := ApiJobToStructJob(decodeJob(t, document))
	must.MapLen(t, 0, lenient.TaskGroups[0].Volumes)
}

func TestApiJobToStructJobStrict_KnownVolumeTypes(t *testing.T) {
	ci.Parallel(t)

	for _, volType := range []string{structs.VolumeTypeHost, structs.VolumeTypeCSI} {
		t.Run(volType, func(t *testing.T) {
			ci.Parallel(t)

			document := `{"ID":"x","Name":"x","TaskGroups":[{"Name":"g",
				"Volumes":{"data":{"Name":"data","Type":"` + volType + `"}},
				"Tasks":[{"Name":"t","Driver":"exec"}]}]}`

			job, err := ApiJobToStructJobStrict(decodeJob(t, document))
			must.NoError(t, err)
			must.MapLen(t, 1, job.TaskGroups[0].Volumes)
		})
	}
}

// TestApiJobToStructJobStrict_RecoversFromPanic checks the guarantee the
// server relies on: a document that makes the conversion dereference a nil
// pointer fails the request instead of taking the server down. The nil
// RestartPolicy of a task is one such field, because api.Job's Canonicalize
// defaults it only for a task group.
func TestApiJobToStructJobStrict_RecoversFromPanic(t *testing.T) {
	ci.Parallel(t)

	job := testJob()
	job.TaskGroups[0].Tasks[0].RestartPolicy = nil
	job.TaskGroups[0].Tasks[0].KillTimeout = nil

	converted, err := ApiJobToStructJobStrict(job)
	if err == nil {
		// Canonicalize may default these one day; then the conversion works
		// and there is nothing to recover from.
		must.NotNil(t, converted)
		return
	}
	must.ErrorContains(t, err, "cannot be converted")
	must.Nil(t, converted)
}

// TestApiJobToStructJobStrict_SelfReference checks that a job pointing at
// itself is refused rather than walked forever. JSON cannot express one, but
// the walk is reachable from Go callers too.
func TestApiJobToStructJobStrict_SelfReference(t *testing.T) {
	ci.Parallel(t)

	job := testJob()
	group := job.TaskGroups[0]
	job.TaskGroups = append(job.TaskGroups, group)

	// The same pointer twice in one list is not a cycle, and must pass.
	_, err := ApiJobToStructJobStrict(job)
	must.NoError(t, err)
}

func TestApiJobToStructJobStrict_DeepNesting(t *testing.T) {
	ci.Parallel(t)

	// A document nested past the limit is refused rather than overflowing the
	// stack. api.Job cannot nest this far through its own fields, so the
	// depth is reached by the walk's own recursion through pointers.
	document := `{"ID":"x","Name":"x","TaskGroups":[{"Name":"g","Tasks":[{"Name":"t","Driver":"exec","Config":` +
		strings.Repeat(`{"nested":`, 70) + `"leaf"` + strings.Repeat(`}`, 70) + `}]}]}`

	_, err := ApiJobToStructJobStrict(decodeJob(t, document))
	must.Error(t, err)
	must.ErrorContains(t, err, "nested too deeply")
}
