package components

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// alpineHandlerAttribute matches Alpine event handlers and x-init/x-effect,
// with a quoted value or a templ expression, at the start of an attribute.
var alpineHandlerAttribute = regexp.MustCompile(`(?:^|\s)(@[\w:.-]+|x-on:[\w:.-]+|x-init|x-effect)=("[^"]*"|\{[^}\n]*\})`)

// The UI loads the CSP build of Alpine, which evaluates one expression per
// attribute. A statement list such as "a = 1; b = true" fails to parse when
// the handler first runs, so the control silently does nothing. Handlers
// that need more than one step belong in a method of an Alpine.data
// component.
func TestTemplatesUseSingleExpressionAlpineHandlers(t *testing.T) {
	root := filepath.Join("..")
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".templ") {
			return err
		}
		source, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		for number, line := range strings.Split(string(source), "\n") {
			for _, match := range alpineHandlerAttribute.FindAllStringSubmatch(line, -1) {
				if strings.Contains(match[2], ";") {
					t.Errorf("%s:%d: %s runs a statement list the CSP build cannot parse: %s", path, number+1, match[1], match[2])
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk templates: %v", err)
	}
}
