// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package admission

import (
	"context"
	"time"

	hclog "github.com/hashicorp/go-hclog"

	protocol "github.com/open-wander/wander/admission"
	"github.com/open-wander/wander/admission/proto"
	"github.com/open-wander/wander/nomad/structs/config"
)

// TestController is a controller that answers from what a test put in it,
// without a plugin process behind it. The job endpoints are exercised through
// it, because what they have to get right is the order of the pipeline, the
// guards and the status codes, not the transport.
type TestController struct {
	// ControllerName is how the controller appears in warnings and violations.
	ControllerName string

	// Policy is the controller's failure policy, defaulting to fail.
	Policy string

	// Roles, Operations and Skip decide whether the controller is asked at all.
	Roles      []string
	Operations []string
	Skip       []string

	// MessageSize bounds a patched job, defaulting to the configured default.
	MessageSize int64

	// MutateFunc and ValidateFunc answer the calls. A nil one answers with
	// nothing to say.
	MutateFunc   func(context.Context, *proto.MutateRequest) (*proto.MutateResponse, error)
	ValidateFunc func(context.Context, *proto.ValidateRequest) (*proto.ValidateResponse, error)

	// Mutations and Validations count the calls that were made.
	Mutations   int
	Validations int

	// LastRequest is what the controller was told about the last call.
	LastRequest *proto.AdmissionRequest
}

func (c *TestController) Name() string { return c.ControllerName }

func (c *TestController) FailurePolicy() string {
	if c.Policy == "" {
		return config.AdmissionFailurePolicyFail
	}
	return c.Policy
}

func (c *TestController) SkipsNamespace(namespace string) bool {
	for _, skipped := range c.Skip {
		if skipped == namespace {
			return true
		}
	}
	return false
}

func (c *TestController) Wants(role, operation, kind string) bool {
	roles := c.Roles
	if len(roles) == 0 {
		roles = protocol.Roles
	}
	return protocol.HasRole(roles, role) &&
		protocol.WantsOperation(c.Operations, operation) &&
		protocol.WantsObjectKind(nil, kind)
}

func (c *TestController) MaxMessageSize() int64 {
	if c.MessageSize == 0 {
		return config.DefaultAdmissionMaxMessageSize
	}
	return c.MessageSize
}

func (c *TestController) Mutate(ctx context.Context, req *proto.MutateRequest) (*proto.MutateResponse, error) {
	c.Mutations++
	c.LastRequest = req.GetAdmission()
	if c.MutateFunc == nil {
		return &proto.MutateResponse{}, nil
	}
	return c.MutateFunc(ctx, req)
}

func (c *TestController) Validate(ctx context.Context, req *proto.ValidateRequest) (*proto.ValidateResponse, error) {
	c.Validations++
	c.LastRequest = req.GetAdmission()
	if c.ValidateFunc == nil {
		return &proto.ValidateResponse{}, nil
	}
	return c.ValidateFunc(ctx, req)
}

// testSource hands a stage the controllers a test put in it.
type testSource struct {
	controllers []client
	total       time.Duration
}

func (s *testSource) Enabled() bool { return len(s.controllers) > 0 }

func (s *testSource) TotalTimeout() time.Duration {
	if s.total <= 0 {
		return config.DefaultAdmissionTotalTimeout
	}
	return s.total
}

func (s *testSource) clients() []client { return s.controllers }

// TestStage returns a stage that runs the given controllers in order, with no
// plugin process behind them.
func TestStage(logger hclog.Logger, controllers ...*TestController) *Stage {
	clients := make([]client, 0, len(controllers))
	for _, c := range controllers {
		clients = append(clients, c)
	}
	return newStage(&testSource{controllers: clients}, logger)
}

// TestStageWithTimeout is TestStage with a total timeout of its own, for a test
// about what happens when admission takes too long.
func TestStageWithTimeout(logger hclog.Logger, total time.Duration, controllers ...*TestController) *Stage {
	stage := TestStage(logger, controllers...)
	stage.src.(*testSource).total = total
	return stage
}
