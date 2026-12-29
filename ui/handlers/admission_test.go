// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/open-wander/wander/api"
	"github.com/open-wander/wander/ui/templates/partials/jobspartials"
	"github.com/shoenig/test/must"
)

func admissionWithChanges(changes ...*api.JobAdmissionFieldChange) *api.JobAdmission {
	return &api.JobAdmission{
		Record: &api.JobAdmissionRecord{
			Controllers: []*api.AdmissionControllerRecord{
				{Name: "labeller", Result: api.AdmissionResultMutated},
				{Name: "auditor", Result: api.AdmissionResultPassed},
			},
		},
		Changes: changes,
	}
}

func TestBuildJobAdmissionSummary(t *testing.T) {
	document := []byte(`{"ID":"example","Meta":{"owner":"platform"},"Priority":50}`)

	summary := buildJobAdmissionSummary(admissionWithChanges(
		&api.JobAdmissionFieldChange{Path: "/Meta/owner", Kind: api.AdmissionChangeAdded, Controller: "labeller"},
		&api.JobAdmissionFieldChange{Path: "/Datacenters", Kind: api.AdmissionChangeRemoved, Controller: "labeller"},
	), document, false)

	must.NotNil(t, summary)
	must.Eq(t, []string{"labeller", "auditor"}, summary.Controllers)
	must.Len(t, 1, summary.Changed)
	must.Len(t, 1, summary.Removed)
	must.Eq(t, "/Datacenters", summary.Removed[0].Path)
	must.Eq(t, 2, summary.Count())
	must.Eq(t, "2 fields were changed by admission controllers", summary.Notice())

	// The marker sits on the line the path addresses, and nowhere else.
	var marked []string
	for _, line := range summary.Lines {
		if line.Marked() {
			marked = append(marked, strings.TrimSpace(line.Text))
		}
	}
	must.Eq(t, []string{`"owner": "platform"`}, marked)
	must.Eq(t, "added by labeller", summary.Changed[0].Kind+" by "+summary.Changed[0].Controller)
}

func TestBuildJobAdmissionSummary_NothingChanged(t *testing.T) {
	must.Nil(t, buildJobAdmissionSummary(nil, []byte(`{"ID":"example"}`), false))
	must.Nil(t, buildJobAdmissionSummary(admissionWithChanges(), []byte(`{"ID":"example"}`), false))
}

func TestBuildJobAdmissionSummary_CountsDroppedChanges(t *testing.T) {
	admission := admissionWithChanges(
		&api.JobAdmissionFieldChange{Path: "/Meta/owner", Kind: api.AdmissionChangeChanged, Controller: "labeller"},
	)
	admission.Record.Controllers[0].ChangesDropped = 7
	admission.Record.Controllers[1].ChangesDropped = 2

	summary := buildJobAdmissionSummary(admission, []byte(`{"Meta":{"owner":"platform"}}`), false)
	must.Eq(t, 9, summary.Dropped)
	must.Eq(t, "1 field was changed by admission controllers", summary.Notice())
}

func TestBuildJobAdmissionSummary_UnreadableDocument(t *testing.T) {
	// A job that cannot be re-rendered costs the markers, never the summary.
	summary := buildJobAdmissionSummary(admissionWithChanges(
		&api.JobAdmissionFieldChange{Path: "/Meta/owner", Kind: api.AdmissionChangeAdded, Controller: "labeller"},
	), []byte(`{"ID":`), false)

	must.NotNil(t, summary)
	must.SliceEmpty(t, summary.Lines)
	must.Len(t, 1, summary.Changed)
}

// TestBuildJobAdmissionSummary_UnmatchedPath covers a changed path the stored
// job has no line for. Canonicalisation or a later controller can move or
// remove what an earlier one changed, and a record addresses an unnamed list
// entry by a fingerprint of the document that controller patched. The field
// changed either way, so it is still reported.
func TestBuildJobAdmissionSummary_UnmatchedPath(t *testing.T) {
	summary := buildJobAdmissionSummary(admissionWithChanges(
		&api.JobAdmissionFieldChange{Path: "/Meta/owner", Kind: api.AdmissionChangeAdded, Controller: "labeller"},
		&api.JobAdmissionFieldChange{Path: "/TaskGroups/web/Count", Kind: api.AdmissionChangeChanged, Controller: "auditor"},
	), []byte(`{"Meta":{"owner":"platform"}}`), false)

	must.NotNil(t, summary)
	must.SliceNotEmpty(t, summary.Lines)
	must.Len(t, 1, summary.Unmatched)
	must.Eq(t, "/TaskGroups/web/Count", summary.Unmatched[0].Path)
	must.Eq(t, "auditor", summary.Unmatched[0].Controller)

	// A path that did get a line is not listed twice.
	must.Eq(t, 2, summary.Count())
}

// TestBuildJobAdmissionSummary_OnStoredJob covers a version with no submitted
// source, where the definition the tab shows is already the stored job.
func TestBuildJobAdmissionSummary_OnStoredJob(t *testing.T) {
	summary := buildJobAdmissionSummary(admissionWithChanges(
		&api.JobAdmissionFieldChange{Path: "/Meta/owner", Kind: api.AdmissionChangeAdded, Controller: "labeller"},
	), []byte(`{"Meta":{"owner":"platform"}}`), true)

	must.NotNil(t, summary)
	must.True(t, summary.OnStoredJob)
}

