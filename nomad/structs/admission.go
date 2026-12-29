// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"fmt"
	"slices"
	"strings"
	"time"
)

// What an admission controller had to say about a job. A controller that was
// asked and had nothing to change reports passed; one that was not asked at all
// because of its skip_namespaces reports skipped.
const (
	AdmissionResultPassed   = "passed"
	AdmissionResultMutated  = "mutated"
	AdmissionResultRejected = "rejected"
	AdmissionResultFailed   = "failed"
	AdmissionResultSkipped  = "skipped"
)

// Who asked for the change. These are the four cases the admission protocol
// distinguishes, and none of them carries a secret.
const (
	AdmissionCallerACLToken    = "acl-token"
	AdmissionCallerWorkload    = "workload"
	AdmissionCallerAnonymous   = "anonymous"
	AdmissionCallerACLDisabled = "acl-disabled"
)

// The record is written to Raft and read back by every server, so it is capped
// on every axis a controller controls. A controller that returns more than
// these limits has the excess dropped and counted, rather than the record being
// refused: the job itself was admitted, and losing the audit detail is better
// than losing the registration.
const (
	// MaxAdmissionPaths is how many changed fields one controller may report.
	MaxAdmissionPaths = 100

	// MaxAdmissionPathLength is how long one reported path may be.
	MaxAdmissionPathLength = 512

	// MaxAdmissionCodes is how many violation codes one controller may report.
	MaxAdmissionCodes = 50

	// MaxAdmissionCodeLength is how long one violation code may be.
	MaxAdmissionCodeLength = 128

	// MaxAdmissionRecordSize bounds the whole record, counted over the fields
	// a controller can grow. It is the last line of defence: the per-field
	// caps alone would still allow a hundred controllers to add up.
	MaxAdmissionRecordSize = 64 * 1024

	// MaxAdmissionControllers is how many controllers one record may describe.
	// It is well above any sane configuration and exists so that a record
	// restored from a snapshot cannot be unbounded.
	MaxAdmissionControllers = 64
)

// AdmissionCaller is who asked for the admitted change. It names the kind of
// caller, and for a workload identity what the workload is rather than its
// signed identity. Which ACL token asked is deliberately absent, for the
// reason given below. It never carries an accessor ID, a secret ID, a JWT or a
// Vault or Consul token.
type AdmissionCaller struct {
	// Kind is one of the AdmissionCaller constants.
	Kind string

	// Which ACL token asked is deliberately not here. A record is readable
	// with read-job on its namespace, and through the event stream, and
	// whoever may read a job is not necessarily allowed to know which token
	// submitted it. The accessor ID and the token name go to the server log
	// instead, where the request ID ties them back to this record.

	// Namespace, JobID, AllocID and TaskName describe a workload identity. The
	// namespace is the workload's own, which is not necessarily the one the
	// record is in: a workload may hold permission to submit, scale or dispatch
	// in another namespace, and an auditor reading the record has to be able to
	// see which workload that was.
	Namespace string
	JobID     string
	AllocID   string
	TaskName  string
}

func (c *AdmissionCaller) Copy() *AdmissionCaller {
	if c == nil {
		return nil
	}
	nc := *c
	return &nc
}

// How a field a controller touched changed. The kind is worked out from the
// job before and after the patch rather than from the patch operation, so that
// an "add" over a field that was already there reads as a change.
const (
	AdmissionChangeAdded   = "added"
	AdmissionChangeChanged = "changed"
	AdmissionChangeRemoved = "removed"
)

// AdmissionChange is one job field a controller changed. It names the field and
// says how it changed; it never carries the value, old or new.
type AdmissionChange struct {
	// Path addresses the field as an RFC 6901 pointer, in the record's stable
	// grammar: groups, tasks and services by name, an entry with no name by
	// position and a fingerprint of its content.
	Path string

	// Kind is one of the AdmissionChange constants.
	Kind string
}

