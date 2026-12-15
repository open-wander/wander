// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package markdown

import (
	"strings"
	"testing"
)

func TestRenderProduces(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want string
	}{
		{"heading", "# H", "<h1>H</h1>"},
		{"emphasis", "**b** and *i*", "<strong>b</strong>"},
		{"italic", "*i*", "<em>i</em>"},
		{"list", "- a\n- b", "<li>a</li>"},
		{"code span", "use `x`", "<code>x</code>"},
		{"table", "| a | b |\n|---|---|\n| 1 | 2 |", "<table>"},
		{"strikethrough", "~~gone~~", "<del>gone</del>"},
		{"autolink", "see https://example.com now", `<a href="https://example.com"`},
		{"www autolink", "see www.example.com now", `<a href="http://www.example.com"`},
		{"mailto", "[m](mailto:a@example.com)", `href="mailto:a@example.com"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Render(tt.src)
			if !strings.Contains(got, tt.want) {
				t.Fatalf("Render(%q) = %q, want it to contain %q", tt.src, got, tt.want)
			}
		})
	}
}

func TestRenderNeutralisesActiveContent(t *testing.T) {
	tests := []struct {
		name      string
		src       string
		forbidden []string
	}{
		{"script", "<script>alert(1)</script>", []string{"<script", "alert(1)</script"}},
		{"img onerror", "<img src=x onerror=alert(1)>", []string{"<img", "onerror"}},
		{"iframe", "<iframe src=\"https://example.com\"></iframe>", []string{"<iframe"}},
		{"mixed case script", "<ScRiPt>alert(1)</sCrIpT>", []string{"<script"}},
		{"javascript link", "[x](javascript:alert(1))", []string{"javascript:", "href"}},
		{"mixed case javascript link", "[x](JavaScript:alert(1))", []string{"javascript:", "href"}},
		{"data link", "[x](data:text/html,<b>x</b>)", []string{"data:", "href"}},
		{"vbscript link", "[x](vbscript:msgbox(1))", []string{"vbscript:", "href"}},
		{"javascript image", "![i](javascript:alert(1))", []string{"javascript:", "src="}},
		{"data image", "![i](data:image/png;base64,AAAA)", []string{"data:", "src="}},
		{"relative link", "[x](/v1/acl)", []string{"href"}},
		{"protocol relative link", "[x](//evil.example/a)", []string{"href"}},
		{"heading has no id", "# Title", []string{"id="}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := strings.ToLower(Render(tt.src))
			for _, bad := range tt.forbidden {
				if strings.Contains(got, bad) {
					t.Fatalf("Render(%q) = %q, must not contain %q", tt.src, got, bad)
				}
			}
		})
	}
}

func TestRenderLinkRel(t *testing.T) {
	got := Render("[docs](https://example.com/docs)")
	for _, token := range []string{"noopener", "noreferrer", "nofollow", `target="_blank"`} {
		if !strings.Contains(got, token) {
			t.Fatalf("Render link = %q, want it to contain %q", got, token)
		}
	}
}

func TestRenderEmpty(t *testing.T) {
	for _, src := range []string{"", "   \n"} {
		if got := strings.TrimSpace(Render(src)); got != "" {
			t.Fatalf("Render(%q) = %q, want empty", src, got)
		}
	}
}
