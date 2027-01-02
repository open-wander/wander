// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/shoenig/test/must"

	"github.com/open-wander/wander/ci"
)

func testAdmissionRecord() *JobAdmissionRecord {
	return &JobAdmissionRecord{
		RequestID:   "4a2f0a2e-0f0e-4f2a-9a9f-7f1a6b2f3c4d",
		Namespace:   "default",
		JobID:       "web",
		Version:     3,
		Operation:   "register",
		Caller:      &AdmissionCaller{Kind: AdmissionCallerACLToken},
		Fingerprint: "a1b2c3d4e5f60718",
		Duration:    42 * time.Millisecond,
		Controllers: []*AdmissionControllerRecord{{
			Name:          "labeller",
			Result:        AdmissionResultMutated,
			FailurePolicy: "fail",
			Duration:      12 * time.Millisecond,
			Changes: []AdmissionChange{{
				Path: "/Meta/owner", Kind: AdmissionChangeAdded,
			}},
		}},
	}
}

func TestJobAdmissionRecord_Validate(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name    string
		mutate  func(*JobAdmissionRecord)
		errorIs string
	}{
		{
			name:   "a complete record",
			mutate: func(*JobAdmissionRecord) {},
		},
		{
			name:    "no namespace",
			mutate:  func(r *JobAdmissionRecord) { r.Namespace = "" },
			errorIs: "requires a namespace",
		},
		{
			name:    "no job",
			mutate:  func(r *JobAdmissionRecord) { r.JobID = "" },
			errorIs: "requires a job ID",
		},
		{
			name:    "no request",
			mutate:  func(r *JobAdmissionRecord) { r.RequestID = "" },
			errorIs: "requires a request ID",
		},
		{
			name:    "no operation",
			mutate:  func(r *JobAdmissionRecord) { r.Operation = "" },
			errorIs: "requires an operation",
		},
		{
			name:    "an unknown caller kind",
			mutate:  func(r *JobAdmissionRecord) { r.Caller.Kind = "root" },
			errorIs: `unknown caller kind "root"`,
		},
		{
			name:    "an unnamed controller",
			mutate:  func(r *JobAdmissionRecord) { r.Controllers[0].Name = "" },
			errorIs: "controller with no name",
		},
		{
			name: "the same controller twice",
			mutate: func(r *JobAdmissionRecord) {
				r.Controllers = append(r.Controllers, r.Controllers[0].Copy())
			},
			errorIs: `names controller "labeller" twice`,
		},
		{
			name:    "an unknown result",
			mutate:  func(r *JobAdmissionRecord) { r.Controllers[0].Result = "maybe" },
			errorIs: `unknown result "maybe"`,
		},
		{
			name:    "a negative duration",
			mutate:  func(r *JobAdmissionRecord) { r.Controllers[0].Duration = -1 },
			errorIs: "negative duration",
		},
		{
			name:    "a negative dropped count",
			mutate:  func(r *JobAdmissionRecord) { r.Controllers[0].ChangesDropped = -1 },
			errorIs: "negative dropped count",
		},
		{
			name: "an empty controller entry",
			mutate: func(r *JobAdmissionRecord) {
				r.Controllers = append(r.Controllers, nil)
			},
			errorIs: "empty controller entry",
		},
		{
			name: "too many controllers",
			mutate: func(r *JobAdmissionRecord) {
				for i := 0; i <= MaxAdmissionControllers; i++ {
					r.Controllers = append(r.Controllers, &AdmissionControllerRecord{
						Name:   fmt.Sprintf("c%d", i),
						Result: AdmissionResultPassed,
					})
				}
			},
			errorIs: "more than 64",
		},
		{
			name: "too many changes",
			mutate: func(r *JobAdmissionRecord) {
				for i := 0; i <= MaxAdmissionPaths; i++ {
					r.Controllers[0].Changes = append(r.Controllers[0].Changes,
						AdmissionChange{
							Path: fmt.Sprintf("/Meta/k%d", i),
							Kind: AdmissionChangeAdded,
						})
				}
			},
			errorIs: "more than 100",
		},
		{
			name: "an unknown change kind",
			mutate: func(r *JobAdmissionRecord) {
				r.Controllers[0].Changes[0].Kind = "shuffled"
			},
			errorIs: `unknown change kind "shuffled"`,
		},
		{
			name: "too many violations",
			mutate: func(r *JobAdmissionRecord) {
				for i := 0; i <= MaxAdmissionCodes; i++ {
					r.Controllers[0].Violations = append(r.Controllers[0].Violations,
						fmt.Sprintf("org.rule%d", i))
				}
			},
			errorIs: "more than 50",
		},
		{
			name: "a violation code that is too long",
			mutate: func(r *JobAdmissionRecord) {
				r.Controllers[0].Violations = []string{strings.Repeat("x", MaxAdmissionCodeLength+1)}
			},
			errorIs: "longer than 128 bytes",
		},
		{
			name: "a path that is not a pointer",
			mutate: func(r *JobAdmissionRecord) {
				r.Controllers[0].Changes = []AdmissionChange{{
					Path: "Meta.owner", Kind: AdmissionChangeAdded,
				}}
			},
			errorIs: "is not a JSON pointer",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ci.Parallel(t)

			record := testAdmissionRecord()
			tc.mutate(record)
			err := record.Validate()
			if tc.errorIs == "" {
				must.NoError(t, err)
				return
			}
			must.ErrorContains(t, err, tc.errorIs)
		})
	}

	must.ErrorContains(t, (*JobAdmissionRecord)(nil).Validate(), "missing admission record")
}