// AdmissionControllerRecord is what one controller did during one admission.
type AdmissionControllerRecord struct {
	// Name is the controller as the operator named it in the configuration.
	Name string

	// Result is one of the AdmissionResult constants.
	Result string

	// FailurePolicy is the policy that was in force, so a reader can tell a
	// controller that was ignored on purpose from one that simply passed.
	FailurePolicy string

	// Duration is how long the controller took over all the calls it was made
	// for in this admission.
	Duration time.Duration

	// Changes are the job fields the controller changed.
	Changes []AdmissionChange

	// Violations are the stable codes the controller rejected the job with.
	// The human messages that went with them are told to the caller and are
	// not kept here.
	Violations []string

	// ChangesDropped and ViolationsDropped count what the caps cut, so a reader
	// knows the lists are partial.
	ChangesDropped    int
	ViolationsDropped int
}

func (r *AdmissionControllerRecord) Copy() *AdmissionControllerRecord {
	if r == nil {
		return nil
	}
	nr := *r
	nr.Changes = slices.Clone(r.Changes)
	nr.Violations = slices.Clone(r.Violations)
	return &nr
}

// JobAdmissionRecord is the audit trail of one admission: which controllers ran
// over which version of which job, what they changed, and how long they took.
// It is stored beside the job version rather than on the job, so that the job a
// controller produced still compares equal to the one an operator resubmits.
type JobAdmissionRecord struct {
	// RequestID ties the record to the log lines and to the requests the
	// controllers themselves saw.
	RequestID string

	Namespace string
	JobID     string

	// Version is the job version the record describes.
	Version uint64

	// Operation is what was being admitted: register, revert, scale, dispatch,
	// plan or validate.
	Operation string

	// Caller is who asked.
	Caller *AdmissionCaller

	// Fingerprint is the admission configuration the controllers ran under, so
	// that a record can be told apart from one produced by a later
	// configuration.
	Fingerprint string

	// Controllers is what each controller did, in the order they were asked.
	Controllers []*AdmissionControllerRecord

	// Duration is how long the whole admission took.
	Duration time.Duration

	// ControllersDropped counts controllers the caps cut from the record.
	ControllersDropped int

	// JobModifyIndex is the index the record was written at. Pruning keeps the
	// most recent records by this index, as job submissions are kept.
	JobModifyIndex uint64

	CreateIndex uint64
	ModifyIndex uint64
}

func (r *JobAdmissionRecord) Copy() *JobAdmissionRecord {
	if r == nil {
		return nil
	}
	nr := *r
	nr.Caller = r.Caller.Copy()
	if r.Controllers != nil {
		nr.Controllers = make([]*AdmissionControllerRecord, len(r.Controllers))
		for i, c := range r.Controllers {
			nr.Controllers[i] = c.Copy()
		}
	}
	return &nr
}

// Changed reports whether any controller changed the job.
func (r *JobAdmissionRecord) Changed() bool {
	if r == nil {
		return false
	}
	for _, c := range r.Controllers {
		if len(c.Changes) > 0 || c.ChangesDropped > 0 {
			return true
		}
	}
	return false
}

// Rejected reports whether any controller refused the job.
func (r *JobAdmissionRecord) Rejected() bool {
	if r == nil {
		return false
	}
	for _, c := range r.Controllers {
		if c.Result == AdmissionResultRejected {
			return true
		}
	}
	return false
}

// Codes are every violation code in the record, in order, for a log line.
func (r *JobAdmissionRecord) Codes() []string {
	if r == nil {
		return nil
	}
	var codes []string
	for _, c := range r.Controllers {
		codes = append(codes, c.Violations...)
	}
	return codes
}

// ControllerNames are the controllers the record describes, for a log line.
func (r *JobAdmissionRecord) ControllerNames() []string {
	if r == nil {
		return nil
	}
	names := make([]string, 0, len(r.Controllers))
	for _, c := range r.Controllers {
		names = append(names, c.Name)
	}
	return names
}

