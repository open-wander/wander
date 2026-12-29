// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"testing"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/shoenig/test/must"
)

// scalingJob returns a job in namespace whose policy says target. All of them
// share a job ID, as when one job file is submitted to several namespaces.
func scalingJob(namespace, target, policyID string, limit int64) *structs.Job {
	job, policy := mock.JobWithScalingPolicy()
	job.ID, job.Name, job.Namespace = "web", "web", namespace
	policy.ID, policy.Max = policyID, limit
	policy.Target[structs.ScalingTargetNamespace] = target
	policy.Target[structs.ScalingTargetJob] = job.ID
	return job
}

func scalingStore(t *testing.T, jobs ...*structs.Job) *StateStore {
	t.Helper()
	store := testStateStore(t)
	must.NoError(t, store.UpsertNamespaces(10, []*structs.Namespace{{Name: "apps"}, {Name: "prod"}, {Name: "qa"}}))
	for i, job := range jobs {
		must.NoError(t, store.UpsertJob(structs.MsgTypeTestSetup, uint64(100+i), nil, job))
	}
	return store
}

// scalingRows returns the policy rows by namespace, and checks that each is
// alone there and that the stored job agrees with it.
func scalingRows(t *testing.T, store *StateStore) map[string]*structs.ScalingPolicy {
	t.Helper()
	iter, err := store.ScalingPolicies(nil)
	must.NoError(t, err)
	rows := map[string]*structs.ScalingPolicy{}
	ids := map[string]bool{}
	for raw := iter.Next(); raw != nil; raw = iter.Next() {
		row := raw.(*structs.ScalingPolicy)
		namespace := row.Target[structs.ScalingTargetNamespace]
		must.MapNotContainsKey(t, rows, namespace)
		must.False(t, ids[row.ID])
		rows[namespace], ids[row.ID] = row, true
	}
	return rows
}

func mustNeedRepair(t *testing.T, store *StateStore, want bool) {
	t.Helper()
	needed, err := store.NeedsScalingPolicyRepair()
	must.NoError(t, err)
	must.Eq(t, want, needed)
}

func mustJobMatchesRow(t *testing.T, store *StateStore, namespace string, row *structs.ScalingPolicy) {
	t.Helper()
	job, err := store.JobByID(nil, namespace, "web")
	must.NoError(t, err)
	must.NotNil(t, job)
	policy := job.TaskGroups[0].Scaling
	must.Eq(t, row.ID, policy.ID)
	must.Eq(t, row.Max, policy.Max)
	must.Eq(t, namespace, policy.Target[structs.ScalingTargetNamespace])
}

