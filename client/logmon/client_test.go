// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package logmon

import (
	"math"
	"strconv"
	"testing"

	"github.com/open-wander/wander/ci"
	"github.com/shoenig/test/must"
)

func TestClampUint32(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name string
		in   int
		want uint32
	}{
		{"negative", -1, 0},
		{"zero", 0, 0},
		{"typical", 10, 10},
	}
	// The large values do not fit in int on 32-bit targets, so build them
	// at runtime.
	if strconv.IntSize == 64 {
		maxU32 := int64(math.MaxUint32)
		cases = append(cases,
			struct {
				name string
				in   int
				want uint32
			}{"max", int(maxU32), math.MaxUint32},
			struct {
				name string
				in   int
				want uint32
			}{"above max", int(maxU32 + 1), math.MaxUint32},
		)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			must.Eq(t, tc.want, clampUint32(tc.in))
		})
	}
}