// Cap trims the record to the limits above, counting what it drops. It is
// called on the server that built the record, before the record is written, and
// again on restore, so that a record from another server cannot be larger than
// this server would have produced.
func (r *JobAdmissionRecord) Cap() {
	if r == nil {
		return
	}

	if len(r.Controllers) > MaxAdmissionControllers {
		r.ControllersDropped += len(r.Controllers) - MaxAdmissionControllers
		r.Controllers = r.Controllers[:MaxAdmissionControllers]
	}

	for _, c := range r.Controllers {
		if c == nil {
			continue
		}
		c.Changes, c.ChangesDropped = capChanges(c.Changes, c.ChangesDropped)
		c.Violations, c.ViolationsDropped = capStrings(
			c.Violations, c.ViolationsDropped, MaxAdmissionCodes, MaxAdmissionCodeLength)
	}

	// The per-field caps still allow many controllers to add up, so drop whole
	// controllers' detail from the end until the record fits. The controller
	// itself stays in the record with its result: that a controller ran is
	// worth more than what it changed.
	for r.size() > MaxAdmissionRecordSize {
		trimmed := false
		for i := len(r.Controllers) - 1; i >= 0; i-- {
			c := r.Controllers[i]
			if c == nil || (len(c.Changes) == 0 && len(c.Violations) == 0) {
				continue
			}
			c.ChangesDropped += len(c.Changes)
			c.ViolationsDropped += len(c.Violations)
			c.Changes = nil
			c.Violations = nil
			trimmed = true
			break
		}
		if !trimmed {
			// Nothing left to drop. The fixed fields alone are over the limit,
			// which only an abusive controller name or fingerprint can manage;
			// those are bounded by the configuration, so stop rather than loop.
			return
		}
	}
}

// size is the record's weight against MaxAdmissionRecordSize: the bytes a
// controller can grow, not the encoded form, so the bound does not change with
// the encoding.
func (r *JobAdmissionRecord) size() int {
	size := len(r.RequestID) + len(r.Namespace) + len(r.JobID) +
		len(r.Operation) + len(r.Fingerprint)
	if r.Caller != nil {
		size += len(r.Caller.Kind) + len(r.Caller.Namespace) +
			len(r.Caller.JobID) + len(r.Caller.AllocID) + len(r.Caller.TaskName)
	}
	for _, c := range r.Controllers {
		if c == nil {
			continue
		}
		size += len(c.Name) + len(c.Result) + len(c.FailurePolicy)
		for _, change := range c.Changes {
			size += len(change.Path) + len(change.Kind)
		}
		for _, v := range c.Violations {
			size += len(v)
		}
	}
	return size
}

