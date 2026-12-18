// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/mitchellh/cli"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/command/agent"
	"github.com/shoenig/test/must"
)

const unknownFieldsHCLJob = `
job "unknown-fields-hcl" {
  datacenters = ["dc1"]
  foo         = "bar"
  group "web" {
    task "app" {
      driver = "mock_driver"
      later_release_option {
        enabled = true
      }
      config {
        run_for = "1s"
      }
    }
  }
}`

const unknownFieldsJSONJob = `{
  "Job": {
    "ID": "unknown-fields-json",
    "Name": "unknown-fields-json",
    "Type": "service",
    "Datacenters": ["dc1"],
    "Foo": 1,
    "TaskGroups": [{
      "Name": "web",
      "Count": 1,
      "Tasks": [{
        "Name": "app",
        "Driver": "mock_driver",
        "Config": {"run_for": "1s"},
        "Bar": true
      }]
    }]
  }
}`

const knownFieldsHCLJob = `
job "known-fields" {
  datacenters = ["dc1"]
  group "web" {
    task "app" {
      driver = "mock_driver"
      config {
        run_for = "1s"
      }
    }
  }
}`

func TestJobRunPlan_UnknownFields(t *testing.T) {
	ci.Parallel(t)

	_, _, warnAddr := testServer(t, false, nil)
	_, _, rejectAddr := testServer(t, false, func(c *agent.Config) {
		c.RejectUnknownJobFields = true
	})

	dir := t.TempDir()
	write := func(name, body string) string {
		path := filepath.Join(dir, name)
		must.NoError(t, os.WriteFile(path, []byte(body), 0o600))
		return path
	}
	hclFile := write("unknown.nomad.hcl", unknownFieldsHCLJob)
	jsonFile := write("unknown.json", unknownFieldsJSONJob)
	knownFile := write("known.nomad.hcl", knownFieldsHCLJob)

	hclWarnings := []string{
		`group "web" -> task "app": unknown field "later_release_option"`,
		`job: unknown field "foo"`,
	}
	jsonWarnings := []string{
		`group "web" -> task "app": unknown field "Bar"`,
		`job: unknown field "Foo"`,
	}

	run := func(c cli.Command, ui *cli.MockUi, args ...string) (string, string, int) {
		code := c.Run(args)
		return ui.OutputWriter.String(), ui.ErrorWriter.String(), code
	}

	cases := []struct {
		name     string
		cmd      string
		reject   bool
		args     []string
		code     int
		stderr   []string
		noStderr bool
	}{
		{
			name:   "run HCL warns",
			cmd:    "run",
			args:   []string{"-detach", hclFile},
			code:   0,
			stderr: hclWarnings,
		},
		{
			name:   "run JSON warns",
			cmd:    "run",
			args:   []string{"-detach", "-json", jsonFile},
			code:   0,
			stderr: jsonWarnings,
		},
		{
			// -output prints the job instead of submitting it, and the JSON
			// it prints has lost the unknown fields.
			name:   "run -output warns",
			cmd:    "run",
			args:   []string{"-output", hclFile},
			code:   0,
			stderr: hclWarnings,
		},
		{
			name:     "run without unknown fields is quiet",
			cmd:      "run",
			args:     []string{"-detach", knownFile},
			code:     0,
			noStderr: true,
		},
		{
			// The run cases above registered the same jobs, so the plans
			// have no changes and exit 0; the warnings must not change that.
			// The cases therefore run in order, not in parallel.
			name:   "plan HCL warns",
			cmd:    "plan",
			args:   []string{hclFile},
			code:   0,
			stderr: hclWarnings,
		},
		{
			name:   "plan JSON warns",
			cmd:    "plan",
			args:   []string{"-json", jsonFile},
			code:   0,
			stderr: jsonWarnings,
		},
		{
			name:   "run HCL refused",
			cmd:    "run",
			reject: true,
			args:   []string{"-detach", hclFile},
			code:   1,
			stderr: append([]string{"reject_unknown_job_fields"}, hclWarnings...),
		},
		{
			name:   "run JSON refused",
			cmd:    "run",
			reject: true,
			args:   []string{"-detach", "-json", jsonFile},
			code:   1,
			stderr: append([]string{"reject_unknown_job_fields"}, jsonWarnings...),
		},
		{
			name:   "plan HCL refused",
			cmd:    "plan",
			reject: true,
			args:   []string{hclFile},
			code:   255,
			stderr: append([]string{"reject_unknown_job_fields"}, hclWarnings...),
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			addr := warnAddr
			if tc.reject {
				addr = rejectAddr
			}
			ui := cli.NewMockUi()
			meta := Meta{Ui: ui}

			var c cli.Command
			switch tc.cmd {
			case "run":
				c = &JobRunCommand{Meta: meta}
			case "plan":
				c = &JobPlanCommand{Meta: meta}
			}

			stdout, stderr, code := run(c, ui, append([]string{"-address", addr}, tc.args...)...)
			must.Eq(t, tc.code, code, must.Sprintf("stdout: %s\nstderr: %s", stdout, stderr))
			if tc.noStderr {
				must.Eq(t, "", stderr)
			}
			for _, want := range tc.stderr {
				must.StrContains(t, stderr, want)
				must.StrNotContains(t, stdout, want)
			}
		})
	}
}

// job validate shares the parser, so it must not lose the unknown fields
// without a word either.
func TestJobValidate_UnknownFields(t *testing.T) {
	ci.Parallel(t)

	path := filepath.Join(t.TempDir(), "unknown.nomad.hcl")
	must.NoError(t, os.WriteFile(path, []byte(unknownFieldsHCLJob), 0o600))

	ui := cli.NewMockUi()
	cmd := &JobValidateCommand{Meta: Meta{Ui: ui}}
	code := cmd.Run([]string{"-address", "http://127.0.0.1:1", path})
	must.Zero(t, code, must.Sprintf("stderr: %s", ui.ErrorWriter.String()))
	must.StrContains(t, ui.ErrorWriter.String(), `job: unknown field "foo"`)
	must.StrContains(t, ui.ErrorWriter.String(), `group "web" -> task "app": unknown field "later_release_option"`)
}
