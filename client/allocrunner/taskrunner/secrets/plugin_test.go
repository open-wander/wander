// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

//go:build !windows

package secrets

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/client/execplugin"
	"github.com/open-wander/wander/client/secretsplugin"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/shoenig/test/must"
)

func writeSecretsPlugin(t *testing.T, dir, name, body string) execplugin.Candidate {
	t.Helper()
	p := filepath.Join(dir, name)
	must.NoError(t, os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), 0o755))
	must.NoError(t, os.Chmod(p, 0o755))
	return execplugin.Candidate{ID: name, Path: p}
}

func TestSplit(t *testing.T) {
	ci.Parallel(t)
	n := &structs.Secret{Name: "n", Provider: structs.SecretProviderNomad}
	p1 := &structs.Secret{Name: "p1", Provider: "keystore"}
	v := &structs.Secret{Name: "v", Provider: structs.SecretProviderVault}
	p2 := &structs.Secret{Name: "p2", Provider: "other"}

	builtIn, plugin := Split([]*structs.Secret{p1, n, p2, v})
	must.Eq(t, []*structs.Secret{n, v}, builtIn)
	must.Eq(t, []*structs.Secret{p1, p2}, plugin)
}

func TestLookupPlugins(t *testing.T) {
	ci.Parallel(t)
	dir := t.TempDir()
	// t.TempDir follows the umask, which can leave the directory group-writable.
	must.NoError(t, os.Chmod(dir, 0o755))
	good := writeSecretsPlugin(t, dir, "good", "true")

	cases := []struct {
		name      string
		providers []string
		found     map[string]execplugin.Candidate
		err       string
	}{
		{name: "none"},
		{name: "found once", providers: []string{"good", "good"}, found: map[string]execplugin.Candidate{"good": good}},
		{name: "one missing", providers: []string{"good", "gone", "gone"},
			err: "1 error occurred:\n\t* plugin not found: \"gone\"\n\n"},
		{name: "two missing", providers: []string{"gone", "nomad-like", "good"},
			err: "2 errors occurred:\n\t* plugin not found: \"gone\"\n\t* plugin not found: \"nomad-like\"\n\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var secrets []*structs.Secret
			for i, p := range tc.providers {
				secrets = append(secrets, &structs.Secret{Name: string(rune('a' + i)), Provider: p})
			}
			found, err := LookupPlugins(dir, secrets)
			if tc.err != "" {
				must.EqError(t, err, tc.err)
				return
			}
			must.NoError(t, err)
			if tc.found == nil {
				must.MapEmpty(t, found)
				return
			}
			must.Eq(t, tc.found, found)
		})
	}
}

func TestFetchPlugin(t *testing.T) {
	ci.Parallel(t)
	s := &structs.Secret{Name: "s", Provider: "plug"}

	cases := []struct {
		name    string
		body    string
		values  map[string]string
		err     string
		bounded bool
	}{
		{name: "values", body: `echo '{"result": {"k": "v"}}'`, values: map[string]string{"k": "v"}},
		{name: "response error redacted", body: `echo '{"error": "token TOPSECRET rejected, had OTHERVALUE"}'`,
			err: `provider "plug" for secret "s" response contained error: "token [redacted] rejected, had [redacted]"`},
		{name: "response error bounded", body: `printf '{"error": "%0300d"}' 0`, bounded: true},
		{name: "invalid output", body: `echo '{"result": {"n": 1}}'`,
			err: `failed executing plugin "plug" for secret "s": json: cannot unmarshal number into Go struct field .result.n of type string`},
		{name: "non-zero exit", body: `exit 3`, err: `failed executing plugin "plug" for secret "s": exit status 3`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := writeSecretsPlugin(t, t.TempDir(), "plug", tc.body)
			req := secretsplugin.FetchRequest{Path: "p", Env: map[string]string{"TOKEN": "TOPSECRET"}}
			values, err := FetchPlugin(context.Background(), c, s, req, []string{"TOPSECRET", "OTHERVALUE"})
			switch {
			case tc.bounded:
				must.ErrorContains(t, err, execplugin.TruncationMarker)
				must.Less(t, execplugin.MaxDiagDetail+100, len(err.Error()))
			case tc.err != "":
				must.EqError(t, err, tc.err)
			default:
				must.NoError(t, err)
				must.Eq(t, tc.values, values)
			}
		})
	}
}
