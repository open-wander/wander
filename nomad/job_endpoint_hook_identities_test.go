// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Implicit Identities Hook Tests
//
// Project: Wander
//
// Covers the admission mutator that adds the servers' configured identities,
// such as vault.default_identity, to the tasks that need them.
// -------------------------------------------------------------------------------

package nomad

import (
	"testing"
	"time"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/nomad/structs/config"
	"github.com/shoenig/test/must"
)

// -------------------------------------------------------------------------
// MUTATE
// -------------------------------------------------------------------------

// TestJobImplicitIdentitiesHook_Mutate runs the mutator over jobs with and
// without a vault block. Only a task with a vault block on the default cluster
// and no vault_default of its own gets the server's default identity, and a
// task that sets policies without a role stays on the token workflow.
func TestJobImplicitIdentitiesHook_Mutate(t *testing.T) {
	ci.Parallel(t)

	defaultIdentity := &config.WorkloadIdentityConfig{
		Audience: []string{"vault.io"},
		Env:      new(true),
		File:     new(true),
		TTL:      time.Hour,
	}
	injected := &structs.WorkloadIdentity{
		Name:     "vault_default",
		Audience: []string{"vault.io"},
		Env:      true,
		File:     true,
		TTL:      time.Hour,
	}
	own := &structs.WorkloadIdentity{Name: "vault_default", Audience: []string{"custom.example"}, TTL: 2 * time.Minute}

	cases := []struct {
		name     string
		identity *config.WorkloadIdentityConfig
		vault    *structs.Vault
		existing []*structs.WorkloadIdentity
		exp      []*structs.WorkloadIdentity
	}{
		{
			name:     "vault block gets the default identity",
			identity: defaultIdentity,
			vault:    &structs.Vault{Cluster: structs.VaultDefaultCluster},
			exp:      []*structs.WorkloadIdentity{injected},
		},
		{
			name:     "own vault_default is kept",
			identity: defaultIdentity,
			vault:    &structs.Vault{Cluster: structs.VaultDefaultCluster},
			existing: []*structs.WorkloadIdentity{own},
			exp:      []*structs.WorkloadIdentity{own},
		},
		{
			name:     "role gets the default identity",
			identity: defaultIdentity,
			vault:    &structs.Vault{Cluster: structs.VaultDefaultCluster, Role: "workloads"},
			exp:      []*structs.WorkloadIdentity{injected},
		},
		{
			name:     "policies keep the token workflow",
			identity: defaultIdentity,
			vault:    &structs.Vault{Cluster: structs.VaultDefaultCluster, Policies: []string{"read"}},
		},
		{
			name:     "policies with a role get the default identity",
			identity: defaultIdentity,
			vault:    &structs.Vault{Cluster: structs.VaultDefaultCluster, Policies: []string{"read"}, Role: "workloads"},
			exp:      []*structs.WorkloadIdentity{injected},
		},
		{
			name:     "no vault block",
			identity: defaultIdentity,
		},
		{
			name:  "no default identity configured",
			vault: &structs.Vault{Cluster: structs.VaultDefaultCluster},
		},
		{
			name:     "other cluster",
			identity: defaultIdentity,
			vault:    &structs.Vault{Cluster: "other"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hook := jobImplicitIdentitiesHook{srv: &Server{config: &Config{
				VaultConfig: &config.VaultConfig{DefaultIdentity: tc.identity},
			}}}

			job := mock.Job()
			task := job.TaskGroups[0].Tasks[0]
			task.Vault = tc.vault
			task.Identities = tc.existing

			out, warnings, err := hook.Mutate(job)
			must.NoError(t, err)
			must.SliceEmpty(t, warnings)
			must.Eq(t, job, out)
			must.Eq(t, tc.exp, out.TaskGroups[0].Tasks[0].Identities)
		})
	}
}

// TestJobImplicitIdentitiesHook_Mutate_Twice runs the mutator twice over the
// same job, as a revert re-registers a stored version. The identity is added
// once, and nil groups and tasks are skipped.
func TestJobImplicitIdentitiesHook_Mutate_Twice(t *testing.T) {
	ci.Parallel(t)

	hook := jobImplicitIdentitiesHook{srv: &Server{config: &Config{
		VaultConfig: &config.VaultConfig{DefaultIdentity: &config.WorkloadIdentityConfig{Audience: []string{"vault.io"}}},
	}}}

	job := mock.Job()
	job.TaskGroups[0].Tasks[0].Vault = &structs.Vault{Cluster: structs.VaultDefaultCluster}
	job.TaskGroups[0].Tasks = append(job.TaskGroups[0].Tasks, nil)
	job.TaskGroups = append(job.TaskGroups, nil)

	for range 2 {
		_, _, err := hook.Mutate(job)
		must.NoError(t, err)
	}
	must.Len(t, 1, job.TaskGroups[0].Tasks[0].Identities)
}
