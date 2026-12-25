// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package jobspec

import (
	"bytes"
	"fmt"
	"unicode"

	hclscanner "github.com/hashicorp/hcl/hcl/scanner"
	hcltoken "github.com/hashicorp/hcl/hcl/token"
	jsonscanner "github.com/hashicorp/hcl/json/scanner"
	jsontoken "github.com/hashicorp/hcl/json/token"
)

// CheckNesting refuses source whose brackets nest deeper than limit. The HCL
// parser is recursive and a stack overflow cannot be recovered from, so call it
// before Parse whenever the input comes from someone else.
func CheckNesting(src []byte, limit int) error {
	var stack []byte
	// Only a matching closer pops, which can only overstate the depth of
	// malformed source. Scanning continues past errors because the parser does.
	track := func(c byte) bool {
		switch c {
		case '{':
			stack = append(stack, '}')
		case '[':
			stack = append(stack, ']')
		case '}', ']':
			if n := len(stack); n > 0 && stack[n-1] == c {
				stack = stack[:n-1]
			}
		}
		return len(stack) <= limit
	}
	tooDeep := fmt.Errorf("input exceeds the nesting depth limit of %d", limit)

	// The same choice between HCL and JSON that hcl.Parse makes.
	if bytes.HasPrefix(bytes.TrimLeftFunc(src, unicode.IsSpace), []byte("{")) {
		s := jsonscanner.New(src)
		s.Error = func(jsontoken.Pos, string) {}
		for t := s.Scan(); t.Type != jsontoken.EOF; t = s.Scan() {
			switch t.Type {
			case jsontoken.LBRACE, jsontoken.RBRACE, jsontoken.LBRACK, jsontoken.RBRACK:
				if !track(t.Text[0]) {
					return tooDeep
				}
			}
		}
		return nil
	}

	s := hclscanner.New(src)
	s.Error = func(hcltoken.Pos, string) {}
	for t := s.Scan(); t.Type != hcltoken.EOF; t = s.Scan() {
		switch t.Type {
		case hcltoken.LBRACE, hcltoken.RBRACE, hcltoken.LBRACK, hcltoken.RBRACK:
			if !track(t.Text[0]) {
				return tooDeep
			}
		}
	}
	return nil
}
