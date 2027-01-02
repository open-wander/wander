// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package admission

import (
	"context"

	"github.com/open-wander/wander/admission/proto"
)

// MockController is a controller whose answers a test sets, for the tests of
// this module and for a controller author who wants to exercise their own
// plumbing before writing any rules. A nil function answers with an empty
// response rather than an error, so a test sets only what it cares about.
type MockController struct {
	DescribeFunc func(context.Context, *proto.DescribeRequest) (*proto.DescribeResponse, error)
	MutateFunc   func(context.Context, *proto.MutateRequest) (*proto.MutateResponse, error)
	ValidateFunc func(context.Context, *proto.ValidateRequest) (*proto.ValidateResponse, error)
}

// Describe reports what DescribeFunc says.
func (m *MockController) Describe(ctx context.Context, req *proto.DescribeRequest) (*proto.DescribeResponse, error) {
	if m.DescribeFunc == nil {
		return &proto.DescribeResponse{}, nil
	}
	return m.DescribeFunc(ctx, req)
}

// Mutate returns what MutateFunc says.
func (m *MockController) Mutate(ctx context.Context, req *proto.MutateRequest) (*proto.MutateResponse, error) {
	if m.MutateFunc == nil {
		return &proto.MutateResponse{}, nil
	}
	return m.MutateFunc(ctx, req)
}

// Validate returns what ValidateFunc says.
func (m *MockController) Validate(ctx context.Context, req *proto.ValidateRequest) (*proto.ValidateResponse, error) {
	if m.ValidateFunc == nil {
		return &proto.ValidateResponse{}, nil
	}
	return m.ValidateFunc(ctx, req)
}
