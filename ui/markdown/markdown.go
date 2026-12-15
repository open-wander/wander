// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

// Package markdown renders user-supplied GitHub Flavored Markdown to HTML that
// is safe to place in a page.
package markdown

import (
	"bytes"

	"github.com/microcosm-cc/bluemonday"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/extension"
)

// Raw HTML stays disabled and heading ids and attribute syntax are left off,
// so authors cannot inject elements or ids that collide with the page's own.
var converter = goldmark.New(goldmark.WithExtensions(extension.GFM))

// Relative URLs are refused so a description cannot link to same-origin
// routes of the UI or the HTTP API.
var policy = newPolicy()

func newPolicy() *bluemonday.Policy {
	p := bluemonday.UGCPolicy()
	p.AllowURLSchemes("http", "https", "mailto")
	p.RequireParseableURLs(true)
	p.AllowRelativeURLs(false)
	p.RequireNoFollowOnLinks(true)
	p.RequireNoReferrerOnLinks(true)
	p.AddTargetBlankToFullyQualifiedLinks(true)
	return p
}

// Render converts src to sanitised HTML. The result is empty for empty input
// or when conversion fails; unsanitised output is never returned.
func Render(src string) string {
	if src == "" {
		return ""
	}
	var buf bytes.Buffer
	if err := converter.Convert([]byte(src), &buf); err != nil {
		return ""
	}
	return policy.Sanitize(buf.String())
}
