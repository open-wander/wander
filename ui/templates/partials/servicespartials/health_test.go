package servicespartials

import (
	"bytes"
	"context"
	"strings"
	"testing"
)

func TestAggregateHealth(t *testing.T) {
	for _, test := range []struct {
		name       string
		instances  []ServiceHealth
		wantState  string
		wantUnread int
	}{
		{"empty", nil, HealthNone, 0},
		{"all healthy", []ServiceHealth{{State: HealthSuccess, Healthy: 1, Total: 1}, {State: HealthSuccess, Healthy: 2, Total: 2}}, HealthSuccess, 0},
		{"failure wins over pending", []ServiceHealth{{State: HealthPending, Total: 1}, {State: HealthFailure, Total: 1}, {State: HealthSuccess, Healthy: 1, Total: 1}}, HealthFailure, 0},
		{"pending wins over success", []ServiceHealth{{State: HealthSuccess, Healthy: 1, Total: 1}, {State: HealthPending, Total: 1}}, HealthPending, 0},
		{"unreadable outranks success", []ServiceHealth{{State: HealthSuccess, Healthy: 1, Total: 1}, {State: HealthDenied}, {State: HealthUnavailable}}, HealthDenied, 2},
		{"no checks only", []ServiceHealth{{State: HealthNone}}, HealthNone, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			got := AggregateHealth(test.instances)
			if got.State != test.wantState || got.Unreadable != test.wantUnread {
				t.Fatalf("got %+v, want state %q unreadable %d", got, test.wantState, test.wantUnread)
			}
		})
	}
}

func TestInstanceHealthCell(t *testing.T) {
	for _, test := range []struct {
		health ServiceHealth
		want   []string
	}{
		{ServiceHealth{State: HealthSuccess, Healthy: 2, Total: 2}, []string{`data-check-summary="success"`, "Healthy", "2/2 healthy"}},
		{ServiceHealth{State: HealthFailure, Healthy: 1, Total: 2}, []string{`data-check-summary="failure"`, "Unhealthy", "1/2 healthy"}},
		{ServiceHealth{State: HealthNone}, []string{`data-check-summary="none"`, "No checks"}},
		{ServiceHealth{State: HealthDenied}, []string{`data-check-summary="denied"`, "Denied"}},
		{ServiceHealth{State: HealthUnknown}, []string{"Open allocation for health"}},
	} {
		var out bytes.Buffer
		if err := InstanceHealthCell("alloc-1", "default", "", test.health).Render(context.Background(), &out); err != nil {
			t.Fatal(err)
		}
		for _, want := range test.want {
			if !strings.Contains(out.String(), want) {
				t.Errorf("%s: missing %q in %s", test.health.State, want, out.String())
			}
		}
	}
}

func TestInstanceHealthCellLink(t *testing.T) {
	for _, test := range []struct {
		name      string
		allocID   string
		namespace string
		region    string
		want      []string
		reject    []string
	}{
		{
			name: "scoped to namespace and region", allocID: "alloc-1", namespace: "team-b", region: "eu",
			want: []string{`href="/ui/allocations/alloc-1?namespace=team-b&amp;region=eu"`},
		},
		{
			name: "namespace only", allocID: "alloc-1", namespace: "default",
			want: []string{`href="/ui/allocations/alloc-1?namespace=default"`},
		},
		{
			name: "no allocation renders plain text", namespace: "default", region: "eu",
			want:   []string{`data-check-summary="unknown"`, "Unknown"},
			reject: []string{"href=", "<a", "Open allocation for health"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			var out bytes.Buffer
			if err := InstanceHealthCell(test.allocID, test.namespace, test.region, ServiceHealth{State: HealthUnknown}).Render(context.Background(), &out); err != nil {
				t.Fatal(err)
			}
			for _, want := range test.want {
				if !strings.Contains(out.String(), want) {
					t.Errorf("missing %q in %s", want, out.String())
				}
			}
			for _, reject := range test.reject {
				if strings.Contains(out.String(), reject) {
					t.Errorf("unexpected %q in %s", reject, out.String())
				}
			}
		})
	}
}
