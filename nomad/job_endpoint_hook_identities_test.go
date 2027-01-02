// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Implicit Identities Hook Tests
//
// Project: Wander
//
// Covers the admission mutator that adds the servers' configured identities,
// such as vault.default_identity, to the tasks and services that need them.
// -------------------------------------------------------------------------------

package nomad

import (
	"slices"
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

			out, warnings, err := hook.Mutate(nil, job)
			must.NoError(t, err)
			must.SliceEmpty(t, warnings)
			must.Eq(t, job, out)
			must.Eq(t, tc.exp, out.TaskGroups[0].Tasks[0].Identities)
		})
	}
}

// TestJobImplicitIdentitiesHook_Mutate_Consul runs the mutator over a group
// with a group service, a task with a service and a second task. A consul block
// covers its own task, or every task when it is the group's; every Consul
// service gets an identity named for it; other providers are left alone.
func TestJobImplicitIdentitiesHook_Mutate_Consul(t *testing.T) {
	ci.Parallel(t)

	conf := &config.ConsulConfig{
		TaskIdentity: &config.WorkloadIdentityConfig{
			Audience: []string{"consul.io"},
			Env:      new(true),
			TTL:      time.Hour,
		},
		ServiceIdentity: &config.WorkloadIdentityConfig{
			Audience: []string{"consul.io"},
			Env:      new(true),
			File:     new(true),
			TTL:      time.Hour,
		},
	}
	taskID := &structs.WorkloadIdentity{Name: "consul_default", Audience: []string{"consul.io"}, Env: true, TTL: time.Hour}
	groupSvcID := &structs.WorkloadIdentity{Name: "consul-service_group-svc-http", ServiceName: "group-svc", Audience: []string{"consul.io"}, TTL: time.Hour}
	taskSvcID := &structs.WorkloadIdentity{Name: "consul-service_web-api-http", ServiceName: "api", Audience: []string{"consul.io"}, TTL: time.Hour}
	ownTask := &structs.WorkloadIdentity{Name: "consul_default", Audience: []string{"custom.example"}, TTL: 2 * time.Minute}
	ownSvc := &structs.WorkloadIdentity{Name: "custom", Audience: []string{"custom.example"}, TTL: 2 * time.Minute}
	ownSvcNamed := &structs.WorkloadIdentity{Name: "consul-service_web-api-http", ServiceName: "api", Audience: []string{"custom.example"}, TTL: 2 * time.Minute}

	cases := []struct {
		name        string
		conf        *config.ConsulConfig
		groupConsul *structs.Consul
		taskConsul  *structs.Consul
		taskOwn     []*structs.WorkloadIdentity
		serviceOwn  *structs.WorkloadIdentity
		provider    string
		expWeb      []*structs.WorkloadIdentity
		expSide     []*structs.WorkloadIdentity
		expGroupSvc *structs.WorkloadIdentity
		expTaskSvc  *structs.WorkloadIdentity
	}{
		{
			name:        "group block covers every task",
			conf:        conf,
			groupConsul: &structs.Consul{},
			expWeb:      []*structs.WorkloadIdentity{taskID},
			expSide:     []*structs.WorkloadIdentity{taskID},
			expGroupSvc: groupSvcID,
			expTaskSvc:  taskSvcID,
		},
		{
			name:        "task block covers its task only",
			conf:        conf,
			taskConsul:  &structs.Consul{},
			expWeb:      []*structs.WorkloadIdentity{taskID},
			expGroupSvc: groupSvcID,
			expTaskSvc:  taskSvcID,
		},
		{
			name:        "own consul_default is kept",
			conf:        conf,
			groupConsul: &structs.Consul{},
			taskOwn:     []*structs.WorkloadIdentity{ownTask},
			expWeb:      []*structs.WorkloadIdentity{ownTask},
			expSide:     []*structs.WorkloadIdentity{taskID},
			expGroupSvc: groupSvcID,
			expTaskSvc:  taskSvcID,
		},
		{
			name:        "no consul block still gives services identities",
			conf:        conf,
			expGroupSvc: groupSvcID,
			expTaskSvc:  taskSvcID,
		},
		{
			name:        "service's own identity is renamed and kept",
			conf:        conf,
			serviceOwn:  ownSvc,
			expGroupSvc: groupSvcID,
			expTaskSvc:  ownSvcNamed,
		},
		{
			name:        "no config adds nothing but still names",
			conf:        &config.ConsulConfig{},
			groupConsul: &structs.Consul{},
			serviceOwn:  ownSvc,
			expTaskSvc:  ownSvcNamed,
		},
		{
			name:       "nomad services are left alone",
			conf:       conf,
			serviceOwn: ownSvc,
			provider:   structs.ServiceProviderNomad,
			expTaskSvc: ownSvc,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hook := jobImplicitIdentitiesHook{srv: &Server{config: &Config{ConsulConfig: tc.conf}}}

			job := mock.Job()
			tg := job.TaskGroups[0]
			tg.Consul = tc.groupConsul
			tg.Services = []*structs.Service{{Name: "group-svc", PortLabel: "http", Provider: tc.provider}}
			web := tg.Tasks[0]
			web.Consul = tc.taskConsul
			web.Identities = slices.Clone(tc.taskOwn)
			web.Services = []*structs.Service{{Name: "api", PortLabel: "http", Provider: tc.provider, Identity: tc.serviceOwn.Copy()}}
			tg.Tasks = append(tg.Tasks, &structs.Task{Name: "side"})

			out, warnings, err := hook.Mutate(nil, job)
			must.NoError(t, err)
			must.SliceEmpty(t, warnings)
			must.Eq(t, tc.expWeb, out.TaskGroups[0].Tasks[0].Identities)
			must.Eq(t, tc.expSide, out.TaskGroups[0].Tasks[1].Identities)
			must.Eq(t, tc.expGroupSvc, out.TaskGroups[0].Services[0].Identity)
			must.Eq(t, tc.expTaskSvc, out.TaskGroups[0].Tasks[0].Services[0].Identity)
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
		_, _, err := hook.Mutate(nil, job)
		must.NoError(t, err)
	}
	must.Len(t, 1, job.TaskGroups[0].Tasks[0].Identities)
}
