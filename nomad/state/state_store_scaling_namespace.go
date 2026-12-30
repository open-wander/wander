// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Scaling Policy Namespaces
//
// Project: Wander
//
// Files scaling policies under the namespace of the job that holds them. A job
// whose namespace came from the request and not from the job file used to get a
// policy target that says "default", so jobs with the same ID in several
// namespaces could share one policy row. CorrectScalingPolicyNamespaces repairs
// such state once and leaves a marker. While the marker is present, every job
// write corrects the targets of the job it stores.
//
// The marker makes the new behaviour part of the replicated state, so servers
// that apply the same log always agree on it.
// -------------------------------------------------------------------------------

package state

import (
	"cmp"
	"crypto/sha256"
	"fmt"
	"slices"
	"strings"

	"github.com/open-wander/wander/nomad/structs"
)

// scalingPolicyNamespacesIndex is the entry of the index table that marks the
// repair as done. The index table is part of every snapshot, and older servers
// restore entries they do not know.
const scalingPolicyNamespacesIndex = "scaling_policy_namespaces"

// scalingRowKey identifies the one row a scaling policy may have.
type scalingRowKey struct {
	namespace, job, group, task, policyType string
}

func scalingRowKeyOf(p *structs.ScalingPolicy) scalingRowKey {
	return scalingRowKey{
		namespace:  p.Target[structs.ScalingTargetNamespace],
		job:        p.Target[structs.ScalingTargetJob],
		group:      p.Target[structs.ScalingTargetGroup],
		task:       p.Target[structs.ScalingTargetTask],
		policyType: p.Type,
	}
}

// policyID returns an ID that every server derives alike. It is needed when a
// policy's own ID belongs to another row.
func (k scalingRowKey) policyID() string {
	sum := sha256.Sum256([]byte(strings.Join(
		[]string{k.namespace, k.job, k.group, k.task, k.policyType}, "\000")))
	return fmt.Sprintf("%x-%x-%x-%x-%x", sum[0:4], sum[4:6], sum[6:8], sum[8:10], sum[10:16])
}

// ScalingPolicyNamespacesCorrected returns whether scaling policies are filed
// under the namespace of their job.
func (s *StateStore) ScalingPolicyNamespacesCorrected() (bool, error) {
	return scalingPolicyNamespacesCorrected(s.db.ReadTxn())
}

func scalingPolicyNamespacesCorrected(txn ReadTxn) (bool, error) {
	marker, err := txn.First("index", "id", scalingPolicyNamespacesIndex)
	if err != nil {
		return false, fmt.Errorf("index lookup failed: %w", err)
	}
	return marker != nil, nil
}

// NeedsScalingPolicyRepair returns whether policies are filed under the wrong
// namespace, or show that they once were: a job whose policy has no row because
// a job of the same ID in another namespace took it, or a stored version that
// would bring the wrong namespace back in a revert.
func (s *StateStore) NeedsScalingPolicyRepair() (bool, error) {
	txn := s.db.ReadTxn()
	repair, err := newScalingNamespaceRepair(txn)
	if err != nil {
		return false, err
	}
	if repair.needed() {
		return true, nil
	}

	versions, err := txn.Get("job_version", "id")
	if err != nil {
		return false, fmt.Errorf("job_version lookup failed: %w", err)
	}
	for raw := versions.Next(); raw != nil; raw = versions.Next() {
		if raw.(*structs.Job).HasMisfiledScalingPolicy() {
			return true, nil
		}
	}
	return false, nil
}

// CorrectScalingPolicyNamespaces gives every scaling policy one row under the
// real namespace of its job, corrects the stored jobs and their versions to
// match, and removes rows that no job holds. The version and the modify indexes
// of a job stay as they are, because its specification did not change. It does
// nothing when it has run before.
func (s *StateStore) CorrectScalingPolicyNamespaces(index uint64) error {
	txn := s.db.WriteTxn(index)
	defer txn.Abort()

	if done, err := scalingPolicyNamespacesCorrected(txn); err != nil || done {
		return err
	}

	repair, err := newScalingNamespaceRepair(txn)
	if err != nil {
		return err
	}
	repair.assignIDs()
	if err := repair.writeJobs(txn); err != nil {
		return err
	}
	if err := repair.writeRows(index, txn); err != nil {
		return err
	}

	for _, name := range []string{"scaling_policy", scalingPolicyNamespacesIndex} {
		if err := txn.Insert("index", &IndexEntry{name, index}); err != nil {
			return fmt.Errorf("index update failed: %w", err)
		}
	}
	return txn.Commit()
}

