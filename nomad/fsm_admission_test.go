// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package nomad

import (
	"testing"

	"github.com/shoenig/test/must"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
)

func fsmAdmissionRecord(requestID string) *structs.JobAdmissionRecord {
	return &structs.JobAdmissionRecord{
		RequestID:   requestID,
		Operation:   "register",
		Fingerprint: "a1b2c3d4e5f60718",
		Caller: &structs.AdmissionCaller{Kind: structs.AdmissionCallerACLToken},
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

// TestFSM_SnapshotRestore_JobAdmissions checks that the audit records survive a
// snapshot and restore. Without this a restored cluster would run jobs whose
// records had vanished, and an operator could not tell whether a controller had
// ever touched them.
func TestFSM_SnapshotRestore_JobAdmissions(t *testing.T) {
	ci.Parallel(t)

	fsm := testFSM(t)
	state := fsm.State()

	job1 := mock.Job()
	must.NoError(t, state.UpsertJobWithAdmission(
		structs.MsgTypeTestSetup, 1000, nil, fsmAdmissionRecord("r1"), job1))

	job2 := mock.Job()
	must.NoError(t, state.UpsertJobWithAdmission(
		structs.MsgTypeTestSetup, 1001, nil, fsmAdmissionRecord("r2"), job2))

	// A job with no record stays a job with no record.
	job3 := mock.Job()
	must.NoError(t, state.UpsertJob(structs.MsgTypeTestSetup, 1002, nil, job3))

	fsm2 := testSnapshotRestore(t, fsm)
	restored := fsm2.State()

	one, err := restored.JobAdmission(nil, job1.Namespace, job1.ID, 0)
	must.NoError(t, err)
	must.Eq(t, "r1", one.RequestID)
	must.Eq(t, "/Meta/owner", one.Controllers[0].Changes[0].Path)
	must.Eq(t, structs.AdmissionChangeAdded, one.Controllers[0].Changes[0].Kind)

	two, err := restored.JobAdmission(nil, job2.Namespace, job2.ID, 0)
	must.NoError(t, err)
	must.Eq(t, "r2", two.RequestID)

	none, err := restored.JobAdmission(nil, job3.Namespace, job3.ID, 0)
	must.NoError(t, err)
	must.Nil(t, none)
}

// TestFSM_ApplyUpsertJob_Admission checks that a register applied from the Raft
// log stores the record the admitting server attached, against the version the
// apply assigned.
func TestFSM_ApplyUpsertJob_Admission(t *testing.T) {
	ci.Parallel(t)

	fsm := testFSM(t)
	job := mock.Job()

	req := structs.JobRegisterRequest{
		Job:       job,
		Admission: fsmAdmissionRecord("r1"),
		WriteRequest: structs.WriteRequest{
			Namespace: job.Namespace,
		},
	}
	buf, err := structs.Encode(structs.JobRegisterRequestType, req)
	must.NoError(t, err)
	must.Nil(t, fsm.Apply(makeLog(buf)))

	record, err := fsm.State().JobAdmission(nil, job.Namespace, job.ID, 0)
	must.NoError(t, err)
	must.NotNil(t, record)
	must.Eq(t, "r1", record.RequestID)
	must.Eq(t, job.ID, record.JobID)
	must.Eq(t, uint64(0), record.Version)

	// The job itself is untouched by the record: admission must not show up in
	// a plan diff or make a resubmission look like a change.
	stored, err := fsm.State().JobByID(nil, job.Namespace, job.ID)
	must.NoError(t, err)
	must.False(t, stored.SpecChanged(job))
}
