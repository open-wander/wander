// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"math"
	"strings"
	"testing"

	"github.com/shoenig/test/must"

	"github.com/open-wander/wander/ci"
)

func TestJob_ValidateTotalCount(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name    string
		counts  []int
		refused bool
	}{
		{name: "large job", counts: []int{100_000, 100_000}},
		{name: "at the limit", counts: []int{MaxJobTotalCount}},
		{name: "one group over", counts: []int{MaxJobTotalCount + 1}, refused: true},
		{name: "groups over together", counts: []int{MaxJobTotalCount, 1}, refused: true},
		{name: "sum that would overflow", counts: []int{math.MaxInt, math.MaxInt}, refused: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			job := &Job{}
			for _, count := range tc.counts {
				job.TaskGroups = append(job.TaskGroups, &TaskGroup{Name: "g", Count: count})
			}
			err := job.Validate()
			// The job is otherwise incomplete, so only the count matters here.
			must.Error(t, err)
			must.EqOp(t, tc.refused, strings.Contains(err.Error(), "total task group count"))
		})
	}
}
