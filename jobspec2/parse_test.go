// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package jobspec2

import (
	"bytes"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/open-wander/wander/api"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/jobspec"
	"github.com/shoenig/test/must"
	"github.com/stretchr/testify/require"
)

func TestEquivalentToHCL1(t *testing.T) {
	ci.Parallel(t)

	hclSpecDir := "../jobspec/test-fixtures/"
	fis, err := os.ReadDir(hclSpecDir)
	require.NoError(t, err)

	for _, fi := range fis {
		name := fi.Name()

		t.Run(name, func(t *testing.T) {
			f, err := os.Open(hclSpecDir + name)
			require.NoError(t, err)
			defer f.Close()

			job1, err := jobspec.Parse(f)
			if err != nil {
				t.Skip("file is not parsable in v1")
			}

			f.Seek(0, 0)

			job2, err := Parse(name, f)
			require.NoError(t, err)

			require.Equal(t, job1, job2)
		})
	}
}

func TestEquivalentToHCL1_ComplexConfig(t *testing.T) {
	ci.Parallel(t)

	name := "./test-fixtures/config-compatibility.hcl"
	f, err := os.Open(name)
	require.NoError(t, err)
	defer f.Close()

	job1, err := jobspec.Parse(f)
	require.NoError(t, err)

	f.Seek(0, 0)

	job2, err := Parse(name, f)
	require.NoError(t, err)

	require.Equal(t, job1, job2)
}

func TestParse_ConnectJob(t *testing.T) {
	ci.Parallel(t)

	name := "./test-fixtures/connect-example.hcl"
	f, err := os.Open(name)
	must.NoError(t, err)
	t.Cleanup(func() { _ = f.Close() })

	job2, err := Parse(name, f)
	must.NoError(t, err)

	timeout := job2.TaskGroups[0].Services[0].Connect.SidecarService.Proxy.Upstreams[0].Config["connect_timeout_ms"]
	must.Eq(t, 9999, timeout)
}

func TestParse_DistinctHostsValues(t *testing.T) {
	ci.Parallel(t)

	hcl := `
job "example" {
  constraint {
    distinct_hosts = true
  }
  constraint {
    distinct_hosts = false
  }
}
`

	job, err := Parse("input.hcl", strings.NewReader(hcl))
	require.NoError(t, err)
	require.Equal(t, []*api.Constraint{
		{Operand: api.ConstraintDistinctHosts},
		{RTarget: "false", Operand: api.ConstraintDistinctHosts},
	}, job.Constraints)
}

func TestParse_AffinityWeightDoesNotOverflow(t *testing.T) {
	ci.Parallel(t)

	hcl := `
job "example" {
  affinity {
    attribute = "${node.datacenter}"
    value     = "dc1"
    weight    = 156
  }
}
`

	_, err := Parse("input.hcl", strings.NewReader(hcl))
	require.ErrorContains(t, err, "Affinity weight must be within the range [-100,100]")
}

func TestParse_VarsAndFunctions(t *testing.T) {
	ci.Parallel(t)

	hcl := `
variables {
  region_var = "default"
}
job "example" {
  datacenters = [for s in ["dc1", "dc2"] : upper(s)]
  region      = var.region_var
}
`

	out, err := ParseWithConfig(&ParseConfig{
		Path:    "input.hcl",
		Body:    []byte(hcl),
		ArgVars: []string{"region_var=aug"},
		AllowFS: true,
	})
	require.NoError(t, err)

	require.Equal(t, []string{"DC1", "DC2"}, out.Datacenters)
	require.NotNil(t, out.Region)
	require.Equal(t, "aug", *out.Region)
}

func TestParse_VariablesDefaultsAndSet(t *testing.T) {
	ci.Parallel(t)

	hcl := `
variables {
  region_var = "default_region"
}

variable "dc_var" {
  default = "default_dc"
}

variable "obj_var" {
  type = object({
    a = string
    b = optional(string)
    c = optional(number, 5)
  })
  default = { a = "default_a" }
}

job "example" {
  datacenters = [var.dc_var]
  region      = var.region_var

  meta {
    obj = jsonencode(var.obj_var)
  }
}
`

	t.Run("defaults", func(t *testing.T) {
		out, err := ParseWithConfig(&ParseConfig{
			Path:    "input.hcl",
			Body:    []byte(hcl),
			AllowFS: true,
		})
		require.NoError(t, err)

		require.Equal(t, []string{"default_dc"}, out.Datacenters)
		require.NotNil(t, out.Region)
		require.Equal(t, "default_region", *out.Region)
		require.Equal(t, `{"a":"default_a","b":null,"c":5}`, out.Meta["obj"])
	})

	t.Run("set via -var args", func(t *testing.T) {
		out, err := ParseWithConfig(&ParseConfig{
			Path:    "input.hcl",
			Body:    []byte(hcl),
			ArgVars: []string{"dc_var=set_dc", "region_var=set_region", `obj_var={a="set_a",b="set_b"}`},
			AllowFS: true,
		})
		require.NoError(t, err)

		require.Equal(t, []string{"set_dc"}, out.Datacenters)
		require.NotNil(t, out.Region)
		require.Equal(t, "set_region", *out.Region)
		require.Equal(t, `{"a":"set_a","b":"set_b","c":5}`, out.Meta["obj"])
	})

	t.Run("set via envvars", func(t *testing.T) {
		out, err := ParseWithConfig(&ParseConfig{
			Path: "input.hcl",
			Body: []byte(hcl),
			Envs: []string{
				"NOMAD_VAR_dc_var=set_dc",
				"NOMAD_VAR_region_var=set_region",
				`NOMAD_VAR_obj_var={a="set_a",c=null}`,
			},
			AllowFS: true,
		})
		require.NoError(t, err)

		require.Equal(t, []string{"set_dc"}, out.Datacenters)
		require.NotNil(t, out.Region)
		require.Equal(t, "set_region", *out.Region)
		require.Equal(t, `{"a":"set_a","b":null,"c":5}`, out.Meta["obj"])
	})

	t.Run("set via var-files", func(t *testing.T) {
		varFile, err := os.CreateTemp("", "")
		require.NoError(t, err)
		defer os.Remove(varFile.Name())

		content := `dc_var = "set_dc"
	region_var = "set_region"
	obj_var = { a = "set_a" }`
		_, err = varFile.WriteString(content)
		require.NoError(t, err)

		out, err := ParseWithConfig(&ParseConfig{
			Path:     "input.hcl",
			Body:     []byte(hcl),
			VarFiles: []string{varFile.Name()},
			AllowFS:  true,
		})
		require.NoError(t, err)

		require.Equal(t, []string{"set_dc"}, out.Datacenters)
		require.NotNil(t, out.Region)
		require.Equal(t, "set_region", *out.Region)
		require.Equal(t, `{"a":"set_a","b":null,"c":5}`, out.Meta["obj"])
	})

	t.Run("var-file does not exist", func(t *testing.T) {

		out, err := ParseWithConfig(&ParseConfig{
			Path:     "input.hcl",
			Body:     []byte(hcl),
			VarFiles: []string{"does-not-exist.hcl"},
			AllowFS:  true,
		})
		require.Error(t, err)
		require.Nil(t, out)
	})
}

