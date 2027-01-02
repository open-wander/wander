// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Admission Mutation Guards
//
// Project: Wander
//
// What a controller is allowed to change about a job, and what happens to a
// patch that reaches further. A controller runs operator-written code with the
// whole region's jobs passing through it; it may shape a job, but it may not
// change which job it is, who submitted it, or anything the server itself owns.
// -------------------------------------------------------------------------------

package admission

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"

	jsonpatch "github.com/evanphx/json-patch/v5"
	// The admission protocol is generated against the v1 protobuf API.
	pb "github.com/golang/protobuf/proto"

	api "github.com/open-wander/wander/api"
	"github.com/open-wander/wander/jobconv"
	"github.com/open-wander/wander/nomad/structs"
)

// maxPatchOperations bounds one patch. A controller that needs more than this
// is rewriting the job rather than adjusting it, and applying an unbounded
// patch is work a caller can ask for without limit.
const maxPatchOperations = 1000

// guardedFields are the fields of a job a controller may not change. They are
// what the job is (ID, namespace, region), who submitted it, the secrets it
// carried, and the bookkeeping the server owns. A patch that names one of them
// is refused outright, and the few that survive the conversion back from
// api.Job are compared afterwards as well.
var guardedFields = []string{
	"ID",
	"Namespace",
	"Region",
	"ParentID",
	"Dispatched",
	"DispatchIdempotencyToken",
	"NomadTokenID",
	"VaultToken",
	"ConsulToken",
	"Version",
	"Stable",
	"Status",
	"StatusDescription",
	"CreateIndex",
	"ModifyIndex",
	"JobModifyIndex",
	"SubmitTime",
	// A dispatched job's payload is the data the dispatcher sent, not policy
	// material. It is never shown to a controller, so it is guarded on every
	// operation rather than only on a dispatch: a revert registers a stored
	// child job, which carries one.
	"Payload",
}

// dispatchGuardedFields are guarded on a dispatch as well. The server builds a
// dispatched job's parameters and its dispatch meta from the parent and the
// request; a controller rewriting them would make the child something other
// than what was dispatched. The payload is guarded on every operation.
var dispatchGuardedFields = []string{
	"ParameterizedJob",
	"Meta",
}

// restoredFields are put back onto the converted job from the job as it was
// before the patch. It is guardedFields plus the fields api.Job does not carry
// at all, which the conversion would otherwise leave empty.
//
// Every field of structs.Job is either here or in mutableJobFields; a test
// over the type fails when a new one is in neither, so a field added later
// cannot be quietly lost or quietly left open.
var restoredFields = append(append([]string{}, guardedFields...),
	// Not carried by api.Job, so the conversion leaves them zero.
	"ConsulNamespace",
)

// mutableJobFields are what a controller may change. They are listed only so
// that the sum of the two lists can be checked against structs.Job.
var mutableJobFields = []string{
	"Stop",
	"Name",
	"Type",
	"Priority",
	"AllAtOnce",
	"Datacenters",
	"NodePool",
	"Constraints",
	"Affinities",
	"Spreads",
	"TaskGroups",
	"Update",
	"Multiregion",
	"Periodic",
	"ParameterizedJob",
	"UI",
	"Meta",
	"VaultNamespace",
}

// comparedFields are the guarded fields that api.Job does carry, and so the
// ones a patch could still reach if the path check missed it. The rest are not
// read by the conversion at all, so a patch cannot move them whatever it says.
var comparedFields = []string{
	"ID",
	"Namespace",
	"Region",
	"VaultToken",
	"ConsulToken",
	"Payload",
}

// notSentFields are the guarded fields a controller is never shown. What comes
// back for one of them has to be empty: anything else is the controller putting
// a value there, not the caller's own value surviving.
var notSentFields = []string{"VaultToken", "ConsulToken", "Payload"}

// patchOperations are the operations RFC 6902 defines. Anything else is a
// patch the server does not understand, which is not something to guess at.
var patchOperations = []string{"add", "remove", "replace", "move", "copy", "test"}

