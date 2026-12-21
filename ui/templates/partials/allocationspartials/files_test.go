package allocationspartials

import (
	"context"
	"regexp"
	"strings"
	"testing"
)

// The files endpoint answers the task selector and Refresh with the whole
// tab, so both must swap the element that wraps the whole tab. A smaller
// target nests a second header, task selector and Refresh button inside it.
func TestFilesTabControlsReplaceTheWholeTab(t *testing.T) {
	var out strings.Builder
	props := FilesTabProps{AllocID: "alloc-a", Tasks: []string{"web", "sidecar"}, SelectedTask: "web"}
	if err := FilesTab(props.AllocID, props.Tasks, props.SelectedTask, nil).Render(context.Background(), &out); err != nil {
		t.Fatalf("render files tab: %v", err)
	}
	html := out.String()

	root := regexp.MustCompile(`^\s*<div id="([^"]+)"`).FindStringSubmatch(html)
	if root == nil {
		t.Fatalf("files tab does not start with an element that has an id: %.200s", html)
	}
	controls := regexp.MustCompile(`hx-get="/ui/allocations/alloc-a/files[^"]*"[^>]*`).FindAllString(html, -1)
	if len(controls) != 2 {
		t.Fatalf("found %d files controls, want the task selector and Refresh: %v", len(controls), controls)
	}
	for _, control := range controls {
		if !strings.Contains(control, `hx-target="#`+root[1]+`"`) || !strings.Contains(control, `hx-swap="outerHTML"`) {
			t.Errorf("control does not replace the whole tab #%s: %s", root[1], control)
		}
	}
}

func TestFileNamesWrapAndKeepFullNameInTitle(t *testing.T) {
	name := "application-server-2026-01-01.very-long-name.log"
	for label, entry := range map[string]FileEntry{
		"file": {Name: name},
		"dir":  {Name: name, IsDir: true},
	} {
		var out strings.Builder
		if err := DirectoryListing([]FileEntry{entry}, "alloc-a", "web", 0).Render(context.Background(), &out); err != nil {
			t.Fatalf("%s: render: %v", label, err)
		}
		html := out.String()
		if !strings.Contains(html, `title="`+name+`"`) {
			t.Errorf("%s: name lacks a title attribute", label)
		}
		if !strings.Contains(html, "break-all") {
			t.Errorf("%s: name does not wrap", label)
		}
	}
}
