// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Admission Audit Record
//
// Project: Wander
//
// What the controllers did to a job, kept so that an operator reading a running
// job can tell which of its fields the cluster put there. The record names
// fields and violation codes; it never carries a field's value, because an
// operator who may read the record is not necessarily one who may read a
// template, an environment variable or a dispatch payload.
// -------------------------------------------------------------------------------

package admission

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	metrics "github.com/armon/go-metrics"

	"github.com/open-wander/wander/nomad/structs"
)

// appendToken is the RFC 6902 pointer token that means "after the last entry
// of this list".
const appendToken = "-"

// pathFingerprintLength is how much of an unnamed entry's content hash goes
// into its path. It is there to tell two entries at the same position apart
// across records, not to identify the content, so a short prefix is enough.
const pathFingerprintLength = 8

// controllerRecord is the entry for one controller in this admission, created
// the first time the controller is asked. A controller is asked twice when it
// holds both roles, and both calls go into the one entry.
func (r *RequestContext) controllerRecord(name, policy string) *structs.AdmissionControllerRecord {
	if r == nil {
		return nil
	}
	if r.started.IsZero() {
		r.started = time.Now()
	}
	for _, existing := range r.results {
		if existing.Name == name {
			return existing
		}
	}
	entry := &structs.AdmissionControllerRecord{
		Name:          name,
		Result:        structs.AdmissionResultPassed,
		FailurePolicy: policy,
	}
	r.results = append(r.results, entry)
	return entry
}

// Recorded reports whether any controller took part in this admission. An
// admission that asked nobody leaves no record at all, so that a cluster with
// no controller configured writes exactly what it wrote before.
func (r *RequestContext) Recorded() bool {
	return r != nil && len(r.results) > 0
}

// Record is the audit record of this admission, under the configuration
// fingerprint the controllers ran with, or nil if no controller was asked. The
// version is filled in where the record is stored, which is the only place that
// knows which version the job ended up as.
func (r *RequestContext) Record(fingerprint, jobID string) *structs.JobAdmissionRecord {
	if !r.Recorded() {
		return nil
	}
	record := &structs.JobAdmissionRecord{
		RequestID:   r.RequestID,
		Namespace:   r.Namespace,
		JobID:       jobID,
		Operation:   r.Operation,
		Caller:      r.caller(),
		Fingerprint: fingerprint,
		Controllers: r.results,
		Duration:    time.Since(r.started),
	}
	record.Cap()
	return record
}

// caller is who asked, in the four cases the protocol distinguishes. It carries
// no secret and no token: a workload is named by what it is rather than by its
// signed identity, and a token not at all.
func (r *RequestContext) caller() *structs.AdmissionCaller {
	switch {
	case r.ACLsDisabled:
		return &structs.AdmissionCaller{Kind: structs.AdmissionCallerACLDisabled}
	case r.Identity.GetACLToken() != nil:
		// The accessor ID and the name are left out on purpose; see
		// structs.AdmissionCaller.
		return &structs.AdmissionCaller{Kind: structs.AdmissionCallerACLToken}
	case r.Identity.GetClaims() != nil:
		claims := r.Identity.GetClaims()
		return &structs.AdmissionCaller{
			Kind:      structs.AdmissionCallerWorkload,
			Namespace: claims.Namespace,
			JobID:     claims.JobID,
			AllocID:   claims.AllocationID,
			TaskName:  claims.TaskName,
		}
	default:
		return &structs.AdmissionCaller{Kind: structs.AdmissionCallerAnonymous}
	}
}

// emitCall counts one call to one controller, so that an operator can see from
// the metrics alone which controller is slow and which is refusing jobs.
func emitCall(controller, operation, call, result string, took time.Duration) {
	labels := []metrics.Label{
		{Name: "controller", Value: controller},
		{Name: "operation", Value: operation},
		{Name: "call", Value: call},
		{Name: "result", Value: result},
	}
	metrics.IncrCounterWithLabels([]string{"wander", "admission", "calls"}, 1, labels)
	metrics.AddSampleWithLabels([]string{"wander", "admission", "call_duration"},
		float32(took.Milliseconds()), labels)
}

// emitSkip counts a controller that was not asked at all.
func emitSkip(controller, operation, reason string) {
	metrics.IncrCounterWithLabels([]string{"wander", "admission", "skips"}, 1, []metrics.Label{
		{Name: "controller", Value: controller},
		{Name: "operation", Value: operation},
		{Name: "reason", Value: reason},
	})
}

// emitRejection counts a job the controllers refused.
func emitRejection(operation string, controllers int) {
	metrics.IncrCounterWithLabels([]string{"wander", "admission", "rejections"}, 1, []metrics.Label{
		{Name: "operation", Value: operation},
		{Name: "controllers", Value: strconv.Itoa(controllers)},
	})
}

