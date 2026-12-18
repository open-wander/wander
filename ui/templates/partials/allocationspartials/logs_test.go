package allocationspartials

import (
	"bytes"
	"context"
	"regexp"
	"testing"
)

func TestLogsTabExposesInheritedNavigationAndWrappingControls(t *testing.T) {
	var output bytes.Buffer
	props := LogsTabProps{AllocID: "alloc-1", Tasks: []string{"web"}, SelectedTask: "web", LogType: "stdout"}
	if err := LogsTabContent(props).Render(context.Background(), &output); err != nil {
		t.Fatalf("render logs tab: %v", err)
	}

	html := output.String()
	contract := regexp.MustCompile(`(?s)data-log-action="head".*data-log-action="live".*data-log-action="tail".*data-log-wrap-toggle.*data-log-pause.*data-log-clear.*data-log-download.*data-log-buffered-count.*data-log-line`)
	if !contract.MatchString(html) {
		t.Fatalf("rendered logs tab is missing navigation or wrapping controls: %s", html)
	}
	wrapping := regexp.MustCompile(`(?s)'whitespace-pre-wrap break-all': wrapLines.*'whitespace-pre': !wrapLines`)
	if !wrapping.MatchString(html) {
		t.Fatalf("rendered log lines do not switch wrapping classes: %s", html)
	}
}

func TestLogViewerDataQuotesArgumentsAsJavaScriptStrings(t *testing.T) {
	cases := []struct {
		name  string
		props LogsTabProps
		want  string
	}{
		{
			name:  "plain names",
			props: LogsTabProps{AllocID: "alloc-1", Tasks: []string{"web"}, LogType: "stderr"},
			want:  `logViewer("alloc-1", "web", "stderr")`,
		},
		{
			name:  "a quote in a task name stays inside the string",
			props: LogsTabProps{AllocID: "alloc-1", SelectedTask: `x');alert(1);('`},
			want:  `logViewer("alloc-1", "x');alert(1);('", "stdout")`,
		},
		{
			name:  "double quotes and markup are escaped",
			props: LogsTabProps{AllocID: `a"b`, SelectedTask: `<script>`},
			want:  `logViewer("a\"b", "\u003cscript\u003e", "stdout")`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := logViewerData(tc.props); got != tc.want {
				t.Fatalf("logViewerData() = %s, want %s", got, tc.want)
			}
		})
	}
}
