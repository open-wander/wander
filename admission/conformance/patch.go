// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package conformance

import (
	"bytes"
	"fmt"

	jsonpatch "github.com/evanphx/json-patch/v5"
)

// emptyPatch reports whether a Mutate response means no change. A controller
// may say so with no bytes at all, with an empty JSON array, with the empty
// string, or with null, which is what marshalling an empty slice of operations
// gives. A server treats all four the same, so the kit must too: a controller
// that answers null is a controller a server accepts, and failing it here
// would send its author looking for a fault that is not there.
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

// applyPatch applies an RFC 6902 patch to a job document, as the server does.
func applyPatch(job, patch []byte) ([]byte, error) {
	if emptyPatch(patch) {
		return job, nil
	}
	p, err := jsonpatch.DecodePatch(patch)
	if err != nil {
		return nil, fmt.Errorf("decoding the patch: %w", err)
	}
	out, err := p.Apply(job)
	if err != nil {
		return nil, fmt.Errorf("applying the patch: %w", err)
	}
	return out, nil
}
