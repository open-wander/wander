// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Task Secret Interpolation Tests
//
// Project: Wander
//
// Covers where ${secret.<name>.<key>} is replaced: task env vars, driver
// config, service tags and the fields that ask for secrets. Task meta, service
// meta and checks, client paths and the env var names never hold a secret.
// -------------------------------------------------------------------------------

package taskenv

import (
	"testing"

	hcl "github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/gohcl"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/shoenig/test/must"
)

// testSecretsEnv builds the env of a task whose env vars and meta refer to
// secrets, after the secrets hook has set them.
func testSecretsEnv() *TaskEnv {
	alloc := mock.Alloc()
	task := alloc.Job.TaskGroups[0].Tasks[0]
	task.Env = map[string]string{"S_USER": "${secret.s.user}", "S_MISSING": "${secret.s.nope}"}
	task.Meta = map[string]string{"m": "${secret.s.user}"}
	b := NewBuilder(mock.Node(), alloc, task, "global")
	b.SetSecrets(map[string]map[string]string{"s": {"user": "u", "tls.crt": "CRT"}})
	return b.Build()
}

// ReplaceEnvAndSecrets replaces a secret's keys, and a missing key or secret
// stays literal. ReplaceEnv and ParseAndReplace, used by every field Nomad
// 2.1.1 leaves secrets literal in, never replace them.
func TestTaskEnv_SecretReplace(t *testing.T) {
	ci.Parallel(t)
	env := testSecretsEnv()
	cases := map[string]string{
		"${secret.s.user}":      "u",
		"x-${secret.s.tls.crt}": "x-CRT",
		"${secret.s.nope}":      "${secret.s.nope}",
		"${secret.other.user}":  "${secret.other.user}",
	}
	for in, want := range cases {
		must.Eq(t, want, env.ReplaceEnvAndSecrets(in))
		must.Eq(t, in, env.ReplaceEnv(in))
	}
	must.Eq(t, []string{"${secret.s.user}"}, env.ParseAndReplace([]string{"${secret.s.user}"}))
}

// Task service tags and canary tags replace secrets. The service's meta and
// check path stay literal, as Nomad 2.1.1 leaves them.
func TestInterpolateService_Secrets(t *testing.T) {
	ci.Parallel(t)
	svc := &structs.Service{
		Name:       "web",
		Tags:       []string{"t-${secret.s.user}"},
		CanaryTags: []string{"c-${secret.s.user}"},
		Meta:       map[string]string{"m": "${secret.s.user}"},
		Checks:     []*structs.ServiceCheck{{Name: "c", Type: "http", Path: "/chk-${secret.s.user}"}},
	}
	out := InterpolateService(testSecretsEnv(), svc)
	must.Eq(t, []string{"t-u"}, out.Tags)
	must.Eq(t, []string{"c-u"}, out.CanaryTags)
	must.Eq(t, "${secret.s.user}", out.Meta["m"])
	must.Eq(t, "/chk-${secret.s.user}", out.Checks[0].Path)
}

// Only task env vars may use secrets. Task meta stays literal, as in Nomad
// 2.1.1, and a secret is never an env var of its own or part of a client path.
func TestTaskEnv_SecretEnvVars(t *testing.T) {
	ci.Parallel(t)
	env := testSecretsEnv()
	for name, m := range map[string]map[string]string{"task": env.EnvMap, "client": env.EnvMapClient} {
		t.Run(name, func(t *testing.T) {
			must.Eq(t, "u", m["S_USER"])
			must.Eq(t, "${secret.s.nope}", m["S_MISSING"])
			must.Eq(t, "${secret.s.user}", m["NOMAD_META_m"])
			must.MapNotContainsKey(t, m, "secret.s.user")
		})
	}
	path, _ := env.ClientPath("${secret.s.user}", true)
	must.StrContains(t, path, "${secret.s.user}")
}

// Driver config reads secrets as the secret object, nested like env keys, so
// a key such as tls.crt is secret.<name>.tls.crt. The errors match Nomad 2.1.1.
func TestTaskEnv_SecretAllValues(t *testing.T) {
	ci.Parallel(t)
	cases := []struct {
		name    string
		env     *TaskEnv
		expr    string
		want    string
		wantErr string
	}{
		{name: "key", env: testSecretsEnv(), expr: "${secret.s.user}", want: "u"},
		{name: "dotted key", env: testSecretsEnv(), expr: "${secret.s.tls.crt}", want: "CRT"},
		{name: "undefined secret", env: testSecretsEnv(), expr: "${secret.other.user}",
			wantErr: `This object does not have an attribute named "other"`},
		{name: "no secrets", env: testEnvBuilder().Build(), expr: "${secret.s.user}",
			wantErr: `There is no variable named "secret"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			values, _, err := tc.env.AllValues()
			must.NoError(t, err)
			expr, diags := hclsyntax.ParseExpression([]byte(`"`+tc.expr+`"`), "test.hcl", hcl.Pos{})
			must.False(t, diags.HasErrors())

			var out string
			diags = gohcl.DecodeExpression(expr, &hcl.EvalContext{Variables: values}, &out)
			if tc.wantErr != "" {
				must.StrContains(t, diags.Error(), tc.wantErr)
				return
			}
			must.False(t, diags.HasErrors())
			must.Eq(t, tc.want, out)
		})
	}
}