func TestAnnotateJobDocument(t *testing.T) {
	cases := []struct {
		name     string
		document string
		changes  []jobspartials.AdmissionField
		marked   []string
	}{
		{
			name:     "named group and task",
			document: `{"TaskGroups":[{"Name":"web","Tasks":[{"Name":"app","Env":{"TIER":"gold"}}]}]}`,
			changes: []jobspartials.AdmissionField{
				{Path: "/TaskGroups/web/Tasks/app/Env/TIER", Kind: "added", Controller: "labeller"},
			},
			marked: []string{`"TIER": "gold"`},
		},
		{
			name:     "whole object",
			document: `{"TaskGroups":[{"Name":"web","Meta":{"team":"ops"}}]}`,
			changes: []jobspartials.AdmissionField{
				{Path: "/TaskGroups/web/Meta", Kind: "added", Controller: "labeller"},
			},
			marked: []string{`"Meta": {`},
		},
		{
			name:     "unnamed entry addressed by position and fingerprint",
			document: `{"Constraints":[{"LTarget":"a"},{"LTarget":"b"}]}`,
			changes: []jobspartials.AdmissionField{
				{Path: "/Constraints/1.9f86d081", Kind: "added", Controller: "labeller"},
			},
			marked: []string{"{"},
		},
		{
			name:     "escaped name",
			document: `{"Meta":{"a/b":"c"}}`,
			changes: []jobspartials.AdmissionField{
				{Path: "/Meta/a~1b", Kind: "changed", Controller: "labeller"},
			},
			marked: []string{`"a/b": "c"`},
		},
		{
			name:     "path the stored job no longer has",
			document: `{"Meta":{"owner":"platform"}}`,
			changes: []jobspartials.AdmissionField{
				{Path: "/Meta/tier", Kind: "added", Controller: "labeller"},
			},
			marked: nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			lines, _ := annotateJobDocument([]byte(tc.document), tc.changes)
			must.SliceNotEmpty(t, lines)

			var marked []string
			for _, line := range lines {
				if line.Marked() {
					marked = append(marked, strings.TrimSpace(line.Text))
				}
			}
			must.Eq(t, tc.marked, marked)

			// The rendering is the same document, only re-indented.
			var original, rendered any
			must.NoError(t, json.Unmarshal([]byte(tc.document), &original))
			must.NoError(t, json.Unmarshal([]byte(joinLines(lines)), &rendered))
			must.Eq(t, original, rendered)
		})
	}
}

func TestAnnotateJobDocument_KeepsKeyOrderAndNumbers(t *testing.T) {
	document := `{"Zebra":1,"Alpha":2,"Big":10000000000000000003,"Nested":{"B":[],"A":{}}}`
	lines, _ := annotateJobDocument([]byte(document), []jobspartials.AdmissionField{
		{Path: "/Alpha", Kind: "changed", Controller: "labeller"},
	})

	rendered := joinLines(lines)
	must.StrContains(t, rendered, "10000000000000000003")
	must.Less(t, strings.Index(rendered, `"Alpha"`), strings.Index(rendered, `"Zebra"`))
	must.StrContains(t, rendered, `"B": [],`)
	must.StrContains(t, rendered, `"A": {}`)
}

func TestAnnotateJobDocument_Empty(t *testing.T) {
	empty, _ := annotateJobDocument(nil, []jobspartials.AdmissionField{{Path: "/ID"}})
	must.SliceEmpty(t, empty)
	empty, _ = annotateJobDocument([]byte(`{"ID":"a"}`), nil)
	must.SliceEmpty(t, empty)
}

func TestNormaliseAdmissionPath(t *testing.T) {
	cases := map[string]string{
		"":                            "",
		"/Meta/owner":                 "/Meta/owner",
		"/Constraints/2.9f86d081":     "/Constraints/2",
		"/TaskGroups/web.api/Count":   "/TaskGroups/web.api/Count",
		"/Meta/release.1":             "/Meta/release.1",
		"/Services/0.abcdef12/Tags/1": "/Services/0/Tags/1",
	}
	for path, expected := range cases {
		must.Eq(t, expected, normaliseAdmissionPath(path), must.Sprintf("path %q", path))
	}
}

func TestBuildPlanAdmission(t *testing.T) {
	must.Nil(t, buildPlanAdmission(nil))
	must.Nil(t, buildPlanAdmission(admissionWithChanges()))

	result := buildPlanAdmission(admissionWithChanges(
		&api.JobAdmissionFieldChange{Path: "/Meta/owner", Kind: api.AdmissionChangeAdded, Controller: "labeller"},
	))
	must.NotNil(t, result)
	must.Eq(t, []string{"labeller", "auditor"}, result.Controllers)
	must.Len(t, 1, result.Changes)
	must.Eq(t, "added by labeller", result.Changes[0].Label)

	// The plan summary travels to the browser as JSON, so the field names the
	// template reads must not drift.
	encoded, err := json.Marshal(result)
	must.NoError(t, err)
	must.StrContains(t, string(encoded), `"changes":[{"path":"/Meta/owner","kind":"added","controller":"labeller","label":"added by labeller"}]`)
}

