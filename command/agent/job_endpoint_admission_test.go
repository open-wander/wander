// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/shoenig/test/must"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
)

// TestHTTP_JobAdmission checks the admission endpoint: a version with a record
// answers with it, one without answers 404, and a version parameter is optional
// because version zero is a real version.
func TestHTTP_JobAdmission(t *testing.T) {
	ci.Parallel(t)

	httpTest(t, nil, func(s *TestAgent) {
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
		must.NoError(t, s.Agent.server.State().UpsertJobWithAdmission(
			structs.MsgTypeTestSetup, 1000, nil, record, job))

		respW := httptest.NewRecorder()

		// No version parameter: the job as it runs now.
		req, err := http.NewRequest(http.MethodGet, "/v1/job/"+job.ID+"/admission", nil)
		must.NoError(t, err)
		out, err := s.Server.jobAdmissionCRUD(respW, req, job.ID)
		must.NoError(t, err)
		must.Eq(t, "labeller", out.Record.Controllers[0].Name)
		must.Eq(t, []*structs.JobAdmissionFieldChange{{
			Path:       "/Meta/owner",
			Kind:       structs.AdmissionChangeAdded,
			Controller: "labeller",
		}}, out.Changes)

		// The same, asked for by version.
		req, err = http.NewRequest(http.MethodGet, "/v1/job/"+job.ID+"/admission?version=0", nil)
		must.NoError(t, err)
		byVersion, err := s.Server.jobAdmissionCRUD(respW, req, job.ID)
		must.NoError(t, err)
		must.Eq(t, out, byVersion)

		// A version with no record is not an error the caller made.
		req, err = http.NewRequest(http.MethodGet, "/v1/job/"+job.ID+"/admission?version=7", nil)
		must.NoError(t, err)
		_, err = s.Server.jobAdmissionCRUD(respW, req, job.ID)
		must.ErrorContains(t, err, "job admission record not found")

		// An unparseable version is.
		req, err = http.NewRequest(http.MethodGet, "/v1/job/"+job.ID+"/admission?version=soon", nil)
		must.NoError(t, err)
		_, err = s.Server.jobAdmissionCRUD(respW, req, job.ID)
		must.ErrorContains(t, err, "Unable to parse job admission version parameter")

		// Reading a record is a read.
		req, err = http.NewRequest(http.MethodPost, "/v1/job/"+job.ID+"/admission", nil)
		must.NoError(t, err)
		_, err = s.Server.jobAdmissionCRUD(respW, req, job.ID)
		must.ErrorContains(t, err, "Invalid method")
	})
}

// TestHTTP_JobAdmission_Routed checks that the suffix reaches the handler
// rather than being read as a job named "<id>/admission".
func TestHTTP_JobAdmission_Routed(t *testing.T) {
	ci.Parallel(t)

	httpTest(t, nil, func(s *TestAgent) {
		job := mock.Job()
		must.NoError(t, s.Agent.server.State().UpsertJob(
			structs.MsgTypeTestSetup, 1000, nil, job))

		respW := httptest.NewRecorder()
		req, err := http.NewRequest(http.MethodGet, "/v1/job/"+job.ID+"/admission", nil)
		must.NoError(t, err)

		// The job exists and has no record, which is a 404 from the admission
		// handler rather than the job itself.
		_, err = s.Server.JobSpecificRequest(respW, req)
		must.ErrorContains(t, err, "job admission record not found")
	})
}