// patchOperation is one operation, decoded far enough to check it.
type patchOperation struct {
	Op   string `json:"op"`
	Path string `json:"path"`
	From string `json:"from"`
}

// emptyPatch reports whether a controller asked for no change at all. An empty
// patch skips the round trip through api.Job entirely, because that round trip
// is not lossless: api.Job fills in defaults the server does not, so a job
// that went through it would differ from the one the server built even though
// the controller changed nothing.
func emptyPatch(patch []byte) bool {
	trimmed := bytes.TrimSpace(patch)
	switch {
	case len(trimmed) == 0:
		return true
	case bytes.Equal(trimmed, []byte("[]")):
		return true
	case bytes.Equal(trimmed, []byte(`""`)):
		return true
	case bytes.Equal(trimmed, []byte("null")):
		return true
	}
	return false
}

// guardedFor is the set of field names a patch may not name, for an operation.
func guardedFor(operation string) []string {
	if operation == OperationDispatch {
		return append(append([]string{}, guardedFields...), dispatchGuardedFields...)
	}
	return guardedFields
}

// checkPatch reads a patch and refuses it if any operation would reach
// somewhere a controller may not. It is deliberately done before the patch is
// applied: the message then names the path the controller asked for rather
// than a difference found afterwards.
func checkPatch(controller, operation string, patch []byte) ([]patchOperation, error) {
	var raw []json.RawMessage
	if err := json.Unmarshal(patch, &raw); err != nil {
		return nil, rejected(controller, CodePatchRefused, "the patch is not an RFC 6902 document: %v", err)
	}
	if len(raw) > maxPatchOperations {
		return nil, rejected(controller, CodePatchRefused,
			"the patch has %d operations, above the limit of %d",
			len(raw), maxPatchOperations)
	}

	operations := make([]patchOperation, len(raw))
	guarded := guardedFor(operation)
	for i, member := range raw {
		// The members are checked before they are decoded. encoding/json
		// matches a field without regard to the case of the key and keeps the
		// last of a repeated one, while the library that applies the patch
		// reads the exact keys "op", "path" and "from" and keeps the first.
		// An operation carrying both "path" and "PATH" would otherwise be
		// checked against one and applied to the other.
		if err := checkPatchMemberKeys(controller, i, member); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(member, &operations[i]); err != nil {
			return nil, rejected(controller, CodePatchRefused,
				"operation %d cannot be read: %v", i, err)
		}
	}

	for i, op := range operations {
		if !slices.Contains(patchOperations, op.Op) {
			return nil, rejected(controller, CodePatchRefused,
				"operation %d is %q, which is not an RFC 6902 operation", i, op.Op)
		}
		if err := checkPatchPath(controller, guarded, i, op.Op, "path", op.Path); err != nil {
			return nil, err
		}
		if op.Op == "move" || op.Op == "copy" {
			if err := checkPatchPath(controller, guarded, i, op.Op, "from", op.From); err != nil {
				return nil, err
			}
		}
	}
	return operations, nil
}

// patchMemberKeys are the keys an RFC 6902 operation may carry. Anything else,
// including the same key in another case, is refused rather than ignored.
var patchMemberKeys = []string{"op", "path", "from", "value"}

