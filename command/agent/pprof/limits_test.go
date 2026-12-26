// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package pprof

import (
	"context"
	"strconv"
	"testing"

	"github.com/shoenig/test/must"
)

func TestCapture_DurationIsLimited(t *testing.T) {
	// The captures are cancelled from the start, so none of them waits.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	captures := map[string]func(context.Context, int) ([]byte, map[string]string, error){
		"cpu":   CPUProfile,
		"trace": Trace,
	}
	for name, capture := range captures {
		t.Run(name, func(t *testing.T) {
			_, _, err := capture(ctx, MaxCaptureSeconds+1)
			must.ErrorContains(t, err, strconv.Itoa(MaxCaptureSeconds)+" seconds")

			_, _, err = capture(ctx, MaxCaptureSeconds)
			must.NoError(t, err)
		})
	}
}

func TestLimitedBuffer(t *testing.T) {
	calls := 0
	buf := &limitedBuffer{limit: 4, full: func() { calls++ }}

	for _, chunk := range []string{"ab", "cd", "e", "f"} {
		n, err := buf.Write([]byte(chunk))
		must.NoError(t, err)
		must.EqOp(t, len(chunk), n)
	}

	must.True(t, buf.exceeded)
	must.Positive(t, calls)
	must.EqOp(t, "abcd", buf.data.String())
}
