// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Secret Redaction Tests
//
// Project: Wander
//
// Covers replacing a value that contains another or overlaps it, the escaped
// forms a program or a URL may echo a value in, and skipping empty values.
// -------------------------------------------------------------------------------

package redact

import (
	"net/url"
	"testing"

	"github.com/open-wander/wander/ci"
	"github.com/shoenig/test/must"
)

// A value that contains another must be replaced whole, whatever order the
// values come in. Replacing the shorter one first leaves the rest of the
// longer one readable.
func TestString_LongestValueFirst(t *testing.T) {
	ci.Parallel(t)
	msg := "auth failed for eu-west-9f3a7c21 in eu-west (eu)"
	want := "auth failed for [redacted] in [redacted] ([redacted])"
	for _, values := range [][]string{
		{"eu", "eu-west", "eu-west-9f3a7c21"},
		{"eu-west-9f3a7c21", "eu-west", "eu"},
		{"eu-west", "eu", "eu-west-9f3a7c21"},
	} {
		must.Eq(t, want, String(msg, values))
	}
}

// A program may echo a value in an escaped form: JSON-escaped, as when it
// prints its own request, or quoted as Go's %q does. Each form is redacted.
func TestString_EscapedForms(t *testing.T) {
	ci.Parallel(t)
	values := []string{"s3\"cr\x01t\n\\x", "abc"}
	cases := map[string]string{
		"raw":    "bad s3\"cr\x01t\n\\x here",
		"json":   `bad s3\"cr\u0001t\n\\x here`,
		"go":     `bad s3\"cr\x01t\n\\x here`,
		"nested": `bad {"token":"s3\"cr\u0001t\n\\x"} here`,
	}
	for name, msg := range cases {
		t.Run(name, func(t *testing.T) {
			got := String(msg, values)
			must.StrNotContains(t, got, "s3")
			must.StrContains(t, got, Placeholder)
		})
	}
	// A value without anything to escape has one form only.
	must.Eq(t, "x [redacted] y", String("x abc y", values))

	// Non-ASCII written as \u escapes, including a surrogate pair.
	uni := []string{"p\u00e4ss-\U0001F512"}
	must.Eq(t, "bad [redacted]", String(`bad p\u00e4ss-\ud83d\udd12`, uni))
	must.Eq(t, "bad [redacted]", String(`bad p\u00e4ss-\U0001f512`, uni))
}

// Values that overlap without one containing the other, or that sit side by
// side, become one placeholder. Replacing them one after the other leaves the
// end of the second readable.
func TestString_Overlapping(t *testing.T) {
	ci.Parallel(t)
	cases := []struct {
		name   string
		msg    string
		values []string
		want   string
	}{
		{name: "overlap", msg: "x abcdef y", values: []string{"abcd", "cdef"}, want: "x [redacted] y"},
		{name: "overlap reversed", msg: "x abcdef y", values: []string{"cdef", "abcd"}, want: "x [redacted] y"},
		{name: "side by side", msg: "x abcdef y", values: []string{"abc", "def"}, want: "x [redacted] y"},
		{name: "repeated", msg: "aaaa", values: []string{"aaa"}, want: "[redacted]"},
		{name: "placeholder text", msg: "redacted", values: []string{"redacted", "d"}, want: "[redacted]"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			must.Eq(t, tc.want, String(tc.msg, tc.values))
		})
	}
}

// A value in a URL comes back escaped once the URL is parsed and written out:
// as an option set on the query, as part of the source's own query, which is
// decoded first so a plus becomes a space, and as part of the path. Each form
// is redacted.
func TestString_URLForms(t *testing.T) {
	ci.Parallel(t)
	secret := "ab+cd/ef=gh jk"
	u, err := url.Parse("https://example.com/p/" + secret + "?q=" + secret)
	must.NoError(t, err)
	q := u.Query()
	q.Set("opt", secret)
	u.RawQuery = q.Encode()

	got := String("download "+u.String()+" failed", []string{secret})
	must.Eq(t, "download https://example.com/p/[redacted]?opt=[redacted]&q=[redacted] failed", got)

	for _, form := range []string{"ab%2Bcd%2Fef%3Dgh+jk", "ab+cd%2Fef%3Dgh+jk", "ab+cd/ef=gh%20jk", "ab+cd%2Fef=gh%20jk"} {
		must.Eq(t, "x [redacted] y", String("x "+form+" y", []string{secret}))
	}
}

// An empty value is skipped. Replacing it would put the placeholder between
// every character of the text.
func TestString_EmptyValue(t *testing.T) {
	ci.Parallel(t)
	must.Eq(t, "abc", String("abc", []string{""}))
}
