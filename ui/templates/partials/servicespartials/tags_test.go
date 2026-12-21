package servicespartials

import (
	"context"
	"strings"
	"testing"
)

func TestTagsTextWrapsAndKeepsTitle(t *testing.T) {
	var out strings.Builder
	if err := tagsText([]string{"traefik.enable=true", "urlprefix-/long"}).Render(context.Background(), &out); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"whitespace-normal", "wrap-anywhere", `title="traefik.enable=true, urlprefix-/long"`} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in %s", want, out.String())
		}
	}
}