func TestStateStore_CorrectScalingPolicyNamespaces(t *testing.T) {
	ci.Parallel(t)

	const a, b, c = "aaaaaaaa-0000-0000-0000-000000000000", "bbbbbbbb-0000-0000-0000-000000000000",
		"cccccccc-0000-0000-0000-000000000000"

	cases := []struct {
		name    string
		jobs    []*structs.Job
		wantMax map[string]int64
		wantID  map[string]string
	}{
		{
			name:    "one misfiled job keeps its policy ID",
			jobs:    []*structs.Job{scalingJob("prod", "default", a, 20)},
			wantMax: map[string]int64{"prod": 20},
			wantID:  map[string]string{"prod": a},
		},
		{
			name: "a job without a problem is left alone",
			jobs: []*structs.Job{
				scalingJob("prod", "prod", a, 20), scalingJob("qa", "default", b, 30)},
			wantMax: map[string]int64{"prod": 20, "qa": 30},
			wantID:  map[string]string{"prod": a, "qa": b},
		},
		{
			name: "the real owner keeps a shared row, with its own content",
			jobs: []*structs.Job{
				scalingJob("default", "default", a, 20), scalingJob("prod", "default", b, 30)},
			wantMax: map[string]int64{"default": 20, "prod": 30},
			wantID:  map[string]string{"default": a},
		},
		{
			name: "the real owner keeps the ID although another namespace sorts first",
			jobs: []*structs.Job{
				scalingJob("apps", "default", a, 20), scalingJob("default", "default", a, 20)},
			wantMax: map[string]int64{"apps": 20, "default": 20},
			wantID:  map[string]string{"default": a},
		},
		{
			name: "two misfiled jobs that share an identical policy each get a row",
			jobs: []*structs.Job{
				scalingJob("prod", "default", a, 20), scalingJob("qa", "default", b, 20)},
			wantMax: map[string]int64{"prod": 20, "qa": 20},
			wantID:  map[string]string{"prod": a, "qa": b},
		},
		{
			name: "three jobs on one row",
			jobs: []*structs.Job{scalingJob("qa", "default", a, 20),
				scalingJob("prod", "default", b, 20), scalingJob("default", "default", c, 40)},
			wantMax: map[string]int64{"default": 40, "prod": 20, "qa": 20},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := scalingStore(t, tc.jobs...)
			before := map[string]*structs.Job{}
			for namespace := range tc.wantMax {
				job, err := store.JobByID(nil, namespace, "web")
				must.NoError(t, err)
				before[namespace] = job
			}

			mustNeedRepair(t, store, true)
			must.NoError(t, store.CorrectScalingPolicyNamespaces(200))

			rows := scalingRows(t, store)
			must.Eq(t, len(tc.wantMax), len(rows))
			for namespace, limit := range tc.wantMax {
				must.Eq(t, limit, rows[namespace].Max)
				mustJobMatchesRow(t, store, namespace, rows[namespace])
				if id := tc.wantID[namespace]; id != "" {
					must.Eq(t, id, rows[namespace].ID)
				}
				job, err := store.JobByID(nil, namespace, "web")
				must.NoError(t, err)
				must.Eq(t, before[namespace].Version, job.Version)
				must.Eq(t, before[namespace].JobModifyIndex, job.JobModifyIndex)
				must.Eq(t, before[namespace].ModifyIndex, job.ModifyIndex)
			}

			mustNeedRepair(t, store, false)
			index, err := store.Index("scaling_policy")
			must.NoError(t, err)
			must.Eq(t, uint64(200), index)

			// Purging one job leaves the policies of the others.
			for namespace := range tc.wantMax {
				must.NoError(t, store.DeleteJob(300, namespace, "web"))
				left := scalingRows(t, store)
				must.Eq(t, len(tc.wantMax)-1, len(left))
				must.MapNotContainsKey(t, left, namespace)
				break
			}

			// Running it again changes nothing.
			must.NoError(t, store.CorrectScalingPolicyNamespaces(400))
			index, err = store.Index("scaling_policy_namespaces")
			must.NoError(t, err)
			must.Eq(t, uint64(200), index)
		})
	}
}

// TestStateStore_CorrectScalingPolicyNamespaces_Same checks that the outcome does
// not depend on the order of a map, because every server computes it alone.
func TestStateStore_CorrectScalingPolicyNamespaces_Same(t *testing.T) {
	ci.Parallel(t)

	run := func() map[string]*structs.ScalingPolicy {
		// All three carry one ID, as after an automatic revert.
		id := "aaaaaaaa-0000-0000-0000-000000000000"
		store := scalingStore(t, scalingJob("default", "default", id, 1),
			scalingJob("prod", "default", id, 1), scalingJob("qa", "default", id, 1))
		must.NoError(t, store.CorrectScalingPolicyNamespaces(200))
		return scalingRows(t, store)
	}
	first := run()
	must.Eq(t, 3, len(first))
	for range 20 {
		must.Eq(t, first, run())
	}
}

func TestStateStore_CorrectScalingPolicyNamespaces_Orphan(t *testing.T) {
	ci.Parallel(t)

	store := scalingStore(t, scalingJob("prod", "default", "aaaaaaaa-0000-0000-0000-000000000000", 20))
	must.NoError(t, store.DeleteJob(150, "prod", "web"))
	must.Eq(t, 1, len(scalingRows(t, store)), must.Sprint("the old purge should leave the row"))

	must.NoError(t, store.CorrectScalingPolicyNamespaces(200))
	must.Eq(t, 0, len(scalingRows(t, store)))
}