// TestParse_OptionalVariableTypes covers optional object attributes and the
// any keyword in variable types. The expected values and error texts are the
// ones Nomad 2.1.1 gives for the same variables.
func TestParse_OptionalVariableTypes(t *testing.T) {
	ci.Parallel(t)

	const nestedType = `object({
    a = string
    b = optional(string)
    c = optional(number, 5)
    d = optional(object({
      e = optional(bool, true)
      f = optional(list(string), ["z"])
    }), {})
  })`
	const nestedFilled = `{"a":"V","b":null,"c":5,"d":{"e":true,"f":["z"]}}`

	cases := []struct {
		name       string
		typ        string
		def        string
		condition  string
		argVars    []string
		envs       []string
		varContent string
		want       string
		wantErr    string
	}{
		{
			name:      "defaults filled in before validation",
			typ:       nestedType,
			def:       `{ a = "A" }`,
			condition: "var.x.c != null",
			want:      `{"a":"A","b":null,"c":5,"d":{"e":true,"f":["z"]}}`,
		},
		{
			name:    "nested value from -var",
			typ:     nestedType,
			def:     `{ a = "A" }`,
			argVars: []string{`x={a="V",b="B",d={e=false}}`},
			want:    `{"a":"V","b":"B","c":5,"d":{"e":false,"f":["z"]}}`,
		},
		{
			name:    "null attribute gets its default",
			typ:     nestedType,
			def:     `{ a = "A" }`,
			argVars: []string{`x={a="V",c=null}`},
			want:    nestedFilled,
		},
		{
			name:    "null object gets its default object",
			typ:     nestedType,
			def:     `{ a = "A" }`,
			argVars: []string{`x={a="V",d=null}`},
			want:    nestedFilled,
		},
		{
			name: "value from env",
			typ:  nestedType,
			def:  `{ a = "A" }`,
			envs: []string{`NOMAD_VAR_x={a="V"}`},
			want: nestedFilled,
		},
		{
			name: "list of objects",
			typ:  `list(object({ a = optional(string, "d"), b = optional(number) }))`,
			def:  `[{}, { a = "given" }]`,
			want: `[{"a":"d","b":null},{"a":"given","b":null}]`,
		},
		{
			name: "map of objects",
			typ:  `map(object({ a = optional(string, "d") }))`,
			def:  `{ one = {}, two = { a = "given" } }`,
			want: `{"one":{"a":"d"},"two":{"a":"given"}}`,
		},
		{
			name: "tuple with an object",
			typ:  `tuple([object({ a = optional(number, 1) }), string])`,
			def:  `[{}, "s"]`,
			want: `[{"a":1},"s"]`,
		},
		{
			name: "set of objects",
			typ:  `set(object({ a = optional(string, "d") }))`,
			def:  `[{}, { a = "given" }]`,
			want: `[{"a":"d"},{"a":"given"}]`,
		},
		{
			name:    "no default and unset",
			typ:     `object({ a = string, c = optional(number, 5) })`,
			wantErr: `Unset variable "x"; A used variable must be set or have a default value`,
		},
		{
			name:    "no default and set by -var",
			typ:     `object({ a = string, c = optional(number, 5) })`,
			argVars: []string{`x={a="V"}`},
			want:    `{"a":"V","c":5}`,
		},
		{
			name: "null default stays null",
			typ:  `object({ a = optional(string, "d") })`,
			def:  "null",
			want: "null",
		},
		{
			name: "any with an object default",
			typ:  "any",
			def:  "{ a = 1 }",
			want: `{"a":1}`,
		},
		{
			name: "optional any attribute",
			typ:  `object({ a = optional(any, "d") })`,
			def:  "{}",
			want: `{"a":"d"}`,
		},
		{
			name:    "any from -var as a quoted string",
			typ:     "any",
			def:     "{ a = 1 }",
			argVars: []string{`x="foo"`},
			want:    `"foo"`,
		},
		{
			name:    "any from -var as an object",
			typ:     "any",
			def:     "{ a = 1 }",
			argVars: []string{"x={b=2}"},
			want:    `{"b":2}`,
		},
		{
			name: "any from env as an object",
			typ:  "any",
			def:  "{ a = 1 }",
			envs: []string{"NOMAD_VAR_x={b=2}"},
			want: `{"b":2}`,
		},
		{
			name:       "any from a var file",
			typ:        "any",
			def:        "{ a = 1 }",
			varContent: "x = { b = 2 }",
			want:       `{"b":2}`,
		},
		{
			name:    "any from -var as a number",
			typ:     "any",
			def:     "{ a = 1 }",
			argVars: []string{"x=1"},
			want:    "1",
		},
		{
			name:    "any from -var as a bool",
			typ:     "any",
			def:     "{ a = 1 }",
			argVars: []string{"x=true"},
			want:    "true",
		},
		{
			name:    "any from -var as a list",
			typ:     "any",
			def:     "{ a = 1 }",
			argVars: []string{"x=[1,2]"},
			want:    "[1,2]",
		},
		{
			name:    "any from -var as null",
			typ:     "any",
			def:     "{ a = 1 }",
			argVars: []string{"x=null"},
			want:    "null",
		},
		{
			name:    "any from -var as a bare word",
			typ:     "any",
			def:     "{ a = 1 }",
			argVars: []string{"x=foo"},
			wantErr: "<value for var.x from arguments>:1,1-4: Variables not allowed; Variables may not be used here.",
		},
		{
			name:    "any from env as a bare word",
			typ:     "any",
			def:     "{ a = 1 }",
			envs:    []string{"NOMAD_VAR_x=foo"},
			wantErr: "<value for var.x from env>:1,1-4: Variables not allowed; Variables may not be used here.",
		},
		{
			name:    "untyped from -var as a word",
			argVars: []string{"x=foo"},
			want:    `"foo"`,
		},
		{
			name:    "untyped from -var as an object",
			argVars: []string{"x={b=2}"},
			want:    `"{b=2}"`,
		},
		{
			name:    "string from -var as a word",
			typ:     "string",
			argVars: []string{"x=foo"},
			want:    `"foo"`,
		},
		{
			name:    "string from -var as an object",
			typ:     "string",
			argVars: []string{"x={b=2}"},
			want:    `"{b=2}"`,
		},
		{
			name:    "optional outside an object attribute",
			typ:     "optional(string)",
			def:     `"s"`,
			wantErr: `Invalid type specification; Keyword "optional" is valid only as a modifier for object type attributes.`,
		},
		{
			name:    "optional with three arguments",
			typ:     `object({ a = optional(string, "a", "b") })`,
			def:     "{}",
			wantErr: "Invalid type specification; Optional attribute modifier expects at most two arguments: the attribute type, and a default value.",
		},
		{
			name:    "optional with no arguments",
			typ:     "object({ a = optional() })",
			def:     "{}",
			wantErr: "Invalid type specification; Optional attribute modifier requires the attribute type as its argument.",
		},
		{
			name:    "optional default of the wrong type",
			typ:     `object({ a = optional(number, "abc") })`,
			def:     "{}",
			wantErr: "Invalid default value for optional attribute; This default value is not compatible with the attribute's type constraint: a number is required.",
		},
		{
			name:    "default missing a required attribute",
			typ:     "object({ a = string, b = optional(string) })",
			def:     `{ b = "B" }`,
			wantErr: `Invalid default value for variable; This default value is not compatible with the variable's type constraint: attribute "a" is required.`,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var src strings.Builder
			src.WriteString("variable \"x\" {\n")
			if tc.typ != "" {
				fmt.Fprintf(&src, "  type = %s\n", tc.typ)
			}
			if tc.def != "" {
				fmt.Fprintf(&src, "  default = %s\n", tc.def)
			}
			if tc.condition != "" {
				fmt.Fprintf(&src, "  validation {\n    condition     = %s\n    error_message = \"Validation failed.\"\n  }\n", tc.condition)
			}
			src.WriteString("}\n\njob \"example\" {\n  meta {\n    v = jsonencode(var.x)\n  }\n}\n")

			out, err := ParseWithConfig(&ParseConfig{
				Path:       "input.hcl",
				Body:       []byte(src.String()),
				ArgVars:    tc.argVars,
				Envs:       tc.envs,
				VarContent: tc.varContent,
				AllowFS:    true,
			})
			if tc.wantErr != "" {
				must.ErrorContains(t, err, tc.wantErr)
				return
			}
			must.NoError(t, err)
			must.Eq(t, tc.want, out.Meta["v"])
		})
	}
}

