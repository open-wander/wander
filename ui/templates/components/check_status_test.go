package components

import "testing"

func TestCheckStatusPresentation(t *testing.T) {
	for _, test := range []struct{ status, label, variant string }{
		{"success", "Healthy", "success"},
		{"failure", "Unhealthy", "error"},
		{"pending", "Pending", "warning"},
		{"odd", "odd", "neutral"},
	} {
		if got := CheckStatusLabel(test.status); got != test.label {
			t.Errorf("label(%q) = %q, want %q", test.status, got, test.label)
		}
		if got := CheckStatusVariant(test.status); got != test.variant {
			t.Errorf("variant(%q) = %q, want %q", test.status, got, test.variant)
		}
	}
}
