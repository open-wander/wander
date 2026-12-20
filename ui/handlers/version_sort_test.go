package handlers

import (
	"slices"
	"testing"
)

func TestCompareWanderVersions(t *testing.T) {
	tests := []struct {
		name string
		a, b string
		want int
	}{
		{"numeric not text", "0.9.0", "0.10.0", -1},
		{"numeric not text reversed", "0.10.0", "0.9.0", 1},
		{"prerelease before release", "0.3.0-dev", "0.3.0", -1},
		{"v prefix", "v0.2.0", "0.10.0", -1},
		{"equal", "0.3.0", "0.3.0", 0},
		{"unknown after version", "unknown", "0.3.0", 1},
		{"version before unknown", "0.3.0", "unknown", -1},
		{"empty after version", "", "0.3.0", 1},
		{"unknown after unparseable", "unknown", "zzz", 1},
		{"unparseable after parseable", "abc", "0.1.0", 1},
		{"parseable before unparseable", "0.1.0", "abc", -1},
		{"unparseable text order", "abc", "abd", -1},
		{"metadata tie-break", "0.3.0+a", "0.3.0+b", -1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := compareWanderVersions(tt.a, tt.b); got != tt.want {
				t.Fatalf("compareWanderVersions(%q, %q) = %d, want %d", tt.a, tt.b, got, tt.want)
			}
		})
	}
}

func TestSortedVersionSetValues(t *testing.T) {
	set := map[string]struct{}{"0.10.0": {}, "0.9.0": {}, "unknown": {}, "0.3.0-dev": {}, "0.3.0": {}, "junk": {}}
	got := sortedVersionSetValues(set)
	want := []string{"0.3.0-dev", "0.3.0", "0.9.0", "0.10.0", "junk", "unknown"}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q, want %q", got, want)
	}
}
