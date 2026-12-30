// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/open-wander/wander/api"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/jobspec2"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/shoenig/test/must"
)

// unknownFieldsJobHCL is a job file with fields no Wander release knows, at
// the top level, in a group and in a task.
const unknownFieldsJobHCL = `
job "unknown-fields" {
  datacenters = ["dc1"]
  foo         = "bar"
  group "web" {
    baz {
      qux = 1
    }
    task "app" {
      driver = "exec"
      unknown_attr = true
      config {
        command = "/bin/sleep"
      }
    }
  }
}`

var unknownFieldsHCLWarnings = []string{
	`group "web" -> task "app": unknown field "unknown_attr"`,
	`group "web": unknown field "baz"`,
	`job: unknown field "foo"`,
}

var unknownFieldsJSONWarnings = []string{
	`group "web" -> task "web": unknown field "Bar"`,
	`job: unknown field "Foo"`,
}

// jobRequestBody encodes a register or plan request for job, as the CLI
// sends it.
func jobRequestBody(t *testing.T, job *api.Job, plan bool, unknown []string) []byte {
	t.Helper()
	var req any = api.JobRegisterRequest{Job: job, UnknownFields: unknown}
	if plan {
		req = api.JobPlanRequest{Job: job, Diff: true, UnknownFields: unknown}
	}
	buf, err := json.Marshal(req)
	must.NoError(t, err)
	return buf
}

func knownFieldsBody(t *testing.T, plan bool) []byte {
	t.Helper()
	job := MockJob()
	job.ID = new("unknown-fields")
	return jobRequestBody(t, job, plan, nil)
}

// unknownFieldsJSONBody adds keys that api.Job does not have to a request, as
// a later client or a hand-written file would.
func unknownFieldsJSONBody(t *testing.T, plan bool) []byte {
	t.Helper()
	var raw map[string]any
	must.NoError(t, json.Unmarshal(knownFieldsBody(t, plan), &raw))
	rawJob := raw["Job"].(map[string]any)
	rawJob["Foo"] = 1
	rawTask := rawJob["TaskGroups"].([]any)[0].(map[string]any)["Tasks"].([]any)[0].(map[string]any)
	rawTask["Bar"] = map[string]any{"Nested": true}

	buf, err := json.Marshal(raw)
	must.NoError(t, err)
	return buf
}

// unknownFieldsHCLBody encodes a request the way the CLI does: the job parsed
// from the HCL file and the parser's unknown fields alongside it.
func unknownFieldsHCLBody(t *testing.T, plan bool) []byte {
	t.Helper()
	job, unknown, err := jobspec2.ParseWithUnknownFields(&jobspec2.ParseConfig{
		Path: "unknown.nomad.hcl",
		Body: []byte(unknownFieldsJobHCL),
	})
	must.NoError(t, err)
	must.Eq(t, unknownFieldsHCLWarnings, unknown)
	return jobRequestBody(t, job, plan, unknown)
}

type unknownFieldsCase struct {
	name     string
	body     func(t *testing.T, plan bool) []byte
	warnings []string
}

var unknownFieldsCases = []unknownFieldsCase{
	{name: "JSON submission", body: unknownFieldsJSONBody, warnings: unknownFieldsJSONWarnings},
	{name: "HCL submission", body: unknownFieldsHCLBody, warnings: unknownFieldsHCLWarnings},
	{name: "no unknown fields", body: knownFieldsBody},
}

// unknownFieldsEndpoints covers every route that registers or plans a job.
var unknownFieldsEndpoints = []struct {
	name string
	path string
	plan bool
}{
	{name: "PUT /v1/jobs", path: "/v1/jobs"},
	{name: "PUT /v1/job/:id", path: "/v1/job/unknown-fields"},
	{name: "PUT /v1/job/:id/plan", path: "/v1/job/unknown-fields/plan", plan: true},
}

func callJobEndpoint(s *TestAgent, path string, body []byte) (any, error) {
	req := httptest.NewRequest(http.MethodPut, path, bytes.NewReader(body))
	if path == "/v1/jobs" {
		return s.Server.JobsRequest(httptest.NewRecorder(), req)
	}
	return s.Server.JobSpecificRequest(httptest.NewRecorder(), req)
}

func responseWarnings(t *testing.T, obj any) string {
	t.Helper()
	switch out := obj.(type) {
	case structs.JobRegisterResponse:
		return out.Warnings
	case structs.JobPlanResponse:
		return out.Warnings
	}
	t.Fatalf("unexpected response type %T", obj)
	return ""
}

func TestHTTP_JobUnknownFields_Warn(t *testing.T) {
	ci.Parallel(t)
	// Without a client the registered jobs are not placed. A client running as
	// root would build a chroot from the host for them.
	noClient := func(c *Config) { c.Client.Enabled = false }
	httpTest(t, noClient, func(s *TestAgent) {
		for _, ep := range unknownFieldsEndpoints {
			for _, tc := range unknownFieldsCases {
				t.Run(ep.name+"/"+tc.name, func(t *testing.T) {
					obj, err := callJobEndpoint(s, ep.path, tc.body(t, ep.plan))
					must.NoError(t, err)

					warnings := responseWarnings(t, obj)
					if len(tc.warnings) == 0 {
						must.Eq(t, "", warnings)
						return
					}
					for _, w := range tc.warnings {
						must.StrContains(t, warnings, "* "+w)
					}
				})
			}
		}
	})
}

func TestHTTP_JobUnknownFields_Reject(t *testing.T) {
	ci.Parallel(t)
	httpTest(t, func(c *Config) {
		c.RejectUnknownJobFields = true
	}, func(s *TestAgent) {
		for _, ep := range unknownFieldsEndpoints {
			for _, tc := range unknownFieldsCases {
				t.Run(ep.name+"/"+tc.name, func(t *testing.T) {
					obj, err := callJobEndpoint(s, ep.path, tc.body(t, ep.plan))
					if len(tc.warnings) == 0 {
						must.NoError(t, err)
						must.Eq(t, "", responseWarnings(t, obj))
						return
					}

					var coded HTTPCodedError
					must.True(t, errors.As(err, &coded), must.Sprintf("want a coded error, got %v", err))
					must.Eq(t, http.StatusBadRequest, coded.Code())
					for _, w := range tc.warnings {
						must.StrContains(t, coded.Error(), "* "+w)
					}
				})
			}
		}
	})
}

// Warnings the servers return must survive next to the unknown fields.
func TestMergeUnknownFieldWarnings(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name     string
		unknown  []string
		warnings string
		want     string
	}{
		{name: "none", want: ""},
		{name: "server only", warnings: "1 warning:\n\n* deprecated", want: "1 warning:\n\n* deprecated"},
		{
			name:    "unknown only",
			unknown: []string{`job: unknown field "a"`},
			want:    "1 warning:\n\n* job: unknown field \"a\"",
		},
		{
			name:     "both",
			unknown:  []string{`job: unknown field "a"`},
			warnings: "2 warnings:\n\n* first\n* second",
			want:     "3 warnings:\n\n* job: unknown field \"a\"\n* first\n* second",
		},
		{
			name:     "unformatted server warning",
			unknown:  []string{`job: unknown field "a"`},
			warnings: "plain text",
			want:     "2 warnings:\n\n* job: unknown field \"a\"\n* plain text",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			must.Eq(t, tc.want, mergeUnknownFieldWarnings(tc.unknown, tc.warnings))
		})
	}
}
