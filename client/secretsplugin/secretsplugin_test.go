// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

//go:build !windows

package secretsplugin

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/client/execplugin"
	"github.com/shoenig/test/must"
)

func writePlugin(t *testing.T, dir, name, body string, mode os.FileMode) execplugin.Candidate {
	t.Helper()
	p := filepath.Join(dir, name)
	must.NoError(t, os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), mode))
	must.NoError(t, os.Chmod(p, mode))
	return execplugin.Candidate{ID: name, Path: p}
}

// checkEnv fails the test when the plugin saw a variable other than the
// protocol's, the ones the shell sets itself, and the lines the plugin wrote.
func checkEnv(t *testing.T, text string, allowed ...string) {
	t.Helper()
	for line := range strings.SplitSeq(strings.TrimSpace(text), "\n") {
		k, _, ok := strings.Cut(line, "=")
		must.True(t, ok)
		switch k {
		case "argc", "arg1", "arg2", "pwd":
		case "PWD", "SHLVL", "_", "OLDPWD":
		default:
			must.SliceContains(t, allowed, k, must.Sprintf("unexpected variable in plugin environment: %q", k))
		}
	}
}

func TestDiscover_SecretsRules(t *testing.T) {
	ci.Parallel(t)
	dir := t.TempDir()
	// t.TempDir follows the umask, which can leave the directory group-writable.
	must.NoError(t, os.Chmod(dir, 0o755))
	writePlugin(t, dir, "good", "true", 0o755)
	writePlugin(t, dir, "nomad", "true", 0o755)
	writePlugin(t, dir, "vault", "true", 0o755)
	writePlugin(t, dir, "shared", "true", 0o775)

	cands, diags := Discover(dir, os.ReadDir)
	must.Eq(t, []execplugin.Candidate{{ID: "good", Path: filepath.Join(dir, "good")}}, cands)
	got := map[string]string{}
	for _, d := range diags {
		got[d.ID] = d.Reason
	}
	must.Eq(t, map[string]string{
		"nomad":  execplugin.ReasonReservedID,
		"shared": execplugin.ReasonWritable,
		"vault":  execplugin.ReasonReservedID,
	}, got)

	for _, name := range []string{"nomad", "shared"} {
		_, err := Lookup(dir, name)
		must.ErrorIs(t, err, execplugin.ErrNotFound)
	}
	c, err := Lookup(dir, "good")
	must.NoError(t, err)
	must.Eq(t, "good", c.ID)

	// Once others can write the directory, none of its plugins runs.
	must.NoError(t, os.Chmod(dir, 0o777))
	cands, diags = Discover(dir, os.ReadDir)
	must.SliceEmpty(t, cands)
	must.Len(t, 1, diags)
	must.Eq(t, execplugin.ReasonUnsafeDir, diags[0].Reason)
	_, err = Lookup(dir, "good")
	must.ErrorIs(t, err, execplugin.ErrNotFound)
}

func TestRunner_Fingerprint(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name    string
		body    string
		version string
		reason  string
		detail  string
	}{
		{name: "valid", body: `echo '{"type": "secrets", "version": "1.2.3"}'`, version: "1.2.3"},
		{name: "version kept as printed", body: `echo '{"type": "secrets", "version": "v1.0.0"}'`, version: "v1.0.0"},
		{name: "stderr ignored", body: `/usr/bin/head -c 2097152 /dev/zero >&2; echo '{"type": "secrets", "version": "1.0.0"}'`, version: "1.0.0"},
		{name: "no type", body: `echo '{"version": "1.0.0"}'`, reason: execplugin.ReasonInvalidType},
		{name: "other type", body: `echo '{"type": "host_volume", "version": "1.0.0"}'`, reason: execplugin.ReasonInvalidType},
		{name: "bad version", body: `echo '{"type": "secrets", "version": "abc"}'`, reason: execplugin.ReasonInvalidVersion},
		{name: "number version", body: `echo '{"type": "secrets", "version": 1}'`, reason: execplugin.ReasonInvalidOutput},
		{name: "trailing object", body: `echo '{"type": "secrets", "version": "1.0.0"}{}'`, reason: execplugin.ReasonInvalidOutput},
		{name: "no output", body: `true`, reason: execplugin.ReasonInvalidOutput},
		{name: "non-zero exit", body: `echo '{"type": "secrets", "version": "1.0.0"}'; exit 1`,
			reason: execplugin.ReasonNonZeroExit, detail: "exit status 1"},
		{name: "oversized output", body: `/usr/bin/head -c 2097152 /dev/zero`, reason: execplugin.ReasonOutputTooLarge},
		{name: "timeout", body: `exec /bin/sleep 30`, reason: execplugin.ReasonTimeout},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := writePlugin(t, t.TempDir(), "plug", tc.body, 0o755)
			v, diag := Runner{Timeout: 300 * time.Millisecond}.Fingerprint(context.Background(), c)
			if tc.reason == "" {
				must.Nil(t, diag)
				must.Eq(t, tc.version, v)
				return
			}
			must.NotNil(t, diag)
			must.Eq(t, "plug", diag.ID)
			must.Eq(t, tc.reason, diag.Reason)
			if tc.detail != "" {
				must.Eq(t, tc.detail, diag.Detail)
			}
		})
	}
}

