// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Secret Redaction
//
// Project: Wander
//
// Replaces secret values in text shown to a user, such as an error from a
// plugin or a remote API. A value is also replaced in the escaped forms it
// takes when the text quotes it as JSON or as Go's %q does, or when it sits in
// a URL that was parsed and written out again, so a program that echoes its
// own request cannot leak it that way.
// -------------------------------------------------------------------------------

package redact

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf16"
)

// Placeholder is the text that replaces each secret value.
const Placeholder = "[redacted]"

// String replaces every non-empty value in s, in its raw form and in each
// escaped form. Every match is found in the original text before anything is
// replaced, and matches that touch or overlap become one placeholder, so no
// part of a value is left readable, whatever the values have in common.
func String(s string, values []string) string {
	covered := make([]bool, len(s))
	found := false
	seen := make(map[string]bool)
	for _, v := range values {
		if v == "" {
			continue
		}
		for _, f := range escapedForms(v) {
			if f == "" || seen[f] {
				continue
			}
			seen[f] = true
			for i := strings.Index(s, f); i >= 0; {
				for j := i; j < i+len(f); j++ {
					covered[j] = true
				}
				found = true
				next := strings.Index(s[i+1:], f)
				if next < 0 {
					break
				}
				i += 1 + next
			}
		}
	}
	if !found {
		return s
	}

	var b strings.Builder
	for i := 0; i < len(s); {
		if !covered[i] {
			b.WriteByte(s[i])
			i++
			continue
		}
		b.WriteString(Placeholder)
		for i < len(s) && covered[i] {
			i++
		}
	}
	return b.String()
}

// escapedForms returns v and the forms it takes inside a quoted string when a
// program prints it as JSON (with and without HTML escaping, and with every
// non-ASCII character escaped, as Python's json.dumps does by default) or as
// Go's %q and %+q do. The surrounding quotes are not part of a form. It adds
// the forms v takes in a URL.
func escapedForms(v string) []string {
	forms := []string{v}
	for _, html := range []bool{false, true} {
		var b bytes.Buffer
		enc := json.NewEncoder(&b)
		enc.SetEscapeHTML(html)
		if enc.Encode(v) == nil {
			forms = append(forms, unquote(strings.TrimSuffix(b.String(), "\n")))
		}
	}
	forms = append(forms, unquote(jsonASCII(v)), unquote(strconv.Quote(v)), unquote(strconv.QuoteToASCII(v)))
	return append(forms, urlForms(v)...)
}

// urlForms returns the forms v takes once a URL holding it is parsed and
// written out again: escaped as a query value, a path, a path segment, a
// fragment, a user name or a password. Parsing first decodes the escapes the
// value already holds, and in a query turns a plus into a space, so each form
// is also taken of the decoded value, and the decoded value is a form itself.
func urlForms(v string) []string {
	raw := []string{v}
	if un, err := url.QueryUnescape(v); err == nil {
		raw = append(raw, un)
	}
	if un, err := url.PathUnescape(v); err == nil {
		raw = append(raw, un)
	}

	var forms []string
	for _, r := range raw {
		forms = append(forms,
			r,
			url.QueryEscape(r),
			url.PathEscape(r),
			(&url.URL{Path: r}).EscapedPath(),
			(&url.URL{Fragment: r}).EscapedFragment(),
			url.User(r).String(),
			strings.TrimPrefix(url.UserPassword("", r).String(), ":"),
		)
	}
	return forms
}

// jsonASCII is the JSON string for v with every character outside printable
// ASCII written as \uXXXX, using surrogate pairs above U+FFFF.
func jsonASCII(v string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range v {
		switch {
		case r == '"' || r == '\\':
			b.WriteByte('\\')
			b.WriteRune(r)
		case r == '\n':
			b.WriteString(`\n`)
		case r == '\r':
			b.WriteString(`\r`)
		case r == '\t':
			b.WriteString(`\t`)
		case r >= 0x20 && r < 0x7f:
			b.WriteRune(r)
		case r > 0xffff:
			r1, r2 := utf16.EncodeRune(r)
			fmt.Fprintf(&b, `\u%04x\u%04x`, r1, r2)
		default:
			fmt.Fprintf(&b, `\u%04x`, r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// unquote drops the surrounding double quotes of a quoted string, leaving the
// escaped text between them as it is.
func unquote(q string) string {
	return strings.TrimSuffix(strings.TrimPrefix(q, `"`), `"`)
}