// scalingNamespaceRepair is the working state of one repair.
type scalingNamespaceRepair struct {
	jobs    []*structs.Job
	rows    map[scalingRowKey]*structs.ScalingPolicy
	placed  map[scalingRowKey]*structs.ScalingPolicy
	claimed map[string]scalingRowKey
}

func newScalingNamespaceRepair(txn ReadTxn) (*scalingNamespaceRepair, error) {
	r := &scalingNamespaceRepair{
		rows:    map[scalingRowKey]*structs.ScalingPolicy{},
		placed:  map[scalingRowKey]*structs.ScalingPolicy{},
		claimed: map[string]scalingRowKey{},
	}

	rows, err := txn.Get("scaling_policy", "id")
	if err != nil {
		return nil, fmt.Errorf("scaling policy lookup failed: %w", err)
	}
	for raw := rows.Next(); raw != nil; raw = rows.Next() {
		row := raw.(*structs.ScalingPolicy)
		if row.Target[structs.ScalingTargetJob] == "" {
			// Not the policy of a job, so it has no namespace to correct.
			continue
		}
		r.rows[scalingRowKeyOf(row)] = row
	}

	jobs, err := txn.Get("jobs", "id")
	if err != nil {
		return nil, fmt.Errorf("job lookup failed: %w", err)
	}
	for raw := jobs.Next(); raw != nil; raw = jobs.Next() {
		if job := raw.(*structs.Job); len(job.GetScalingPolicies()) > 0 {
			r.jobs = append(r.jobs, job)
		}
	}

	// The job a shared row really belongs to comes first and keeps it.
	slices.SortStableFunc(r.jobs, func(a, b *structs.Job) int {
		return cmp.Compare(r.rank(a), r.rank(b))
	})
	return r, nil
}

// needed returns whether a stored job is misfiled, or has lost its row or its
// policy ID to a job in another namespace. Other differences between jobs and
// rows do not count: children, reverts and purges leave them in ordinary use, and
// the repair limits a later rollback.
func (r *scalingNamespaceRepair) needed() bool {
	byID := map[string]scalingRowKey{}
	for key, row := range r.rows {
		byID[row.ID] = key
	}
	for _, job := range r.jobs {
		if job.HasMisfiledScalingPolicy() {
			return true
		}
		for _, policy := range job.GetScalingPolicies() {
			if !ownsPolicy(job, policy) {
				continue
			}
			if r.rows[scalingRowKeyOf(policy)] == nil {
				return true
			}
			if holder, ok := byID[policy.ID]; ok && holder.namespace != job.Namespace {
				return true
			}
		}
	}
	return false
}

// ownsPolicy returns whether policy is the job's own. A dispatched or periodic
// child carries a copy of its parent's policy, which may have been changed or
// removed since.
func ownsPolicy(job *structs.Job, policy *structs.ScalingPolicy) bool {
	return policy.Target[structs.ScalingTargetJob] == job.ID
}

// rank orders jobs by their claim to the rows their policies are filed under.
func (r *scalingNamespaceRepair) rank(job *structs.Job) int {
	policy := job.GetScalingPolicies()[0]
	switch row := r.rows[scalingRowKeyOf(policy)]; {
	case !job.HasMisfiledScalingPolicy():
		return 0
	case row != nil && row.ID == policy.ID:
		return 1
	default:
		return 2
	}
}

// assignIDs decides the row of every policy. Where it can, a policy keeps the ID
// that readers of the API know it by.
func (r *scalingNamespaceRepair) assignIDs() {
	for _, job := range r.jobs {
		for _, policy := range job.GetScalingPolicies() {
			was := scalingRowKeyOf(policy)
			key := was
			key.namespace = job.Namespace
			if r.placed[key] != nil || !ownsPolicy(job, policy) {
				continue
			}

			row := policy.Copy()
			row.Target[structs.ScalingTargetNamespace] = job.Namespace
			row.ID = key.policyID()
			for _, id := range []string{rowID(r.rows[key]), rowID(r.rows[was]), policy.ID} {
				if _, taken := r.claimed[id]; id != "" && !taken {
					row.ID = id
					break
				}
			}
			r.claimed[row.ID] = key
			r.placed[key] = row
		}
	}
}

func rowID(row *structs.ScalingPolicy) string {
	if row == nil {
		return ""
	}
	return row.ID
}

