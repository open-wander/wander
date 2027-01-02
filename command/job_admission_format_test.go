// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"testing"
	"time"

	"github.com/shoenig/test/must"

	"github.com/open-wander/wander/api"
	"github.com/open-wander/wander/ci"
)

func testJobAdmission() *api.JobAdmission {
	return &api.JobAdmission{
		Record: &api.JobAdmissionRecord{
			RequestID:   "4a2f0a2e-0f0e-4f2a-9a9f-7f1a6b2f3c4d",
			Namespace:   "default",
			JobID:       "web",
			Version:     3,
			Operation:   "register",
			Fingerprint: "a1b2c3d4e5f60718",
			Duration:    42 * time.Millisecond,
			Caller: &api.AdmissionCaller{Kind: api.AdmissionCallerACLToken},
			Controllers: []*api.AdmissionControllerRecord{
				{
					Name:          "labeller",
					Result:        api.AdmissionResultMutated,
					FailurePolicy: "fail",
					Changes: []api.AdmissionChange{
						{Path: "/Meta/owner", Kind: api.AdmissionChangeAdded},
					},
				},
				{
					Name:          "auditor",
					Result:        api.AdmissionResultPassed,
					FailurePolicy: "ignore",
				},
			},
		},
		Changes: []*api.JobAdmissionFieldChange{
			{Path: "/Meta/owner", Kind: api.AdmissionChangeAdded, Controller: "labeller"},
		},
	}
}

func TestFormatJobAdmission(t *testing.T) {
	ci.Parallel(t)

	out := formatJobAdmission(testJobAdmission())

	must.StrContains(t, out, "web")
	must.StrContains(t, out, "register")
	must.StrContains(t, out, "a1b2c3d4e5f60718")
	must.StrContains(t, out, "labeller")
	must.StrContains(t, out, "auditor")
	must.StrContains(t, out, "/Meta/owner")
	must.StrContains(t, out, "added")
	// The record says a token asked, and nothing about which one.
	must.StrContains(t, out, "ACL token")
	must.StrContains(t, out, "Field values are not recorded")

	must.StrContains(t, formatJobAdmission(nil), "No admission controller ran")
}

// TestFormatJobAdmission_SaysWhatTheCapsCut checks that an operator reading a
// trimmed record is told it is partial rather than being quietly misled.
func TestFormatJobAdmission_SaysWhatTheCapsCut(t *testing.T) {
	ci.Parallel(t)

	admission := testJobAdmission()
	admission.Record.Controllers[0].ChangesDropped = 12
	admission.Record.Controllers[0].ViolationsDropped = 3
	admission.Record.ControllersDropped = 2

	out := formatJobAdmission(admission)
	must.StrContains(t, out, "+12 not recorded")
	must.StrContains(t, out, "+3 not recorded")
	must.StrContains(t, out, "2 further controllers were left out")
}

func TestFormatJobAdmission_Violations(t *testing.T) {
	ci.Parallel(t)

	admission := testJobAdmission()
	admission.Changes = nil
	admission.Record.Controllers[0].Changes = nil
	admission.Record.Controllers[0].Result = api.AdmissionResultRejected
	admission.Record.Controllers[0].Violations = []string{"org.needs_an_owner"}

	out := formatJobAdmission(admission)
	must.StrContains(t, out, "org.needs_an_owner")
	must.StrContains(t, out, "changed nothing about this job version")
}

func TestFormatAdmissionCaller(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name   string
		caller *api.AdmissionCaller
		want   string
	}{
		{name: "none", caller: nil, want: "<none>"},
		{
			name:   "acls off",
			caller: &api.AdmissionCaller{Kind: api.AdmissionCallerACLDisabled},
			want:   "ACLs disabled",
		},
		{
			name:   "anonymous",
			caller: &api.AdmissionCaller{Kind: api.AdmissionCallerAnonymous},
			want:   "anonymous",
		},
		{
			// The record says that a token asked and not which one: whoever
			// may read a job is not necessarily allowed to know that.
			name:   "a token",
			caller: &api.AdmissionCaller{Kind: api.AdmissionCallerACLToken},
			want:   "ACL token",
		},
		{
			name: "a workload",
			caller: &api.AdmissionCaller{
				Kind: api.AdmissionCallerWorkload, JobID: "web",
				TaskName: "redis", AllocID: "alloc",
			},
			want: "workload web redis alloc",
		},
		{
			// A workload may hold permission in a namespace other than its
			// own, so its own namespace is named with its job.
			name: "a workload from another namespace",
			caller: &api.AdmissionCaller{
				Kind: api.AdmissionCallerWorkload, Namespace: "ci", JobID: "web",
				TaskName: "redis", AllocID: "alloc",
			},
			want: "workload ci/web redis alloc",
		},
		{
			name:   "something this version does not know",
			caller: &api.AdmissionCaller{Kind: "from-the-future"},
			want:   "from-the-future",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ci.Parallel(t)
			must.Eq(t, tc.want, formatAdmissionCaller(tc.caller))
		})
	}
}

// TestFormatPlanAdmission checks the summary printed beside a plan diff, and
// that a cluster with no controller configured gets nothing at all.
func TestFormatPlanAdmission(t *testing.T) {
	ci.Parallel(t)

	must.Eq(t, "", formatPlanAdmission(nil))
	must.Eq(t, "", formatPlanAdmission(&api.JobAdmission{}))

	out := formatPlanAdmission(testJobAdmission())
	must.StrContains(t, out, "labeller: mutated")
	must.StrContains(t, out, "auditor: passed")
	must.StrContains(t, out, "1 field of the diff above is the controllers' doing")
	must.StrContains(t, out, "/Meta/owner")

	nothing := testJobAdmission()
	nothing.Changes = nil
	nothing.Record.Controllers[0].Changes = nil
	must.StrContains(t, formatPlanAdmission(nothing), "would change nothing")
}

func TestEnglishPlural(t *testing.T) {
	ci.Parallel(t)

	must.Eq(t, "field", englishPlural(1, "field", "fields"))
	must.Eq(t, "fields", englishPlural(0, "field", "fields"))
	must.Eq(t, "fields", englishPlural(2, "field", "fields"))
}
