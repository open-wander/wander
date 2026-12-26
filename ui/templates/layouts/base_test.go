package layouts

import (
	"context"
	"strings"
	"testing"

	"github.com/a-h/templ"
)

func TestBaseLayoutExposesResolvedSelectionToScopeHelper(t *testing.T) {
	var output strings.Builder
	err := BaseLayout(BaseLayoutProps{
		Title:            "Scoped page",
		CurrentNamespace: `team-a`,
		CurrentRegion:    `region-a`,
	}, templ.NopComponent).Render(context.Background(), &output)
	if err != nil {
		t.Fatalf("render base layout: %v", err)
	}

	html := output.String()
	for _, expected := range []string{
		`data-wander-namespace="team-a"`,
		`data-wander-region="region-a"`,
		`<link rel="icon" type="image/svg+xml" href="/ui/static/favicon.svg">`,
		`src="/ui/static/js/theme.js"`,
		`src="/ui/static/js/selection-scope.js"`,
		`src="/ui/static/js/keyboard-shortcuts.js"`,
		`data-keyboard-shortcuts-dialog`,
	} {
		if !strings.Contains(html, expected) {
			t.Errorf("rendered layout missing %s", expected)
		}
	}

	themeScript := strings.Index(html, `src="/ui/static/js/theme.js"`)
	stylesheet := strings.Index(html, `href="/ui/static/css/output.css"`)
	if themeScript < 0 || stylesheet < 0 || themeScript > stylesheet {
		t.Errorf("theme bootstrap must load before the application stylesheet")
	}
}

// Pages can show secrets, so htmx must not keep copies of them in the browser's
// storage. Going back then loads the page from the server again.
func TestBaseLayoutKeepsNoHTMXHistory(t *testing.T) {
	var output strings.Builder
	err := BaseLayout(BaseLayoutProps{Title: "Page"}, templ.NopComponent).Render(context.Background(), &output)
	if err != nil {
		t.Fatalf("render base layout: %v", err)
	}
	for _, expected := range []string{`"historyCacheSize":0`, `"refreshOnHistoryMiss":true`} {
		if !strings.Contains(output.String(), expected) {
			t.Errorf("rendered layout missing %s", expected)
		}
	}
}
