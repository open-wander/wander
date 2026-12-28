// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package paginator

import (
	"testing"

	"github.com/shoenig/test/must"
)

func TestExpressionFilter_Evaluate(t *testing.T) {
	type row struct {
		Name string
		Sub  struct{ A string }
		Ptr  *struct{ A string }
	}
	item := row{Name: "web", Ptr: &struct{ A string }{}}

	cases := []struct {
		filter string
		match  bool
		errStr string
	}{
		{filter: `Name is not empty`, match: true},
		{filter: `Name == "api"`},
		{filter: `Sub is empty`, errStr: `filter "Sub is empty" cannot be evaluated`},
		{filter: `Sub is not empty`, errStr: `filter "Sub is not empty" cannot be evaluated`},
		{filter: `Ptr is empty`, errStr: `filter "Ptr is empty" cannot be evaluated`},
	}

	for _, tc := range cases {
		t.Run(tc.filter, func(t *testing.T) {
			f, err := newExpressionFilter(tc.filter, nil)
			must.NoError(t, err)

			match, err := f.Evaluate(item)
			if tc.errStr != "" {
				must.ErrorContains(t, err, tc.errStr)
				must.False(t, match)
				return
			}
			must.NoError(t, err)
			must.Eq(t, tc.match, match)
		})
	}
}
