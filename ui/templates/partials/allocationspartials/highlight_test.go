// SPDX-License-Identifier: MPL-2.0

package allocationspartials

import (
	"crypto/sha256"
	"encoding/hex"
	"html"
	"regexp"
	"strings"
	"testing"

	"github.com/shoenig/test/must"
)

const highlightSample = "#!/bin/sh\n# comment\n/* block */ // line\n{\"k\": \"v\\\"\", \"n\": -1.5e+3, \"b\": [true, false, null]}\n" +
	"job \"x\" { env = 1 } ${A} $(b (c)) $d 'q' | & ; < > é \xff\n" +
	"2024-01-26T10:00:00 plain\n[ts] rest\nERROR x\nwarn y\nInfo z\nTRACE t"

// The output must not change while the way it is built does.
func TestHighlightContent_Output(t *testing.T) {
	for language := range highlightSums {
		t.Run(language, func(t *testing.T) {
			sum := sha256.Sum256([]byte(highlightContent(highlightSample, language)))
			must.Eq(t, highlightSums[language], hex.EncodeToString(sum[:]))
		})
	}
}

// A preview holds up to 50,000 bytes chosen by the workload, so the work must
// grow linearly: building by concatenation allocates once per byte or more.
func TestHighlightContent_Linear(t *testing.T) {
	cases := map[string]string{
		"json":  strings.Repeat("\"a\" ", 12_000),
		"hcl":   strings.Repeat(" ", 50_000),
		"shell": strings.Repeat(" ", 50_000),
		"log":   strings.Repeat("x", 50_000),
		"text":  strings.Repeat("x", 50_000),
	}
	for language, content := range cases {
		t.Run(language, func(t *testing.T) {
			allocs := testing.AllocsPerRun(1, func() { highlightContent(content, language) })
			must.Less(t, 30_000, allocs)
		})
	}
}

var highlightSums = map[string]string{
	"json":  "99d8a80b12206c805d48182a8e35dea91df5150403bef578a81881f668207871",
	"hcl":   "47e4c3d77fc5f6df520d6aeefa933c6376414ee5e9d86ab5280a4677e427907d",
	"shell": "9d9547723a4306fe524986dc85f3c04259089ffdc29a95dd134a5c51bb23a3e5",
	"log":   "0146abc8d5f780e9f6824b52ec486c917fd4cb13352a88771af08de62a4dc8d7",
	"text":  "8cac2f00f8bcca4b43d69827d3a9057960a6b9a7b0f083d6eb3e32c4fd99665a",
}

// A negative number must be consumed, not matched again and again.
func TestHighlightContent_HCLNegativeNumber(t *testing.T) {
	must.Eq(t, `<span class="cm-identifier">a</span> <span class="cm-punctuation">=</span> <span class="cm-number">-1</span>`,
		highlightContent("a = -1", "hcl"))
}

func TestHighlightContent_Strings(t *testing.T) {
	cases := []struct{ language, content, want string }{
		{"json", `{"k": "v"}`, `<span class="cm-punctuation">{</span><span class="cm-attribute">&quot;k&quot;</span>` +
			`<span class="cm-punctuation">:</span> <span class="cm-string">&quot;v&quot;</span><span class="cm-punctuation">}</span>`},
		{"hcl", `name = "a"`, `<span class="cm-identifier">name</span> <span class="cm-punctuation">=</span> ` +
			`<span class="cm-string">&quot;a&quot;</span>`},
		{"shell", `echo 'a' > b`, `<span class="cm-keyword">echo</span> <span class="cm-string">&#39;a&#39;</span> ` +
			`<span class="cm-operator">&gt;</span> <span class="cm-identifier">b</span>`},
		{"hcl", "é", "é"},
	}
	for _, tc := range cases {
		must.Eq(t, tc.want, highlightContent(tc.content, tc.language))
	}
}

var highlightSpan = regexp.MustCompile(`<span class="cm-[a-z-]+">|</span>`)

// FuzzHighlightContent checks that a preview never holds markup from the file and
// never loses text. The page writes the result as it is.
func FuzzHighlightContent(f *testing.F) {
	for _, seed := range []string{highlightSample, `<script>alert("x")</script>`, `"<b>\`, `"\é`, `'<i>`, `${<b>}`,
		`$(<b>`, `# <b>`, `/* <b>`, "/*é", `<span class="cm-string">`, `&lt;b&gt;`, "日本語 \"語\" 1é"} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, content string) {
		for language := range highlightSums {
			text := highlightSpan.ReplaceAllString(highlightContent(content, language), "")
			if strings.ContainsAny(text, `<>"'`) {
				t.Fatalf("%s: unescaped markup in %q", language, text)
			}
			// Bytes that are not UTF-8 are shown as the replacement character.
			if want := string([]rune(content)); html.UnescapeString(text) != want {
				t.Fatalf("%s: got text %q, want %q", language, html.UnescapeString(text), want)
			}
		}
	})
}