// TestParse_UnknownVariables asserts that unknown variables are left intact for further processing
func TestParse_UnknownVariables(t *testing.T) {
	ci.Parallel(t)

	hcl := `
variables {
  region_var = "default"
}
job "example" {
  datacenters = [for s in ["dc1", "dc2"] : upper(s)]
  region      = var.region_var
  meta {
    known_var   = "${var.region_var}"
    unknown_var = "${UNKNOWN}"
  }
}
`

	out, err := ParseWithConfig(&ParseConfig{
		Path:    "input.hcl",
		Body:    []byte(hcl),
		ArgVars: []string{"region_var=aug"},
		AllowFS: true,
	})
	require.NoError(t, err)

	meta := map[string]string{
		"known_var":   "aug",
		"unknown_var": "${UNKNOWN}",
	}

	require.Equal(t, meta, out.Meta)
}

// TestParse_UnsetVariables asserts that variables that have neither types nor
// values return early instead of panicking.
func TestParse_UnsetVariables(t *testing.T) {
	ci.Parallel(t)

	hcl := `
variable "region_var" {}
job "example" {
  datacenters = [for s in ["dc1", "dc2"] : upper(s)]
  region      = var.region_var
}
`

	_, err := ParseWithConfig(&ParseConfig{
		Path:    "input.hcl",
		Body:    []byte(hcl),
		ArgVars: []string{},
		AllowFS: true,
	})

	require.Error(t, err)
	require.Contains(t, err.Error(), "Unset variable")
}

