// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package helper

import (
	"errors"
	"strings"
	"testing"

	"github.com/open-wander/wander/ci"
	"github.com/shoenig/test/must"
)

func TestMergeMultierrorWarnings(t *testing.T) {
	ci.Parallel(t)

	testCases := []struct {
		name     string
		errs     []error
		expected string
	}{
		{
			name:     "no warning",
			errs:     []error{},
			expected: "",
		},
		{
			name: "single warning",
			errs: []error{
				errors.New("warning"),
			},
			expected: `
1 warning:

* warning`,
		},
		{
			name: "multiple warnings",
			errs: []error{
				errors.New("warning 1"),
				errors.New("warning 2"),
			},
			expected: `
2 warnings:

* warning 1
* warning 2`,
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			got := MergeMultierrorWarnings(tc.errs...)
			must.Eq(t, got, strings.TrimSpace(tc.expected))
		})
	}
}

func TestMergeWarnings(t *testing.T) {
	ci.Parallel(t)

	must.Eq(t, "", MergeWarnings())
	must.Eq(t, "2 warnings:\n\n* a\n* b", MergeWarnings("a", "b"))
}

func TestSplitWarnings(t *testing.T) {
	ci.Parallel(t)

	testCases := []struct {
		name     string
		warnings string
		expected []string
	}{
		{name: "empty"},
		{name: "blank", warnings: " \n"},
		{name: "one", warnings: "1 warning:\n\n* a", expected: []string{"a"}},
		{name: "several", warnings: "2 warnings:\n\n* a\n* b", expected: []string{"a", "b"}},
		{name: "multi-line item", warnings: "2 warnings:\n\n* a\n  more\n* b", expected: []string{"a\n  more", "b"}},
		{name: "not formatted", warnings: "plain text", expected: []string{"plain text"}},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			got := SplitWarnings(tc.warnings)
			must.Eq(t, tc.expected, got)
			if len(got) > 0 && tc.name != "not formatted" {
				must.Eq(t, tc.warnings, MergeWarnings(got...))
			}
		})
	}
}
