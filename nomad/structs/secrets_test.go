// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Job Secrets Tests
//
// Project: Wander
//
// Covers secret validation with Nomad's messages, copying, equality and the
// providers a group needs on its clients.
// -------------------------------------------------------------------------------

package structs

import (
	"testing"

	"github.com/open-wander/wander/ci"
	"github.com/shoenig/test/must"
)

// TestTask_SecretErrors validates task secrets and expects exactly Nomad's
// messages for each refused case, and no error for each accepted one.
func TestTask_SecretErrors(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name    string
		vault   *Vault
		secrets []*Secret
		errs    []string
	}{
		{
			name:    "plugin secret",
			secrets: []*Secret{{Name: "s", Provider: "keystore", Path: "a", Env: map[string]string{"ADDR": "x"}}},
		},
		{
			name:    "unknown provider, config key and engine",
			vault:   &Vault{},
			secrets: []*Secret{{Name: "n", Provider: "nomad", Path: "a", Config: map[string]any{"bogus": 1}}, {Name: "v", Provider: "vault", Path: "b", Config: map[string]any{"engine": "kv_v3"}}},
		},
		{
			name:    "no provider",
			secrets: []*Secret{{Name: "s", Path: "a"}},
			errs:    []string{`Secret "s" is invalid: secret provider cannot be empty`},
		},
		{
			name:    "no path",
			secrets: []*Secret{{Name: "s", Provider: "nomad"}},
			errs:    []string{`Secret "s" is invalid: secret path cannot be empty`},
		},
		{
			name:    "duplicate name",
			secrets: []*Secret{{Name: "s", Provider: "nomad", Path: "a"}, {Name: "s", Provider: "nomad", Path: "b"}},
			errs:    []string{`Duplicate secret "s" found`},
		},
		{
			name:    "name with a dash",
			secrets: []*Secret{{Name: "my-secret", Provider: "nomad", Path: "a"}},
			errs:    []string{`Secret "my-secret" is invalid: secret name must match regex ^[a-zA-Z0-9_]{1,128}$`},
		},
		{
			name:    "config with a plugin",
			secrets: []*Secret{{Name: "s", Provider: "keystore", Path: "a", Config: map[string]any{"k": "v"}}},
			errs:    []string{"custom plugin provider keystore cannot use the config block"},
		},
		{
			name:    "env with nomad",
			secrets: []*Secret{{Name: "s", Provider: "nomad", Path: "a", Env: map[string]string{"K": "v"}}},
			errs:    []string{"nomad provider cannot use the env block"},
		},
		{
			name:    "env with vault",
			vault:   &Vault{},
			secrets: []*Secret{{Name: "s", Provider: "vault", Path: "a", Env: map[string]string{"K": "v"}}},
			errs:    []string{"vault provider cannot use the env block"},
		},
		{
			name:    "vault without a vault block",
			secrets: []*Secret{{Name: "s", Provider: "vault", Path: "a"}},
			errs:    []string{`Secret "s" has provider "vault" but no vault block`},
		},
		{
			name:    "nil secret",
			secrets: []*Secret{nil},
			errs:    []string{"Secret 0 is empty"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			task := &Task{Vault: tc.vault, Secrets: tc.secrets}
			var got []string
			for _, err := range task.secretErrors() {
				got = append(got, err.Error())
			}
			must.Eq(t, tc.errs, got)
		})
	}
}

// TestSecret_Copy copies a secret, changes the copy's env and nested config,
// and expects the original unchanged.
func TestSecret_Copy(t *testing.T) {
	ci.Parallel(t)

	orig := &Secret{
		Name:     "s",
		Provider: "keystore",
		Path:     "a",
		Config:   map[string]any{"nested": map[string]any{"k": "v"}},
		Env:      map[string]string{"K": "v"},
	}
	c := orig.Copy()
	must.Eq(t, orig, c)

	c.Config["nested"].(map[string]any)["k"] = "changed"
	c.Env["K"] = "changed"
	must.Eq(t, "v", orig.Config["nested"].(map[string]any)["k"])
	must.Eq(t, "v", orig.Env["K"])
	must.Nil(t, (*Secret)(nil).Copy())
}

// TestSecret_Equal compares secrets that differ in one field each and expects
// only identical ones, with config compared by contents, to be equal.
func TestSecret_Equal(t *testing.T) {
	ci.Parallel(t)

	base := func() *Secret {
		return &Secret{Name: "s", Provider: "nomad", Path: "a", Config: map[string]any{"namespace": "default"}}
	}
	must.True(t, base().Equal(base()))
	must.True(t, (*Secret)(nil).Equal(nil))
	must.False(t, base().Equal(nil))

	for name, change := range map[string]func(*Secret){
		"name":     func(s *Secret) { s.Name = "t" },
		"provider": func(s *Secret) { s.Provider = "vault" },
		"path":     func(s *Secret) { s.Path = "b" },
		"config":   func(s *Secret) { s.Config["namespace"] = "team" },
		"env":      func(s *Secret) { s.Env = map[string]string{"K": "v"} },
	} {
		t.Run(name, func(t *testing.T) {
			other := base()
			change(other)
			must.False(t, base().Equal(other))
		})
	}
}

// TestTaskGroup_SecretProviders collects providers from every task, skipping
// nil tasks and secrets, and expects them sorted without repeats.
func TestTaskGroup_SecretProviders(t *testing.T) {
	ci.Parallel(t)

	tg := &TaskGroup{Tasks: []*Task{
		{Secrets: []*Secret{{Provider: "vault"}, {Provider: "keystore"}, nil}},
		nil,
		{Secrets: []*Secret{{Provider: "nomad"}, {Provider: "vault"}}},
		{},
	}}
	must.Eq(t, []string{"keystore", "nomad", "vault"}, tg.SecretProviders())
	must.SliceEmpty(t, (&TaskGroup{Tasks: []*Task{{}}}).SecretProviders())
}