// TestStateStore_CorrectScalingPolicyNamespaces_Child checks that a dispatched
// job goes on sharing the policy of its parent.
func TestStateStore_CorrectScalingPolicyNamespaces_Child(t *testing.T) {
	ci.Parallel(t)

	parent := scalingJob("prod", "default", "aaaaaaaa-0000-0000-0000-000000000000", 20)
	child := parent.Copy()
	child.ID, child.ParentID = "web/dispatch-1", "web"
	store := scalingStore(t, child, parent)
	must.NoError(t, store.CorrectScalingPolicyNamespaces(200))

	rows := scalingRows(t, store)
	must.Eq(t, 1, len(rows))
	mustJobMatchesRow(t, store, "prod", rows["prod"])
}

// TestStateStore_UpsertJob_CorrectedScalingNamespace covers writes that do not
// pass through Job.Register, such as a scale or an automatic revert.
func TestStateStore_UpsertJob_CorrectedScalingNamespace(t *testing.T) {
	ci.Parallel(t)

	const a = "aaaaaaaa-0000-0000-0000-000000000000"
	store := scalingStore(t, scalingJob("default", "default", a, 20), scalingJob("prod", "default", a, 20))

	// Before the repair a job is stored as in earlier releases.
	job, err := store.JobByID(nil, "prod", "web")
	must.NoError(t, err)
	must.Eq(t, "default", job.TaskGroups[0].Scaling.Target[structs.ScalingTargetNamespace])
	old := job.Copy()

	must.NoError(t, store.CorrectScalingPolicyNamespaces(200))
	repaired := scalingRows(t, store)

	// The stored version matches the current job, or a failed deployment would
	// see a difference and revert to it again and again.
	version, err := store.JobByIDAndVersion(nil, "prod", "web", 0)
	must.NoError(t, err)
	job, err = store.JobByID(nil, "prod", "web")
	must.NoError(t, err)
	must.False(t, version.SpecChanged(job))

	must.NoError(t, store.UpsertJob(structs.MsgTypeTestSetup, 210, nil, old))
	rows := scalingRows(t, store)
	must.Eq(t, repaired["prod"].ID, rows["prod"].ID)
	must.Eq(t, repaired["default"], rows["default"])
	mustJobMatchesRow(t, store, "prod", rows["prod"])

	// A revert that brings back a removed policy does not take over the ID of
	// the policy in another namespace.
	bare := old.Copy()
	bare.TaskGroups[0].Scaling = nil
	must.NoError(t, store.UpsertJob(structs.MsgTypeTestSetup, 220, nil, bare))
	must.MapNotContainsKey(t, scalingRows(t, store), "prod")
	again := scalingJob("prod", "default", a, 20)
	must.NoError(t, store.UpsertJob(structs.MsgTypeTestSetup, 230, nil, again))
	rows = scalingRows(t, store)
	must.Eq(t, a, rows["default"].ID)
	mustJobMatchesRow(t, store, "prod", rows["prod"])
}

// TestStateStore_NeedsScalingPolicyRepair_AfterWorkaround covers jobs that shared
// a row until someone put the namespace into one of the files. No current job is
// misfiled then, but the other job has lost its policy.
func TestStateStore_NeedsScalingPolicyRepair_AfterWorkaround(t *testing.T) {
	ci.Parallel(t)

	const a = "aaaaaaaa-0000-0000-0000-000000000000"
	store := scalingStore(t, scalingJob("default", "default", a, 20), scalingJob("prod", "default", a, 30),
		scalingJob("prod", "prod", a, 30))
	must.MapNotContainsKey(t, scalingRows(t, store), "default")
	mustNeedRepair(t, store, true)

	must.NoError(t, store.CorrectScalingPolicyNamespaces(200))
	rows := scalingRows(t, store)
	must.Eq(t, 2, len(rows))
	must.Eq(t, int64(20), rows["default"].Max)
	must.Eq(t, int64(30), rows["prod"].Max)
	mustJobMatchesRow(t, store, "default", rows["default"])
	mustJobMatchesRow(t, store, "prod", rows["prod"])
}

