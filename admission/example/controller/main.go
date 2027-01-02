// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Example Admission Controller
//
// Project: Wander
//
// A controller an operator can run to see what admission does, and that the
// integration suite runs to rehearse the recovery runbook. What it does comes
// from its environment, because a controller's environment is the only thing an
// operator configures for it: a violation refuses every job, a patch changes
// one, and neither means it passes everything through. It is an example, not a
// policy engine: a real controller decides from the job it is given.
// -------------------------------------------------------------------------------

package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"strings"

	jsonpatch "github.com/evanphx/json-patch/v5"
	hclog "github.com/hashicorp/go-hclog"

	"github.com/open-wander/wander/admission"
	"github.com/open-wander/wander/admission/proto"
)

// The controller's whole configuration. A plugin is started with an empty
// environment plus its `env` block, so these are the only settings it can have.
const (
	// envName is the name the controller reports for itself, for the log.
	envName = "WANDER_EXAMPLE_NAME"

	// envViolationCode and envViolationMessage make the controller refuse
	// every job it is asked about.
	envViolationCode    = "WANDER_EXAMPLE_VIOLATION_CODE"
	envViolationMessage = "WANDER_EXAMPLE_VIOLATION_MESSAGE"

	// envPatch is an RFC 6902 patch the controller returns for every job.
	envPatch = "WANDER_EXAMPLE_PATCH"

	// envWarning is returned with every answer.
	envWarning = "WANDER_EXAMPLE_WARNING"

	// envOperations limits the operations the controller is called for, as a
	// comma-separated list. Empty means every operation.
	envOperations = "WANDER_EXAMPLE_OPERATIONS"
)

func main() {
	admission.Serve(&controller{}, hclog.New(&hclog.LoggerOptions{
		Name:       "example",
		Level:      hclog.Info,
		JSONFormat: true,
		Output:     os.Stderr,
	}))
}

// controller answers from its environment. It keeps no state, because a server
// calls a controller concurrently.
type controller struct {
	proto.UnimplementedAdmissionServiceServer
}

func (c *controller) Describe(context.Context, *proto.DescribeRequest) (*proto.DescribeResponse, error) {
	name := os.Getenv(envName)
	if name == "" {
		name = "example"
	}
	return &proto.DescribeResponse{
		Name:             name,
		Version:          "1.0.0",
		ProtocolVersions: []uint32{admission.ProtocolVersion1},
		Roles:            admission.Roles,
		Operations:       operations(),
	}, nil
}

// Mutate returns the configured patch, which is empty unless one is set.
//
// A controller must be deterministic: asked again about its own output it has
// to answer with an empty patch, or every run of an unchanged job writes a new
// job version. A patch out of the environment knows nothing about the job it
// is given, so this applies it here and returns it only when it would change
// something. A real controller decides from the job instead, and this is the
// check it has to pass all the same.
func (c *controller) Mutate(_ context.Context, req *proto.MutateRequest) (*proto.MutateResponse, error) {
	resp := &proto.MutateResponse{Warnings: warnings()}

	patch := []byte(os.Getenv(envPatch))
	if len(bytes.TrimSpace(patch)) == 0 {
		return resp, nil
	}

	decoded, err := jsonpatch.DecodePatch(patch)
	if err != nil {
		return nil, fmt.Errorf("%s is not an RFC 6902 patch: %w", envPatch, err)
	}

	job := req.GetAdmission().GetJobJson()
	patched, err := decoded.Apply(job)
	if err != nil {
		// A patch that does not apply to this job is nothing this controller
		// can do about this job. Saying so is more use than failing every
		// submission with the same error.
		resp.Warnings = append(resp.Warnings,
			fmt.Sprintf("%s does not apply to this job: %v", envPatch, err))
		return resp, nil
	}
	if jsonpatch.Equal(job, patched) {
		return resp, nil
	}

	resp.Patch = patch
	return resp, nil
}

// Validate refuses every job when a violation is configured, and otherwise has
// nothing to say.
func (c *controller) Validate(context.Context, *proto.ValidateRequest) (*proto.ValidateResponse, error) {
	resp := &proto.ValidateResponse{Warnings: warnings()}
	code, message := os.Getenv(envViolationCode), os.Getenv(envViolationMessage)
	if code != "" || message != "" {
		resp.Violations = []*proto.Violation{{Code: code, Message: message}}
	}
	return resp, nil
}

// operations is the configured list, or nothing, which means every operation.
func operations() []string {
	configured := strings.Split(os.Getenv(envOperations), ",")
	ops := make([]string, 0, len(configured))
	for _, op := range configured {
		if op = strings.TrimSpace(op); op != "" {
			ops = append(ops, op)
		}
	}
	if len(ops) == 0 {
		return nil
	}
	return ops
}

func warnings() []string {
	if warning := os.Getenv(envWarning); warning != "" {
		return []string{warning}
	}
	return nil
}