// writeJobs corrects the policies of the stored jobs and of their versions. The
// versions matter because an automatic revert compares and restores them.
func (r *scalingNamespaceRepair) writeJobs(txn *txn) error {
	for _, table := range []string{"jobs", "job_version"} {
		iter, err := txn.Get(table, "id")
		if err != nil {
			return fmt.Errorf("%s lookup failed: %w", table, err)
		}

		var corrected []*structs.Job
		for raw := iter.Next(); raw != nil; raw = iter.Next() {
			if job := r.correctedJob(raw.(*structs.Job)); job != nil {
				corrected = append(corrected, job)
			}
		}
		for _, job := range corrected {
			if err := txn.Insert(table, job); err != nil {
				return fmt.Errorf("%s update failed: %w", table, err)
			}
		}
	}
	return nil
}

// correctedJob returns a corrected copy of job, or nil if it needs none.
func (r *scalingNamespaceRepair) correctedJob(job *structs.Job) *structs.Job {
	stale := func(p *structs.ScalingPolicy) bool { return p.ID != r.idFor(job, p) }
	if !job.HasMisfiledScalingPolicy() && !slices.ContainsFunc(job.GetScalingPolicies(), stale) {
		return nil
	}
	job = job.Copy()
	job.CorrectScalingPolicyNamespaces()
	for _, policy := range job.GetScalingPolicies() {
		policy.ID = r.idFor(job, policy)
	}
	return job
}

// idFor returns the ID that a policy of job must carry.
func (r *scalingNamespaceRepair) idFor(job *structs.Job, policy *structs.ScalingPolicy) string {
	key := scalingRowKeyOf(policy)
	key.namespace = job.Namespace
	if row := r.placed[key]; row != nil {
		return row.ID
	}
	if owner, taken := r.claimed[policy.ID]; taken && owner != key {
		return key.policyID()
	}
	return policy.ID
}

// writeRows replaces the rows that are wrong and leaves the others alone.
func (r *scalingNamespaceRepair) writeRows(index uint64, txn *txn) error {
	for key, row := range r.rows {
		if want := r.placed[key]; want != nil && want.ID == row.ID && !row.Diff(want) {
			delete(r.placed, key)
			continue
		}
		if err := txn.Delete("scaling_policy", row); err != nil {
			return fmt.Errorf("deleting scaling policy failed: %w", err)
		}
	}

	created := map[string]uint64{}
	for _, row := range r.rows {
		created[row.ID] = row.CreateIndex
	}
	for _, row := range r.placed {
		row.ModifyIndex = index
		row.CreateIndex = index
		if before, ok := created[row.ID]; ok {
			row.CreateIndex = before
		}
		if err := txn.Insert("scaling_policy", row); err != nil {
			return fmt.Errorf("scaling policy insert failed: %w", err)
		}
	}
	return nil
}

// correctJobScalingPolicies corrects the policies of a job that is about to be
// stored, once the repair has run. Raft entries can carry a job copied from an
// older version, or one built by an agent that does not set the namespace.
func (s *StateStore) correctJobScalingPolicies(job *structs.Job, txn *txn) error {
	policies := job.GetScalingPolicies()
	if len(policies) == 0 {
		return nil
	}
	if corrected, err := scalingPolicyNamespacesCorrected(txn); err != nil || !corrected {
		return err
	}

	job.CorrectScalingPolicyNamespaces()
	for _, policy := range policies {
		key := scalingRowKeyOf(policy)
		row, err := scalingPolicyRow(txn, key)
		if err != nil {
			return err
		}
		if row != nil {
			policy.ID = row.ID
			continue
		}

		// Another policy may have taken over the ID that an old version carries.
		holder, err := txn.First("scaling_policy", "id", policy.ID)
		if err != nil {
			return fmt.Errorf("scaling policy lookup failed: %w", err)
		}
		if holder != nil {
			policy.ID = key.policyID()
		}
	}
	return nil
}

func scalingPolicyRow(txn ReadTxn, key scalingRowKey) (*structs.ScalingPolicy, error) {
	iter, err := txn.Get("scaling_policy", "target", key.namespace, key.job, key.group, key.task)
	if err != nil {
		return nil, fmt.Errorf("scaling policy lookup failed: %w", err)
	}
	for raw := iter.Next(); raw != nil; raw = iter.Next() {
		if row := raw.(*structs.ScalingPolicy); row.Type == key.policyType {
			return row, nil
		}
	}
	return nil, nil
}
