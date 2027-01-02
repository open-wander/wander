// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"fmt"

	"github.com/open-wander/wander/nomad/structs"
)

// StateRestore is used to optimize the performance when restoring state by
// only using a single large transaction instead of thousands of sub
// transactions.
type StateRestore struct {
	txn *txn
}

// Abort is used to abort the restore operation
func (r *StateRestore) Abort() {
	r.txn.Abort()
}

// Commit is used to commit the restore operation
func (r *StateRestore) Commit() error {
	return r.txn.Commit()
}

// NodeRestore is used to restore a node
func (r *StateRestore) NodeRestore(node *structs.Node) error {
	if err := r.txn.Insert("nodes", node); err != nil {
		return fmt.Errorf("node insert failed: %v", err)
	}
	return nil
}

// NodePoolRestore is used to restore a node pool
func (r *StateRestore) NodePoolRestore(pool *structs.NodePool) error {
	if err := r.txn.Insert(TableNodePools, pool); err != nil {
		return fmt.Errorf("node pool insert failed: %v", err)
	}
	return nil
}

// JobRestore is used to restore a job
func (r *StateRestore) JobRestore(job *structs.Job) error {

	// When upgrading a cluster pre to post 1.6, the existing jobs will not
	// have a node pool set. Inserting this into the table will fail, as this
	// is indexed and cannot be empty.
	//
	// This cannot happen within the job canonicalize function, as it would
	// break the node pools and governance feature.
	if job.NodePool == "" {
		job.NodePool = structs.NodePoolDefault
	}

	if err := r.txn.Insert("jobs", job); err != nil {
		return fmt.Errorf("job insert failed: %v", err)
	}
	return nil
}

// EvalRestore is used to restore an evaluation
func (r *StateRestore) EvalRestore(eval *structs.Evaluation) error {
	if err := r.txn.Insert("evals", eval); err != nil {
		return fmt.Errorf("eval insert failed: %v", err)
	}
	return nil
}

// AllocRestore is used to restore an allocation
func (r *StateRestore) AllocRestore(alloc *structs.Allocation) error {
	// A 0.1.x snapshot has no key list, so the tokens' kid headers are added to what is recorded
	alloc.AddSigningKeyIDs(alloc.IdentityKeyIDs()...)
	if err := r.txn.Insert("allocs", alloc); err != nil {
		return fmt.Errorf("alloc insert failed: %v", err)
	}
	return nil
}

// IndexRestore is used to restore an index
func (r *StateRestore) IndexRestore(idx *IndexEntry) error {
	if err := r.txn.Insert("index", idx); err != nil {
		return fmt.Errorf("index insert failed: %v", err)
	}
	return nil
}

// PeriodicLaunchRestore is used to restore a periodic launch.
func (r *StateRestore) PeriodicLaunchRestore(launch *structs.PeriodicLaunch) error {
	if err := r.txn.Insert("periodic_launch", launch); err != nil {
		return fmt.Errorf("periodic launch insert failed: %v", err)
	}
	return nil
}

// JobSummaryRestore is used to restore a job summary
func (r *StateRestore) JobSummaryRestore(jobSummary *structs.JobSummary) error {
	if err := r.txn.Insert("job_summary", jobSummary); err != nil {
		return fmt.Errorf("job summary insert failed: %v", err)
	}
	return nil
}

// JobVersionRestore is used to restore a job version
func (r *StateRestore) JobVersionRestore(version *structs.Job) error {
	if err := r.txn.Insert("job_version", version); err != nil {
		return fmt.Errorf("job version insert failed: %v", err)
	}
	return nil
}

// DeploymentRestore is used to restore a deployment
func (r *StateRestore) DeploymentRestore(deployment *structs.Deployment) error {
	if err := r.txn.Insert("deployment", deployment); err != nil {
		return fmt.Errorf("deployment insert failed: %v", err)
	}
	return nil
}

// VaultAccessorRestore is used to restore a vault accessor
func (r *StateRestore) VaultAccessorRestore(accessor *structs.VaultAccessor) error {
	if err := r.txn.Insert("vault_accessors", accessor); err != nil {
		return fmt.Errorf("vault accessor insert failed: %v", err)
	}
	return nil
}

// SITokenAccessorRestore is used to restore an SI token accessor
func (r *StateRestore) SITokenAccessorRestore(accessor *structs.SITokenAccessor) error {
	if err := r.txn.Insert(siTokenAccessorTable, accessor); err != nil {
		return fmt.Errorf("si token accessor insert failed: %w", err)
	}
	return nil
}

// ACLPolicyRestore is used to restore an ACL policy
func (r *StateRestore) ACLPolicyRestore(policy *structs.ACLPolicy) error {
	if err := r.txn.Insert("acl_policy", policy); err != nil {
		return fmt.Errorf("inserting acl policy failed: %v", err)
	}
	return nil
}

