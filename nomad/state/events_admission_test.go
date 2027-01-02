// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package state

import (
	"testing"
	"time"

	memdb "github.com/hashicorp/go-memdb"

	"github.com/shoenig/test/must"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
)

// TestEventsFromChanges_JobAdmission checks that an admitted job produces a
// record event on its own topic, carrying what the controllers did and nothing
// of the job itself.
func TestEventsFromChanges_JobAdmission(t *testing.T) {
	ci.Parallel(t)

	s := TestStateStoreCfg(t, TestStateStorePublisher(t))
	defer s.StopEventBroker()

	job := mock.Job()
	record := &structs.JobAdmissionRecord{
		RequestID:   "4a2f0a2e-0f0e-4f2a-9a9f-7f1a6b2f3c4d",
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

	must.NoError(t, s.UpsertJobWithAdmission(
		structs.JobRegisterRequestType, 100, nil, record, job))

	events := WaitForEvents(t, s, 100, 1, time.Second)

	var admissions []structs.Event
	for _, event := range events {
		if event.Topic == structs.TopicJobAdmission {
			admissions = append(admissions, event)
		}
	}
	must.SliceLen(t, 1, admissions)

	event := admissions[0]
	must.Eq(t, job.ID, event.Key)
	must.Eq(t, job.Namespace, event.Namespace)
	must.Eq(t, []string{record.RequestID}, event.FilterKeys)
	must.Eq(t, uint64(100), event.Index)
	// The type is the one the Raft message carries, so a consumer can tell an
	// admission on a register from one on a revert.
	must.Eq(t, structs.TypeJobRegistered, event.Type)

	payload, ok := event.Payload.(*structs.JobAdmissionEvent)
	must.True(t, ok)
	must.Eq(t, "labeller", payload.Admission.Controllers[0].Name)
	must.Eq(t, "/Meta/owner", payload.Admission.Controllers[0].Changes[0].Path)
}

// TestEventsFromChanges_JobAdmission_NotOnDeletion checks that evicting or
// purging a record says nothing: the only thing its removal means is that the
// job version is gone, which the Job topic already reports.
func TestEventsFromChanges_JobAdmission_NotOnDeletion(t *testing.T) {
	ci.Parallel(t)

	record := &structs.JobAdmissionRecord{
		RequestID: "4a2f0a2e-0f0e-4f2a-9a9f-7f1a6b2f3c4d",
		Namespace: "default",
		JobID:     "web",
		Operation: "register",
	}

	_, ok := eventFromChange(memdb.Change{
		Table:  TableJobAdmission,
		Before: record,
	})
	must.False(t, ok)
}

// TestEventsFromChanges_JobAdmission_OnlyWhenThereIsOne checks that a register
// with no controllers behind it is exactly as it was: one Job event and nothing
// else.
func TestEventsFromChanges_JobAdmission_OnlyWhenThereIsOne(t *testing.T) {
	ci.Parallel(t)

	s := TestStateStoreCfg(t, TestStateStorePublisher(t))
	defer s.StopEventBroker()

	job := mock.Job()
	must.NoError(t, s.UpsertJob(structs.JobRegisterRequestType, 100, nil, job))

	events := WaitForEvents(t, s, 100, 1, time.Second)
	for _, event := range events {
		must.NotEq(t, structs.TopicJobAdmission, event.Topic)
	}
}