// checkPatchMemberKeys refuses an operation whose keys are not exactly the
// RFC 6902 ones, or that carries the same key twice. Both are ways of making
// the check read one thing and the application do another.
func checkPatchMemberKeys(controller string, index int, member json.RawMessage) error {
	decoder := json.NewDecoder(bytes.NewReader(member))
	token, err := decoder.Token()
	if err != nil {
		return rejected(controller, CodePatchRefused,
			"operation %d cannot be read: %v", index, err)
	}
	if delim, ok := token.(json.Delim); !ok || delim != '{' {
		return rejected(controller, CodePatchRefused,
			"operation %d is not an object", index)
	}

	seen := make(map[string]struct{}, len(patchMemberKeys))
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return rejected(controller, CodePatchRefused,
				"operation %d cannot be read: %v", index, err)
		}
		key, ok := token.(string)
		if !ok {
			return rejected(controller, CodePatchRefused,
				"operation %d has a key that is not a string", index)
		}
		if !slices.Contains(patchMemberKeys, key) {
			return rejected(controller, CodePatchRefused,
				"operation %d carries %q, which is not a member of an RFC 6902 operation", index, key)
		}
		if _, repeated := seen[key]; repeated {
			return rejected(controller, CodePatchRefused,
				"operation %d carries %q twice", index, key)
		}
		seen[key] = struct{}{}

		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return rejected(controller, CodePatchRefused,
				"operation %d cannot be read: %v", index, err)
		}
	}
	return nil
}

// checkPatchPath refuses a path that addresses the whole job or whose first
// segment is a guarded field.
func checkPatchPath(controller string, guarded []string, index int, op, which, path string) error {
	if path == "" || path == "/" {
		return rejected(controller, CodePatchRefused,
			"operation %d (%s) addresses the whole job; a controller changes fields, not the document",
			index, op)
	}
	if !strings.HasPrefix(path, "/") {
		return rejected(controller, CodePatchRefused,
			"operation %d (%s) has a %s of %q, which is not a JSON pointer", index, op, which, path)
	}

	field := strings.SplitN(strings.TrimPrefix(path, "/"), "/", 2)[0]
	field = unescapePointerToken(field)
	for _, name := range guarded {
		// JSON decoding of api.Job matches field names without regard to case,
		// so the check has to as well or "/id" would slip past "/ID".
		if strings.EqualFold(field, name) {
			return rejected(controller, CodePatchRefused,
				"operation %d (%s) changes %s, which a controller may not change", index, op, name)
		}
	}
	return nil
}

// unescapePointerToken undoes the RFC 6901 escaping of ~ and /.
func unescapePointerToken(token string) string {
	token = strings.ReplaceAll(token, "~1", "/")
	return strings.ReplaceAll(token, "~0", "~")
}

// applyPatch applies a controller's patch to a job and returns the result.
//
// The patch is applied to the job as api.Job JSON, which is what the
// controller was given, and the result is converted back. Everything a
// controller may not change is put back from the job as it was, and the few
// guarded fields the conversion carries are compared as well: the path check
// above is the first line, and this is the guarantee.
func applyPatch(controller string, rctx *RequestContext, before *structs.Job, patch []byte, maxSize int64) (*structs.Job, []structs.AdmissionChange, error) {
	if emptyPatch(patch) {
		return before, nil, nil
	}
	operations, err := checkPatch(controller, rctx.GetOperation(), patch)
	if err != nil {
		return nil, nil, err
	}

	// The patch is bounded before it is applied and its growth is bounded
	// while it is applied, because checking the result afterwards is too late:
	// a "copy" whose source contains its own destination doubles the document
	// each time, so a few dozen operations can exhaust the server's memory
	// well inside the limit on the number of operations. An "add" or a
	// "replace" can only insert what the patch itself carries, so bounding the
	// patch bounds those.
	if maxSize > 0 && int64(len(patch)) > maxSize {
		return nil, nil, rejected(controller, CodePatchRefused,
			"the patch is %d bytes, above the controller's max_message_size of %d",
			len(patch), maxSize)
	}

	document, err := jobJSON(before)
	if err != nil {
		return nil, nil, err
	}

	decoded, err := jsonpatch.DecodePatch(patch)
	if err != nil {
		return nil, nil, rejected(controller, CodePatchRefused, "the patch cannot be read: %v", err)
	}
	options := jsonpatch.NewApplyOptions()
	if maxSize > 0 {
		options.AccumulatedCopySizeLimit = maxSize
	}
	patched, err := decoded.ApplyWithOptions(document, options)
	if err != nil {
		return nil, nil, rejected(controller, CodePatchRefused, "the patch cannot be applied: %v", err)
	}
	if maxSize > 0 && int64(len(patched)) > maxSize {
		return nil, nil, rejected(controller, CodePatchRefused,
			"the patched job is %d bytes, above the controller's max_message_size of %d",
			len(patched), maxSize)
	}

	var patchedJob api.Job
	if err := json.Unmarshal(patched, &patchedJob); err != nil {
		return nil, nil, rejected(controller, CodePatchRefused,
			"the patched job is not a job any more: %v", err)
	}

	after, err := jobconv.ApiJobToStructJobStrict(&patchedJob)
	if err != nil {
		return nil, nil, rejected(controller, CodePatchRefused, "%v", err)
	}

	if err := compareGuardedFields(controller, rctx.GetOperation(), before, after); err != nil {
		return nil, nil, err
	}
	restoreFields(before, after)

	return after, patchChanges(operations, patched, document), nil
}

