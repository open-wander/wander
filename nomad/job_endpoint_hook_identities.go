// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Implicit Identities Hook
//
// Project: Wander
//
// The admission mutator that adds the servers' configured workload identities
// to the tasks and services that need them: vault.default_identity for tasks
// with a vault block, consul.task_identity for tasks a consul block covers, and
// consul.service_identity for Consul services. A task's own identity of the
// same name wins. A Consul service's identity is always named for the service,
// as the reference does.
// -------------------------------------------------------------------------------

package nomad

import (
	"github.com/open-wander/wander/nomad/admission"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/nomad/structs/config"
)

// -------------------------------------------------------------------------
// TYPES
// -------------------------------------------------------------------------

// jobImplicitIdentitiesHook adds configured identities to tasks and services at admission.
// It changes the job in place, since validators receive the input job.
type jobImplicitIdentitiesHook struct {
	srv *Server
}

// -------------------------------------------------------------------------
// MUTATOR
// -------------------------------------------------------------------------

// Name returns the admission controller name used in errors and logs. It
// covers every identity the servers add from their config.
func (jobImplicitIdentitiesHook) Name() string {
	return "implicit-identities"
}

// Mutate adds the identities the servers' config describes:
//   - vault.default_identity to each task that logs in to the default Vault
//     cluster, unless the task has a vault_default of its own;
//   - consul.task_identity, as consul_default, to each task its own or its
//     group's consul block covers, unless the task has one of its own;
//   - consul.service_identity to each Consul service without an identity.
//
// Every identity on a Consul service is then named for the service, whether or
// not the job named it.
func (h jobImplicitIdentitiesHook) Mutate(_ *admission.RequestContext, job *structs.Job) (*structs.Job, []error, error) {
	// Admission also runs on servers built without a config, which add nothing
	var vaultIdentity, consulTaskIdentity, consulServiceIdentity *config.WorkloadIdentityConfig
	if vconf := h.srv.currentVaultConfig(); vconf != nil {
		vaultIdentity = vconf.DefaultIdentity
	}
	if cconf := h.srv.currentConsulConfig(); cconf != nil {
		consulTaskIdentity = cconf.TaskIdentity
		consulServiceIdentity = cconf.ServiceIdentity
	}

	for _, tg := range job.TaskGroups {
		if tg == nil {
			continue
		}
		for _, task := range tg.Tasks {
			if task == nil {
				continue
			}
			if usesVaultLogin(task) {
				injectIdentity(task, structs.VaultIdentityName(structs.VaultDefaultCluster), vaultIdentity)
			}
			if task.Consul != nil || tg.Consul != nil {
				injectIdentity(task, structs.ConsulTaskIdentityName, consulTaskIdentity)
			}
		}
		for task, service := range tg.AllServices() {
			if !service.IsConsul() {
				continue
			}
			if service.Identity == nil && consulServiceIdentity != nil {
				// Only the client uses a service's token, to register the service,
				// so the task never sees it
				service.Identity = consulServiceIdentity.WorkloadIdentity("")
				service.Identity.Env, service.Identity.File = false, false
			}
			if service.Identity != nil {
				service.Identity.Name = structs.ConsulServiceIdentityName(task, service)
				service.Identity.ServiceName = service.Name
			}
		}
	}
	return job, nil, nil
}

// -------------------------------------------------------------------------
// HELPERS
// -------------------------------------------------------------------------

// usesVaultLogin reports whether the task logs in to the default Vault cluster
// with an identity. Policies without a role ask for the token workflow; moving
// such a task to a login would drop its policies and the submitter-token check.
func usesVaultLogin(task *structs.Task) bool {
	if task.Vault == nil || task.Vault.Cluster != structs.VaultDefaultCluster {
		return false
	}
	return len(task.Vault.Policies) == 0 || task.Vault.Role != ""
}

// injectIdentity adds the identity cfg describes to the task under name. It
// does nothing when cfg is nil or the task already has an identity by that name.
func injectIdentity(task *structs.Task, name string, cfg *config.WorkloadIdentityConfig) {
	if cfg == nil || task.GetIdentity(name) != nil {
		return
	}
	task.Identities = append(task.Identities, cfg.WorkloadIdentity(name))
}