// patchChanges are the job fields a patch addresses, in the record's stable
// grammar and with how each one changed. They are taken from the patch rather
// than from a comparison of the whole job before and after, because the patch
// is what the controller asked for and a comparison would also report what
// canonicalisation did.
//
// Whether a field was added, changed or removed is decided by looking it up in
// the job before and after the patch, not by the patch operation: an RFC 6902
// "add" over a field that was already there replaces it, and an operator
// reading the record wants to know which of the two happened.
func patchChanges(operations []patchOperation, after, before []byte) []structs.AdmissionChange {
	if len(operations) == 0 {
		return nil
	}

	var afterDoc, beforeDoc any
	_ = json.Unmarshal(after, &afterDoc)
	_ = json.Unmarshal(before, &beforeDoc)

	changes := make([]structs.AdmissionChange, 0, len(operations))
	seen := make(map[string]struct{}, len(operations))
	add := func(path string) {
		if !strings.HasPrefix(path, "/") {
			return
		}
		tokens := strings.Split(path[1:], "/")

		afterPath, inAfter, afterOK := resolvePointer(tokens, afterDoc)
		beforePath, inBefore, beforeOK := resolvePointer(tokens, beforeDoc)

		// The patched job names the field where it can, because that is the
		// job the cluster will run; a removed field only exists in the
		// original.
		stable := path
		switch {
		case afterOK:
			stable = afterPath
		case beforeOK:
			stable = beforePath
		}
		if _, ok := seen[stable]; ok {
			return
		}
		seen[stable] = struct{}{}

		kind := structs.AdmissionChangeChanged
		switch {
		case tokens[len(tokens)-1] == appendToken:
			// RFC 6902's append token never addresses a member that is
			// already there, whichever document it is read against, so
			// presence says nothing about it.
			kind = structs.AdmissionChangeAdded
		case inAfter && !inBefore:
			kind = structs.AdmissionChangeAdded
		case inBefore && !inAfter:
			kind = structs.AdmissionChangeRemoved
		}
		changes = append(changes, structs.AdmissionChange{Path: stable, Kind: kind})
	}

	for _, op := range operations {
		if op.Op == "test" {
			// A test asserts what is there and changes nothing. Recording its
			// path would report a field as changed that no controller touched,
			// and would mark a controller that only asserted as a mutator.
			continue
		}
		add(op.Path)
		if op.Op == "move" {
			// Only a move empties the place it reads from. A copy leaves it as
			// it was, so it is not a field this patch changed.
			add(op.From)
		}
	}
	return changes
}

// resolvePointer walks a JSON pointer through a document, rewriting the list
// positions it passes into the names of what they address.
//
// It returns the rewritten path, whether the pointer addresses something that
// is actually there, and whether the pointer could be followed at all. The last
// two differ for the final token: a pointer to a field that an "add" is about
// to create can be followed but addresses nothing yet, which is exactly how an
// addition is told from a change.
func resolvePointer(tokens []string, document any) (string, bool, bool) {
	if document == nil {
		return "", false, false
	}

	node := document
	out := make([]string, 0, len(tokens))
	for i, token := range tokens {
		switch value := node.(type) {
		case map[string]any:
			out = append(out, token)
			child, present := value[unescapePointerToken(token)]
			if !present {
				// Only the last token of a pointer may address something that
				// is not there; anything earlier means the pointer does not
				// fit this document at all.
				return "/" + strings.Join(out, "/"), false, i == len(tokens)-1
			}
			node = child
		case []any:
			index, element, ok := elementAt(value, unescapePointerToken(token))
			if !ok {
				return "", false, false
			}
			out = append(out, elementToken(index, element))
			node = element
		default:
			return "", false, false
		}
	}
	return "/" + strings.Join(out, "/"), true, true
}

// elementAt resolves one list position, including the "-" that RFC 6902 uses
// to append: in the patched document the appended entry is the last one.
func elementAt(list []any, token string) (int, any, bool) {
	if token == appendToken {
		if len(list) == 0 {
			return 0, nil, false
		}
		return len(list) - 1, list[len(list)-1], true
	}
	index, err := strconv.Atoi(token)
	if err != nil || index < 0 || index >= len(list) {
		return 0, nil, false
	}
	return index, list[index], true
}

// elementToken is how one list entry is addressed in the record: by its name
// where it has one, and otherwise by its position and a fingerprint of what it
// holds.
func elementToken(index int, element any) string {
	if object, ok := element.(map[string]any); ok {
		if name, ok := object["Name"].(string); ok && name != "" {
			return structs.EscapeAdmissionPathToken(name)
		}
	}
	return fmt.Sprintf("%d.%s", index, contentFingerprint(element))
}

// contentFingerprint is a short, stable hash of one list entry. json.Marshal
// sorts an object's keys, so the same entry fingerprints the same on every
// server.
func contentFingerprint(element any) string {
	encoded, err := json.Marshal(element)
	if err != nil {
		return strings.Repeat("0", pathFingerprintLength)
	}
	sum := sha256.Sum256(encoded)
	return hex.EncodeToString(sum[:])[:pathFingerprintLength]
}
