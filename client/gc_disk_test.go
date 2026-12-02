// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package client

import (
	"testing"

	"github.com/open-wander/wander/ci"
	"github.com/shoenig/test/must"
)

func TestDiskMBToBytes(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name string
		in   int64
		want uint64
	}{
		{"negative", -1, 0},
		{"zero", 0, 0},
		{"one", 1, 1024 * 1024},
		{"large", 1024, 1024 * 1024 * 1024},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			must.Eq(t, tc.want, diskMBToBytes(tc.in))
		})
	}
}