func TestParse_Locals(t *testing.T) {
	ci.Parallel(t)

	hcl := `
variables {
  region_var = "default_region"
}

locals {
  # literal local
  dc = "local_dc"
  # local that depends on a variable
  region = "${var.region_var}.example"
}

job "example" {
  datacenters = [local.dc]
  region      = local.region
}
`

	t.Run("defaults", func(t *testing.T) {
		out, err := ParseWithConfig(&ParseConfig{
			Path:    "input.hcl",
			Body:    []byte(hcl),
			AllowFS: true,
		})
		require.NoError(t, err)

		require.Equal(t, []string{"local_dc"}, out.Datacenters)
		require.NotNil(t, out.Region)
		require.Equal(t, "default_region.example", *out.Region)
	})

	t.Run("set via -var argments", func(t *testing.T) {
		out, err := ParseWithConfig(&ParseConfig{
			Path:    "input.hcl",
			Body:    []byte(hcl),
			ArgVars: []string{"region_var=set_region"},
			AllowFS: true,
		})
		require.NoError(t, err)

		require.Equal(t, []string{"local_dc"}, out.Datacenters)
		require.NotNil(t, out.Region)
		require.Equal(t, "set_region.example", *out.Region)
	})
}

func TestParse_FileOperators(t *testing.T) {
	ci.Parallel(t)

	hcl := `
job "example" {
  region      = file("parse_test.go")
}
`

	t.Run("enabled", func(t *testing.T) {
		out, err := ParseWithConfig(&ParseConfig{
			Path:    "input.hcl",
			Body:    []byte(hcl),
			ArgVars: nil,
			AllowFS: true,
		})
		require.NoError(t, err)

		expected, err := os.ReadFile("parse_test.go")
		require.NoError(t, err)

		require.NotNil(t, out.Region)
		require.Equal(t, string(expected), *out.Region)
	})

	t.Run("disabled", func(t *testing.T) {
		_, err := ParseWithConfig(&ParseConfig{
			Path:    "input.hcl",
			Body:    []byte(hcl),
			ArgVars: nil,
			AllowFS: false,
		})
		require.Error(t, err)
		require.Contains(t, err.Error(), "filesystem function disabled")
	})
}

func TestParse_VolumeSticky(t *testing.T) {
	ci.Parallel(t)

	hcl := `
job "example" {
  group "cache" {
    volume "data-a" {
      type   = "host"
      source = "data-a"
      sticky = true
    }
    volume "data-b" {
      type   = "host"
      source = "data-b"
    }

    task "simple" {
      driver = "raw_exec"
      config {
        command = "/bin/true"
      }
    }
  }
}
`
	job, err := ParseWithConfig(&ParseConfig{Path: "sticky.hcl", Body: []byte(hcl)})
	must.NoError(t, err)

	vols := job.TaskGroups[0].Volumes
	must.True(t, vols["data-a"].Sticky)
	must.False(t, vols["data-b"].Sticky)
}

// TestParse_Identities parses a task with one unnamed and two named identity
// blocks. The unnamed block must become the task's Identity and the named ones
// its Identities, in order and with every field.
func TestParse_Identities(t *testing.T) {
	ci.Parallel(t)

	body, err := os.ReadFile("../jobspec/test-fixtures/identities.hcl")
	must.NoError(t, err)
	job, err := ParseWithConfig(&ParseConfig{Path: "identities.hcl", Body: body})
	must.NoError(t, err)

	task := job.TaskGroups[0].Tasks[0]
	must.Eq(t, &api.WorkloadIdentity{Env: true, File: true}, task.Identity)
	must.Eq(t, []*api.WorkloadIdentity{
		{
			Name:       "vault_default",
			Audience:   []string{"vault.io"},
			TTL:        time.Hour,
			Env:        true,
			ChangeMode: "restart",
		},
		{
			Name:         "reporter",
			Audience:     []string{"reporter.example", "audit.example"},
			TTL:          10 * time.Minute,
			File:         true,
			Filepath:     "local/reporter.jwt",
			ChangeMode:   "signal",
			ChangeSignal: "SIGHUP",
		},
	}, task.Identities)
}

// TestParse_ConsulIdentities parses a task's consul block and identity blocks
// on a group and a task service. Each arrives on the api type as written.
func TestParse_ConsulIdentities(t *testing.T) {
	ci.Parallel(t)

	body, err := os.ReadFile("../jobspec/test-fixtures/consul-identities.hcl")
	must.NoError(t, err)
	job, err := ParseWithConfig(&ParseConfig{Path: "consul-identities.hcl", Body: body})
	must.NoError(t, err)

	group := job.TaskGroups[0]
	must.Eq(t, &api.WorkloadIdentity{Audience: []string{"consul.io"}, TTL: time.Hour}, group.Services[0].Identity)
	task := group.Tasks[0]
	must.Eq(t, &api.Consul{Namespace: "team"}, task.Consul)
	must.Eq(t, &api.WorkloadIdentity{Name: "custom", Audience: []string{"consul.io"}, TTL: 30 * time.Minute}, task.Services[0].Identity)
}

