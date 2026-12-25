// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package nomad

import (
	"fmt"
	"testing"

	"github.com/open-wander/wander/ci"
	"github.com/shoenig/test/must"
)

func TestLogLimiter(t *testing.T) {
	ci.Parallel(t)

	limiter := newLogLimiter()

	testCases := []struct {
		key   string
		allow bool
	}{
		{key: "a", allow: true},
		{key: "a"},
		{key: "b", allow: true},
		{key: "b"},
		{key: "a"},
	}
	for i, tc := range testCases {
		must.Eq(t, tc.allow, limiter.allow(tc.key), must.Sprintf("call %d for %q", i, tc.key))
	}

	// Keys are chosen by callers, so the number remembered is bounded
	for i := range 2 * logLimiterKeys {
		limiter.allow(fmt.Sprint(i))
	}
	must.Eq(t, logLimiterKeys, limiter.seen.Len())
}