// TestStateStore_NeedsScalingPolicyRepair_OldVersion covers a job whose current
// version is right and whose older one is not.
func TestStateStore_NeedsScalingPolicyRepair_OldVersion(t *testing.T) {
	ci.Parallel(t)

	const a = "aaaaaaaa-0000-0000-0000-000000000000"
	store := scalingStore(t, scalingJob("prod", "default", a, 20))
	fixed := scalingJob("prod", "prod", "bbbbbbbb-0000-0000-0000-000000000000", 20)
	must.NoError(t, store.UpsertJob(structs.MsgTypeTestSetup, 110, nil, fixed))
	mustNeedRepair(t, store, true)

	must.NoError(t, store.CorrectScalingPolicyNamespaces(200))
	old, err := store.JobByIDAndVersion(nil, "prod", "web", 0)
	must.NoError(t, err)
	must.False(t, old.HasMisfiledScalingPolicy())
}

// TestStateStore_NeedsScalingPolicyRepair_OrdinaryUse checks that a cluster that
// never had the problem does not get the repair, which limits its rollback.
func TestStateStore_NeedsScalingPolicyRepair_OrdinaryUse(t *testing.T) {
	ci.Parallel(t)

	const a, b = "aaaaaaaa-0000-0000-0000-000000000000", "bbbbbbbb-0000-0000-0000-000000000000"
	parent := scalingJob("prod", "prod", a, 20)
	child := parent.Copy()
	child.ID, child.ParentID = "web/dispatch-1", "web"
	store := scalingStore(t, parent, child)
	mustNeedRepair(t, store, false)

	// The block is removed and added again, so the policy has a new ID that old
	// versions and children do not carry.
	bare := scalingJob("prod", "prod", a, 20)
	bare.TaskGroups[0].Scaling = nil
	must.NoError(t, store.UpsertJob(structs.MsgTypeTestSetup, 110, nil, bare))
	must.NoError(t, store.UpsertJob(structs.MsgTypeTestSetup, 120, nil, scalingJob("prod", "prod", b, 40)))
	mustNeedRepair(t, store, false)

	// A revert brings back the version with the old ID.
	must.NoError(t, store.UpsertJob(structs.MsgTypeTestSetup, 125, nil, scalingJob("prod", "prod", a, 40)))
	mustNeedRepair(t, store, false)

	// A child outlives its parent, brings the row back when it stops, and goes.
	must.NoError(t, store.DeleteJob(130, "prod", "web"))
	mustNeedRepair(t, store, false)
	stopped := child.Copy()
	stopped.Stop = true
	must.NoError(t, store.UpsertJob(structs.MsgTypeTestSetup, 140, nil, stopped))
	mustNeedRepair(t, store, false)
	must.NoError(t, store.DeleteJob(150, "prod", child.ID))
	must.Eq(t, 1, len(scalingRows(t, store)))
	mustNeedRepair(t, store, false)
}

// TestStateStore_CorrectScalingPolicyNamespaces_ChildOnly checks that a child
// does not bring back a policy that its parent no longer has.
func TestStateStore_CorrectScalingPolicyNamespaces_ChildOnly(t *testing.T) {
	ci.Parallel(t)

	child := scalingJob("prod", "default", "aaaaaaaa-0000-0000-0000-000000000000", 20)
	child.ID, child.ParentID = "web/dispatch-1", "web"
	parent := scalingJob("prod", "prod", "", 20)
	parent.TaskGroups[0].Scaling = nil
	store := scalingStore(t, child, parent)
	must.NoError(t, store.CorrectScalingPolicyNamespaces(200))
	must.Eq(t, 0, len(scalingRows(t, store)))
}