// TestParse_Secrets parses secret blocks at job, group and task level and
// expects each task to hold its own secrets, then the group's, then the job's,
// each task with its own copies, config values of any type, and runtime
// references left as written.
func TestParse_Secrets(t *testing.T) {
	ci.Parallel(t)

	hcl := `
job "example" {
  secret "j" {
    provider = "nomad"
    path     = "nomad/jobs/example"
  }

  group "web" {
    secret "g" {
      provider = "keystore"
      path     = "shared/db"
      env {
        ADDR = "${attr.unique.hostname}"
      }
    }

    task "a" {
      driver = "raw_exec"
      secret "t" {
        provider = "vault"
        path     = "secret/data/a"
        config {
          engine  = "kv_v2"
          version = 3
          opts    = { strict = true, keys = ["x", "y"] }
        }
      }
      env {
        PASSWORD = "${secret.t.password}"
      }
    }

    task "b" {
      driver = "raw_exec"
    }
  }
}
`
	job, err := ParseWithConfig(&ParseConfig{Path: "input.hcl", Body: []byte(hcl)})
	must.NoError(t, err)

	jobSecret := &api.Secret{Name: "j", Provider: "nomad", Path: "nomad/jobs/example"}
	groupSecret := &api.Secret{Name: "g", Provider: "keystore", Path: "shared/db", Env: map[string]string{"ADDR": "${attr.unique.hostname}"}}
	taskSecret := &api.Secret{Name: "t", Provider: "vault", Path: "secret/data/a", Config: map[string]any{
		"engine":  "kv_v2",
		"version": 3,
		"opts":    []map[string]any{{"strict": true, "keys": []any{"x", "y"}}},
	}}
	a, b := job.TaskGroups[0].Tasks[0], job.TaskGroups[0].Tasks[1]
	must.Eq(t, []*api.Secret{taskSecret, groupSecret, jobSecret}, a.Secrets)
	must.Eq(t, []*api.Secret{groupSecret, jobSecret}, b.Secrets)
	must.Eq(t, "${secret.t.password}", a.Env["PASSWORD"])

	a.Secrets[1].Env["ADDR"] = "changed"
	must.Eq(t, "${attr.unique.hostname}", b.Secrets[0].Env["ADDR"])
}

// TestParse_InheritedBlockErrors expects a mistake in a job's or group's vault
// or secret block to fail the parse, not to be dropped.
func TestParse_InheritedBlockErrors(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name  string
		job   string
		group string
		err   string
	}{
		{name: "job secret argument", job: "secret \"s\" {\n bogus = 1\n}", err: "Unsupported argument"},
		{name: "job secret without a name", job: "secret {\n provider = \"nomad\"\n}", err: "Missing name for secret"},
		{name: "group secret argument", group: "secret \"s\" {\n bogus = 1\n}", err: "Unsupported argument"},
		{name: "group secret without a name", group: "secret {\n provider = \"nomad\"\n}", err: "Missing name for secret"},
		{name: "group vault argument", group: "vault {\n bogus = 1\n}", err: "Unsupported argument"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hcl := fmt.Sprintf("job \"example\" {\n%s\ngroup \"web\" {\n%s\ntask \"a\" {\n driver = \"raw_exec\"\n}\n}\n}\n", tc.job, tc.group)
			_, err := ParseWithConfig(&ParseConfig{Path: "input.hcl", Body: []byte(hcl)})
			must.ErrorContains(t, err, tc.err)
		})
	}
}

func TestParseDynamic(t *testing.T) {
	ci.Parallel(t)

	hcl := `
job "example" {

  dynamic "group" {
    for_each = [
      { name = "groupA", idx = 1 },
      { name = "groupB", idx = 2 },
      { name = "groupC", idx = 3 },
    ]
    labels   = [group.value.name]

    content {
      count = group.value.idx

      service {
        port = group.value.name
      }

      task "simple" {
        driver  = "raw_exec"
        config {
          command = group.value.name
        }
        meta {
          VERSION = group.value.idx
        }
        env {
          ID = format("id:%s", group.value.idx)
        }
        resources {
          cpu = group.value.idx
        }
      }
    }
  }
}
`
	out, err := ParseWithConfig(&ParseConfig{
		Path:    "input.hcl",
		Body:    []byte(hcl),
		ArgVars: nil,
		AllowFS: false,
	})
	require.NoError(t, err)

	require.Len(t, out.TaskGroups, 3)
	require.Equal(t, "groupA", *out.TaskGroups[0].Name)
	require.Equal(t, "groupB", *out.TaskGroups[1].Name)
	require.Equal(t, "groupC", *out.TaskGroups[2].Name)
	require.Equal(t, 1, *out.TaskGroups[0].Tasks[0].Resources.CPU)
	require.Equal(t, "groupA", out.TaskGroups[0].Services[0].PortLabel)

	// interpolation inside maps
	require.Equal(t, "groupA", out.TaskGroups[0].Tasks[0].Config["command"])
	require.Equal(t, "1", out.TaskGroups[0].Tasks[0].Meta["VERSION"])
	require.Equal(t, "id:1", out.TaskGroups[0].Tasks[0].Env["ID"])
	require.Equal(t, "id:2", out.TaskGroups[1].Tasks[0].Env["ID"])
	require.Equal(t, "3", out.TaskGroups[2].Tasks[0].Meta["VERSION"])
}

func TestParse_InvalidHCL(t *testing.T) {
	ci.Parallel(t)

	t.Run("invalid body", func(t *testing.T) {
		hcl := `invalid{hcl`

		_, err := ParseWithConfig(&ParseConfig{
			Path:    "input.hcl",
			Body:    []byte(hcl),
			ArgVars: []string{},
			AllowFS: true,
		})
		require.Error(t, err)
	})

	t.Run("invalid vars file", func(t *testing.T) {
		tmp, err := os.CreateTemp("", "nomad-jobspec2-")
		require.NoError(t, err)
		defer os.Remove(tmp.Name())

		vars := `invalid{hcl`
		_, err = tmp.Write([]byte(vars))
		require.NoError(t, err)

		hcl := `
variables {
  region_var = "default"
}
job "example" {
  datacenters = [for s in ["dc1", "dc2"] : upper(s)]
  region      = var.region_var
}
`

		_, err = ParseWithConfig(&ParseConfig{
			Path:     "input.hcl",
			Body:     []byte(hcl),
			VarFiles: []string{tmp.Name()},
			ArgVars:  []string{},
			AllowFS:  true,
		})
		require.Error(t, err)
	})
}

