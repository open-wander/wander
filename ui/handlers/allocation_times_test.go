package handlers

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"time"
)

// useFixedLocalZone moves the process to a zone one hour east of UTC so a
// JSON-decoded UTC time that skips normalisation renders a different clock
// value from the local one. time.Local is process-global, so callers must not
// run in parallel.
func useFixedLocalZone(t *testing.T) {
	t.Helper()
	previous := time.Local
	time.Local = time.FixedZone("CET", 3600)
	t.Cleanup(func() { time.Local = previous })
}

// assertRenderedTime checks the value captured by pattern, so a failure names
// the element that rendered in the wrong zone rather than a total count.
func assertRenderedTime(t *testing.T, body, element string, pattern *regexp.Regexp, want string) {
	t.Helper()
	match := pattern.FindStringSubmatch(body)
	if match == nil {
		t.Errorf("%s not found in page", element)
		return
	}
	if got := strings.TrimSpace(match[1]); got != want {
		t.Errorf("%s rendered %q, want local %q", element, got, want)
	}
}

// The task card and the allocation events used to render the task state's
// JSON-decoded UTC times beside events built in the server's local zone, so
// the same instant showed two different clock values.
func TestAllocationTimesShareOneZone(t *testing.T) {
	useFixedLocalZone(t)

	started := time.Date(2024, 12, 20, 19, 50, 9, 0, time.UTC)
	created := started.Add(-10 * time.Second)
	handler := newAllocationBackend(t, "alloc-1", fmt.Sprintf(`{
		"ID":"alloc-1","Namespace":"team-a","JobID":"example","TaskGroup":"web","ClientStatus":"running",
		"CreateTime":%d,
		"TaskStates":{"app":{"State":"running","StartedAt":%q,
			"Events":[{"Type":"Started","Time":%d,"DisplayMessage":"Task started by client"}]}},
		"Job":%s
	}`, created.UnixNano(), started.Format(time.RFC3339Nano), started.UnixNano(), allocationTasksJob))

	body := serveAllocationTaskRequest(t, NewAllocationsHandler(handler), "/ui/allocations/alloc-1/app?namespace=team-a&region=west", false, http.StatusOK)

	const localStart = "Dec 20, 20:50:09"
	for _, element := range []struct {
		name    string
		pattern *regexp.Regexp
		want    string
	}{
		{
			name:    "task card STARTED",
			pattern: regexp.MustCompile(`tracking-wide">Started</div><div[^>]*>([^<]*)</div>`),
			want:    localStart,
		},
		{
			name:    "Recent Events Started entry",
			pattern: regexp.MustCompile(`>Started</span>\s*<span[^>]*>([^<]*)</span>`),
			want:    localStart,
		},
		{
			name:    "Task Started allocation event",
			pattern: regexp.MustCompile(`<div class="shrink-0[^"]*">([^<]*)</div><div class="flex-1"><span[^>]*>Task Started:</span>`),
			want:    localStart,
		},
		{
			name:    "Received allocation event",
			pattern: regexp.MustCompile(`<div class="shrink-0[^"]*">([^<]*)</div><div class="flex-1"><span[^>]*>Received:</span>`),
			want:    "Dec 20, 20:49:59",
		},
	} {
		assertRenderedTime(t, body, element.name, element.pattern, element.want)
	}
	if strings.Contains(body, "Dec 20, 19:50:09") {
		t.Errorf("a UTC time leaked into the page")
	}
}

// The file listing decodes ModTime from JSON as UTC, so without normalisation
// the Files tab showed a different clock value from the rest of the page.
func TestAllocationFileListModTimeUsesLocalZone(t *testing.T) {
	useFixedLocalZone(t)

	handler := newAllocationFileTestHandler(t, nil, "text/plain")
	response := httptest.NewRecorder()
	request := requestWithToken(http.MethodGet, "/ui/allocations/alloc-1/files/list?namespace=team-a&region=west&task=fixture&path=%2Flocal")
	handler.FilesListHandler(response, request, "alloc-1")
	if response.Code != http.StatusOK {
		t.Fatalf("files list status=%d body=%q, want %d", response.Code, response.Body.String(), http.StatusOK)
	}
	body := response.Body.String()

	assertRenderedTime(t, body, "file row modified time",
		regexp.MustCompile(`<span class="w-32 text-right">([^<]*)</span>`), "Dec 20, 20:50")
	if strings.Contains(body, "Dec 20, 19:50") {
		t.Errorf("file row rendered the UTC modified time")
	}
}
