package jobspartials

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestDefinitionTabKeepsContentOutOfAlpineExpression(t *testing.T) {
	definition := "job `quoted` {\n  meta { value = \"${literal}\" }\n}"
	var output bytes.Buffer
	err := DefinitionTab(JobDefinition{
		JobID:       "example",
		Content:     definition,
		HCLContent:  definition,
		JSONContent: `{"ID":"example"}`,
		Variables:   `image = "busybox:stable"`,
		Format:      "hcl",
		ModifyIndex: 42,
		CanEdit:     true,
	}).Render(context.Background(), &output)
	if err != nil {
		t.Fatalf("render definition tab: %v", err)
	}

	html := output.String()
	for _, expected := range []string{
		`x-data="jobDefinitionEditor"`,
		`x-ref="definitionSource"`,
		`x-ref="hclSource"`,
		`x-ref="jsonSource"`,
		`x-ref="variablesSource"`,
		`data-job-modify-index="42"`,
		`Job Spec`,
		`Full Definition`,
		`Review changes`,
		`image = &#34;busybox:stable&#34;`,
		"${literal}",
	} {
		if !strings.Contains(html, expected) {
			t.Fatalf("rendered definition does not contain %q: %s", expected, html)
		}
	}
	if strings.Contains(html, "jobDefinitionEditor(") {
		t.Fatalf("job content must not be embedded in the Alpine expression: %s", html)
	}
}

func TestDefinitionTabHidesEditControlsWithoutSubmitPermission(t *testing.T) {
	var output bytes.Buffer
	err := DefinitionTab(JobDefinition{
		JobID:       "example",
		Content:     `{"ID":"example"}`,
		JSONContent: `{"ID":"example"}`,
		Format:      "json",
		CanEdit:     false,
	}).Render(context.Background(), &output)
	if err != nil {
		t.Fatalf("render definition tab: %v", err)
	}

	html := output.String()
	if strings.Contains(html, `@click="toggleEdit"`) || strings.Contains(html, `@click="planJob"`) {
		t.Fatalf("definition rendered edit controls without submit permission: %s", html)
	}
}

func TestVersionsTabRevertsThroughTheRevertComponent(t *testing.T) {
	var output bytes.Buffer
	versions := []JobVersion{{Version: 4, Active: true}, {Version: 3}}
	if err := VersionsTab(versions, "nightly/periodic-1").Render(context.Background(), &output); err != nil {
		t.Fatalf("render versions tab: %v", err)
	}
	html := output.String()
	for _, expected := range []string{
		`x-data="jobVersionRevert"`,
		`data-revert-base="/ui/jobs/nightly%2Fperiodic-1/versions/"`,
		`@click="openRevert(3)"`,
		`@click="confirmRevert"`,
		`@htmx:after-request="revertFinished"`,
	} {
		if !strings.Contains(html, expected) {
			t.Errorf("versions tab does not contain %s", expected)
		}
	}
	if strings.Contains(html, "openRevert(4)") {
		t.Error("the active version offers a revert")
	}
	if strings.Contains(html, "${jobID}") || strings.Contains(html, ":hx-post") {
		t.Error("the revert URL is still built in an attribute expression")
	}
}
