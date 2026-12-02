// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package fingerprint

import (
	"testing"

	"github.com/open-wander/wander/ci"
	"github.com/shoenig/test/must"
)

func TestCPUComputeOverride(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name string
		in   int
		want uint64
	}{
		{"negative", -100, 0},
		{"zero", 0, 0},
		{"set", 4000, 4000},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			must.Eq(t, tc.want, cpuComputeOverride(tc.in))
		})
	}
}
