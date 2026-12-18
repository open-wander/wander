package allocationspartials

import (
	"context"
	"strings"
	"testing"
)

func TestExecLauncher(t *testing.T) {
	web := ExecTarget{
		TaskGroup: "web", Task: "app", AllocID: "alloc-a", AllocShortID: "alloc-a", AllocName: "example.web[0]", NodeName: "node-a",
		URL: "/ui/allocations/alloc-a/exec?namespace=team-a&task=app",
	}
	hostile := ExecTarget{
		TaskGroup: "<g>", Task: `<script>alert(1)</script>`, AllocID: "alloc-b", AllocShortID: "alloc-b", AllocName: "example.web[1]", NodeName: "node-b",
		URL: "/ui/allocations/alloc-b/exec?task=%3Cscript%3E",
	}

	tests := []struct {
		name       string
		targets    []ExecTarget
		wantEmpty  bool
		contains   []string
		notContain []string
	}{
		{
			name:      "no target renders nothing",
			targets:   nil,
			wantEmpty: true,
		},
		{
			name:       "one target links straight to the allocation exec tab",
			targets:    []ExecTarget{web},
			contains:   []string{`data-exec-launch`, `href="/ui/allocations/alloc-a/exec?namespace=team-a&amp;task=app"`, ">Exec<"},
			notContain: []string{`x-data="modal()"`},
		},
		{
			name:    "several targets open a chooser listing task group, task and allocation",
			targets: []ExecTarget{web, hostile},
			contains: []string{
				`x-data="modal()"`, `data-exec-launcher`, `@click="open"`,
				`data-exec-target`, "example.web[0]", "node-a", "alloc-a",
				`href="/ui/allocations/alloc-a/exec?namespace=team-a&amp;task=app"`,
				"&lt;script&gt;alert(1)&lt;/script&gt;", "&lt;g&gt;",
			},
			notContain: []string{"<script>alert(1)</script>"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var output strings.Builder
			if err := ExecLauncher(test.targets).Render(context.Background(), &output); err != nil {
				t.Fatalf("render exec launcher: %v", err)
			}
			html := output.String()
			if test.wantEmpty {
				if strings.TrimSpace(html) != "" {
					t.Fatalf("expected no output, got %s", html)
				}
				return
			}
			for _, want := range test.contains {
				if !strings.Contains(html, want) {
					t.Errorf("exec launcher is missing %q: %s", want, html)
				}
			}
			for _, unwanted := range test.notContain {
				if strings.Contains(html, unwanted) {
					t.Errorf("exec launcher unexpectedly contains %q", unwanted)
				}
			}
		})
	}
}
