// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package api

import "time"

// What an admission controller had to say about a job.
const (
	AdmissionResultPassed   = "passed"
	AdmissionResultMutated  = "mutated"
	AdmissionResultRejected = "rejected"
	AdmissionResultFailed   = "failed"
	AdmissionResultSkipped  = "skipped"
)

// How a field the controllers touched changed.
const (
	AdmissionChangeAdded   = "added"
	AdmissionChangeChanged = "changed"
	AdmissionChangeRemoved = "removed"
)

// Who asked for an admitted change.
const (
	AdmissionCallerACLToken    = "acl-token"
	AdmissionCallerWorkload    = "workload"
	AdmissionCallerAnonymous   = "anonymous"
	AdmissionCallerACLDisabled = "acl-disabled"
)

// AdmissionCaller is who asked for an admitted change. It says what kind of
// caller it was, and for a workload what it is. It never carries a secret, and
// it does not say which ACL token submitted the job: whoever may read a job is
// not necessarily allowed to know that, so it is in the server log instead.
type AdmissionCaller struct {
	Kind string `hcl:"kind,optional"`

	// Namespace is the workload's own, which a workload holding permission in
	// another namespace does not share with the record it appears in.
	Namespace string `hcl:"namespace,optional"`
	JobID     string `hcl:"job_id,optional"`
	AllocID   string `hcl:"alloc_id,optional"`
	TaskName  string `hcl:"task_name,optional"`
}

// AdmissionChange is one job field a controller changed, as an RFC 6901
// pointer. It never carries the value.
type AdmissionChange struct {
	Path string `hcl:"path,optional"`
	Kind string `hcl:"kind,optional"`
}

// AdmissionControllerRecord is what one controller did during one admission.
type AdmissionControllerRecord struct {
	Name              string            `hcl:"name,optional"`
	Result            string            `hcl:"result,optional"`
	FailurePolicy     string            `hcl:"failure_policy,optional"`
	Duration          time.Duration     `hcl:"duration,optional"`
	Changes           []AdmissionChange `hcl:"changes,block"`
	Violations        []string          `hcl:"violations,optional"`
	ChangesDropped    int               `hcl:"changes_dropped,optional"`
	ViolationsDropped int               `hcl:"violations_dropped,optional"`
}

// JobAdmissionRecord is the audit trail of one admission.
type JobAdmissionRecord struct {
	RequestID          string                       `hcl:"request_id,optional"`
	Namespace          string                       `hcl:"namespace,optional"`
	JobID              string                       `hcl:"job_id,optional"`
	Version            uint64                       `hcl:"version,optional"`
	Operation          string                       `hcl:"operation,optional"`
	Caller             *AdmissionCaller             `hcl:"caller,block"`
	Fingerprint        string                       `hcl:"fingerprint,optional"`
	Controllers        []*AdmissionControllerRecord `hcl:"controllers,block"`
	Duration           time.Duration                `hcl:"duration,optional"`
	ControllersDropped int                          `hcl:"controllers_dropped,optional"`
	JobModifyIndex     uint64                       `hcl:"job_modify_index,optional"`
	CreateIndex        uint64                       `hcl:"create_index,optional"`
	ModifyIndex        uint64                       `hcl:"modify_index,optional"`
}

// JobAdmissionFieldChange is one job field the controllers changed, naming the
// controller that last wrote it.
type JobAdmissionFieldChange struct {
	Path       string `hcl:"path,optional"`
	Kind       string `hcl:"kind,optional"`
	Controller string `hcl:"controller,optional"`
}

// JobAdmission is what the external admission controllers did to one job
// version: the record of each controller, and one entry per field that changed
// naming the controller answerable for it.
type JobAdmission struct {
	Record  *JobAdmissionRecord        `hcl:"record,block"`
	Changes []*JobAdmissionFieldChange `hcl:"changes,block"`
}

// Changed reports whether the controllers changed anything about the job.
func (a *JobAdmission) Changed() bool {
	return a != nil && len(a.Changes) > 0
}

// Controller returns what one named controller did, or nil.
func (a *JobAdmission) Controller(name string) *AdmissionControllerRecord {
	if a == nil || a.Record == nil {
		return nil
	}
	for _, c := range a.Record.Controllers {
		if c != nil && c.Name == name {
			return c
		}
	}
	return nil
}
