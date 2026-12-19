// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package migrate

import (
	"testing"

	"github.com/shoenig/test/must"
)

func TestPrintable(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"plain", "team/web-1", "team/web-1"},
		{"non-ascii letters", "café/日本", "café/日本"},
		{"escape sequence", "web\x1b[2K\x1b[1Gcreated", `web\x1b[2K\x1b[1Gcreated`},
		{"newline and carriage return", "a\nfake line\rb", `a\x0afake line\x0db`},
		{"tab and delete", "a\tb\x7f", `a\x09b\x7f`},
		{"c1 control", "a\u009bb", `a\u009bb`},
		{"bidi override", "evil\u202egnp.exe", `evil\u202egnp.exe`},
		{"line separator", "a\u2028b", `a\u2028b`},
		{"invalid utf-8", "a\xffb", `a\xffb`},
		{"empty", "", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			must.Eq(t, tc.want, Printable(tc.in))
		})
	}
}
