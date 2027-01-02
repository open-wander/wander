// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Vault Admission Hook Tests
//
// Project: Wander
//
// Covers the Vault admission rules that depend on whether a task logs in with
// a vault_default identity or takes a token from the legacy workflow.
// -------------------------------------------------------------------------------

package nomad

import (
	"testing"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/nomad/structs/config"
	"github.com/shoenig/test/must"
)

// -------------------------------------------------------------------------
// VALIDATE
// -------------------------------------------------------------------------

// TestJobVaultHook_Validate checks jobs against servers with different Vault
// config. Identity tasks need no token and may not set policies, legacy tasks
// need both, and a disabled Vault or another cluster is refused with the
// reference's wording.
func TestJobVaultHook_Validate(t *testing.T) {
	ci.Parallel(t)

	identity := &structs.WorkloadIdentity{Name: "vault_default", Audience: []string{"vault.io"}}
	defaultIdentity := &config.WorkloadIdentityConfig{Audience: []string{"vault.io"}}

	cases := []struct {
		name     string
		conf     *config.VaultConfig
		vault    *structs.Vault
		identity bool
		errs     []string
	}{
		{
			name:     "vault disabled",
			conf:     &config.VaultConfig{},
			vault:    &structs.Vault{Cluster: "default"},
			identity: true,
			errs:     []string{`Vault "default" not enabled but used in the job`},
		},
		{
			name:  "other cluster",
			conf:  &config.VaultConfig{Enabled: new(true)},
			vault: &structs.Vault{Cluster: "other"},
			errs: []string{
				`Vault "other" not enabled but used in the job`,
				"Task web uses Vault cluster other but does not have an identity named vault_other and no default identity is provided in agent configuration",
			},
		},
		{
			name:     "identity without token",
			conf:     &config.VaultConfig{Enabled: new(true), AllowUnauthenticated: new(false)},
			vault:    &structs.Vault{Cluster: "default", Role: "workloads"},
			identity: true,
		},
		{
			name:     "identity refuses policies",
			conf:     &config.VaultConfig{Enabled: new(true), Token: "token"},
			vault:    &structs.Vault{Cluster: "default", Policies: []string{"read"}},
			identity: true,
			errs:     []string{`Task "web" logs in with its vault_default identity, so it cannot set Vault policies`},
		},
		{
			name:  "legacy without policies",
			conf:  &config.VaultConfig{Enabled: new(true), Token: "token", AllowUnauthenticated: new(true)},
			vault: &structs.Vault{Cluster: "default"},
			errs:  []string{`Task "web" has no vault_default identity, so its Vault policy list cannot be empty`},
		},
		{
			name:  "legacy with role",
			conf:  &config.VaultConfig{Enabled: new(true), Token: "token", AllowUnauthenticated: new(true)},
			vault: &structs.Vault{Cluster: "default", Policies: []string{"read"}, Role: "workloads"},
			errs:  []string{`Task "web" sets a Vault role but has no vault_default identity`},
		},
		{
			name:  "legacy without server token",
			conf:  &config.VaultConfig{Enabled: new(true), AllowUnauthenticated: new(true)},
			vault: &structs.Vault{Cluster: "default", Policies: []string{"read"}},
			errs:  []string{`Task "web" has no vault_default identity, and this server has no Vault token for the token workflow`},
		},
		{
			name:  "policies without server token beside a default identity",
			conf:  &config.VaultConfig{Enabled: new(true), DefaultIdentity: defaultIdentity},
			vault: &structs.Vault{Cluster: "default", Policies: []string{"read"}},
			errs:  []string{`Task "web" sets Vault policies, so it uses the token workflow, but this server has no Vault token: remove the policies to log in with the servers' default identity`},
		},
		{
			name:  "legacy with token",
			conf:  &config.VaultConfig{Enabled: new(true), Token: "token", AllowUnauthenticated: new(true)},
			vault: &structs.Vault{Cluster: "default", Policies: []string{"read"}},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hook := jobVaultHook{srv: &Server{config: &Config{VaultConfig: tc.conf}, vault: &TestVaultClient{}}}

			job := mock.Job()
			task := job.TaskGroups[0].Tasks[0]
			task.Vault = tc.vault
			if tc.identity {
				task.Identities = []*structs.WorkloadIdentity{identity}
			}

			warnings, err := hook.Validate(nil, job)
			if len(tc.errs) == 0 {
				must.NoError(t, err)
			}
			for _, msg := range tc.errs {
				must.ErrorContains(t, err, msg)
			}
			must.SliceEmpty(t, warnings)
		})
	}
}
