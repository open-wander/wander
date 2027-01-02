// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/mitchellh/cli"
	"github.com/open-wander/wander/api"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/command/agent"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/posener/complete"
	"github.com/shoenig/test/must"
	"github.com/stretchr/testify/assert"
)

func TestInspectCommand_Implements(t *testing.T) {
	ci.Parallel(t)
	var _ cli.Command = &JobInspectCommand{}
}

func TestInspectCommand_Fails(t *testing.T) {
	ci.Parallel(t)
	srv, _, url := testServer(t, false, nil)
	defer srv.Shutdown()

	ui := cli.NewMockUi()
	cmd := &JobInspectCommand{Ui: ui}

	// Fails on misuse
	if code := cmd.Run([]string{"some", "bad", "args"}); code != 1 {
		t.Fatalf("expected exit code 1, got: %d", code)
	}
	if out := ui.ErrorWriter.String(); !strings.Contains(out, commandErrorText(cmd)) {
		t.Fatalf("expected help output, got: %s", out)
	}
	ui.ErrorWriter.Reset()

	// Fails on nonexistent job ID
	if code := cmd.Run([]string{"-address=" + url, "nope"}); code != 1 {
		t.Fatalf("expect exit 1, got: %d", code)
	}
	if out := ui.ErrorWriter.String(); !strings.Contains(out, "No job(s) with prefix or ID") {
		t.Fatalf("expect not found error, got: %s", out)
	}
	ui.ErrorWriter.Reset()

	// Fails on connection failure
	if code := cmd.Run([]string{"-address=nope", "nope"}); code != 1 {
		t.Fatalf("expected exit code 1, got: %d", code)
	}
	if out := ui.ErrorWriter.String(); !strings.Contains(out, "Error querying job prefix") {
		t.Fatalf("expected failed query error, got: %s", out)
	}
	ui.ErrorWriter.Reset()

	// Failed on both -json and -t options are specified
	if code := cmd.Run([]string{"-address=" + url, "-json", "-t", "{{.ID}}"}); code != 1 {
		t.Fatalf("expected exit 1, got: %d", code)
	}
	if out := ui.ErrorWriter.String(); !strings.Contains(out, "Both json and template formatting are not allowed") {
		t.Fatalf("expected getting formatter error, got: %s", out)
	}
}

func TestInspectCommand_AutocompleteArgs(t *testing.T) {
	ci.Parallel(t)
	assert := assert.New(t)

	srv, _, url := testServer(t, true, nil)
	defer srv.Shutdown()

	ui := cli.NewMockUi()
	cmd := &JobInspectCommand{Ui: ui, flagAddress: url}

	state := srv.Agent.Server().State()
	j := mock.Job()
	assert.Nil(state.UpsertJob(structs.MsgTypeTestSetup, 1000, nil, j))

	prefix := j.ID[:len(j.ID)-5]
	args := complete.Args{Last: prefix}
	predictor := cmd.AutocompleteArgs()

	res := predictor.Predict(args)
	assert.Equal(1, len(res))
	assert.Equal(j.ID, res[0])
}