func TestParse_InvalidScalingSyntax(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name        string
		expectedErr string
		hcl         string
	}{
		{
			"valid",
			"",
			`
job "example" {
  group "g1" {
    scaling {
      max  = 40
      type = "horizontal"
    }

    task "t1" {
      scaling "cpu" {
        max = 20
      }
      scaling "mem" {
        max = 15
      }
    }
  }
}
`,
		},
		{
			"group missing max",
			`argument "max" is required`,
			`
job "example" {
  group "g1" {
    scaling {
      #max  = 40
      type = "horizontal"
    }

    task "t1" {
      scaling "cpu" {
        max = 20
      }
      scaling "mem" {
        max = 15
      }
    }
  }
}
`,
		},
		{
			"group invalid type",
			`task group scaling policy had invalid type`,
			`
job "example" {
  group "g1" {
    scaling {
      max  = 40
      type = "invalid_type"
    }

    task "t1" {
      scaling "cpu" {
        max = 20
      }
      scaling "mem" {
        max = 15
      }
    }
  }
}
`,
		},
		{
			"task invalid label",
			`scaling policy name must be "cpu" or "mem"`,
			`
job "example" {
  group "g1" {
    scaling {
      max  = 40
      type = "horizontal"
    }

    task "t1" {
      scaling "not_cpu" {
        max = 20
      }
      scaling "mem" {
        max = 15
      }
    }
  }
}
`,
		},
		{
			"task duplicate blocks",
			`Duplicate scaling "cpu" block`,
			`
job "example" {
  group "g1" {
    scaling {
      max  = 40
      type = "horizontal"
    }

    task "t1" {
      scaling "cpu" {
        max = 20
      }
      scaling "cpu" {
        max = 15
      }
    }
  }
}
`,
		},
		{
			"task invalid type",
			`Invalid scaling policy type`,
			`
job "example" {
  group "g1" {
    scaling {
      max  = 40
      type = "horizontal"
    }

    task "t1" {
      scaling "cpu" {
        max  = 20
        type = "invalid"
      }
      scaling "mem" {
        max = 15
      }
    }
  }
}
`,
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := ParseWithConfig(&ParseConfig{
				Path:    c.name + ".hcl",
				Body:    []byte(c.hcl),
				AllowFS: false,
			})
			if c.expectedErr == "" {
				require.NoError(t, err)
			} else {
				require.Error(t, err)
				require.Contains(t, err.Error(), c.expectedErr)
			}
		})
	}
}

func TestParseJob_JobWithFunctionsAndLookups(t *testing.T) {
	ci.Parallel(t)

	hcl := `
variable "env" {
  description = "target environment for the job"
}

locals {
  environments = {
    prod    = { count = 20, dcs = ["prod-dc1", "prod-dc2"] },
    staging = { count = 3, dcs = ["dc1"] },
  }

  env = lookup(local.environments, var.env, { count = 0, dcs = [] })
}

job "job-webserver" {
  datacenters = local.env.dcs
  group "group-webserver" {
    count = local.env.count

    task "server" {
      driver = "docker"

      config {
        image = "hashicorp/http-echo"
        args  = ["-text", "Hello from ${var.env}"]
      }
    }
  }
}
`
	cases := []struct {
		env         string
		expectedJob *api.Job
	}{
		{
			"prod",
			&api.Job{
				ID:          new("job-webserver"),
				Name:        new("job-webserver"),
				Datacenters: []string{"prod-dc1", "prod-dc2"},
				TaskGroups: []*api.TaskGroup{
					{
						Name:  new("group-webserver"),
						Count: new(20),

						Tasks: []*api.Task{
							{
								Name:   "server",
								Driver: "docker",

								Config: map[string]any{
									"image": "hashicorp/http-echo",
									"args":  []any{"-text", "Hello from prod"},
								},
							},
						},
					},
				},
			},
		},
		{
			"staging",
			&api.Job{
				ID:          new("job-webserver"),
				Name:        new("job-webserver"),
				Datacenters: []string{"dc1"},
				TaskGroups: []*api.TaskGroup{
					{
						Name:  new("group-webserver"),
						Count: new(3),

						Tasks: []*api.Task{
							{
								Name:   "server",
								Driver: "docker",

								Config: map[string]any{
									"image": "hashicorp/http-echo",
									"args":  []any{"-text", "Hello from staging"},
								},
							},
						},
					},
				},
			},
		},
		{
			"unknown",
			&api.Job{
				ID:          new("job-webserver"),
				Name:        new("job-webserver"),
				Datacenters: []string{},
				TaskGroups: []*api.TaskGroup{
					{
						Name:  new("group-webserver"),
						Count: new(0),

						Tasks: []*api.Task{
							{
								Name:   "server",
								Driver: "docker",

								Config: map[string]any{
									"image": "hashicorp/http-echo",
									"args":  []any{"-text", "Hello from unknown"},
								},
							},
						},
					},
				},
			},
		},
	}

	for _, c := range cases {
		t.Run(c.env, func(t *testing.T) {
			found, err := ParseWithConfig(&ParseConfig{
				Path:    "example.hcl",
				Body:    []byte(hcl),
				AllowFS: false,
				ArgVars: []string{"env=" + c.env},
			})
			require.NoError(t, err)
			require.Equal(t, c.expectedJob, found)
		})
	}
}

