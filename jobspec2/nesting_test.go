// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package jobspec2

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shoenig/test/must"
)

const nestingTestLimit = 200

func parseLimited(body, vars string) error {
	_, err := ParseWithConfig(&ParseConfig{
		Path:       "input.hcl",
		Body:       []byte(body),
		VarContent: vars,
		MaxNesting: nestingTestLimit,
	})
	return err
}

func TestParse_MaxNesting(t *testing.T) {
	deep := nestingTestLimit + 1
	rep := func(s string) string { return strings.Repeat(s, deep) }
	job := func(expr string) string {
		return "locals {\n  a = " + expr + "\n}\njob \"j\" {}\n"
	}
	jsonJob := func(value string) string {
		return `{"locals": {"a": ` + value + `}, "job": {"j": {}}}`
	}

	var localChain strings.Builder
	localChain.WriteString("locals {\n  l0 = 1\n")
	for i := 1; i < 30; i++ {
		fmt.Fprintf(&localChain, "  l%d = %slocal.l%d%s\n",
			i, strings.Repeat("[", 10), i-1, strings.Repeat("]", 10))
	}
	localChain.WriteString("}\njob \"j\" {}\n")

	cases := []struct {
		name string
		body string
		vars string
	}{
		{name: "parentheses", body: "x = " + rep("(")},
		{name: "brackets", body: job(rep("[") + rep("]"))},
		{name: "blocks", body: rep("a {\n") + rep("}\n")},
		{name: "unary minus", body: job(rep("-") + "1")},
		{name: "not", body: job(rep("!") + "true")},
		{name: "binary chain", body: job("1" + rep(" + 1"))},
		{name: "chain across parentheses", body: job("(1" + rep(" +\n1") + ")")},
		{name: "chains on closed children", body: job(strings.Repeat("(", 10) + "1" + strings.Repeat(strings.Repeat("+1", 40)+")", 10))},
		{name: "conditionals", body: job(rep("true ? 1 : ") + "2")},
		{name: "index chain", body: job("local.b" + rep("[0]"))},
		{name: "splat chain", body: job("local.b" + rep("[*]"))},
		{name: "templates", body: job(rep(`"${`) + "1" + rep(`}"`))},
		{name: "template directives", body: job(`"` + rep("%{if true}") + rep("%{endif}") + `"`)},
		{name: "heredoc parentheses", body: job("<<EOF\n${" + rep("(") + "1" + rep(")") + "}\nEOF")},
		{name: "variable content", body: `job "j" {}`, vars: "x = " + rep("(")},
		{name: "JSON arrays", body: jsonJob(rep("[") + rep("]"))},
		{name: "JSON template", body: jsonJob(`"${` + rep("(") + "1" + rep(")") + `}"`)},
		{name: "JSON key template", body: jsonJob(`{"${` + rep("(") + "1" + rep(")") + `}": 1}`)},
		{name: "JSON variable content", body: `job "j" {}`, vars: `{"x": ` + rep("[") + rep("]") + "}"},
		{name: "jsondecode", body: job(`jsondecode("` + rep("[") + rep("]") + `")`)},
		{name: "yamldecode flow", body: job(`yamldecode("` + rep("[") + rep("]") + `")`)},
		{name: "yamldecode block", body: job(`yamldecode("` + rep("- ") + `x")`)},
		{name: "chain of locals", body: localChain.String()},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := parseLimited(tc.body, tc.vars)
			must.ErrorContains(t, err, "nesting depth limit of 200")
		})
	}
}

// Breadth is not depth: a long job made of many siblings must still parse.
func TestParse_MaxNesting_Breadth(t *testing.T) {
	var b strings.Builder
	b.WriteString("locals {\n")
	for i := range 3 * nestingTestLimit {
		fmt.Fprintf(&b, "  l%d = [-1, -2, 1 + 2, [true ? 1 : 2], \"a-b-${1 + 1}\", { a = -1, b = -2 }] # - - -\n", i)
	}
	b.WriteString("  list = [\n" + strings.Repeat("    -1,\n", 3*nestingTestLimit) + "  ]\n")
	b.WriteString("  text = <<EOF\n" + strings.Repeat("a - b ${1 + 1} %{if true}!%{endif}\n", 3*nestingTestLimit) + "EOF\n")
	b.WriteString("  y = yamldecode(\"a: [1, 2]\")\n  j = jsondecode(\"[[1], [2]]\")\n}\n")
	b.WriteString("job \"j\" {\n" + strings.Repeat("  group \"g\" {\n    count = -1 + 2\n  }\n", 3*nestingTestLimit) + "}\n")

	must.NoError(t, parseLimited(b.String(), ""))
}

// Every job file shipped with the repository must be accepted under a limit far
// below the one the HTTP API applies.
func TestParse_MaxNesting_RepositoryJobs(t *testing.T) {
	var checked int
	for _, pattern := range []string{
		"../command/asset/*.hcl",
		"../command/agent/testdata/*.hcl",
		"test-fixtures/*",
		"../e2e/*/input/*.nomad",
		"../e2e/*/input/*.hcl",
	} {
		paths, err := filepath.Glob(pattern)
		must.NoError(t, err)
		for _, path := range paths {
			src, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			checked++
			must.NoError(t, checkNesting(src, path, 64), must.Sprint(path))
		}
	}
	must.Positive(t, checked)
}
