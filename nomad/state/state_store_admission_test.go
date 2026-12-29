// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"fmt"
	"testing"

	memdb "github.com/hashicorp/go-memdb"
	"github.com/shoenig/test/must"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
)

func testAdmissionRecord(requestID string) *structs.JobAdmissionRecord {
	return &structs.JobAdmissionRecord{
		RequestID:   requestID,
		Operation:   "register",
		Fingerprint: "a1b2c3d4e5f60718",
		Caller:      &structs.AdmissionCaller{Kind: structs.AdmissionCallerACLDisabled},
		Controllers: []*structs.AdmissionControllerRecord{{
			Name:          "labeller",
			Result:        structs.AdmissionResultMutated,
			FailurePolicy: "fail",
			Changes: []structs.AdmissionChange{{
				Path: "/Meta/owner", Kind: structs.AdmissionChangeAdded,
			}},
		}},
	}
}

// TestStateStore_UpsertJobWithAdmission checks that the record lands beside the
// job version it describes, is addressed by it, and is not written at all when
// there was no admission to record.
func TestStateStore_UpsertJobWithAdmission(t *testing.T) {
	ci.Parallel(t)

	state := testStateStore(t)
	job := mock.Job()

	// A job with no controllers behind it has no record.
	must.NoError(t, state.UpsertJob(structs.MsgTypeTestSetup, 1000, nil, job))
	record, err := state.JobAdmission(nil, job.Namespace, job.ID, 0)
	must.NoError(t, err)
	must.Nil(t, record)

	// The next version was admitted.
	job = job.Copy()
	job.Meta = map[string]string{"owner": "platform"}
	must.NoError(t, state.UpsertJobWithAdmission(
		structs.MsgTypeTestSetup, 1001, nil, testAdmissionRecord("r1"), job))

	record, err = state.JobAdmission(nil, job.Namespace, job.ID, 1)
	must.NoError(t, err)
	must.NotNil(t, record)
	must.Eq(t, "r1", record.RequestID)
	must.Eq(t, job.Namespace, record.Namespace)
	must.Eq(t, job.ID, record.JobID)
	must.Eq(t, uint64(1), record.Version)
	must.Eq(t, uint64(1001), record.JobModifyIndex)
	must.Eq(t, uint64(1001), record.CreateIndex)

	// The earlier version still has none: a record belongs to one version.
	record, err = state.JobAdmission(nil, job.Namespace, job.ID, 0)
	must.NoError(t, err)
	must.Nil(t, record)

	// The table has its own index, so a watcher can follow it.
	index, err := state.Index(TableJobAdmission)
	must.NoError(t, err)
	must.Eq(t, uint64(1001), index)
}

// TestStateStore_UpsertJobWithAdmission_Copies checks that the stored record is
// not the one the RPC is still holding: the endpoint goes on using its copy
// after the apply returns.
func TestStateStore_UpsertJobWithAdmission_Copies(t *testing.T) {
	ci.Parallel(t)

	state := testStateStore(t)
	job := mock.Job()
	supplied := testAdmissionRecord("r1")

	must.NoError(t, state.UpsertJobWithAdmission(
		structs.MsgTypeTestSetup, 1000, nil, supplied, job))

	supplied.Controllers[0].Changes[0].Path = "/Meta/other"
	supplied.RequestID = "changed"

	record, err := state.JobAdmission(nil, job.Namespace, job.ID, 0)
	must.NoError(t, err)
	must.Eq(t, "r1", record.RequestID)
	must.Eq(t, "/Meta/owner", record.Controllers[0].Changes[0].Path)
}

// TestStateStore_UpsertJobWithAdmission_Twice checks that re-applying the same
// version keeps the record of the admission that actually shaped the job.
func TestStateStore_UpsertJobWithAdmission_Twice(t *testing.T) {
	ci.Parallel(t)

	state := testStateStore(t)
	job := mock.Job()

	must.NoError(t, state.UpsertJobWithAdmission(
		structs.MsgTypeTestSetup, 1000, nil, testAdmissionRecord("first"), job))
	must.NoError(t, state.UpsertJobWithAdmission(
		structs.MsgTypeTestSetup, 1001, nil, testAdmissionRecord("second"), job.Copy()))

	record, err := state.JobAdmission(nil, job.Namespace, job.ID, 0)
	must.NoError(t, err)
	must.Eq(t, "first", record.RequestID)
}

