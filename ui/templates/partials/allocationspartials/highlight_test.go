// SPDX-License-Identifier: MPL-2.0

package allocationspartials

import (
	"crypto/sha256"
	"encoding/hex"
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
	"json":  "9d46d22c9797348499405cf2adc3acbb5bdea9cd6e3b3e9f3dce2d9245c58c38",
	"hcl":   "354248fe3f4df1b35a7a35e57d35b8496eaf0f480f2efae86a966bbfc96541a7",
	"shell": "2e9ec1bceefbfc7113eab8ffe2124eaafcf36ad609d6cf21b072614fdd74819a",
	"log":   "0146abc8d5f780e9f6824b52ec486c917fd4cb13352a88771af08de62a4dc8d7",
	"text":  "8cac2f00f8bcca4b43d69827d3a9057960a6b9a7b0f083d6eb3e32c4fd99665a",
}

// A negative number must be consumed, not matched again and again.
func TestHighlightContent_HCLNegativeNumber(t *testing.T) {
	must.Eq(t, `<span class="cm-identifier">a</span> <span class="cm-punctuation">=</span> <span class="cm-number">-1</span>`,
		highlightContent("a = -1", "hcl"))
}