func TestJobInspectCommand_ACL(t *testing.T) {
	ci.Parallel(t)

	// Start server with ACL enabled.
	srv, _, url := testServer(t, true, func(c *agent.Config) {
		c.ACL.Enabled = true
	})
	defer srv.Shutdown()

	// Create a job
	job := mock.MinJob()
	state := srv.Agent.Server().State()
	err := state.UpsertJob(structs.MsgTypeTestSetup, 100, nil, job)
	must.NoError(t, err)

	testCases := []struct {
		name        string
		jobPrefix   bool
		aclPolicy   string
		expectedErr string
	}{
		{
			name:        "no token",
			aclPolicy:   "",
			expectedErr: api.PermissionDeniedErrorContent,
		},
		{
			name: "missing read-job",
			aclPolicy: `
namespace "default" {
	capabilities = ["list-jobs"]
}
`,
			expectedErr: api.PermissionDeniedErrorContent,
		},
		{
			name: "read-job allowed",
			aclPolicy: `
namespace "default" {
	capabilities = ["read-job"]
}
`,
		},
		{
			name:      "job prefix requires list-job",
			jobPrefix: true,
			aclPolicy: `
namespace "default" {
	capabilities = ["read-job"]
}
`,
			expectedErr: "job not found",
		},
		{
			name:      "job prefix works with list-job",
			jobPrefix: true,
			aclPolicy: `
namespace "default" {
	capabilities = ["read-job", "list-jobs"]
}
`,
		},
	}

	for i, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			ui := cli.NewMockUi()
			cmd := &JobInspectCommand{Ui: ui}
			args := []string{
				"-address", url,
			}

			if tc.aclPolicy != "" {
				// Create ACL token with test case policy and add it to the
				// command.
				policyName := nonAlphaNum.ReplaceAllString(tc.name, "-")
				token := mock.CreatePolicyAndToken(t, state, uint64(302+i), policyName, tc.aclPolicy)
				args = append(args, "-token", token.SecretID)
			}

			// Add job ID or job ID prefix to the command.
			if tc.jobPrefix {
				args = append(args, job.ID[:3])
			} else {
				args = append(args, job.ID)
			}

			// Run command.
			code := cmd.Run(args)
			if tc.expectedErr == "" {
				must.Zero(t, code)
			} else {
				must.One(t, code)
				must.StrContains(t, ui.ErrorWriter.String(), tc.expectedErr)
			}
		})
	}
}

// inspectWithAdmission puts a job and an admission record in the state store,
// so that the inspect command has something to report.
func inspectWithAdmission(t *testing.T, srv *agent.TestAgent, changed bool) *structs.Job {
	t.Helper()

	job := mock.Job()
	record := &structs.JobAdmissionRecord{
		RequestID:   "4a2f0a2e-0f0e-4f2a-9a9f-7f1a6b2f3c4d",
		Operation:   "register",
		Fingerprint: "a1b2c3d4e5f60718",
		Caller:      &structs.AdmissionCaller{Kind: structs.AdmissionCallerACLDisabled},
		Controllers: []*structs.AdmissionControllerRecord{{
			Name:          "labeller",
			Result:        structs.AdmissionResultPassed,
			FailurePolicy: "fail",
		}},
	}
	if changed {
		record.Controllers[0].Result = structs.AdmissionResultMutated
		record.Controllers[0].Changes = []structs.AdmissionChange{{
			Path: "/Meta/owner", Kind: structs.AdmissionChangeAdded,
		}}
	}

	must.NoError(t, srv.Agent.Server().State().UpsertJobWithAdmission(
		structs.MsgTypeTestSetup, 1000, nil, record, job))
	return job
}

// TestInspectCommand_AdmissionNote checks that inspect still prints the stored
// job on stdout and adds a note on stderr when the controllers changed it, so
// that a script reading the job is unaffected.
func TestInspectCommand_AdmissionNote(t *testing.T) {
	ci.Parallel(t)

	srv, _, url := testServer(t, true, nil)
	defer srv.Shutdown()

	job := inspectWithAdmission(t, srv, true)

	ui := cli.NewMockUi()
	cmd := &JobInspectCommand{Ui: ui}
	must.Zero(t, cmd.Run([]string{"-address=" + url, job.ID}))

	// The job itself, unchanged, on stdout.
	must.StrContains(t, ui.OutputWriter.String(), job.ID)
	must.StrNotContains(t, ui.OutputWriter.String(), "admission")

	// The note, on stderr.
	must.StrContains(t, ui.ErrorWriter.String(), "1 field of this job version was set by admission controller (labeller)")
	must.StrContains(t, ui.ErrorWriter.String(), "-admission")
}

