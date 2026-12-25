// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package jobspec2

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/hashicorp/hcl/v2/hclsyntax"
	"github.com/zclconf/go-cty/cty"
	"github.com/zclconf/go-cty/cty/function"
)

func nestingError(limit int) error {
	return fmt.Errorf("input exceeds the nesting depth limit of %d", limit)
}

// checkNesting refuses source whose parse or evaluation could recurse deeper
// than limit, without using recursion itself.
func checkNesting(src []byte, filename string, limit int) error {
	_, err := nestingDepth(src, filename, limit)
	return err
}

// nestingDepth returns an upper bound on the nesting of native syntax or JSON
// source, and an error if it exceeds limit.
func nestingDepth(src []byte, filename string, limit int) (int, error) {
	if isJSON(src) {
		return jsonDepth(src, filename, limit)
	}
	// Lexing errors are left for the parser to report.
	tokens, _ := hclsyntax.LexConfig(src, filename, hcl.InitialPos)
	return tokenDepth(tokens, limit)
}

// nestingFrame is one open bracket, string or template sequence. An element is
// the part of a frame between two separators.
type nestingFrame struct {
	closer hclsyntax.TokenType
	// chain counts the operators of the current element, each of which may
	// add a level to the syntax tree.
	chain int
	// below is the deepest closed child of the current element and best the
	// deepest finished element.
	below, best int
	// directives counts the open %{if} and %{for} of a template.
	directives int
	// lines says whether a newline ends an element, and fresh whether no
	// token has been seen in the frame yet.
	lines, fresh bool
}

func (f *nestingFrame) open() int   { return 1 + f.chain + f.below + f.directives }
func (f *nestingFrame) height() int { return 1 + max(f.best, f.chain+f.below) + f.directives }

// tokenDepth errs on the side of counting too much: a closer that does not
// match the innermost frame closes nothing.
func tokenDepth(tokens hclsyntax.Tokens, limit int) (int, error) {
	stack := []nestingFrame{{lines: true}}
	total := 1
	var prev hclsyntax.TokenType
	directive := false

	push := func(closer hclsyntax.TokenType, lines bool) {
		stack = append(stack, nestingFrame{closer: closer, lines: lines, fresh: true})
		total++
	}
	endElement := func(f *nestingFrame) {
		f.best = max(f.best, f.chain+f.below)
		total -= f.chain + f.below
		f.chain, f.below = 0, 0
	}

	for _, token := range tokens {
		f := &stack[len(stack)-1]

		if token.Type == hclsyntax.TokenNewline || token.Type == hclsyntax.TokenComment {
			if f.lines && bytes.HasSuffix(token.Bytes, []byte("\n")) {
				endElement(f)
				prev = hclsyntax.TokenNewline
			}
			continue
		}

		if directive && token.Type == hclsyntax.TokenIdent {
			// The directive belongs to the template around the sequence.
			template := &stack[len(stack)-2]
			switch string(token.Bytes) {
			case "if", "for":
				template.directives++
				total++
			case "endif", "endfor":
				if template.directives > 0 {
					template.directives--
					total--
				}
			}
		}
		// A strip marker is part of the opening token, so the keyword is
		// always the first token of the sequence.
		directive = false

		// Newlines are insignificant inside a for expression.
		if f.fresh {
			if token.Type == hclsyntax.TokenIdent && string(token.Bytes) == "for" {
				f.lines = false
			}
			f.fresh = false
		}

		switch token.Type {
		case hclsyntax.TokenOParen:
			push(hclsyntax.TokenCParen, false)
		case hclsyntax.TokenOBrack:
			// An index wraps the expression before it.
			switch prev {
			case hclsyntax.TokenIdent, hclsyntax.TokenNumberLit, hclsyntax.TokenStar,
				hclsyntax.TokenCBrack, hclsyntax.TokenCParen, hclsyntax.TokenCBrace,
				hclsyntax.TokenCQuote, hclsyntax.TokenCHeredoc:
				f.chain++
				total++
			}
			push(hclsyntax.TokenCBrack, false)
		case hclsyntax.TokenOBrace:
			push(hclsyntax.TokenCBrace, true)
		case hclsyntax.TokenOQuote:
			push(hclsyntax.TokenCQuote, false)
		case hclsyntax.TokenOHeredoc:
			push(hclsyntax.TokenCHeredoc, false)
		case hclsyntax.TokenTemplateInterp:
			push(hclsyntax.TokenTemplateSeqEnd, false)
		case hclsyntax.TokenTemplateControl:
			push(hclsyntax.TokenTemplateSeqEnd, false)
			directive = true

		case hclsyntax.TokenCParen, hclsyntax.TokenCBrack, hclsyntax.TokenCBrace,
			hclsyntax.TokenCQuote, hclsyntax.TokenCHeredoc, hclsyntax.TokenTemplateSeqEnd:
			if len(stack) > 1 && f.closer == token.Type {
				height := f.height()
				total -= f.open()
				stack = stack[:len(stack)-1]
				parent := &stack[len(stack)-1]
				if height > parent.below {
					total += height - parent.below
					parent.below = height
				}
			}

		case hclsyntax.TokenComma:
			endElement(f)

		case hclsyntax.TokenMinus, hclsyntax.TokenBang, hclsyntax.TokenPlus,
			hclsyntax.TokenStar, hclsyntax.TokenSlash, hclsyntax.TokenPercent,
			hclsyntax.TokenEqualOp, hclsyntax.TokenNotEqual,
			hclsyntax.TokenLessThan, hclsyntax.TokenLessThanEq,
			hclsyntax.TokenGreaterThan, hclsyntax.TokenGreaterThanEq,
			hclsyntax.TokenAnd, hclsyntax.TokenOr, hclsyntax.TokenQuestion:
			f.chain++
			total++
		}
		prev = token.Type

		if total > limit {
			return total, nestingError(limit)
		}
	}

	// Unclosed frames are only possible in malformed source, which the running
	// total above already bounds.
	root := &stack[0]
	return root.height(), nil
}

