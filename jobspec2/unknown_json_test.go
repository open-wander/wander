// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package jobspec2

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/open-wander/wander/ci"
	"github.com/shoenig/test/must"
)

func TestUnknownJSONJobFields(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name     string
		job      string
		warnings []string
	}{
		{
			name: "no unknown fields",
			job: `{
  "ID": "example",
  "Datacenters": ["dc1"],
  "Meta": {"anything": "goes"},
  "TaskGroups": [{
    "Name": "web",
    "Count": 1,
    "Volumes": {"data": {"Type": "host", "Source": "data"}},
    "Tasks": [{
      "Name": "app",
      "Driver": "docker",
      "Config": {"image": "redis", "nested": {"free": "form"}},
      "Env": {"A": "B"},
      "Resources": {"CPU": 100, "Networks": [{"MBits": 10}]}
    }]
  }]
}`,
		},
		{
			name: "keys match case-insensitively like encoding/json",
			job:  `{"id": "example", "taskgroups": [{"name": "web", "count": 1}]}`,
		},
		{
			name:     "top level",
			job:      `{"ID": "example", "Foo": 1}`,
			warnings: []string{`job: unknown field "Foo"`},
		},
		{
			name:     "null value is still unknown",
			job:      `{"ID": "example", "Foo": null}`,
			warnings: []string{`job: unknown field "Foo"`},
		},
		{
			name:     "group",
			job:      `{"ID": "example", "TaskGroups": [{"Name": "web", "Foo": {"Bar": 1}}]}`,
			warnings: []string{`group "web": unknown field "Foo"`},
		},
		{
			name:     "task",
			job:      `{"ID": "example", "TaskGroups": [{"Name": "web", "Tasks": [{"Name": "app", "Foo": 1}]}]}`,
			warnings: []string{`group "web" -> task "app": unknown field "Foo"`},
		},
		{
			name: "nested struct in task",
			job: `{"ID": "example", "TaskGroups": [{"Name": "web", "Tasks": [
  {"Name": "app", "Resources": {"CPU": 100, "Foo": 1}}]}]}`,
			warnings: []string{`group "web" -> task "app" -> Resources: unknown field "Foo"`},
		},
		{
			name:     "slice element",
			job:      `{"ID": "example", "TaskGroups": [{"Name": "web", "Services": [{"Name": "a"}, {"Name": "b", "Foo": 1}]}]}`,
			warnings: []string{`group "web" -> Services[1]: unknown field "Foo"`},
		},
		{
			name:     "map element",
			job:      `{"ID": "example", "TaskGroups": [{"Name": "web", "Volumes": {"data": {"Type": "host", "Foo": 1}}}]}`,
			warnings: []string{`group "web" -> Volumes["data"]: unknown field "Foo"`},
		},
		{
			name:     "group without a name",
			job:      `{"ID": "example", "TaskGroups": [{"Foo": 1}]}`,
			warnings: []string{`TaskGroups[0]: unknown field "Foo"`},
		},
		{
			name: "several, sorted",
			job:  `{"ID": "example", "Zed": 1, "Alpha": 2, "TaskGroups": [{"Name": "web", "Foo": 1}]}`,
			warnings: []string{
				`group "web": unknown field "Foo"`,
				`job: unknown field "Alpha"`,
				`job: unknown field "Zed"`,
			},
		},
		{
			name: "service namespace written by the servers",
			job:  `{"ID": "example", "TaskGroups": [{"Name": "web", "Services": [{"Name": "a", "Namespace": "default"}]}]}`,
		},
		{
			name: "wrong type is left to the decoder",
			job:  `{"ID": "example", "TaskGroups": {"Name": "web"}}`,
		},
		{
			name: "secrets at job, group and task level",
			job: `{"ID": "example", "Secrets": [{"Name": "j"}], "TaskGroups": [{"Name": "web", "Secrets": [{"Name": "g"}],
  "Tasks": [{"Name": "app", "Secrets": [{"Name": "t", "Provider": "nomad", "Path": "a", "Config": {"any": {"thing": 1}}, "Env": {"K": "v"}}]}]}]}`,
		},
		{
			name:     "unknown field in a task secret",
			job:      `{"ID": "example", "TaskGroups": [{"Name": "web", "Tasks": [{"Name": "app", "Secrets": [{"Name": "t", "Foo": 1}]}]}]}`,
			warnings: []string{`group "web" -> task "app" -> Secrets[0]: unknown field "Foo"`},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			warnings, err := UnknownJSONJobFields([]byte(tc.job))
			must.NoError(t, err)
			must.Eq(t, tc.warnings, warnings)
		})
	}
}

func TestUnknownJSONRequestJobFields(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name     string
		body     string
		warnings []string
	}{
		{
			name:     "job key",
			body:     `{"Job": {"ID": "example", "Foo": 1}, "EnforceIndex": true}`,
			warnings: []string{`job: unknown field "Foo"`},
		},
		{
			name:     "job key in another case",
			body:     `{"job": {"ID": "example", "Foo": 1}}`,
			warnings: []string{`job: unknown field "Foo"`},
		},
		{
			name: "unknown request keys are not job fields",
			body: `{"Job": {"ID": "example"}, "SomeNewOption": true}`,
		},
		{name: "no job", body: `{"Diff": true}`},
		{name: "null job", body: `{"Job": null}`},
		{name: "not an object", body: `[1, 2]`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			warnings, err := UnknownJSONRequestJobFields([]byte(tc.body))
			must.NoError(t, err)
			must.Eq(t, tc.warnings, warnings)
		})
	}
}

func TestUnknownJSONJobFields_InvalidJSON(t *testing.T) {
	ci.Parallel(t)

	_, err := UnknownJSONJobFields([]byte(`{"ID": `))
	must.Error(t, err)
}

// A job the api package encodes itself must never produce a warning, or every
// job the CLI sends would warn.
func TestUnknownJSONJobFields_APIJobRoundTrip(t *testing.T) {
	ci.Parallel(t)

	job, err := Parse("example.hcl", strings.NewReader(`
job "example" {
  datacenters = ["dc1"]
  group "web" {
    network {
      port "http" {}
    }
    service {
      name = "web"
      port = "http"
      check {
        type     = "http"
        path     = "/"
        interval = "10s"
        timeout  = "2s"
      }
    }
    task "app" {
      driver = "docker"
      config {
        image = "redis"
      }
      template {
        data        = "x"
        destination = "local/x"
      }
      resources {
        cpu    = 100
        memory = 64
      }
    }
  }
}`))
	must.NoError(t, err)
	job.Canonicalize()

	buf, err := json.Marshal(job)
	must.NoError(t, err)
	warnings, err := UnknownJSONJobFields(buf)
	must.NoError(t, err)
	must.SliceEmpty(t, warnings)
}