func TestValidateAdmissionPath(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		path    string
		errorIs string
	}{
		{path: ""},
		{path: "/Meta/owner"},
		{path: "/TaskGroups/web/Tasks/redis/Env/DATABASE~1URL"},
		{path: "/Meta/a~0b"},
		{path: "/TaskGroups/web/Networks/0.3f2a9c41"},
		{path: "Meta/owner", errorIs: "is not a JSON pointer"},
		{path: "/Meta/a~b", errorIs: `has an unescaped "~"`},
		{path: "/Meta/a~", errorIs: `has an unescaped "~"`},
		{path: "/Meta/" + strings.Repeat("x", MaxAdmissionPathLength), errorIs: "longer than 512 bytes"},
	}

	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			ci.Parallel(t)

			err := ValidateAdmissionPath(tc.path)
			if tc.errorIs == "" {
				must.NoError(t, err)
				return
			}
			must.ErrorContains(t, err, tc.errorIs)
		})
	}
}

func TestEscapeAdmissionPathToken(t *testing.T) {
	ci.Parallel(t)

	must.Eq(t, "web", EscapeAdmissionPathToken("web"))
	must.Eq(t, "a~1b", EscapeAdmissionPathToken("a/b"))
	must.Eq(t, "a~0b", EscapeAdmissionPathToken("a~b"))
	// The tilde is escaped first, so a literal "~1" does not become a slash
	// when the path is read back.
	must.Eq(t, "a~01b", EscapeAdmissionPathToken("a~1b"))
	must.NoError(t, ValidateAdmissionPath("/"+EscapeAdmissionPathToken("a~1b")))
}