// TestInspectCommand_AdmissionNote_Quiet checks that the note is left out for
// -json and -t, whose output a reader is parsing, and when the controllers
// changed nothing.
func TestInspectCommand_AdmissionNote_Quiet(t *testing.T) {
	ci.Parallel(t)

	srv, _, url := testServer(t, true, nil)
	defer srv.Shutdown()

	job := inspectWithAdmission(t, srv, true)

	ui := cli.NewMockUi()
	cmd := &JobInspectCommand{Ui: ui}
	must.Zero(t, cmd.Run([]string{"-address=" + url, "-json", job.ID}))
	must.StrNotContains(t, ui.ErrorWriter.String(), "admission")

	unchanged := inspectWithAdmission(t, srv, false)
	ui = cli.NewMockUi()
	cmd = &JobInspectCommand{Ui: ui}
	must.Zero(t, cmd.Run([]string{"-address=" + url, unchanged.ID}))
	must.StrNotContains(t, ui.ErrorWriter.String(), "admission")
}

// TestInspectCommand_AdmissionNote_NoRecord checks that a job no controller
// ever ran over inspects exactly as it did before, note included.
func TestInspectCommand_AdmissionNote_NoRecord(t *testing.T) {
	ci.Parallel(t)

	srv, _, url := testServer(t, true, nil)
	defer srv.Shutdown()

	job := mock.Job()
	must.NoError(t, srv.Agent.Server().State().UpsertJob(
		structs.MsgTypeTestSetup, 1000, nil, job))

	ui := cli.NewMockUi()
	cmd := &JobInspectCommand{Ui: ui}
	must.Zero(t, cmd.Run([]string{"-address=" + url, job.ID}))
	must.StrContains(t, ui.OutputWriter.String(), job.ID)
	must.Eq(t, "", ui.ErrorWriter.String())
}

// TestInspectCommand_Admission checks the -admission flag, which prints the
// record instead of the job.
func TestInspectCommand_Admission(t *testing.T) {
	ci.Parallel(t)

	srv, _, url := testServer(t, true, nil)
	defer srv.Shutdown()

	job := inspectWithAdmission(t, srv, true)

	ui := cli.NewMockUi()
	cmd := &JobInspectCommand{Ui: ui}
	must.Zero(t, cmd.Run([]string{"-address=" + url, "-admission", job.ID}))

	out := ui.OutputWriter.String()
	must.StrContains(t, out, "labeller")
	must.StrContains(t, out, "/Meta/owner")
	must.StrContains(t, out, "added")
	// The job itself is not printed: the flag asked for the record.
	must.StrNotContains(t, out, "TaskGroups")

	// And a version with no record says so rather than failing.
	plain := mock.Job()
	must.NoError(t, srv.Agent.Server().State().UpsertJob(
		structs.MsgTypeTestSetup, 1001, nil, plain))

	ui = cli.NewMockUi()
	cmd = &JobInspectCommand{Ui: ui}
	must.Zero(t, cmd.Run([]string{"-address=" + url, "-admission", plain.ID}))
	must.StrContains(t, ui.OutputWriter.String(), "No admission controller ran")
}

// TestInspectCommand_Admission_JSON checks that -admission respects -json, so
// that the record can be read by a script.
func TestInspectCommand_Admission_JSON(t *testing.T) {
	ci.Parallel(t)

	srv, _, url := testServer(t, true, nil)
	defer srv.Shutdown()

	job := inspectWithAdmission(t, srv, true)

	ui := cli.NewMockUi()
	cmd := &JobInspectCommand{Ui: ui}
	must.Zero(t, cmd.Run([]string{"-address=" + url, "-admission", "-json", job.ID}))

	var out api.JobAdmission
	must.NoError(t, json.Unmarshal([]byte(ui.OutputWriter.String()), &out))
	must.Eq(t, "labeller", out.Record.Controllers[0].Name)
	must.Eq(t, "/Meta/owner", out.Changes[0].Path)
	must.Eq(t, "labeller", out.Changes[0].Controller)
}
