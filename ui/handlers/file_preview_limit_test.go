package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	"github.com/shoenig/test/must"
)

// A task can grow a file between the upstream stat and the read.
func TestAllocationFilePreviewIsBoundedForAFileThatGrows(t *testing.T) {
	content := strings.Repeat("a", int(4*FilePreviewSize))

	for _, mode := range []string{"head", "tail"} {
		t.Run(mode, func(t *testing.T) {
			var limit int
			backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v1/allocation/alloc-1":
					writeJSON(t, w, json.RawMessage(`{"ID":"alloc-1"}`))
				case "/v1/client/fs/stat/alloc-1":
					writeJSON(t, w, map[string]any{"Name": "sample.txt", "Size": 0, "ContentType": "text/plain"})
				case "/v1/client/fs/readat/alloc-1":
					limit, _ = strconv.Atoi(r.URL.Query().Get("limit"))
					// Sends everything, whatever it was asked for.
					_, _ = w.Write([]byte(content))
				default:
					http.NotFound(w, r)
				}
			}))
			defer backend.Close()
			handler := NewAllocationsHandler(newJobsTestHandler(t, backend.URL))

			response := runAllocationFileAction(t, handler, "preview", mode)

			must.EqOp(t, http.StatusOK, response.Code)
			must.EqOp(t, int(FilePreviewSize), limit)
			must.False(t, strings.Contains(response.Body.String(), strings.Repeat("a", int(FilePreviewSize)+1)))
		})
	}
}
