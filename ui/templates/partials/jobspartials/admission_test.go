// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package jobspartials

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func renderAdmission(t *testing.T, summary *JobAdmissionSummary) string {
	t.Helper()
	var output bytes.Buffer
	if err := AdmissionNotice(summary).Render(context.Background(), &output); err != nil {
		t.Fatalf("render admission notice: %v", err)
	}
	return output.String()
}

func TestAdmissionNotice(t *testing.T) {
	html := renderAdmission(t, &JobAdmissionSummary{
		Controllers: []string{"labeller", "auditor"},
		Changed: []AdmissionField{
			{Path: "/Meta/owner", Kind: "added", Controller: "labeller"},
		},
		Removed: []AdmissionField{
			{Path: "/Datacenters", Kind: "removed", Controller: "auditor"},
		},
		Lines: []AdmissionLine{
			{Text: `{`},
			{Text: `  "owner": "platform"`, Marker: AdmissionMarker{Kind: "added", Controller: "labeller"}},
			{Text: `}`},
		},
		Dropped: 3,
	})

	for _, expected := range []string{
		`data-testid="admission-notice"`,
		"2 fields were changed by admission controllers",
		"Controllers that ran: labeller and auditor",
		"added by labeller",
		"/Datacenters",
		"removed by auditor",
		"3 further changes were not recorded",
		`data-testid="admission-marked-line"`,
		"Field values are not recorded, only which fields changed.",
		"Show the marked job",
		"The source below is what was submitted.",
		`x-data="{ showAdmitted: false }"`,
	} {
		if !strings.Contains(html, expected) {
			t.Fatalf("rendered notice does not contain %q: %s", expected, html)
		}
	}

	// The record carries no values, so none can leak into the markers.
	if strings.Count(html, "platform") != 1 {
		t.Fatalf("job values appear outside the stored job rendering: %s", html)
	}
}

// TestAdmissionNoticeOnTheStoredJob covers a version with no submitted source,
// where the definition the tab shows is the stored job itself. There is no
// submission to compare it with, so the notice says so and the markers are
// already open rather than hidden behind a switch.
func TestAdmissionNoticeOnTheStoredJob(t *testing.T) {
	html := renderAdmission(t, &JobAdmissionSummary{
		Controllers: []string{"labeller"},
		Changed: []AdmissionField{
			{Path: "/Meta/owner", Kind: "added", Controller: "labeller"},
		},
		Lines: []AdmissionLine{
			{Text: `{`},
			{Text: `  "owner": "platform"`, Marker: AdmissionMarker{Kind: "added", Controller: "labeller"}},
			{Text: `}`},
		},
		OnStoredJob: true,
	})

	for _, expected := range []string{
		"This version has no submitted source",
		`x-data="{ showAdmitted: true }"`,
	} {
		if !strings.Contains(html, expected) {
			t.Fatalf("rendered notice does not contain %q: %s", expected, html)
		}
	}
	if strings.Contains(html, "The source below is what was submitted") {
		t.Fatalf("the notice claims a submitted source that is not there: %s", html)
	}
}

// TestAdmissionNoticeListsUnmatchedFields covers a changed path the rendered
// job has no line for. The field changed all the same, so it is listed beside
// the rendering rather than left out of the tab altogether.
func TestAdmissionNoticeListsUnmatchedFields(t *testing.T) {
	html := renderAdmission(t, &JobAdmissionSummary{
		Controllers: []string{"labeller"},
		Changed: []AdmissionField{
			{Path: "/Meta/owner", Kind: "added", Controller: "labeller"},
			{Path: "/TaskGroups/web/Constraints/0", Kind: "added", Controller: "labeller"},
		},
		Lines: []AdmissionLine{
			{Text: `{`},
			{Text: `  "owner": "platform"`, Marker: AdmissionMarker{Kind: "added", Controller: "labeller"}},
			{Text: `}`},
		},
		Unmatched: []AdmissionField{
			{Path: "/TaskGroups/web/Constraints/0", Kind: "added", Controller: "labeller"},
		},
	})

	for _, expected := range []string{
		`data-testid="admission-unmatched"`,
		"/TaskGroups/web/Constraints/0",
		"Changed fields the stored job no longer has a line for",
	} {
		if !strings.Contains(html, expected) {
			t.Fatalf("rendered notice does not contain %q: %s", expected, html)
		}
	}
}