func TestRunner_Fingerprint_ArgvAndEnv(t *testing.T) {
	t.Setenv("SECRETS_TEST_CANARY", "leak")
	out := filepath.Join(t.TempDir(), "out")
	c := writePlugin(t, t.TempDir(), "plug",
		`{ echo "argc=$#"; echo "arg1=$1"; echo "pwd=$(pwd -P)"; /usr/bin/env; } > '`+out+`'; echo '{"type": "secrets", "version": "1.0.0"}'`, 0o755)
	_, diag := Runner{}.Fingerprint(context.Background(), c)
	must.Nil(t, diag)

	b, err := os.ReadFile(out)
	must.NoError(t, err)
	text := string(b)
	must.StrContains(t, text, "argc=1\n")
	must.StrContains(t, text, "arg1=fingerprint\n")
	must.StrContains(t, text, "pwd=/\n")
	must.StrContains(t, text, "CPI_OPERATION=fingerprint\n")
	checkEnv(t, text, "CPI_OPERATION")
}

func TestRunner_Fetch(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name     string
		body     string
		values   map[string]string
		err      string
		response bool
	}{
		{name: "string values", body: `echo '{"result": {"s": "x", "tls.crt": "CRT"}}'`,
			values: map[string]string{"s": "x", "tls.crt": "CRT"}},
		{name: "null value", body: `echo '{"result": {"k": "v", "z": null}}'`,
			values: map[string]string{"k": "v", "z": ""}},
		{name: "number value", body: `echo '{"result": {"n": 42}}'`,
			err: "json: cannot unmarshal number into Go struct field .result.n of type string"},
		{name: "bool value", body: `echo '{"result": {"b": true}}'`,
			err: "json: cannot unmarshal bool into Go struct field .result.b of type string"},
		{name: "object value", body: `echo '{"result": {"o": {"a": "x"}}}'`,
			err: "json: cannot unmarshal object into Go struct field .result.o of type string"},
		{name: "list value", body: `echo '{"result": {"l": ["x"]}}'`,
			err: "json: cannot unmarshal array into Go struct field .result.l of type string"},
		{name: "string result", body: `echo '{"result": "x"}'`,
			err: "json: cannot unmarshal string into Go struct field .result of type map[string]string"},
		{name: "empty object", body: `echo '{}'`},
		{name: "null result", body: `echo '{"result": null}'`},
		{name: "empty error", body: `echo '{"result": {"k": "v"}, "error": ""}'`, err: "", response: true},
		{name: "null error", body: `echo '{"result": {"k": "v"}, "error": null}'`,
			values: map[string]string{"k": "v"}},
		{name: "number error", body: `echo '{"result": {"k": "v"}, "error": 5}'`,
			err: "json: cannot unmarshal number into Go struct field .error of type string"},
		{name: "result and error", body: `echo '{"result": {"k": "v"}, "error": "boom"}'`, err: "boom", response: true},
		{name: "trailing object", body: `echo '{"result": {}}{}'`, err: "invalid character '{' after top-level value"},
		{name: "no output", body: `true`, err: "unexpected end of JSON input"},
		{name: "non-zero exit", body: `echo '{"result": {"k": "v"}}'; exit 3`, err: "exit status 3"},
		{name: "stderr ignored", body: `/usr/bin/head -c 2097152 /dev/zero >&2; echo '{"result": {"k": "v"}}'`,
			values: map[string]string{"k": "v"}},
		{name: "oversized output", body: `/usr/bin/head -c 2097152 /dev/zero`, err: ErrOutputTooLarge.Error()},
		{name: "timeout", body: `exec /bin/sleep 30`, err: "signal: terminated"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := writePlugin(t, t.TempDir(), "plug", tc.body, 0o755)
			values, err := Runner{Timeout: 300 * time.Millisecond}.Fetch(context.Background(), c, FetchRequest{Path: "p"})
			if tc.err == "" && !tc.response {
				must.NoError(t, err)
				must.Eq(t, tc.values, values)
				return
			}
			must.Nil(t, values)
			must.EqError(t, err, tc.err)
			_, isResponse := errors.AsType[*ResponseError](err)
			must.Eq(t, tc.response, isResponse)
		})
	}
}

