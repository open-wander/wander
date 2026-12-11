// Copyright (c) Open Wander contributors
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/open-wander/wander/ci"
	"github.com/shoenig/test/must"
)

type countingRecorder struct {
	*httptest.ResponseRecorder
	flushes int
}

func (r *countingRecorder) Flush() {
	r.flushes++
	r.ResponseRecorder.Flush()
}

func TestFlushWriter(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name      string
		canFlush  bool
		wantFlush bool
	}{
		{name: "flushes after every write", canFlush: true, wantFlush: true},
		{name: "writes to a response that cannot flush", canFlush: false, wantFlush: false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rec := &countingRecorder{ResponseRecorder: httptest.NewRecorder()}
			var resp http.ResponseWriter = rec
			if !tc.canFlush {
				resp = struct{ http.ResponseWriter }{rec}
			}
			w := flushWriter{resp: resp}

			for i, entry := range []string{"first\n", "second\n"} {
				n, err := w.Write([]byte(entry))
				must.NoError(t, err)
				must.Eq(t, len(entry), n)

				wantFlushes := 0
				if tc.wantFlush {
					wantFlushes = i + 1
				}
				must.Eq(t, wantFlushes, rec.flushes)
			}
			must.Eq(t, "first\nsecond\n", rec.Body.String())
		})
	}
}