// ACLTokenRestore is used to restore an ACL token
func (r *StateRestore) ACLTokenRestore(token *structs.ACLToken) error {
	if err := r.txn.Insert("acl_token", token); err != nil {
		return fmt.Errorf("inserting acl token failed: %v", err)
	}
	return nil
}

// OneTimeTokenRestore is used to restore a one-time token
func (r *StateRestore) OneTimeTokenRestore(token *structs.OneTimeToken) error {
	if err := r.txn.Insert("one_time_token", token); err != nil {
		return fmt.Errorf("inserting one-time token failed: %v", err)
	}
	return nil
}

func (r *StateRestore) SchedulerConfigRestore(schedConfig *structs.SchedulerConfiguration) error {
	if err := r.txn.Insert("scheduler_config", schedConfig); err != nil {
		return fmt.Errorf("inserting scheduler config failed: %s", err)
	}
	return nil
}

func (r *StateRestore) ClusterMetadataRestore(meta *structs.ClusterMetadata) error {
	if err := r.txn.Insert("cluster_meta", meta); err != nil {
		return fmt.Errorf("inserting cluster meta failed: %v", err)
	}
	return nil
}

// ScalingPolicyRestore is used to restore a scaling policy
func (r *StateRestore) ScalingPolicyRestore(scalingPolicy *structs.ScalingPolicy) error {
	if err := r.txn.Insert("scaling_policy", scalingPolicy); err != nil {
		return fmt.Errorf("scaling policy insert failed: %v", err)
	}
	return nil
}

// CSIPluginRestore is used to restore a CSI plugin
func (r *StateRestore) CSIPluginRestore(plugin *structs.CSIPlugin) error {
	if err := r.txn.Insert("csi_plugins", plugin); err != nil {
		return fmt.Errorf("csi plugin insert failed: %v", err)
	}
	return nil
}

// CSIVolumeRestore is used to restore a CSI volume
func (r *StateRestore) CSIVolumeRestore(volume *structs.CSIVolume) error {
	if err := r.txn.Insert("csi_volumes", volume); err != nil {
		return fmt.Errorf("csi volume insert failed: %v", err)
	}
	return nil
}

// DynamicHostVolumeRestore restores one dynamic host volume. A plain memdb
// insert would silently replace a record with the same ID and would not reject
// another record's unique key, so those cases are checked explicitly.
//
// Restore validates per-record invariants, duplicate (namespace, ID) and
// node/name uniqueness only. It deliberately performs no namespace or
// claim-to-volume referential checks: RestoreWithFilter may drop parent
// records, and such a check would turn a valid filtered restore into a
// failure. Table indexes are restored from the index snapshot entries.
// Errors carry no record values.
func (r *StateRestore) DynamicHostVolumeRestore(volume *structs.DynamicHostVolume) error {
	if volume == nil || volume.Type != structs.VolumeTypeHost ||
		volume.CreateIndex == 0 || volume.CreateIndex > volume.ModifyIndex {
		return ErrDynamicHostVolumeStateInvalid
	}
	if err := dynamicHostVolumeKeys(3, volume.Namespace, volume.ID, volume.Name, volume.NodeID, volume.PluginID); err != nil {
		return err
	}
	existing, err := r.txn.First(TableDynamicHostVolumes, indexID, volume.Namespace, volume.ID)
	if err != nil {
		return ErrDynamicHostVolumeStateStorage
	}
	if existing != nil {
		return ErrDynamicHostVolumeStateConflict
	}
	if volume.NodeID != "" {
		conflict, err := r.txn.First(TableDynamicHostVolumes, dynamicHostVolumeNodeNameIndex, volume.Namespace, volume.NodeID, volume.Name)
		if err != nil {
			return ErrDynamicHostVolumeStateStorage
		}
		if conflict != nil && conflict.(*structs.DynamicHostVolume).ID != volume.ID {
			return ErrDynamicHostVolumeStateConflict
		}
	}
	if err := r.txn.Insert(TableDynamicHostVolumes, volume.Copy()); err != nil {
		return ErrDynamicHostVolumeStateStorage
	}
	return nil
}

// DynamicHostVolumeClaimRestore restores one sticky claim, with the same
// checks and the same deliberate absence of referential checks as
// DynamicHostVolumeRestore.
func (r *StateRestore) DynamicHostVolumeClaimRestore(claim *structs.DynamicHostVolumeClaim) error {
	if claim == nil || claim.Validate() != nil ||
		claim.CreateIndex == 0 || claim.CreateIndex > claim.ModifyIndex {
		return ErrDynamicHostVolumeStateInvalid
	}
	if err := dynamicHostVolumeKeys(2, claim.Namespace, claim.ID, claim.JobID, claim.VolumeID,
		claim.TaskGroupName, claim.VolumeName, claim.AllocationID); err != nil {
		return err
	}
	existing, err := r.txn.First(TableDynamicHostVolumeClaims, indexID, claim.Namespace, claim.ID)
	if err != nil {
		return ErrDynamicHostVolumeStateStorage
	}
	if existing != nil {
		return ErrDynamicHostVolumeStateConflict
	}
	if err := r.txn.Insert(TableDynamicHostVolumeClaims, claim.Copy()); err != nil {
		return ErrDynamicHostVolumeStateStorage
	}
	return nil
}