// TestStateStore_UpsertJobWithAdmission_Caps checks that a record from another
// server is trimmed to this server's limits rather than stored as it arrived.
func TestStateStore_UpsertJobWithAdmission_Caps(t *testing.T) {
	ci.Parallel(t)

	state := testStateStore(t)
	job := mock.Job()

	record := testAdmissionRecord("r1")
	record.Controllers[0].Changes = nil
	for i := 0; i < structs.MaxAdmissionPaths+5; i++ {
		record.Controllers[0].Changes = append(record.Controllers[0].Changes,
			structs.AdmissionChange{
				Path: fmt.Sprintf("/Meta/k%d", i),
				Kind: structs.AdmissionChangeAdded,
			})
	}

	must.NoError(t, state.UpsertJobWithAdmission(
		structs.MsgTypeTestSetup, 1000, nil, record, job))

	stored, err := state.JobAdmission(nil, job.Namespace, job.ID, 0)
	must.NoError(t, err)
	must.SliceLen(t, structs.MaxAdmissionPaths, stored.Controllers[0].Changes)
	must.Eq(t, 5, stored.Controllers[0].ChangesDropped)
}

// TestStateStore_UpsertJobWithAdmission_Invalid checks that a record the state
// store cannot address stops the apply rather than sitting in the table with
// no job to evict it.
func TestStateStore_UpsertJobWithAdmission_Invalid(t *testing.T) {
	ci.Parallel(t)

	state := testStateStore(t)
	job := mock.Job()

	record := testAdmissionRecord("r1")
	record.Controllers[0].Result = "maybe"

	err := state.UpsertJobWithAdmission(structs.MsgTypeTestSetup, 1000, nil, record, job)
	must.ErrorContains(t, err, `unknown result "maybe"`)

	// Nothing was written, job included.
	stored, err := state.JobByID(nil, job.Namespace, job.ID)
	must.NoError(t, err)
	must.Nil(t, stored)
}

// TestStateStore_JobAdmission_EvictedWithTheVersion checks that a record goes
// when the job version it describes is evicted: it describes that version and
// nothing would ever ask for it again.
func TestStateStore_JobAdmission_EvictedWithTheVersion(t *testing.T) {
	ci.Parallel(t)

	state := testStateStore(t)
	tracked := state.Config().JobTrackedVersions

	job := mock.Job()
	index := uint64(1000)
	for i := 0; i <= tracked; i++ {
		next := job.Copy()
		next.Meta = map[string]string{"round": fmt.Sprintf("%d", i)}
		index++
		must.NoError(t, state.UpsertJobWithAdmission(
			structs.MsgTypeTestSetup, index, nil,
			testAdmissionRecord(fmt.Sprintf("r%d", i)), next))
	}

	// Version 0 has been pushed out of the version table, and its record with
	// it.
	versions, err := state.JobVersionsByID(nil, job.Namespace, job.ID)
	must.NoError(t, err)
	must.SliceLen(t, tracked, versions)

	record, err := state.JobAdmission(nil, job.Namespace, job.ID, 0)
	must.NoError(t, err)
	must.Nil(t, record)

	// The versions that are still tracked still have theirs.
	for _, version := range versions {
		record, err := state.JobAdmission(nil, job.Namespace, job.ID, version.Version)
		must.NoError(t, err)
		must.NotNil(t, record)
	}
}

// TestStateStore_JobAdmission_DeletedWithTheJob checks that purging a job takes
// every record with it, whatever the version.
func TestStateStore_JobAdmission_DeletedWithTheJob(t *testing.T) {
	ci.Parallel(t)

	state := testStateStore(t)
	job := mock.Job()

	must.NoError(t, state.UpsertJobWithAdmission(
		structs.MsgTypeTestSetup, 1000, nil, testAdmissionRecord("r0"), job))
	next := job.Copy()
	next.Meta = map[string]string{"owner": "platform"}
	must.NoError(t, state.UpsertJobWithAdmission(
		structs.MsgTypeTestSetup, 1001, nil, testAdmissionRecord("r1"), next))

	// Another job's records are left alone.
	other := mock.Job()
	other.ID = job.ID + "-other"
	must.NoError(t, state.UpsertJobWithAdmission(
		structs.MsgTypeTestSetup, 1002, nil, testAdmissionRecord("other"), other))

	must.NoError(t, state.DeleteJob(1003, job.Namespace, job.ID))

	for version := uint64(0); version < 2; version++ {
		record, err := state.JobAdmission(nil, job.Namespace, job.ID, version)
		must.NoError(t, err)
		must.Nil(t, record)
	}

	record, err := state.JobAdmission(nil, other.Namespace, other.ID, 0)
	must.NoError(t, err)
	must.NotNil(t, record)
}