// Validate checks a record the way the state store needs it: addressable, inside
// the caps, and with every path a pointer rather than a value. It is checked on
// the way into Raft and again on restore, because a record is written by a
// server this one does not control.
func (r *JobAdmissionRecord) Validate() error {
	if r == nil {
		return fmt.Errorf("missing admission record")
	}
	if r.Namespace == "" {
		return fmt.Errorf("admission record requires a namespace")
	}
	if r.JobID == "" {
		return fmt.Errorf("admission record requires a job ID")
	}
	if r.RequestID == "" {
		return fmt.Errorf("admission record requires a request ID")
	}
	if r.Operation == "" {
		return fmt.Errorf("admission record requires an operation")
	}
	if len(r.Controllers) > MaxAdmissionControllers {
		return fmt.Errorf("admission record describes %d controllers, more than %d",
			len(r.Controllers), MaxAdmissionControllers)
	}
	if r.Caller != nil {
		switch r.Caller.Kind {
		case AdmissionCallerACLToken, AdmissionCallerWorkload,
			AdmissionCallerAnonymous, AdmissionCallerACLDisabled:
		default:
			return fmt.Errorf("admission record has an unknown caller kind %q", r.Caller.Kind)
		}
	}

	seen := make(map[string]struct{}, len(r.Controllers))
	for _, c := range r.Controllers {
		if c == nil {
			return fmt.Errorf("admission record has an empty controller entry")
		}
		if c.Name == "" {
			return fmt.Errorf("admission record has a controller with no name")
		}
		if _, ok := seen[c.Name]; ok {
			return fmt.Errorf("admission record names controller %q twice", c.Name)
		}
		seen[c.Name] = struct{}{}

		switch c.Result {
		case AdmissionResultPassed, AdmissionResultMutated, AdmissionResultRejected,
			AdmissionResultFailed, AdmissionResultSkipped:
		default:
			return fmt.Errorf("controller %q has an unknown result %q", c.Name, c.Result)
		}
		if c.Duration < 0 || r.Duration < 0 {
			return fmt.Errorf("controller %q has a negative duration", c.Name)
		}
		if c.ChangesDropped < 0 || c.ViolationsDropped < 0 {
			return fmt.Errorf("controller %q has a negative dropped count", c.Name)
		}
		if len(c.Changes) > MaxAdmissionPaths {
			return fmt.Errorf("controller %q reported %d changes, more than %d",
				c.Name, len(c.Changes), MaxAdmissionPaths)
		}
		if len(c.Violations) > MaxAdmissionCodes {
			return fmt.Errorf("controller %q reported %d violations, more than %d",
				c.Name, len(c.Violations), MaxAdmissionCodes)
		}
		for _, change := range c.Changes {
			if err := ValidateAdmissionPath(change.Path); err != nil {
				return fmt.Errorf("controller %q: %w", c.Name, err)
			}
			switch change.Kind {
			case AdmissionChangeAdded, AdmissionChangeChanged, AdmissionChangeRemoved:
			default:
				return fmt.Errorf("controller %q reported an unknown change kind %q",
					c.Name, change.Kind)
			}
		}
		for _, code := range c.Violations {
			if len(code) > MaxAdmissionCodeLength {
				return fmt.Errorf("controller %q reported a violation code longer than %d bytes",
					c.Name, MaxAdmissionCodeLength)
			}
		}
	}
	if r.ControllersDropped < 0 {
		return fmt.Errorf("admission record has a negative dropped count")
	}
	if size := r.size(); size > MaxAdmissionRecordSize {
		return fmt.Errorf("admission record is %d bytes, more than %d",
			size, MaxAdmissionRecordSize)
	}
	return nil
}

// ValidateAdmissionPath checks one reported path against the grammar the record
// promises: an RFC 6901 JSON pointer, either the whole document or a sequence of
// "/" prefixed tokens, with "~" only ever in the "~0" and "~1" escapes. A reader
// has to be able to compare paths across records, which only holds if every
// server writes them the same way.
func ValidateAdmissionPath(path string) error {
	if len(path) > MaxAdmissionPathLength {
		return fmt.Errorf("path is longer than %d bytes", MaxAdmissionPathLength)
	}
	if path == "" {
		// The whole document. A controller that replaced the job reports this
		// rather than every field in it.
		return nil
	}
	if !strings.HasPrefix(path, "/") {
		return fmt.Errorf("path %q is not a JSON pointer", path)
	}
	for _, token := range strings.Split(path[1:], "/") {
		for i := 0; i < len(token); i++ {
			if token[i] != '~' {
				continue
			}
			if i+1 >= len(token) || (token[i+1] != '0' && token[i+1] != '1') {
				return fmt.Errorf("path %q has an unescaped %q", path, "~")
			}
			i++
		}
	}
	return nil
}

// EscapeAdmissionPathToken escapes one path segment for a JSON pointer, so that
// a group, task or service whose name contains "/" or "~" still addresses the
// field it names.
func EscapeAdmissionPathToken(token string) string {
	token = strings.ReplaceAll(token, "~", "~0")
	return strings.ReplaceAll(token, "/", "~1")
}

// capChanges keeps at most MaxAdmissionPaths changes that the record's grammar
// accepts, counting the rest as dropped. A change that does not fit the grammar
// is dropped rather than kept: the record is audit detail, and losing a line of
// it must never cost an operator the registration the record describes.
func capChanges(changes []AdmissionChange, dropped int) ([]AdmissionChange, int) {
	kept := make([]AdmissionChange, 0, min(len(changes), MaxAdmissionPaths))
	for _, change := range changes {
		if len(kept) >= MaxAdmissionPaths || ValidateAdmissionPath(change.Path) != nil {
			dropped++
			continue
		}
		switch change.Kind {
		case AdmissionChangeAdded, AdmissionChangeChanged, AdmissionChangeRemoved:
		default:
			dropped++
			continue
		}
		kept = append(kept, change)
	}
	if len(kept) == 0 {
		return nil, dropped
	}
	return kept, dropped
}

