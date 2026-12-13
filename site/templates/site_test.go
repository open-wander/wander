package templates

import (
	"bytes"
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/open-wander/wander/jobspec2"
)

func TestPagesHaveDocumentLandmarks(t *testing.T) {
	for _, page := range Pages() {
		t.Run(page.Output, func(t *testing.T) {
			var output bytes.Buffer
			if err := page.Component.Render(context.Background(), &output); err != nil {
				t.Fatal(err)
			}
			html := output.String()
			for _, required := range []string{"<!doctype html>", "<title>", `<main id="main">`, "<footer", `<link rel="icon" type="image/svg+xml" href="/assets/favicon.svg">`} {
				if !strings.Contains(strings.ToLower(html), strings.ToLower(required)) {
					t.Errorf("missing %q", required)
				}
			}
			// The header and the footer each show the same icon as the browser tab
			if got := strings.Count(html, `<img src="/assets/favicon.svg" alt=""`); got != 2 {
				t.Errorf("expected the Wander icon twice, got %d", got)
			}
		})
	}
}

func TestHelloWanderJobParses(t *testing.T) {
	job, err := jobspec2.Parse("hello-wander.nomad.hcl", strings.NewReader(HelloWanderJob))
	if err != nil {
		t.Fatalf("parse tutorial job: %v", err)
	}
	if job.ID == nil || *job.ID != "hello-wander" {
		t.Fatalf("unexpected job ID: %#v", job.ID)
	}
}

func TestOpenBaoJobParses(t *testing.T) {
	job, err := jobspec2.Parse("hello.nomad.hcl", strings.NewReader(OpenBaoJob))
	if err != nil {
		t.Fatalf("parse tutorial job: %v", err)
	}
	if job.ID == nil || *job.ID != "hello" {
		t.Fatalf("unexpected job ID: %#v", job.ID)
	}
	task := job.TaskGroups[0].Tasks[0]
	if task.Vault == nil || task.Vault.Role == nil || *task.Vault.Role != "hello" {
		t.Fatalf("task vault block = %#v, want role hello", task.Vault)
	}
	if len(task.Vault.Policies) != 0 {
		t.Fatal("a task that logs in may not set policies")
	}
}

// The role must admit the tutorial job's identity: same audience as the agent
// configuration, bound to the job ID, granting the policy the tutorial writes.
func TestOpenBaoRoleMatchesTutorial(t *testing.T) {
	var role struct {
		BoundAudiences []string          `json:"bound_audiences"`
		BoundClaims    map[string]string `json:"bound_claims"`
		TokenPolicies  []string          `json:"token_policies"`
	}
	if err := json.Unmarshal([]byte(OpenBaoRole), &role); err != nil {
		t.Fatalf("role is not valid JSON: %v", err)
	}
	if !slices.Equal(role.BoundAudiences, []string{"openbao.io"}) || !strings.Contains(OpenBaoAgentConfig, `aud = ["openbao.io"]`) {
		t.Fatalf("role audience %v does not match the agent configuration", role.BoundAudiences)
	}
	if role.BoundClaims["nomad_job_id"] != "hello" {
		t.Fatalf("role bound to job %q, want hello", role.BoundClaims["nomad_job_id"])
	}
	if !slices.Equal(role.TokenPolicies, []string{"hello-read"}) || !strings.Contains(OpenBaoPolicy, `"secret/data/hello"`) {
		t.Fatalf("role policies %v do not match the tutorial policy", role.TokenPolicies)
	}
}
