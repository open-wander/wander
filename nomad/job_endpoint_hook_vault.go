// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package nomad

import (
	"context"
	"fmt"
	"slices"
	"strings"

	multierror "github.com/hashicorp/go-multierror"
	vapi "github.com/hashicorp/vault/api"
	"github.com/open-wander/wander/helper"
	"github.com/open-wander/wander/nomad/admission"
	"github.com/open-wander/wander/nomad/structs"
)

// jobVaultHook is an job registration admission controller for Vault blocks.
type jobVaultHook struct {
	srv *Server
}

func (jobVaultHook) Name() string {
	return "vault"
}

// Validate checks every task with a vault block. A task with a vault_default
// identity logs in with it, needs no token and may not set policies; any other
// task takes a token from the legacy workflow, which needs policies and a
// server token.
func (h jobVaultHook) Validate(_ *admission.RequestContext, job *structs.Job) ([]error, error) {
	vconf := h.srv.currentVaultConfig()
	var mErr multierror.Error
	notEnabled := make(map[string]bool)
	vaultBlocks := make(map[string]map[string]*structs.Vault)

	for _, tg := range job.TaskGroups {
		if tg == nil {
			continue
		}
		for _, task := range tg.Tasks {
			if task == nil || task.Vault == nil {
				continue
			}
			cluster := task.Vault.Cluster
			name := structs.VaultIdentityName(cluster)
			if (!vconf.IsEnabled() || cluster != structs.VaultDefaultCluster) && !notEnabled[cluster] {
				notEnabled[cluster] = true
				_ = multierror.Append(&mErr, fmt.Errorf("Vault %q not enabled but used in the job", cluster))
			}
			if cluster != structs.VaultDefaultCluster && task.GetIdentity(name) == nil {
				_ = multierror.Append(&mErr, fmt.Errorf("Task %s uses Vault cluster %s but does not have an identity named %s and no default identity is provided in agent configuration", task.Name, cluster, name))
			}

			if task.GetIdentity(name) != nil {
				if len(task.Vault.Policies) > 0 {
					_ = multierror.Append(&mErr, fmt.Errorf("Task %q logs in with its %s identity, so it cannot set Vault policies, which belong to the token workflow", task.Name, name))
				}
				continue
			}

			if len(task.Vault.Policies) == 0 {
				_ = multierror.Append(&mErr, fmt.Errorf("Task %q has no %s identity, so its Vault policy list cannot be empty", task.Name, name))
			}
			if task.Vault.Role != "" {
				_ = multierror.Append(&mErr, fmt.Errorf("Task %q sets a Vault role but has no %s identity: set vault.default_identity on the servers or add the identity to the task", task.Name, name))
			}
			switch {
			case !vconf.IsEnabled() || vconf.Token != "":
			case vconf.DefaultIdentity != nil && len(task.Vault.Policies) > 0:
				_ = multierror.Append(&mErr, fmt.Errorf("Task %q sets Vault policies, so it uses the token workflow, but this server has no Vault token: remove the policies to log in with the servers' default identity", task.Name))
			default:
				_ = multierror.Append(&mErr, fmt.Errorf("Task %q has no %s identity, and this server has no Vault token for the token workflow: set vault.default_identity on the servers or add the identity to the task", task.Name, name))
			}
			if vaultBlocks[tg.Name] == nil {
				vaultBlocks[tg.Name] = make(map[string]*structs.Vault)
			}
			vaultBlocks[tg.Name][task.Name] = task.Vault
		}
	}

	if err := mErr.ErrorOrNil(); err != nil {
		return nil, err
	}

	// Only legacy tasks need the submitter's token, and only when the server asks for it
	if len(vaultBlocks) == 0 || vconf.AllowsUnauthenticated() {
		return nil, nil
	}

	// At this point the job has a vault block and the server requires
	// authentication, so check if the user has the right permissions.
	if job.VaultToken == "" {
		return nil, fmt.Errorf("Vault used in the job but missing Vault token")
	}

	tokenSecret, err := h.srv.vault.LookupToken(context.Background(), job.VaultToken)
	if err != nil {
		return nil, fmt.Errorf("failed to lookup Vault token: %v", err)
	}

	// Check namespaces.
	err = h.validateNamespaces(vaultBlocks, tokenSecret)
	if err != nil {
		return nil, err
	}

	// Check policies.
	err = h.validatePolicies(vaultBlocks, tokenSecret)
	if err != nil {
		return nil, err
	}

	return nil, nil
}

// validatePolicies returns an error if the job contains Vault blocks that
// require policies that the request token is not allowed to access.
func (jobVaultHook) validatePolicies(
	blocks map[string]map[string]*structs.Vault,
	token *vapi.Secret,
) error {

	jobPolicies := structs.VaultPoliciesSet(blocks)
	if len(jobPolicies) == 0 {
		return nil
	}

	allowedPolicies, err := token.TokenPolicies()
	if err != nil {
		return fmt.Errorf("failed to lookup Vault token policies: %v", err)
	}

	// If we are given a root token it can access all policies
	if slices.Contains(allowedPolicies, "root") {
		return nil
	}

	subset, offending := helper.IsSubset(allowedPolicies, jobPolicies)
	if !subset {
		return fmt.Errorf("Vault token doesn't allow access to the following policies: %s",
			strings.Join(offending, ", "))
	}

	return nil
}