// checkRequestSize refuses a job that does not fit in one message to the
// controller, before anything is sent.
//
// gRPC would refuse it on the way out, which reaches the stage as a controller
// that could not be asked. A failure policy of "ignore" would then excuse it,
// and a submitter who padded a job past the limit would have it admitted
// without the operator's rules ever having been applied. No policy excuses a
// job nobody could look at, so this is a refusal like a guarded path is.
func checkRequestSize(controller string, message pb.Message, maxSize int64) error {
	if maxSize <= 0 {
		return nil
	}
	size := int64(pb.Size(message))
	if size <= maxSize {
		return nil
	}
	return rejected(controller, CodeJobTooLarge,
		"the request is %d bytes, above the max_message_size of %d configured for this controller",
		size, maxSize)
}

// jobJSON is the job as the controller sees it: api.Job JSON with the tokens
// the caller submitted taken out. A controller has no business with them, and
// they are cleared from the stored job later anyway.
func jobJSON(job *structs.Job) ([]byte, error) {
	sent := job.Copy()
	sent.VaultToken = ""
	sent.ConsulToken = ""
	// The dispatch payload never goes to a controller; the protocol carries its
	// size instead. It is whatever the dispatcher sent, which is as likely to
	// be a secret as a template's data, and no rule about a job needs to read
	// it. It is put back after a patch, because the document it was taken out
	// of is the one a patch applies to.
	sent.Payload = nil
	return json.Marshal(sent)
}

// compareGuardedFields fails when a guarded field the conversion carries came
// back different from the job the controller was given.
func compareGuardedFields(controller, operation string, before, after *structs.Job) error {
	compared := comparedFields
	if operation == OperationDispatch {
		compared = append(append([]string{}, comparedFields...), dispatchGuardedFields...)
	}

	beforeValue := reflect.ValueOf(before).Elem()
	afterValue := reflect.ValueOf(after).Elem()
	for _, name := range compared {
		was := beforeValue.FieldByName(name)
		is := afterValue.FieldByName(name)
		if !was.IsValid() || !is.IsValid() {
			return fmt.Errorf("admission: no job field named %q to compare", name)
		}
		// What is taken out of the job a controller is sent has to come back
		// empty rather than as what the caller submitted. Len covers both a
		// string token and the payload's bytes.
		if slices.Contains(notSentFields, name) {
			if is.Len() != 0 {
				return rejected(controller, CodePatchRefused,
					"the patch set %s, which a controller may not set", name)
			}
			continue
		}
		if !reflect.DeepEqual(was.Interface(), is.Interface()) {
			return rejected(controller, CodePatchRefused,
				"the patch changed %s, which a controller may not change", name)
		}
	}
	return nil
}

// restoreFields copies everything a controller may not change, and everything
// api.Job does not carry, from the job as it was onto the patched one.
func restoreFields(before, after *structs.Job) {
	beforeValue := reflect.ValueOf(before).Elem()
	afterValue := reflect.ValueOf(after).Elem()
	for _, name := range restoredFields {
		afterValue.FieldByName(name).Set(beforeValue.FieldByName(name))
	}
}
