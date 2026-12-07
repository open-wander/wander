// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package api

import (
	"testing"

	"github.com/open-wander/wander/api/internal/testutil"
	"github.com/shoenig/test/must"
)

func TestResources_Canonicalize(t *testing.T) {
	testutil.Parallel(t)
	testCases := []struct {
		name     string
		input    *Resources
		expected *Resources
	}{
		{
			name:     "empty",
			input:    &Resources{},
			expected: DefaultResources(),
		},
		{
			name: "cores",
			input: &Resources{
				Cores:    new(2),
				MemoryMB: new(1024),
			},
			expected: &Resources{
				CPU:      new(0),
				Cores:    new(2),
				MemoryMB: new(1024),
			},
		},
		{
			name: "cpu",
			input: &Resources{
				CPU:      new(500),
				MemoryMB: new(1024),
			},
			expected: &Resources{
				CPU:      new(500),
				Cores:    new(0),
				MemoryMB: new(1024),
			},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			tc.input.Canonicalize()
			must.Eq(t, tc.expected, tc.input)
		})
	}
}