// jsonDepth bounds JSON source, including the templates that evaluation parses
// out of its strings.
func jsonDepth(src []byte, filename string, limit int) (int, error) {
	depth, deepest := 0, 0
	for i := 0; i < len(src); i++ {
		switch src[i] {
		case '{', '[':
			depth++
			deepest = max(deepest, depth)
		case '}', ']':
			depth = max(depth-1, 0)
		case '"':
			end := i + 1
			for end < len(src) && src[end] != '"' {
				if src[end] == '\\' {
					end++
				}
				end++
			}
			if end >= len(src) {
				return deepest, nil
			}
			var s string
			// An invalid string fails the parse, so it is never evaluated.
			if json.Unmarshal(src[i:end+1], &s) == nil &&
				(strings.Contains(s, "${") || strings.Contains(s, "%{")) {
				tokens, _ := hclsyntax.LexTemplate([]byte(s), filename, hcl.InitialPos)
				height, err := tokenDepth(tokens, limit-depth)
				if err != nil {
					return limit + 1, nestingError(limit)
				}
				deepest = max(deepest, depth+height)
			}
			i = end
		}
		if deepest > limit {
			return deepest, nestingError(limit)
		}
	}
	return deepest, nil
}

// yamlDepth bounds YAML given as a string. Flow collections are counted without
// looking for their ends, because a quoted bracket is indistinguishable from a
// real one here. Block collections can only nest as far as the run of
// indentation and indicators that starts a line allows.
func yamlDepth(src string) int {
	flow := strings.Count(src, "[") + strings.Count(src, "{")
	block := 0
	for line := range strings.Lines(src) {
		block = max(block, len(line)-len(strings.TrimLeft(line, " \t-?:")))
	}
	return flow + 2*block
}

// limitDecodeNesting guards the functions that run a recursive parser over a
// string, which may be built during evaluation and so cannot be checked in
// the source.
func limitDecodeNesting(funcs map[string]function.Function, limit int) {
	funcs["jsondecode"] = guardNesting(funcs["jsondecode"], func(s string) error {
		return checkJSONText(s, limit)
	})
	funcs["yamldecode"] = guardNesting(funcs["yamldecode"], func(s string) error {
		if yamlDepth(s) > limit {
			return nestingError(limit)
		}
		return nil
	})
}

// checkJSONText bounds plain JSON, whose strings are not templates.
func checkJSONText(s string, limit int) error {
	depth, quoted := 0, false
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case quoted && c == '\\':
			i++
		case c == '"':
			quoted = !quoted
		case quoted:
		case c == '{' || c == '[':
			depth++
			if depth > limit {
				return nestingError(limit)
			}
		case c == '}' || c == ']':
			depth = max(depth-1, 0)
		}
	}
	return nil
}

// guardNesting wraps a single string parameter function with check. The check
// also runs when the return type is worked out, as that already parses.
func guardNesting(fn function.Function, check func(string) error) function.Function {
	guard := func(args []cty.Value) error {
		if len(args) == 1 && args[0].Type() == cty.String && args[0].IsKnown() && !args[0].IsNull() {
			return check(args[0].AsString())
		}
		return nil
	}

	return function.New(&function.Spec{
		Params:   fn.Params(),
		VarParam: fn.VarParam(),
		Type: func(args []cty.Value) (cty.Type, error) {
			if err := guard(args); err != nil {
				return cty.DynamicPseudoType, err
			}
			return fn.ReturnTypeForValues(args)
		},
		Impl: func(args []cty.Value, _ cty.Type) (cty.Value, error) {
			if err := guard(args); err != nil {
				return cty.DynamicVal, err
			}
			return fn.Call(args)
		},
	})
}

// localDepth bounds the nesting of a local's value from its expression and the
// locals it refers to, because a chain of locals can nest a value far deeper
// than any one expression. The value itself is not walked: shared references
// make that exponential.
func (c *jobConfig) localDepth(local *LocalBlock) (int, error) {
	limit := c.ParseConfig.MaxNesting
	if limit <= 0 {
		return 0, nil
	}
	if c.localDepths == nil {
		c.localDepths = map[string]int{}
	}

	rng := local.Expr.Range()
	src := rng.SliceBytes(c.ParseConfig.Body)
	own, err := nestingDepth(src, rng.Filename, limit)
	if err != nil {
		return 0, err
	}

	referred := 0
	for _, traversal := range local.Expr.Variables() {
		if traversal.RootName() != localsAccessor {
			continue
		}
		if len(traversal) > 1 {
			if attr, ok := traversal[1].(hcl.TraverseAttr); ok {
				referred = max(referred, c.localDepths[attr.Name])
				continue
			}
		}
		// The whole object, or an index into it, may reach any local.
		referred = c.deepestLocal
	}

	if own+referred > limit {
		return 0, nestingError(limit)
	}
	return own + referred, nil
}
