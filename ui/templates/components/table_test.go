package components

import (
	"context"
	"strings"
	"testing"
)

func TestTableSortHeaderWrapsOnlyWhenCompact(t *testing.T) {
	for _, test := range []struct {
		name     string
		compact  bool
		wantWrap bool
	}{
		{name: "compact", compact: true, wantWrap: true},
		{name: "regular", compact: false, wantWrap: false},
	} {
		t.Run(test.name, func(t *testing.T) {
			var body strings.Builder
			err := Table(TableProps{
				Columns: []Column{{Key: "version", Label: "Version", Sortable: true}},
				Compact: test.compact,
				SortURL: "/ui/clients",
			}).Render(context.Background(), &body)
			if err != nil {
				t.Fatalf("render table: %v", err)
			}
			html := body.String()
			if got := strings.Contains(html, "flex-wrap"); got != test.wantWrap {
				t.Errorf("sort header wraps = %t, want %t: %s", got, test.wantWrap, html)
			}
			if got := strings.Contains(html, "table-compact"); got != test.compact {
				t.Errorf("table-compact class = %t, want %t", got, test.compact)
			}
		})
	}
}
