package components

import "testing"

func TestSidebarSectionFor(t *testing.T) {
	for _, test := range []struct {
		path      string
		wantLabel string
		wantPath  string
		wantOK    bool
	}{
		{path: "/ui/jobs", wantLabel: "Jobs", wantPath: "/ui/jobs", wantOK: true},
		{path: "/ui/jobs/web/allocations", wantLabel: "Jobs", wantPath: "/ui/jobs", wantOK: true},
		{path: "/ui/clients/abc", wantLabel: "Clients", wantPath: "/ui/clients", wantOK: true},
		{path: "/ui/", wantOK: false},
		{path: "/elsewhere", wantOK: false},
	} {
		t.Run(test.path, func(t *testing.T) {
			label, path, ok := SidebarSectionFor(test.path)
			if ok != test.wantOK || label != test.wantLabel || path != test.wantPath {
				t.Errorf("SidebarSectionFor(%q) = %q, %q, %v; want %q, %q, %v",
					test.path, label, path, ok, test.wantLabel, test.wantPath, test.wantOK)
			}
		})
	}
}
