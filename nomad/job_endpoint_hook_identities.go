// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Implicit Identities Hook
//
// Project: Wander
//
// The admission mutator that adds the servers' configured workload identities
// to the tasks that need them, such as vault.default_identity for tasks with a
// vault block. A job's own identity of the same name wins.
// -------------------------------------------------------------------------------

package nomad

import (
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/nomad/structs/config"
)

// -------------------------------------------------------------------------
// TYPES
// -------------------------------------------------------------------------

// jobImplicitIdentitiesHook adds configured identities to tasks at admission.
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

// Mutate gives each task with a vault block on the default cluster the servers'
// vault.default_identity, unless the task has a vault_default of its own or
// sets policies without a role.
func (h jobImplicitIdentitiesHook) Mutate(job *structs.Job) (*structs.Job, []error, error) {
	// Admission also runs on servers built without a config, which add nothing
	var vaultIdentity *config.WorkloadIdentityConfig
	if vconf := h.srv.currentVaultConfig(); vconf != nil {
		vaultIdentity = vconf.DefaultIdentity
	}

	for _, tg := range job.TaskGroups {
		if tg == nil {
			continue
		}
		for _, task := range tg.Tasks {
			if task == nil || task.Vault == nil || task.Vault.Cluster != structs.VaultDefaultCluster {
				continue
			}
			// Policies without a role ask for the token workflow; moving such a task
			// to a login would drop its policies and the submitter-token check
			if len(task.Vault.Policies) > 0 && task.Vault.Role == "" {
				continue
			}
			injectIdentity(task, structs.VaultIdentityName(structs.VaultDefaultCluster), vaultIdentity)
		}
	}
	return job, nil, nil
}

// -------------------------------------------------------------------------
// HELPERS
// -------------------------------------------------------------------------

// injectIdentity adds the identity cfg describes to the task under name. It
// does nothing when cfg is nil or the task already has an identity by that name.
func injectIdentity(task *structs.Task, name string, cfg *config.WorkloadIdentityConfig) {
	if cfg == nil || task.GetIdentity(name) != nil {
		return
	}
	task.Identities = append(task.Identities, cfg.WorkloadIdentity(name))
}
