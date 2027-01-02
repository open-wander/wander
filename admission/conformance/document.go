// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package conformance

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

// unknownField is a job field no Wander release defines. The kit puts it on
// the job, on every group and on every task to check that a controller leaves
// what it does not know alone.
const unknownField = "WanderFieldFromALaterRelease"

// withUnknownFields puts unknownField on the job, on every task group and on
// every task, each with a value of its own, and returns the values it used.
//
// One field on the job is not enough. A controller that decodes a group or a
// task into its own types and writes it back whole drops the fields of a
// release it does not know while the job's own fields survive, and that is the
// mistake most likely to reach a cluster: it shows up only once the cluster
// runs a newer release than the controller was built against.
func withUnknownFields(job []byte) ([]byte, []string, error) {
	doc, err := decodeObject(job)
	if err != nil {
		return nil, nil, fmt.Errorf("decoding the job: %w", err)
	}

	var want []string
	mark := func(object map[string]json.RawMessage, value string) {
		object[unknownField] = json.RawMessage(strconv.Quote(value))
		want = append(want, value)
	}
	mark(doc, "the job")

	groups, err := decodeArray(doc["TaskGroups"])
	if err != nil {
		return nil, nil, fmt.Errorf("decoding the task groups: %w", err)
	}
	for i, rawGroup := range groups {
		group, err := decodeObject(rawGroup)
		if err != nil {
			return nil, nil, fmt.Errorf("decoding task group %d: %w", i, err)
		}
		mark(group, fmt.Sprintf("group %d", i))

		tasks, err := decodeArray(group["Tasks"])
		if err != nil {
			return nil, nil, fmt.Errorf("decoding the tasks of group %d: %w", i, err)
		}
		for j, rawTask := range tasks {
			task, err := decodeObject(rawTask)
			if err != nil {
				return nil, nil, fmt.Errorf("decoding task %d of group %d: %w", j, i, err)
			}
			mark(task, fmt.Sprintf("task %d of group %d", j, i))
			if tasks[j], err = json.Marshal(task); err != nil {
				return nil, nil, err
			}
		}
		if len(tasks) > 0 {
			if group["Tasks"], err = json.Marshal(tasks); err != nil {
				return nil, nil, err
			}
		}
		if groups[i], err = json.Marshal(group); err != nil {
			return nil, nil, err
		}
	}
	if len(groups) > 0 {
		if doc["TaskGroups"], err = json.Marshal(groups); err != nil {
			return nil, nil, err
		}
	}

	out, err := json.Marshal(doc)
	if err != nil {
		return nil, nil, fmt.Errorf("encoding the job: %w", err)
	}
	return out, want, nil
}

// collectUnknownFields returns the values of unknownField the document still
// carries, wherever the kit may have put one.
func collectUnknownFields(job []byte) ([]string, error) {
	doc, err := decodeObject(job)
	if err != nil {
		return nil, fmt.Errorf("decoding the job: %w", err)
	}

	var found []string
	take := func(object map[string]json.RawMessage) {
		raw, ok := object[unknownField]
		if !ok {
			return
		}
		var value string
		if err := json.Unmarshal(raw, &value); err != nil {
			// A value that is no longer a string is a changed value, and is
			// collected as it stands so that it matches nothing expected.
			value = string(raw)
		}
		found = append(found, value)
	}
	take(doc)

	groups, err := decodeArray(doc["TaskGroups"])
	if err != nil {
		return nil, fmt.Errorf("decoding the task groups: %w", err)
	}
	for i, rawGroup := range groups {
		group, err := decodeObject(rawGroup)
		if err != nil {
			return nil, fmt.Errorf("decoding task group %d: %w", i, err)
		}
		take(group)

		tasks, err := decodeArray(group["Tasks"])
		if err != nil {
			return nil, fmt.Errorf("decoding the tasks of group %d: %w", i, err)
		}
		for j, rawTask := range tasks {
			task, err := decodeObject(rawTask)
			if err != nil {
				return nil, fmt.Errorf("decoding task %d of group %d: %w", j, i, err)
			}
			take(task)
		}
	}
	return found, nil
}

// compareUnknownFields fails when the patched job no longer carries a value
// the kit put there. Presence of the key is not enough: a controller that
// rewrote a group wholesale may leave a key of its own in its place, and one
// that changed the value has changed a field it does not understand.
//
// Values are looked for anywhere in the document rather than where they were,
// because a controller may legitimately reorder or add groups and tasks.
func compareUnknownFields(want []string, patched []byte) error {
	found, err := collectUnknownFields(patched)
	if err != nil {
		return fmt.Errorf("decoding the patched job: %w", err)
	}

	var missing []string
	for _, value := range want {
		if !slices.Contains(found, value) {
			missing = append(missing, value)
		}
	}
	if len(missing) > 0 {
		return fmt.Errorf(
			"the patch dropped or changed %q on %s; a controller must not touch fields it does not know",
			unknownField, strings.Join(missing, ", "))
	}
	return nil
}

// jobVariants returns n jobs that differ from one another, for the concurrency
// check. Only the ID differs: a controller's rules may turn on anything else
// in the job, and each answer is compared with the answer to that same job
// made on its own, which only works if the jobs are otherwise identical to the
// ones answered alone.
func jobVariants(job []byte, n int) ([][]byte, error) {
	doc, err := decodeObject(job)
	if err != nil {
		return nil, fmt.Errorf("decoding the job: %w", err)
	}

	id := "conformance"
	if raw, ok := doc["ID"]; ok {
		var value string
		if err := json.Unmarshal(raw, &value); err == nil && value != "" {
			id = value
		}
	}

	variants := make([][]byte, 0, n)
	for i := 0; i < n; i++ {
		variant := make(map[string]json.RawMessage, len(doc))
		for key, value := range doc {
			variant[key] = value
		}
		encoded, err := json.Marshal(fmt.Sprintf("%s-%d", id, i))
		if err != nil {
			return nil, err
		}
		variant["ID"] = encoded

		out, err := json.Marshal(variant)
		if err != nil {
			return nil, fmt.Errorf("encoding the job: %w", err)
		}
		variants = append(variants, out)
	}
	return variants, nil
}

// decodeObject decodes a JSON object, treating null and an absent value as an
// empty one so that a caller can mark it and write it back.
func decodeObject(raw []byte) (map[string]json.RawMessage, error) {
	if len(raw) == 0 {
		return map[string]json.RawMessage{}, nil
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(raw, &object); err != nil {
		return nil, err
	}
	if object == nil {
		object = map[string]json.RawMessage{}
	}
	return object, nil
}

// decodeArray decodes a JSON array, treating null and an absent value as no
// members at all. A server sends an unset list as null, which is why this is
// not an error.
func decodeArray(raw []byte) ([]json.RawMessage, error) {
	if len(raw) == 0 {
		return nil, nil
	}
	var members []json.RawMessage
	if err := json.Unmarshal(raw, &members); err != nil {
		return nil, err
	}
	return members, nil
}
