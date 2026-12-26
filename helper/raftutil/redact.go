// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package raftutil

import (
	"bytes"
	"encoding/json"

	"github.com/open-wander/wander/nomad/structs"
)

// redacted replaces a credential in the printed log, so that it stays visible
// that one was stored.
const redacted = "REDACTED"

// redact replaces credentials in a decoded log entry, by field name. It changes
// only what is printed. Entries written by older servers carry request tokens,
// and others hold secrets as part of the object they store.
func redact(v any) {
	switch v2 := v.(type) {
	case map[string]any:
		for key, value := range v2 {
			if key == "Submission" {
				redactSubmission(value)
			}
			if isCredential(key, value) {
				v2[key] = redacted
				continue
			}
			redact(value)
		}
	case []any:
		for _, e := range v2 {
			redact(e)
		}
	}
}

// redactSubmission covers the job source and variables kept with a job
// version, any of which can hold secrets. Their names are too common to redact
// wherever they appear.
func redactSubmission(v any) {
	submission, ok := v.(map[string]any)
	if !ok {
		return
	}
	for _, key := range []string{"Source", "VariableFlags", "Variables"} {
		switch value := submission[key].(type) {
		case string:
			if value != "" {
				submission[key] = redacted
			}
		case map[string]any:
			if len(value) > 0 {
				submission[key] = redacted
			}
		}
	}
}

// redactObject returns a stored object as it should be printed, leaving the
// object itself alone. An object that cannot be encoded is not returned, as
// it could not be checked.
func redactObject(obj any) any {
	encoded, err := json.Marshal(obj)
	if err != nil {
		return redacted
	}
	decoder := json.NewDecoder(bytes.NewReader(encoded))
	// Raft indexes and timestamps do not fit in a float
	decoder.UseNumber()
	var v any
	if err := decoder.Decode(&v); err != nil {
		return redacted
	}
	redact(v)
	return v
}

func isCredential(key string, value any) bool {
	switch key {
	case "AuthToken", "BootstrapSecret", "ConsulToken", "LeaderACL",
		"OIDCClientSecret", "OneTimeSecretID", "SecretID", "Token", "VaultToken":
		// An object under one of these names is walked instead
		s, ok := value.(string)
		return ok && s != ""
	case "Items", "Secrets", "SignedIdentities":
		// A task's secrets are a list of references, not values
		m, ok := value.(map[string]any)
		return ok && len(m) > 0
	case "MountFlags":
		l, ok := value.([]any)
		return ok && len(l) > 0
	}
	return false
}

// redactJobBatchDeregister covers the one request that is decoded into a
// struct. The values are decoded for printing alone, so it writes to them.
func redactJobBatchDeregister(req *structs.JobBatchDeregisterRequest) {
	if req.AuthToken != "" {
		req.AuthToken = redacted
	}
	for _, eval := range req.Evals {
		if eval != nil && eval.LeaderACL != "" {
			eval.LeaderACL = redacted
		}
	}
}