func TestParse_TaskEnvs(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name       string
		envSnippet string
		expected   map[string]string
	}{
		{
			"none",
			``,
			nil,
		},
		{
			"block",
			`
env {
  key = "value"
} `,
			map[string]string{"key": "value"},
		},
		{
			"attribute",
			`
env = {
  "key.dot"                = "val1"
  key_unquoted_without_dot = "val2"
} `,
			map[string]string{"key.dot": "val1", "key_unquoted_without_dot": "val2"},
		},
		{
			"attribute_colons",
			`env = {
  "key.dot" : "val1"
  key_unquoted_without_dot : "val2"
} `,
			map[string]string{"key.dot": "val1", "key_unquoted_without_dot": "val2"},
		},
		{
			"attribute_empty",
			`env = {}`,
			map[string]string{},
		},
		{
			"attribute_expression",
			`env = {for k in ["a", "b"]: k => "val-${k}" }`,
			map[string]string{"a": "val-a", "b": "val-b"},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			hcl := `
job "example" {
  group "group" {
    task "task" {
      driver = "docker"
      config {}

      ` + c.envSnippet + `
    }
  }
}`

			out, err := ParseWithConfig(&ParseConfig{
				Path: "input.hcl",
				Body: []byte(hcl),
			})
			require.NoError(t, err)

			require.Equal(t, c.expected, out.TaskGroups[0].Tasks[0].Env)
		})
	}
}

func TestParse_TaskEnvs_Multiple(t *testing.T) {
	ci.Parallel(t)

	hcl := `
job "example" {
  group "group" {
    task "task" {
      driver = "docker"
      config {}

      env = {"a": "b"}
      env {
        c = "d"
      }
    }
  }
}`

	_, err := ParseWithConfig(&ParseConfig{
		Path: "input.hcl",
		Body: []byte(hcl),
	})
	require.Error(t, err)
	require.Contains(t, err.Error(), "Duplicate env block")
}

func Test_TaskEnvs_Invalid(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name        string
		envSnippet  string
		expectedErr string
	}{
		{
			"attr: invalid expression",
			`env = { key = local.undefined_local }`,
			`does not have an attribute named "undefined_local"`,
		},
		{
			"block: invalid block expression",
			`env {
  for k in ["a", "b"]: k => k
}`,
			"Invalid block definition",
		},
		{
			"attr: not make sense",
			`env = [ "a" ]`,
			"Unsuitable value: map of string required",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			hcl := `
job "example" {
  group "group" {
    task "task" {
      driver = "docker"
      config {}

      ` + c.envSnippet + `
    }
  }
}`
			_, err := ParseWithConfig(&ParseConfig{
				Path: "input.hcl",
				Body: []byte(hcl),
			})
			require.Error(t, err)
			require.Contains(t, err.Error(), c.expectedErr)
		})
	}
}

func TestParse_Meta_Alternatives(t *testing.T) {
	ci.Parallel(t)

	hcl := ` job "example" {
  group "group" {
    task "task" {
      driver = "config"
      config {}

      meta {
        source = "task"
      }
    }

    meta {
      source = "group"

    }
  }

  meta {
    source = "job"
  }
}
`

	asBlock, err := ParseWithConfig(&ParseConfig{
		Path: "input.hcl",
		Body: []byte(hcl),
	})
	require.NoError(t, err)

	hclAsAttr := strings.ReplaceAll(hcl, "meta {", "meta = {")
	require.Equal(t, 3, strings.Count(hclAsAttr, "meta = {"))

	asAttr, err := ParseWithConfig(&ParseConfig{
		Path: "input.hcl",
		Body: []byte(hclAsAttr),
	})
	require.NoError(t, err)

	require.Equal(t, asBlock, asAttr)
	require.Equal(t, map[string]string{"source": "job"}, asBlock.Meta)
	require.Equal(t, map[string]string{"source": "group"}, asBlock.TaskGroups[0].Meta)
	require.Equal(t, map[string]string{"source": "task"}, asBlock.TaskGroups[0].Tasks[0].Meta)

}

// TestParse_UndefinedVariables asserts that values with undefined variables are left
// intact in the job representation
func TestParse_UndefinedVariables(t *testing.T) {
	ci.Parallel(t)

	cases := []string{
		"plain",
		"foo-${BAR}",
		"foo-${attr.network.dev-us-east1-relay-vpc.external-ip.0}",
		`${env["BLAH"]}`,
		`${mixed-indexing.0[3]["FOO"].5}`,
		`with spaces ${   root.  field[  "FOO"].5  }`,
	}

	for _, c := range cases {
		t.Run(c, func(t *testing.T) {
			hcl := `job "example" {
  region = "` + c + `"
}`

			job, err := ParseWithConfig(&ParseConfig{
				Path: "input.hcl",
				Body: []byte(hcl),
			})
			require.NoError(t, err)

			require.Equal(t, c, *job.Region)
		})
	}

	t.Run("unquoted", func(t *testing.T) {
		hcl := `job "example" {
  region = meta.mytest
}`

		job, err := ParseWithConfig(&ParseConfig{
			Path: "input.hcl",
			Body: []byte(hcl),
		})
		require.NoError(t, err)

		require.Equal(t, "${meta.mytest}", *job.Region)

	})
}

func TestParseServiceCheck(t *testing.T) {
	ci.Parallel(t)

	hcl := ` job "group_service_check_script" {
  group "group" {
    service {
      name = "foo-service"
      port = "http"
      check {
        name   = "check-name"
        type   = "http"
        method = "POST"
        body   = "{\"check\":\"mem\"}"
      }
    }
  }
}
`
	parsedJob, err := ParseWithConfig(&ParseConfig{
		Path: "input.hcl",
		Body: []byte(hcl),
	})
	require.NoError(t, err)

	expectedJob := &api.Job{
		ID:   new("group_service_check_script"),
		Name: new("group_service_check_script"),
		TaskGroups: []*api.TaskGroup{
			{
				Name: new("group"),
				Services: []*api.Service{
					{
						Name:      "foo-service",
						PortLabel: "http",
						Checks: []api.ServiceCheck{
							{
								Name:   "check-name",
								Type:   "http",
								Method: "POST",
								Body:   "{\"check\":\"mem\"}",
							},
						},
					},
				},
			},
		},
	}

	require.Equal(t, expectedJob, parsedJob)
}