// TestJobAdmissionRecord_Cap checks that a controller cannot grow the record
// past the limits, and that what is dropped is counted rather than lost
// silently.
func TestJobAdmissionRecord_Cap(t *testing.T) {
	ci.Parallel(t)

	t.Run("too many changes", func(t *testing.T) {
		ci.Parallel(t)

		record := testAdmissionRecord()
		record.Controllers[0].Changes = nil
		for i := 0; i < MaxAdmissionPaths+25; i++ {
			record.Controllers[0].Changes = append(record.Controllers[0].Changes,
				AdmissionChange{
					Path: fmt.Sprintf("/Meta/k%d", i),
					Kind: AdmissionChangeAdded,
				})
		}
		record.Cap()

		must.SliceLen(t, MaxAdmissionPaths, record.Controllers[0].Changes)
		must.Eq(t, 25, record.Controllers[0].ChangesDropped)
		must.NoError(t, record.Validate())
	})

	t.Run("a path that is too long", func(t *testing.T) {
		ci.Parallel(t)

		record := testAdmissionRecord()
		// Dropped whole rather than shortened: a truncated pointer would read
		// as a perfectly good pointer to a different field.
		record.Controllers[0].Changes = []AdmissionChange{
			{Path: "/Meta/" + strings.Repeat("x", MaxAdmissionPathLength), Kind: AdmissionChangeAdded},
			{Path: "/Meta/owner", Kind: AdmissionChangeAdded},
		}
		record.Cap()

		must.Eq(t, []AdmissionChange{{Path: "/Meta/owner", Kind: AdmissionChangeAdded}},
			record.Controllers[0].Changes)
		must.Eq(t, 1, record.Controllers[0].ChangesDropped)
	})

	t.Run("an unknown change kind", func(t *testing.T) {
		ci.Parallel(t)

		record := testAdmissionRecord()
		record.Controllers[0].Changes = []AdmissionChange{
			{Path: "/Meta/owner", Kind: "shuffled"},
			{Path: "/Meta/tier", Kind: AdmissionChangeChanged},
		}
		record.Cap()

		must.Eq(t, []AdmissionChange{{Path: "/Meta/tier", Kind: AdmissionChangeChanged}},
			record.Controllers[0].Changes)
		must.Eq(t, 1, record.Controllers[0].ChangesDropped)
		must.NoError(t, record.Validate())
	})

	t.Run("too many controllers", func(t *testing.T) {
		ci.Parallel(t)

		record := testAdmissionRecord()
		record.Controllers = nil
		for i := 0; i < MaxAdmissionControllers+3; i++ {
			record.Controllers = append(record.Controllers, &AdmissionControllerRecord{
				Name:   fmt.Sprintf("c%d", i),
				Result: AdmissionResultPassed,
			})
		}
		record.Cap()

		must.SliceLen(t, MaxAdmissionControllers, record.Controllers)
		must.Eq(t, 3, record.ControllersDropped)
		must.NoError(t, record.Validate())
	})

	t.Run("the whole record is too large", func(t *testing.T) {
		ci.Parallel(t)

		// Each controller stays inside its own caps, but together they are
		// well over the record limit.
		record := testAdmissionRecord()
		record.Controllers = nil
		for i := 0; i < 40; i++ {
			changes := make([]AdmissionChange, 0, MaxAdmissionPaths)
			for p := 0; p < MaxAdmissionPaths; p++ {
				changes = append(changes, AdmissionChange{
					Path: "/Meta/" + strings.Repeat("k", 100) + fmt.Sprintf("%d", p),
					Kind: AdmissionChangeChanged,
				})
			}
			record.Controllers = append(record.Controllers, &AdmissionControllerRecord{
				Name:    fmt.Sprintf("c%d", i),
				Result:  AdmissionResultMutated,
				Changes: changes,
			})
		}
		must.ErrorContains(t, record.Validate(), "more than 65536")

		record.Cap()
		must.NoError(t, record.Validate())

		// Every controller is still named, and the ones whose detail went say
		// how much went.
		must.SliceLen(t, 40, record.Controllers)
		dropped := 0
		for _, c := range record.Controllers {
			dropped += c.ChangesDropped
		}
		must.Greater(t, 0, dropped)

		// The first controller keeps its detail: the trimming works from the
		// end, so the earliest controller in the pipeline is the last to lose
		// what it reported.
		must.SliceNotEmpty(t, record.Controllers[0].Changes)
	})
}

func TestJobAdmissionRecord_Copy(t *testing.T) {
	ci.Parallel(t)

	record := testAdmissionRecord()
	clone := record.Copy()
	must.Eq(t, record, clone)

	clone.Controllers[0].Changes[0].Path = "/Meta/other"
	clone.Caller.Kind = AdmissionCallerAnonymous
	must.Eq(t, "/Meta/owner", record.Controllers[0].Changes[0].Path)
	must.Eq(t, AdmissionCallerACLToken, record.Caller.Kind)

	must.Nil(t, (*JobAdmissionRecord)(nil).Copy())
	must.Nil(t, (*AdmissionCaller)(nil).Copy())
	must.Nil(t, (*AdmissionControllerRecord)(nil).Copy())
}

