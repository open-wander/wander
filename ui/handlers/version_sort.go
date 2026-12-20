package handlers

import (
	"slices"
	"strings"

	"github.com/hashicorp/go-version"

	"github.com/open-wander/wander/ui/templates/components"
)

func isUnknownWanderVersion(s string) bool {
	return s == "" || s == components.UnknownWanderVersion
}

// compareWanderVersions orders versions ascending: parseable versions by
// release order, then unparseable strings by text, then unknown or empty.
// Keeping each tier separate preserves a strict weak ordering.
func compareWanderVersions(a, b string) int {
	ua, ub := isUnknownWanderVersion(a), isUnknownWanderVersion(b)
	switch {
	case ua && ub:
		return 0
	case ua:
		return 1
	case ub:
		return -1
	}
	va, errA := version.NewVersion(a)
	vb, errB := version.NewVersion(b)
	switch {
	case errA == nil && errB == nil:
		if c := va.Compare(vb); c != 0 {
			return c
		}
		// Compare ignores build metadata; fall back to text for a stable order.
		return strings.Compare(a, b)
	case errA == nil:
		return -1
	case errB == nil:
		return 1
	}
	return strings.Compare(a, b)
}

// compareWanderVersionsDirected applies the direction while keeping unknown
// versions last either way.
func compareWanderVersionsDirected(a, b string, desc bool) int {
	ua, ub := isUnknownWanderVersion(a), isUnknownWanderVersion(b)
	if ua != ub || !desc {
		return compareWanderVersions(a, b)
	}
	return -compareWanderVersions(a, b)
}

// sortedVersionSetValues returns the set's values in version order.
func sortedVersionSetValues(set map[string]struct{}) []string {
	values := make([]string, 0, len(set))
	for v := range set {
		values = append(values, v)
	}
	slices.SortFunc(values, compareWanderVersions)
	return values
}
