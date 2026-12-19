package components

import (
	"context"
	"strings"
	"testing"
)

func TestWanderVersionOrUnknown(t *testing.T) {
	for _, test := range []struct {
		version string
		want    string
	}{
		{version: "0.3.0", want: "0.3.0"},
		{version: "", want: UnknownWanderVersion},
	} {
		if got := WanderVersionOrUnknown(test.version); got != test.want {
			t.Errorf("WanderVersionOrUnknown(%q) = %q, want %q", test.version, got, test.want)
		}
	}
}

func TestWanderVersionValue(t *testing.T) {
	for _, test := range []struct {
		name      string
		version   string
		wantText  string
		wantMuted bool
	}{
		{name: "release", version: "0.3.0", wantText: `<span class="font-mono">0.3.0</span>`},
		{name: "unknown", version: UnknownWanderVersion, wantText: `title="This server does not report its Wander version">unknown</span>`, wantMuted: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			var out strings.Builder
			if err := WanderVersionValue(test.version, "server", "font-mono").Render(context.Background(), &out); err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(out.String(), test.wantText) {
				t.Errorf("rendered %q, want it to contain %q", out.String(), test.wantText)
			}
			if got := strings.Contains(out.String(), "italic"); got != test.wantMuted {
				t.Errorf("muted = %t, want %t: %q", got, test.wantMuted, out.String())
			}
		})
	}
}