func joinLines(lines []jobspartials.AdmissionLine) string {
	texts := make([]string, 0, len(lines))
	for _, line := range lines {
		texts = append(texts, line.Text)
	}
	return strings.Join(texts, "\n")
}

func TestGetLiveJobDefinitionCarriesTheAdmissionSummary(t *testing.T) {
	var admissionQuery string
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/job/example":
			_, _ = w.Write([]byte(`{"ID":"example","Name":"example","Version":3,"Meta":{"owner":"platform"}}`))
		case "/v1/job/example/admission":
			admissionQuery = r.URL.RawQuery
			_, _ = w.Write([]byte(`{"Record":{"Controllers":[{"Name":"labeller","Result":"mutated"}]},` +
				`"Changes":[{"Path":"/Meta/owner","Kind":"added","Controller":"labeller"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer backend.Close()

	handler := newJobsTestHandler(t, backend.URL)
	definition, err := NewJobsHandler(handler).getLiveJobDefinition(
		httptest.NewRequest(http.MethodGet, "/ui/jobs/example/definition", nil),
		"example",
	)
	must.NoError(t, err)

	// The tab asks for the version it is showing, not the latest.
	must.StrContains(t, admissionQuery, "version=3")
	must.NotNil(t, definition.Admission)
	must.Eq(t, []string{"labeller"}, definition.Admission.Controllers)
	must.Len(t, 1, definition.Admission.Changed)
	must.Eq(t, "/Meta/owner", definition.Admission.Changed[0].Path)
	must.SliceNotEmpty(t, definition.Admission.Lines)

	// This backend serves no submission, so the tab is showing the stored job
	// and the notice must not claim otherwise.
	must.True(t, definition.Admission.OnStoredJob)
}

// TestGetLiveJobDefinitionKnowsASubmittedSource is the other half: with a
// submission to show, the definition in the editor is not the stored job and
// the notice has two things to tell apart.
func TestGetLiveJobDefinitionKnowsASubmittedSource(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/job/example":
			_, _ = w.Write([]byte(`{"ID":"example","Name":"example","Version":3,"Meta":{"owner":"platform"}}`))
		case "/v1/job/example/submission":
			_, _ = w.Write([]byte(`{"Source":"job \"example\" {}","Format":"hcl","JobID":"example","Version":3}`))
		case "/v1/job/example/admission":
			_, _ = w.Write([]byte(`{"Record":{"Controllers":[{"Name":"labeller","Result":"mutated"}]},` +
				`"Changes":[{"Path":"/Meta/owner","Kind":"added","Controller":"labeller"}]}`))
		default:
			http.NotFound(w, r)
		}
	}))
	defer backend.Close()

	handler := newJobsTestHandler(t, backend.URL)
	definition, err := NewJobsHandler(handler).getLiveJobDefinition(
		httptest.NewRequest(http.MethodGet, "/ui/jobs/example/definition", nil),
		"example",
	)
	must.NoError(t, err)

	must.Eq(t, "hcl", definition.Format)
	must.NotNil(t, definition.Admission)
	must.False(t, definition.Admission.OnStoredJob)

	// The markers are still placed on the stored job rather than on the source
	// the editor shows.
	must.SliceNotEmpty(t, definition.Admission.Lines)
}

func TestGetLiveJobDefinitionSurvivesAServerWithoutTheEndpoint(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusForbidden, http.StatusInternalServerError} {
		backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			if r.URL.Path == "/v1/job/example" {
				_, _ = w.Write([]byte(`{"ID":"example","Name":"example","Version":3}`))
				return
			}
			http.Error(w, "nope", status)
		}))

		handler := newJobsTestHandler(t, backend.URL)
		definition, err := NewJobsHandler(handler).getLiveJobDefinition(
			httptest.NewRequest(http.MethodGet, "/ui/jobs/example/definition", nil),
			"example",
		)
		backend.Close()

		must.NoError(t, err)
		must.Nil(t, definition.Admission)
		must.StrContains(t, definition.JSONContent, `"ID": "example"`)
	}
}

// TestAnnotateJobDocument_WholeDocumentChange checks that a change to the
// whole document marks its first line only, rather than every line that closes
// a container.
func TestAnnotateJobDocument_WholeDocumentChange(t *testing.T) {
	lines, _ := annotateJobDocument(
		[]byte(`{"Meta":{"owner":"platform"},"TaskGroups":[{"Name":"web"}]}`),
		[]jobspartials.AdmissionField{{Path: "", Kind: "changed", Controller: "labeller"}},
	)

	must.SliceNotEmpty(t, lines)
	must.True(t, lines[0].Marked())
	for i, line := range lines[1:] {
		must.False(t, line.Marked(), must.Sprintf("line %d is marked: %q", i+2, line.Text))
	}
}
