// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package jobspec2

import (
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/hashicorp/hcl/v2"
	"github.com/open-wander/wander/api"
)

// unknownJobPathRoot names the job itself when an unknown field sits directly
// in the job block, so that every warning starts with a path.
const unknownJobPathRoot = "job"

// unknownFieldSummaries are the diagnostic summaries HCL produces for content
// a schema does not declare: the first two come from native syntax, the last
// from JSON syntax. Matching on them is the only way to tell an unknown field
// from a real error, because HCL reports both as plain error diagnostics.
var unknownFieldSummaries = map[string]struct{}{
	"Unsupported argument":            {},
	"Unsupported block type":          {},
	"Extraneous JSON object property": {},
}

// quotedName finds the field name HCL quotes in an unknown field diagnostic.
var quotedName = regexp.MustCompile(`"(?:[^"\\]|\\.)*"`)

// ParseWithUnknownFields parses a job file like ParseWithConfig, but accepts
// blocks and attributes that the job schema does not know. Each one is
// returned as a warning naming its path, for example
// `group "web" -> task "app": unknown field "foo"`, so that a job file written
// for a later release can still be submitted and the operator still learns
// what Wander ignored. The warnings are sorted and free of duplicates.
func ParseWithUnknownFields(args *ParseConfig) (*api.Job, []string, error) {
	job, unknown, err := parse(args, &unknownFields{})
	if err != nil {
		return nil, nil, err
	}
	return job, unknown.warnings(), nil
}

// UnknownFieldWarning formats the warning for an unknown field at a path. The
// path elements are joined with " -> "; an empty path means the job itself.
func UnknownFieldWarning(path []string, field string) string {
	where := unknownJobPathRoot
	if len(path) > 0 {
		where = strings.Join(path, " -> ")
	}
	return fmt.Sprintf("%s: unknown field %q", where, field)
}

// unknownFields collects the warnings for unknown fields found while
// decoding. The same body can be decoded more than once, for example for each
// iteration of a dynamic block, so it removes duplicates.
type unknownFields struct {
	seen map[string]struct{}
}

func (u *unknownFields) add(path []string, field string) {
	if u.seen == nil {
		u.seen = make(map[string]struct{})
	}
	u.seen[UnknownFieldWarning(path, field)] = struct{}{}
}

func (u *unknownFields) warnings() []string {
	if len(u.seen) == 0 {
		return nil
	}
	// HCL visits attributes in map order, so sorting is what keeps the
	// warnings stable between runs.
	return slices.Sorted(maps.Keys(u.seen))
}

// lenientBody wraps an HCL body so that content outside the schema is
// recorded as an unknown field instead of failing the decode. It wraps every
// nested block it hands out as well, which carries the block path down to the
// place where an unknown field is found.
type lenientBody struct {
	body hcl.Body
	path []string
	sink *unknownFields
}

func newLenientBody(body hcl.Body, path []string, sink *unknownFields) hcl.Body {
	return &lenientBody{body: body, path: path, sink: sink}
}

func (b *lenientBody) Content(schema *hcl.BodySchema) (*hcl.BodyContent, hcl.Diagnostics) {
	content, diags := b.body.Content(schema)
	b.wrapBlocks(content)
	return content, b.collect(diags)
}

func (b *lenientBody) PartialContent(schema *hcl.BodySchema) (*hcl.BodyContent, hcl.Body, hcl.Diagnostics) {
	content, remain, diags := b.body.PartialContent(schema)
	b.wrapBlocks(content)
	if remain != nil {
		remain = newLenientBody(remain, b.path, b.sink)
	}
	return content, remain, b.collect(diags)
}

func (b *lenientBody) JustAttributes() (hcl.Attributes, hcl.Diagnostics) {
	return b.body.JustAttributes()
}

func (b *lenientBody) MissingItemRange() hcl.Range {
	return b.body.MissingItemRange()
}

// collect moves the unknown field diagnostics into the sink and returns the
// rest unchanged.
func (b *lenientBody) collect(diags hcl.Diagnostics) hcl.Diagnostics {
	if len(diags) == 0 {
		return diags
	}
	kept := diags[:0:0]
	for _, d := range diags {
		if name, ok := unknownFieldName(d); ok {
			b.sink.add(b.path, name)
			continue
		}
		kept = append(kept, d)
	}
	return kept
}

func (b *lenientBody) wrapBlocks(content *hcl.BodyContent) {
	if content == nil {
		return
	}
	for i, block := range content.Blocks {
		wrapped := *block
		wrapped.Body = newLenientBody(block.Body, b.childPath(block), b.sink)
		content.Blocks[i] = &wrapped
	}
}

// childPath returns the path of a nested block. The content of a dynamic
// block is reported under the block type it generates, because that is the
// block the operator is writing even though it sits inside dynamic/content.
func (b *lenientBody) childPath(block *hcl.Block) []string {
	if block.Type == "content" && len(b.path) > 0 {
		if label, ok := strings.CutPrefix(b.path[len(b.path)-1], "dynamic "); ok {
			if generated, err := strconv.Unquote(label); err == nil {
				return append(slices.Clone(b.path[:len(b.path)-1]), generated)
			}
		}
	}

	var elem strings.Builder
	elem.WriteString(block.Type)
	for _, label := range block.Labels {
		elem.WriteString(" ")
		elem.WriteString(strconv.Quote(label))
	}
	return append(slices.Clone(b.path), elem.String())
}

// unknownFieldName reports whether d is HCL's diagnostic for content outside
// a schema, and if so returns the field name it quotes.
func unknownFieldName(d *hcl.Diagnostic) (string, bool) {
	if d == nil || d.Severity != hcl.DiagError {
		return "", false
	}
	if _, ok := unknownFieldSummaries[d.Summary]; !ok {
		return "", false
	}
	quoted := quotedName.FindString(d.Detail)
	if quoted == "" {
		return "", false
	}
	name, err := strconv.Unquote(quoted)
	if err != nil {
		return "", false
	}
	return name, true
}