// ScalingEventsRestore is used to restore scaling events for a job
func (r *StateRestore) ScalingEventsRestore(jobEvents *structs.JobScalingEvents) error {
	if err := r.txn.Insert("scaling_event", jobEvents); err != nil {
		return fmt.Errorf("scaling event insert failed: %v", err)
	}
	return nil
}

// NamespaceRestore is used to restore a namespace
func (r *StateRestore) NamespaceRestore(ns *structs.Namespace) error {
	// Handle upgrade path.
	ns.Canonicalize()
	if err := r.txn.Insert(TableNamespaces, ns); err != nil {
		return fmt.Errorf("namespace insert failed: %v", err)
	}
	return nil
}

// ServiceRegistrationRestore is used to restore a single service registration
// into the service_registrations table.
func (r *StateRestore) ServiceRegistrationRestore(service *structs.ServiceRegistration) error {
	if err := r.txn.Insert(TableServiceRegistrations, service); err != nil {
		return fmt.Errorf("service registration insert failed: %v", err)
	}
	return nil
}

// VariablesRestore is used to restore a single variable into the variables
// table.
func (r *StateRestore) VariablesRestore(variable *structs.VariableEncrypted) error {
	if err := r.txn.Insert(TableVariables, variable); err != nil {
		return fmt.Errorf("variable insert failed: %v", err)
	}
	return nil
}

// VariablesQuotaRestore is used to restore a single variable quota into the
// variables_quota table.
func (r *StateRestore) VariablesQuotaRestore(quota *structs.VariablesQuota) error {
	if err := r.txn.Insert(TableVariablesQuotas, quota); err != nil {
		return fmt.Errorf("variable quota insert failed: %v", err)
	}
	return nil
}

// RootKeyMetaQuotaRestore is used to restore a single root key meta into the
// root_key_meta table.
func (r *StateRestore) RootKeyMetaRestore(quota *structs.RootKeyMeta) error {
	if err := r.txn.Insert(TableRootKeyMeta, quota); err != nil {
		return fmt.Errorf("root key meta insert failed: %v", err)
	}
	return nil
}

// ACLRoleRestore is used to restore a single ACL role into the acl_roles
// table.
func (r *StateRestore) ACLRoleRestore(aclRole *structs.ACLRole) error {
	if err := r.txn.Insert(TableACLRoles, aclRole); err != nil {
		return fmt.Errorf("ACL role insert failed: %v", err)
	}
	return nil
}

// ACLAuthMethodRestore is used to restore a single ACL auth method into the
// acl_auth_methods table.
func (r *StateRestore) ACLAuthMethodRestore(aclAuthMethod *structs.ACLAuthMethod) error {
	if err := r.txn.Insert(TableACLAuthMethods, aclAuthMethod); err != nil {
		return fmt.Errorf("ACL auth method insert failed: %v", err)
	}
	return nil
}

// ACLBindingRuleRestore is used to restore a single ACL binding rule into the
// acl_binding_rules table.
func (r *StateRestore) ACLBindingRuleRestore(aclBindingRule *structs.ACLBindingRule) error {
	if err := r.txn.Insert(TableACLBindingRules, aclBindingRule); err != nil {
		return fmt.Errorf("ACL binding rule insert failed: %v", err)
	}
	return nil
}

// JobAdmissionRestore restores one admission audit record into the
// job_admission table.
//
// The record was written by another server, so it is capped to this server's
// limits and checked before it is inserted: a snapshot is not a trusted input,
// and a record that cannot be addressed by (namespace, job ID, version) would
// sit in the table forever without any job to evict it. A duplicate key is
// refused rather than silently replacing the record already restored, because
// memdb's insert would otherwise lose one of two differing records without
// saying so.
func (r *StateRestore) JobAdmissionRestore(record *structs.JobAdmissionRecord) error {
	if record == nil {
		return fmt.Errorf("job admission record insert failed: missing record")
	}
	record.Cap()
	if err := record.Validate(); err != nil {
		return fmt.Errorf("job admission record insert failed: %w", err)
	}
	existing, err := r.txn.First(TableJobAdmission, indexID,
		record.Namespace, record.JobID, record.Version)
	if err != nil {
		return fmt.Errorf("job admission record insert failed: %v", err)
	}
	if existing != nil {
		return fmt.Errorf("job admission record insert failed: version %d of job in namespace %q is already restored",
			record.Version, record.Namespace)
	}
	if err := r.txn.Insert(TableJobAdmission, record); err != nil {
		return fmt.Errorf("job admission record insert failed: %v", err)
	}
	return nil
}