func TestWaitConfig(t *testing.T) {
	ci.Parallel(t)

	hclBytes, err := os.ReadFile("test-fixtures/template-wait-config.hcl")
	require.NoError(t, err)

	job, err := ParseWithConfig(&ParseConfig{
		Path:    "test-fixtures/template-wait-config.hcl",
		Body:    hclBytes,
		AllowFS: false,
	})

	require.NoError(t, err)

	tmpl := job.TaskGroups[0].Tasks[0].Templates[0]
	require.NotNil(t, tmpl)
	require.NotNil(t, tmpl.Wait)
	require.Equal(t, 5*time.Second, *tmpl.Wait.Min)
	require.Equal(t, 60*time.Second, *tmpl.Wait.Max)
}

func TestErrMissingKey(t *testing.T) {
	ci.Parallel(t)
	hclBytes, err := os.ReadFile("test-fixtures/template-err-missing-key.hcl")
	require.NoError(t, err)
	job, err := ParseWithConfig(&ParseConfig{
		Path:    "test-fixtures/template-err-missing-key.hcl",
		Body:    hclBytes,
		AllowFS: false,
	})
	require.NoError(t, err)
	tmpl := job.TaskGroups[0].Tasks[0].Templates[0]
	require.NotNil(t, tmpl)
	require.NotNil(t, tmpl.ErrMissingKey)
	require.True(t, *tmpl.ErrMissingKey)
}

func TestRestartRenderTemplates(t *testing.T) {
	ci.Parallel(t)
	hclBytes, err := os.ReadFile("test-fixtures/restart-render-templates.hcl")
	require.NoError(t, err)
	job, err := ParseWithConfig(&ParseConfig{
		Path:    "test-fixtures/restart-render-templates.hcl",
		Body:    hclBytes,
		AllowFS: false,
	})
	require.NoError(t, err)
	tg := job.TaskGroups[0]
	require.NotNil(t, tg.RestartPolicy)
	require.True(t, *tg.RestartPolicy.RenderTemplates)

	require.Nil(t, tg.Tasks[0].RestartPolicy)
	require.False(t, *tg.Tasks[1].RestartPolicy.RenderTemplates)
}

func TestParse_UIBlock(t *testing.T) {
	ci.Parallel(t)

	wrap := func(body string) string {
		return `job "j" {
  datacenters = ["dc1"]
` + body + `
  group "g" {
    task "t" {
      driver = "docker"
    }
  }
}`
	}

	cases := []struct {
		name    string
		hcl     string
		want    *api.JobUIConfig
		wantErr string
	}{
		{
			name: "two links in order",
			hcl: wrap(`ui {
  description = "x"
  link {
    label = "a"
    url   = "https://a"
  }
  link {
    label = "b"
    url   = "https://b"
  }
}`),
			want: &api.JobUIConfig{Description: "x", Links: []*api.JobUILink{
				{Label: "a", URL: "https://a"}, {Label: "b", URL: "https://b"},
			}},
		},
		{
			name: "no links",
			hcl:  wrap(`ui { description = "x" }`),
			want: &api.JobUIConfig{Description: "x"},
		},
		{name: "no ui block", hcl: wrap(``), want: nil},
		{name: "empty block", hcl: wrap(`ui {}`), want: &api.JobUIConfig{}},
		{
			name: "link without url",
			hcl: wrap(`ui {
  link {
    label = "a"
  }
}`),
			wantErr: "url",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			out, err := ParseWithConfig(&ParseConfig{Path: "input.hcl", Body: []byte(tc.hcl)})
			if tc.wantErr != "" {
				must.ErrorContains(t, err, tc.wantErr)
				return
			}
			must.NoError(t, err)
			must.Eq(t, tc.want, out.UI)
		})
	}

	t.Run("fixture", func(t *testing.T) {
		name := "./test-fixtures/ui-block.hcl"
		f, err := os.Open(name)
		must.NoError(t, err)
		t.Cleanup(func() { _ = f.Close() })

		out, err := Parse(name, f)
		must.NoError(t, err)
		must.Eq(t, "Billing service", out.UI.Description)
		must.SliceLen(t, 2, out.UI.Links)
		must.Eq(t, "Runbook", out.UI.Links[0].Label)
		must.Eq(t, "https://example.com/dash", out.UI.Links[1].URL)
	})
}

// A sidecar_task accepts the identity blocks a task does, and reports none of
// them as unknown.
func TestParse_SidecarTaskIdentities(t *testing.T) {
	ci.Parallel(t)

	body, err := os.ReadFile("../jobspec/test-fixtures/sidecar-identities.hcl")
	must.NoError(t, err)
	job, err := ParseWithConfig(&ParseConfig{Path: "sidecar-identities.hcl", Body: body})
	must.NoError(t, err)

	sidecar := job.TaskGroups[0].Services[0].Connect.SidecarTask
	must.Eq(t, "envoy", sidecar.User)
	must.Eq(t, &api.WorkloadIdentity{Env: true}, sidecar.Identity)
	must.Eq(t, []*api.WorkloadIdentity{
		{Name: "billing", Audience: []string{"billing.example"}, TTL: time.Hour, File: true},
		{Name: "audit", Audience: []string{"audit.example"}, TTL: 30 * time.Minute},
	}, sidecar.Identities)

	// The older parser reads the same file the same way
	hcl1, err := jobspec.Parse(bytes.NewReader(body))
	must.NoError(t, err)
	must.Eq(t, sidecar.Identity, hcl1.TaskGroups[0].Services[0].Connect.SidecarTask.Identity)
	must.Eq(t, sidecar.Identities, hcl1.TaskGroups[0].Services[0].Connect.SidecarTask.Identities)
}