// TestStateStore_JobAdmissions checks the iterator a snapshot reads.
func TestStateStore_JobAdmissions(t *testing.T) {
	ci.Parallel(t)

	state := testStateStore(t)
	job := mock.Job()
	other := mock.Job()
	other.ID = job.ID + "-other"

	must.NoError(t, state.UpsertJobWithAdmission(
		structs.MsgTypeTestSetup, 1000, nil, testAdmissionRecord("r0"), job))
	must.NoError(t, state.UpsertJobWithAdmission(
		structs.MsgTypeTestSetup, 1001, nil, testAdmissionRecord("r1"), other))

	iter, err := state.JobAdmissions(memdb.NewWatchSet())
	must.NoError(t, err)

	seen := map[string]bool{}
	for raw := iter.Next(); raw != nil; raw = iter.Next() {
		seen[raw.(*structs.JobAdmissionRecord).RequestID] = true
	}
	must.Eq(t, map[string]bool{"r0": true, "r1": true}, seen)
}

// TestStateRestore_JobAdmission checks that a record from a snapshot is capped
// and checked before it is inserted: a snapshot comes from another server and
// is not a trusted input.
func TestStateRestore_JobAdmission(t *testing.T) {
	ci.Parallel(t)

	t.Run("a good record", func(t *testing.T) {
		ci.Parallel(t)

		state := testStateStore(t)
		record := testAdmissionRecord("r1")
		record.Namespace = "default"
		record.JobID = "web"
		record.Version = 2

		restore, err := state.Restore()
		must.NoError(t, err)
		must.NoError(t, restore.JobAdmissionRestore(record))
		must.NoError(t, restore.Commit())

		stored, err := state.JobAdmission(nil, "default", "web", 2)
		must.NoError(t, err)
		must.Eq(t, "r1", stored.RequestID)
	})

	t.Run("a record that is too large", func(t *testing.T) {
		ci.Parallel(t)

		state := testStateStore(t)
		record := testAdmissionRecord("r1")
		record.Namespace = "default"
		record.JobID = "web"
		record.Controllers[0].Changes = nil
		for i := 0; i < structs.MaxAdmissionPaths+9; i++ {
			record.Controllers[0].Changes = append(record.Controllers[0].Changes,
				structs.AdmissionChange{
					Path: fmt.Sprintf("/Meta/k%d", i),
					Kind: structs.AdmissionChangeAdded,
				})
		}

		restore, err := state.Restore()
		must.NoError(t, err)
		must.NoError(t, restore.JobAdmissionRestore(record))
		must.NoError(t, restore.Commit())

		stored, err := state.JobAdmission(nil, "default", "web", 0)
		must.NoError(t, err)
		must.SliceLen(t, structs.MaxAdmissionPaths, stored.Controllers[0].Changes)
		must.Eq(t, 9, stored.Controllers[0].ChangesDropped)
	})

	t.Run("a malformed record", func(t *testing.T) {
		ci.Parallel(t)

		state := testStateStore(t)
		record := testAdmissionRecord("r1")
		record.Namespace = ""

		restore, err := state.Restore()
		must.NoError(t, err)
		must.ErrorContains(t, restore.JobAdmissionRestore(record), "requires a namespace")
		must.ErrorContains(t, restore.JobAdmissionRestore(nil), "missing record")
	})

	t.Run("the same version twice", func(t *testing.T) {
		ci.Parallel(t)

		state := testStateStore(t)
		record := testAdmissionRecord("r1")
		record.Namespace = "default"
		record.JobID = "web"

		restore, err := state.Restore()
		must.NoError(t, err)
		must.NoError(t, restore.JobAdmissionRestore(record))

		// A second record for the same version is refused rather than
		// replacing the first without saying so.
		duplicate := testAdmissionRecord("r2")
		duplicate.Namespace = "default"
		duplicate.JobID = "web"
		must.ErrorContains(t, restore.JobAdmissionRestore(duplicate), "already restored")
	})
}
