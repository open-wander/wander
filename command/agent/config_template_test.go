// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/hashicorp/go-hclog"
	"github.com/open-wander/wander/ci"
	client "github.com/open-wander/wander/client/config"
	"github.com/shoenig/test/must"
)

// The final client config is what templates are rendered with, so these cases
// assert on it rather than on any single parsed file.
func TestConfig_TemplateBlock_ClientConfig(t *testing.T) {
	ci.Parallel(t)

	defaults := []string{"plugin", "writeToFile"}
	hclBlock := func(body string) string {
		return "client {\n  template {\n" + body + "\n  }\n}\n"
	}
	jsonBlock := func(body string) string {
		return `{"client": {"enabled": true, "template": {` + body + `}}}`
	}
	bounds := hclBlock("wait_bounds {\n min = \"5s\"\n max = \"10s\"\n }")

	type file struct{ name, body string }
	one := func(body string) []file { return []file{{"a.hcl", body}} }
	oneJSON := func(body string) []file { return []file{{"a.json", body}} }
	two := func(a, b string) []file { return []file{{"a.hcl", a}, {"b.hcl", b}} }

	pair := hclBlock("use_client_consul_token = true\nwait_bounds {\n min = \"5s\"\n max = \"10s\"\n }")
	boundsOf := func(body string) string { return hclBlock("wait_bounds {\n " + body + "\n }") }

	cases := []struct {
		name           string
		files          []file
		dev            bool
		denylist       []string
		disableSandbox bool
		consulToken    bool
		boundsMin      time.Duration
		boundsMax      time.Duration
		warning        string
	}{
		{
			name:        "other setting only",
			files:       one(hclBlock("use_client_consul_token = true")),
			denylist:    defaults,
			consulToken: true,
		},
		{
			name:        "other setting only in JSON",
			files:       oneJSON(jsonBlock(`"use_client_consul_token": true`)),
			denylist:    defaults,
			consulToken: true,
		},
		{
			name:     "explicit list",
			files:    one(hclBlock(`function_denylist = ["env"]`)),
			denylist: []string{"env"},
		},
		{
			name:     "explicit list in JSON",
			files:    oneJSON(jsonBlock(`"function_denylist": ["env"]`)),
			denylist: []string{"env"},
		},
		{
			name:     "explicit empty list",
			files:    one(hclBlock(`function_denylist = []`)),
			denylist: []string{},
		},
		{
			name:     "explicit empty list in JSON",
			files:    oneJSON(jsonBlock(`"function_denylist": []`)),
			denylist: []string{},
		},
		{
			name:     "legacy key only",
			files:    one(hclBlock(`function_blacklist = ["env"]`)),
			denylist: []string{"env"},
		},
		{
			name:     "legacy key only in JSON",
			files:    oneJSON(jsonBlock(`"function_blacklist": ["env"]`)),
			denylist: []string{"env"},
		},
		{
			name:     "legacy empty list",
			files:    one(hclBlock(`function_blacklist = []`)),
			denylist: []string{},
		},
		{
			name: "current key wins over legacy key",
			files: one(hclBlock(`function_denylist = ["env"]
function_blacklist = ["key"]`)),
			denylist: []string{"env"},
		},
		{
			name: "later block keeps earlier list",
			files: two(
				hclBlock(`function_denylist = ["env"]`),
				hclBlock("use_client_consul_token = true")),
			denylist:    []string{"env"},
			consulToken: true,
		},
		{
			name: "later block keeps earlier empty list",
			files: two(
				hclBlock(`function_denylist = []`),
				hclBlock("use_client_consul_token = true")),
			denylist:    []string{},
			consulToken: true,
		},
		{
			name: "later block keeps earlier legacy list",
			files: two(
				hclBlock(`function_blacklist = ["env"]`),
				hclBlock("use_client_consul_token = true")),
			denylist:    []string{"env"},
			consulToken: true,
		},
		{
			name: "later legacy list replaces earlier list",
			files: two(
				hclBlock(`function_denylist = ["env"]`),
				hclBlock(`function_blacklist = ["key"]`)),
			denylist: []string{"key"},
		},
		{
			name: "later block can turn the sandbox back on",
			files: two(
				hclBlock("disable_file_sandbox = true"),
				hclBlock("use_client_consul_token = true\ndisable_file_sandbox = false")),
			denylist:    defaults,
			consulToken: true,
		},
		{
			name:      "wait bounds only",
			files:     one(bounds),
			denylist:  defaults,
			boundsMin: 5 * time.Second,
			boundsMax: 10 * time.Second,
		},
		{
			name: "later wait bounds keep earlier settings",
			files: two(
				hclBlock("disable_file_sandbox = true\nfunction_denylist = [\"env\"]"),
				bounds),
			denylist:       []string{"env"},
			disableSandbox: true,
			boundsMin:      5 * time.Second,
			boundsMax:      10 * time.Second,
		},
		{
			name:     "invalid wait bounds are dropped",
			files:    one(hclBlock("wait_bounds {\n min = \"10s\"\n max = \"5s\"\n }")),
			denylist: defaults,
			warning:  "min 10s is greater than max 5s",
		},
		{
			name:        "later invalid wait bounds keep the earlier ones",
			files:       two(pair, boundsOf("min = \"10s\"\n max = \"5s\"")),
			denylist:    defaults,
			consulToken: true,
			boundsMin:   5 * time.Second,
			boundsMax:   10 * time.Second,
			warning:     "min 10s is greater than max 5s",
		},
		{
			name:        "later min keeps the earlier max",
			files:       two(pair, boundsOf(`min = "7s"`)),
			denylist:    defaults,
			consulToken: true,
			boundsMin:   7 * time.Second,
			boundsMax:   10 * time.Second,
		},
		{
			name:        "later max keeps the earlier min",
			files:       two(pair, boundsOf(`max = "30s"`)),
			denylist:    defaults,
			consulToken: true,
			boundsMin:   5 * time.Second,
			boundsMax:   30 * time.Second,
		},
		{
			name:        "later min above the earlier max is ignored",
			files:       two(pair, boundsOf(`min = "20s"`)),
			denylist:    defaults,
			consulToken: true,
			boundsMin:   5 * time.Second,
			boundsMax:   10 * time.Second,
			warning:     "min 20s is greater than max 10s",
		},
		{
			name: "ignored wait bounds are reported after a later merge",
			files: []file{
				{"a.hcl", bounds},
				{"b.hcl", boundsOf(`min = "20s"`)},
				{"c.hcl", boundsOf(`max = "30s"`)},
			},
			denylist:  defaults,
			boundsMin: 5 * time.Second,
			boundsMax: 30 * time.Second,
			warning:   "min 20s is greater than max 10s",
		},
		{
			name:        "later block without wait bounds drops earlier ones",
			files:       two(bounds, hclBlock("use_client_consul_token = true")),
			denylist:    defaults,
			consulToken: true,
		},
		{
			name:        "later wait bounds are added to an earlier block",
			files:       two(hclBlock("use_client_consul_token = true"), bounds),
			denylist:    defaults,
			consulToken: true,
			boundsMin:   5 * time.Second,
			boundsMax:   10 * time.Second,
		},
		{
			name:     "no block",
			files:    one("client {\n  enabled = true\n}\n"),
			denylist: defaults,
		},
		{
			name:     "empty block",
			files:    one(hclBlock("")),
			denylist: defaults,
		},
		{
			name:        "dev mode base",
			files:       one(hclBlock("use_client_consul_token = true")),
			dev:         true,
			denylist:    defaults,
			consulToken: true,
		},
	}

	for _, tc := range cases {
		for _, form := range []string{"directory", "successive files"} {
			t.Run(tc.name+"/"+form, func(t *testing.T) {
				ci.Parallel(t)

				dir := t.TempDir()
				var paths []string
				for _, f := range tc.files {
					path := filepath.Join(dir, f.name)
					must.NoError(t, os.WriteFile(path, []byte(f.body), 0o600))
					paths = append(paths, path)
				}
				if form == "directory" {
					paths = []string{dir}
				}

				agentConfig := DefaultConfig()
				if tc.dev {
					mode, err := newDevModeConfig(true, false)
					must.NoError(t, err)
					agentConfig = DevConfig(mode)
				}
				for _, path := range paths {
					loaded, err := LoadConfig(path)
					must.NoError(t, err)
					agentConfig = agentConfig.Merge(loaded)
				}

				var logs bytes.Buffer
				agent := &Agent{
					config: agentConfig,
					logger: hclog.NewInterceptLogger(&hclog.LoggerOptions{Output: &logs, Level: hclog.Warn}),
				}
				clientConfig, err := agent.clientConfig()
				must.NoError(t, err)

				got := clientConfig.TemplateConfig
				must.NotNil(t, got)
				// Unset and empty differ, which must.Eq does not report for slices.
				must.True(t, got.FunctionDenylist != nil)
				must.Eq(t, tc.denylist, got.FunctionDenylist)
				must.Eq(t, tc.disableSandbox, got.DisableSandbox)
				must.Eq(t, tc.consulToken, got.UseClientConsulToken)

				if tc.boundsMin == 0 {
					must.Nil(t, got.WaitBounds)
				} else {
					must.NotNil(t, got.WaitBounds)
					must.NotNil(t, got.WaitBounds.Min)
					must.Eq(t, tc.boundsMin, *got.WaitBounds.Min)
					must.NotNil(t, got.WaitBounds.Max)
					must.Eq(t, tc.boundsMax, *got.WaitBounds.Max)
				}

				if tc.warning != "" {
					must.StrContains(t, logs.String(), "wait_bounds")
					must.StrContains(t, logs.String(), tc.warning)
				} else {
					must.StrNotContains(t, logs.String(), "wait_bounds")
				}

				// Merging must not write through to the shared default list.
				must.Eq(t, defaults, client.DefaultTemplateFunctionDenylist)
			})
		}
	}
}