// capStrings trims a list to at most count entries of at most length bytes,
// adding what it dropped to dropped. An entry that is too long is dropped rather
// than shortened: a truncated JSON pointer would read as a valid pointer to
// another field. The list is rebuilt rather than trimmed in place, so a caller
// that still holds the original is not changed under it.
func capStrings(values []string, dropped, count, length int) ([]string, int) {
	kept := make([]string, 0, min(len(values), count))
	for _, value := range values {
		if len(value) > length {
			dropped++
			continue
		}
		if len(kept) >= count {
			dropped++
			continue
		}
		kept = append(kept, value)
	}
	if len(kept) == 0 {
		return nil, dropped
	}
	return kept, dropped
}

// JobAdmissionFieldChange is one job field the controllers changed, as a reader
// wants it: what changed, how, and which controller is answerable for it. It
// never carries the value, old or new.
type JobAdmissionFieldChange struct {
	// Path addresses the field, in the record's stable grammar.
	Path string

	// Kind is the net effect over the whole admission: a field one controller
	// added and another then edited was added, because it was not in the job
	// the operator submitted.
	Kind string

	// Controller is the last controller that wrote the field. A field two
	// controllers changed in turn belongs to the second: that is the value the
	// cluster is running.
	Controller string
}

// JobAdmissionResult is an admission record together with the per-field view of
// it. The record says what each controller did; the field list says, for each
// field of the job, who is answerable for it. Both are needed: a controller
// that refused leaves no fields behind, and a field two controllers wrote
// appears once.
type JobAdmissionResult struct {
	Record  *JobAdmissionRecord
	Changes []*JobAdmissionFieldChange
}

// NewJobAdmissionResult turns a record into the answer an API reader gets, or
// nil for no record.
func NewJobAdmissionResult(record *JobAdmissionRecord) *JobAdmissionResult {
	if record == nil {
		return nil
	}
	return &JobAdmissionResult{
		Record:  record,
		Changes: record.FieldChanges(),
	}
}

// FieldChanges is one entry per field the controllers changed, in path order.
//
// A field that was added and then removed again during the one admission is
// left out: the job that was submitted and the job that was stored agree about
// it, and reporting it as changed would send an operator looking for a
// difference that is not there.
func (r *JobAdmissionRecord) FieldChanges() []*JobAdmissionFieldChange {
	if r == nil {
		return nil
	}

	type state struct {
		first      string
		last       string
		controller string
	}

	fields := make(map[string]*state)
	for _, c := range r.Controllers {
		if c == nil {
			continue
		}
		for _, change := range c.Changes {
			existing, ok := fields[change.Path]
			if !ok {
				fields[change.Path] = &state{
					first:      change.Kind,
					last:       change.Kind,
					controller: c.Name,
				}
				continue
			}
			existing.last = change.Kind
			existing.controller = c.Name
		}
	}

	changes := make([]*JobAdmissionFieldChange, 0, len(fields))
	for path, s := range fields {
		existedBefore := s.first != AdmissionChangeAdded
		existsAfter := s.last != AdmissionChangeRemoved

		var kind string
		switch {
		case !existedBefore && existsAfter:
			kind = AdmissionChangeAdded
		case existedBefore && !existsAfter:
			kind = AdmissionChangeRemoved
		case existedBefore && existsAfter:
			kind = AdmissionChangeChanged
		default:
			// Added and removed again: the submitted job and the stored one
			// agree, so there is nothing to report.
			continue
		}

		changes = append(changes, &JobAdmissionFieldChange{
			Path:       path,
			Kind:       kind,
			Controller: s.controller,
		})
	}

	slices.SortFunc(changes, func(a, b *JobAdmissionFieldChange) int {
		return strings.Compare(a.Path, b.Path)
	})
	return changes
}
