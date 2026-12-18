package allocationspartials

import (
	"context"
	"strings"
	"testing"
)

func TestExecTabReliesOnAlpineInitLifecycle(t *testing.T) {
	var output strings.Builder
	if err := ExecTabContent(ExecTabProps{
		AllocID:      "allocation-id",
		Tasks:        []string{"web"},
		SelectedTask: "web",
		Command:      "/bin/sh",
	}).Render(context.Background(), &output); err != nil {
		t.Fatalf("render exec tab: %v", err)
	}

	html := output.String()
	if !strings.Contains(html, `x-data="execTerminal(`) {
		t.Fatalf("exec tab is missing its Alpine component: %s", html)
	}
	if strings.Contains(html, `x-init="init()"`) {
		t.Fatal("exec tab must not invoke init explicitly; Alpine invokes object init methods automatically")
	}
	for _, contract := range []string{
		`connectionState === 'complete'`,
		`x-text="connectionMessage()"`,
		`data-exec-completion`,
		`data-exec-exit-code`,
	} {
		if !strings.Contains(html, contract) {
			t.Fatalf("exec tab is missing lifecycle contract %q: %s", contract, html)
		}
	}
}

func TestExecTerminalDataQuotesArgumentsAsJavaScriptStrings(t *testing.T) {
	cases := []struct {
		name  string
		props ExecTabProps
		want  string
	}{
		{
			name:  "defaults to the first task and /bin/sh",
			props: ExecTabProps{AllocID: "alloc-1", Tasks: []string{"web", "db"}},
			want:  `execTerminal("alloc-1", "web", "/bin/sh")`,
		},
		{
			name:  "a quote in the task stays inside the string",
			props: ExecTabProps{AllocID: "alloc-1", SelectedTask: `x', $dispatch('pwn'), '`},
			want:  `execTerminal("alloc-1", "x', $dispatch('pwn'), '", "/bin/sh")`,
		},
		{
			name:  "a quote in the command stays inside the string",
			props: ExecTabProps{AllocID: "alloc-1", SelectedTask: "web", Command: `sh -c 'echo "hi"'`},
			want:  `execTerminal("alloc-1", "web", "sh -c 'echo \"hi\"'")`,
		},
		{
			name:  "markup is escaped",
			props: ExecTabProps{AllocID: "alloc-1", SelectedTask: "web", Command: `</div><script>`},
			want:  `execTerminal("alloc-1", "web", "\u003c/div\u003e\u003cscript\u003e")`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := execTerminalData(tc.props); got != tc.want {
				t.Fatalf("execTerminalData() = %s, want %s", got, tc.want)
			}
		})
	}
}
