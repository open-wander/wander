// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"bytes"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"

	"github.com/open-wander/wander/helper"
	"github.com/open-wander/wander/jobspec2"
)

// decodeJobRequestBody decodes a job register or plan request like decodeBody
// and also returns the fields of its Job that encoding/json dropped because
// api.Job does not have them. Those are invisible once decoded, so the body
// is kept as it is read and checked separately.
func decodeJobRequestBody(req *http.Request, out any) ([]string, error) {
	var raw bytes.Buffer
	if req.Body != http.NoBody {
		req.Body = io.NopCloser(io.TeeReader(req.Body, &raw))
	}
	if err := decodeBody(req, out); err != nil {
		return nil, err
	}
	return jobspec2.UnknownJSONRequestJobFields(raw.Bytes())
}

// unknownJobFields combines the unknown fields found in the request body with
// those the client's job file parser reported, sorted and without duplicates.
// With reject_unknown_job_fields set it refuses the request instead.
func (s *HTTPServer) unknownJobFields(fromBody, fromClient []string) ([]string, error) {
	unknown := make([]string, 0, len(fromBody)+len(fromClient))
	unknown = append(unknown, fromBody...)
	for _, f := range fromClient {
		if f = strings.TrimSpace(f); f != "" {
			unknown = append(unknown, f)
		}
	}
	slices.Sort(unknown)
	unknown = slices.Compact(unknown)

	if len(unknown) > 0 && s.agent.GetConfig().RejectUnknownJobFields {
		return nil, CodedError(http.StatusBadRequest, fmt.Sprintf(
			"Job has fields Wander does not know and reject_unknown_job_fields is set:\n\n* %s",
			strings.Join(unknown, "\n* ")))
	}
	return unknown, nil
}

// mergeUnknownFieldWarnings puts the unknown field warnings in front of the
// warnings the servers returned, in the format the CLI and UI already print.
func mergeUnknownFieldWarnings(unknown []string, warnings string) string {
	if len(unknown) == 0 {
		return warnings
	}
	return helper.MergeWarnings(append(slices.Clone(unknown), helper.SplitWarnings(warnings)...)...)
}