func TestAdmissionNoticeIsAbsentWithoutASummary(t *testing.T) {
	if html := renderAdmission(t, nil); strings.TrimSpace(html) != "" {
		t.Fatalf("expected no notice without a summary, got %q", html)
	}
}

func TestAdmissionNoticeFallsBackToTheFieldList(t *testing.T) {
	html := renderAdmission(t, &JobAdmissionSummary{
		Controllers: []string{"labeller"},
		Changed: []AdmissionField{
			{Path: "/TaskGroups/web/Count", Kind: "changed", Controller: "labeller"},
		},
	})

	for _, expected := range []string{
		"1 field was changed by admission controllers",
		`data-testid="admission-changed"`,
		"/TaskGroups/web/Count",
		"— changed by labeller",
	} {
		if !strings.Contains(html, expected) {
			t.Fatalf("rendered notice does not contain %q: %s", expected, html)
		}
	}
	if strings.Contains(html, `data-testid="admission-marked-line"`) {
		t.Fatalf("expected no marked lines without a rendering: %s", html)
	}
}

func TestAdmissionMarkerLabel(t *testing.T) {
	cases := map[AdmissionMarker]string{
		{Kind: "added", Controller: "labeller"}: "added by labeller",
		{Kind: "changed"}:                       "changed",
	}
	for marker, expected := range cases {
		if got := marker.Label(); got != expected {
			t.Fatalf("label for %+v is %q, want %q", marker, got, expected)
		}
	}
}

func TestDefinitionTabShowsTheAdmissionNotice(t *testing.T) {
	var output bytes.Buffer
	err := DefinitionTab(JobDefinition{
		JobID:       "example",
		Content:     `{"ID":"example"}`,
		JSONContent: `{"ID":"example"}`,
		Format:      "json",
		Admission: &JobAdmissionSummary{
			Controllers: []string{"labeller"},
			Changed: []AdmissionField{
				{Path: "/Meta/owner", Kind: "added", Controller: "labeller"},
			},
		},
	}).Render(context.Background(), &output)
	if err != nil {
		t.Fatalf("render definition tab: %v", err)
	}
	if !strings.Contains(output.String(), `data-testid="admission-notice"`) {
		t.Fatalf("definition tab does not show the admission notice: %s", output.String())
	}
}

func TestDefinitionTabWithoutAdmissionNotice(t *testing.T) {
	var output bytes.Buffer
	err := DefinitionTab(JobDefinition{
		JobID:       "example",
		Content:     `{"ID":"example"}`,
		JSONContent: `{"ID":"example"}`,
		Format:      "json",
	}).Render(context.Background(), &output)
	if err != nil {
		t.Fatalf("render definition tab: %v", err)
	}
	// The plan modal's panel is always in the markup and gated by Alpine; the
	// notice for a stored version is not.
	if strings.Contains(output.String(), `data-testid="admission-notice"`) {
		t.Fatalf("definition tab shows the admission notice without a record: %s", output.String())
	}
}

func TestPlanAdmissionPanel(t *testing.T) {
	var output bytes.Buffer
	if err := PlanAdmissionPanel().Render(context.Background(), &output); err != nil {
		t.Fatalf("render plan admission panel: %v", err)
	}
	html := output.String()
	for _, expected := range []string{
		`data-testid="plan-admission"`,
		`x-if="planResult.admission && planResult.admission.changes && planResult.admission.changes.length > 0"`,
		`x-for="change in planResult.admission.changes"`,
		`x-text="change.path"`,
		`x-text="'— ' + change.label"`,
	} {
		if !strings.Contains(html, expected) {
			t.Fatalf("rendered panel does not contain %q: %s", expected, html)
		}
	}
}

func TestJoinNames(t *testing.T) {
	cases := []struct {
		names    []string
		expected string
	}{
		{nil, ""},
		{[]string{"a"}, "a"},
		{[]string{"a", "b"}, "a and b"},
		{[]string{"a", "b", "c"}, "a, b and c"},
	}
	for _, tc := range cases {
		if got := joinNames(tc.names); got != tc.expected {
			t.Fatalf("joinNames(%v) = %q, want %q", tc.names, got, tc.expected)
		}
	}
}
