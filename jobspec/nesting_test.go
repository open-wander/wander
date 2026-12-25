// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package jobspec

import (
	"strings"
	"testing"

	"github.com/shoenig/test/must"
)

func TestCheckNesting(t *testing.T) {
	cases := []struct {
		name    string
		src     string
		tooDeep bool
	}{
		{name: "HCL lists", src: "x = " + strings.Repeat("[", 11), tooDeep: true},
		{name: "HCL blocks", src: strings.Repeat("a {\n", 11), tooDeep: true},
		{name: "JSON", src: `{"a":` + strings.Repeat("[", 10), tooDeep: true},
		{name: "mismatched closers", src: "x = " + strings.Repeat("[}", 11), tooDeep: true},
		{name: "after a scan error", src: "x = 09 ? " + strings.Repeat("[", 11), tooDeep: true},
		{name: "siblings", src: strings.Repeat("a {\n  b = [1]\n}\n", 100)},
		{name: "brackets in strings", src: `x = "` + strings.Repeat("[", 100) + `"`},
		{name: "brackets in comments", src: "# " + strings.Repeat("[", 100)},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := CheckNesting([]byte(tc.src), 10)
			if tc.tooDeep {
				must.ErrorContains(t, err, "nesting depth limit of 10")
			} else {
				must.NoError(t, err)
			}
		})
	}
}