func TestRunner_Fetch_ArgvAndEnv(t *testing.T) {
	t.Setenv("SECRETS_TEST_CANARY", "leak")
	out := filepath.Join(t.TempDir(), "out")
	c := writePlugin(t, t.TempDir(), "plug",
		`{ echo "argc=$#"; echo "arg1=$1"; echo "arg2=$2"; echo "pwd=$(pwd -P)"; /usr/bin/env; } > '`+out+`'; echo '{"result": {}}'`, 0o755)
	req := FetchRequest{
		Path:      "a/b c",
		JobID:     "job",
		Namespace: "ns",
		Env:       map[string]string{"TOKEN": "t", "NOMAD_JOB_ID": "other", "CPI_OPERATION": "other"},
	}
	_, err := Runner{}.Fetch(context.Background(), c, req)
	must.NoError(t, err)

	b, err := os.ReadFile(out)
	must.NoError(t, err)
	text := string(b)
	for _, want := range []string{
		"argc=2\n", "arg1=fetch\n", "arg2=a/b c\n", "pwd=/\n",
		"CPI_OPERATION=fetch\n", "NOMAD_JOB_ID=job\n", "NOMAD_NAMESPACE=ns\n", "TOKEN=t\n",
	} {
		must.StrContains(t, text, want)
	}
	must.StrNotContains(t, text, "=other")
	checkEnv(t, text, "CPI_OPERATION", "NOMAD_JOB_ID", "NOMAD_NAMESPACE", "TOKEN")
}

// SafeEnv drops loader, shell and runtime variables by exact name or prefix,
// matched case-sensitively, and keeps everything else.
func TestSafeEnv(t *testing.T) {
	ci.Parallel(t)
	cases := []struct {
		name    string
		env     map[string]string
		safe    map[string]string
		dropped []string
	}{
		{name: "nil", env: nil, safe: map[string]string{}},
		{name: "all safe", env: map[string]string{"TOKEN": "t", "ADDR": "a"},
			safe: map[string]string{"TOKEN": "t", "ADDR": "a"}},
		{name: "exact names", env: map[string]string{"PATH": "/x", "BASH_ENV": "/x", "IFS": " ", "HOME": "/x", "TOKEN": "t"},
			safe: map[string]string{"TOKEN": "t"}, dropped: []string{"BASH_ENV", "HOME", "IFS", "PATH"}},
		{name: "prefixes", env: map[string]string{"LD_PRELOAD": "/x.so", "BASH_FUNC_echo%%": "() { id; }", "PYTHONPATH": "/x", "NODE_OPTIONS": "-r /x"},
			safe: map[string]string{}, dropped: []string{"BASH_FUNC_echo%%", "LD_PRELOAD", "NODE_OPTIONS", "PYTHONPATH"}},
		{name: "near misses", env: map[string]string{"MY_PATH": "/x", "ENVIRONMENT": "prod", "ld_preload": "/x.so", "XLD_PRELOAD": "/x"},
			safe: map[string]string{"MY_PATH": "/x", "ENVIRONMENT": "prod", "ld_preload": "/x.so", "XLD_PRELOAD": "/x"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			safe, dropped := SafeEnv(tc.env)
			must.Eq(t, tc.safe, safe)
			must.Eq(t, tc.dropped, dropped)
		})
	}
}

func TestRunner_Fetch_Canceled(t *testing.T) {
	ci.Parallel(t)
	c := writePlugin(t, t.TempDir(), "plug", `exec /bin/sleep 30`, 0o755)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	_, err := Runner{Timeout: 20 * time.Second}.Fetch(ctx, c, FetchRequest{Path: "p"})
	must.ErrorIs(t, err, context.DeadlineExceeded)
}