func TestJobAdmissionRecord_Summaries(t *testing.T) {
	ci.Parallel(t)

	record := testAdmissionRecord()
	must.True(t, record.Changed())
	must.False(t, record.Rejected())
	must.Eq(t, []string{"labeller"}, record.ControllerNames())
	must.SliceEmpty(t, record.Codes())

	record.Controllers[0].Result = AdmissionResultRejected
	record.Controllers[0].Changes = nil
	record.Controllers[0].Violations = []string{"org.needs_an_owner"}
	must.False(t, record.Changed())
	must.True(t, record.Rejected())
	must.Eq(t, []string{"org.needs_an_owner"}, record.Codes())

	// A controller whose changes the caps cut still counts as having changed
	// the job, or a reader would conclude nothing happened.
	record.Controllers[0].ChangesDropped = 3
	must.True(t, record.Changed())

	var missing *JobAdmissionRecord
	must.False(t, missing.Changed())
	must.False(t, missing.Rejected())
	must.Nil(t, missing.Codes())
	must.Nil(t, missing.ControllerNames())
}

// TestJobAdmissionRecord_FieldChanges checks the per-field view an API reader
// gets: one entry per field, the net effect over the whole admission, and the
// controller answerable for the value the cluster is running.
func TestJobAdmissionRecord_FieldChanges(t *testing.T) {
	ci.Parallel(t)

	record := &JobAdmissionRecord{
		Controllers: []*AdmissionControllerRecord{
			{
				Name: "first",
				Changes: []AdmissionChange{
					{Path: "/Meta/owner", Kind: AdmissionChangeAdded},
					{Path: "/Meta/tier", Kind: AdmissionChangeChanged},
					{Path: "/Meta/scratch", Kind: AdmissionChangeAdded},
					{Path: "/Priority", Kind: AdmissionChangeChanged},
				},
			},
			{
				Name: "second",
				Changes: []AdmissionChange{
					// A field the first controller added and this one edited
					// was still added: it was not in the submitted job.
					{Path: "/Meta/owner", Kind: AdmissionChangeChanged},
					// Added then removed again: the submitted job and the
					// stored one agree, so there is nothing to report.
					{Path: "/Meta/scratch", Kind: AdmissionChangeRemoved},
					{Path: "/Meta/tier", Kind: AdmissionChangeRemoved},
				},
			},
			// A controller that refused changes no fields.
			{Name: "third", Result: AdmissionResultRejected, Violations: []string{"org.no"}},
		},
	}

	must.Eq(t, []*JobAdmissionFieldChange{
		{Path: "/Meta/owner", Kind: AdmissionChangeAdded, Controller: "second"},
		{Path: "/Meta/tier", Kind: AdmissionChangeRemoved, Controller: "second"},
		{Path: "/Priority", Kind: AdmissionChangeChanged, Controller: "first"},
	}, record.FieldChanges())

	must.Nil(t, (*JobAdmissionRecord)(nil).FieldChanges())
	must.Nil(t, NewJobAdmissionResult(nil))

	result := NewJobAdmissionResult(record)
	must.Eq(t, record, result.Record)
	must.SliceLen(t, 3, result.Changes)
}

// TestJobAdmissionRecord_FieldChanges_RemovedThenAdded checks the other order:
// a field one controller removed and another put back was changed, because the
// submitted job had it and so does the stored one.
func TestJobAdmissionRecord_FieldChanges_RemovedThenAdded(t *testing.T) {
	ci.Parallel(t)

	record := &JobAdmissionRecord{
		Controllers: []*AdmissionControllerRecord{
			{Name: "first", Changes: []AdmissionChange{
				{Path: "/Meta/owner", Kind: AdmissionChangeRemoved},
			}},
			{Name: "second", Changes: []AdmissionChange{
				{Path: "/Meta/owner", Kind: AdmissionChangeAdded},
			}},
		},
	}

	must.Eq(t, []*JobAdmissionFieldChange{
		{Path: "/Meta/owner", Kind: AdmissionChangeChanged, Controller: "second"},
	}, record.FieldChanges())
}
