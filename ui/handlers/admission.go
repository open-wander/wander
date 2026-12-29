// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package handlers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/open-wander/wander/api"
	"github.com/open-wander/wander/ui/templates/partials/jobspartials"
)

// maxAdmissionMarkedLines bounds the annotated rendering of a stored job. A
// job large enough to pass it is read in the editor instead; the field list
// above it still names every change.
const maxAdmissionMarkedLines = 4000

// noPointer is the path of a line that closes a container. Every real pointer
// is empty or starts with a slash, so a change to the whole document cannot
// mark every closing brace.
const noPointer = "\x00"

// buildJobAdmissionSummary projects an admission record onto the stored job,
// so the Definition tab can show which fields a controller provided. document
// is the stored job as JSON; an unreadable one costs the markers, not the
// summary. onStoredJob says that the definition the tab shows is that same
// stored job, because the version has no submitted source to show instead.
func buildJobAdmissionSummary(admission *api.JobAdmission, document []byte, onStoredJob bool) *jobspartials.JobAdmissionSummary {
	if !admission.Changed() {
		return nil
	}

	summary := &jobspartials.JobAdmissionSummary{
		Controllers: admissionControllerNames(admission.Record),
		Dropped:     admissionDropped(admission.Record),
		OnStoredJob: onStoredJob,
	}
	for _, change := range admission.Changes {
		if change == nil {
			continue
		}
		field := jobspartials.AdmissionField{
			Path:       change.Path,
			Kind:       change.Kind,
			Controller: change.Controller,
		}
		if change.Kind == api.AdmissionChangeRemoved {
			summary.Removed = append(summary.Removed, field)
			continue
		}
		summary.Changed = append(summary.Changed, field)
	}

	var matched map[string]struct{}
	summary.Lines, matched = annotateJobDocument(document, summary.Changed)

	// A record addresses an unnamed list entry by position and a fingerprint of
	// the document the controller patched, and canonicalisation or a later
	// controller can move or remove what an earlier one changed. A path the
	// rendered job has no line for is listed beside it rather than dropped: the
	// field changed either way, and an operator reading the tab has to be told.
	if len(summary.Lines) > 0 {
		for _, field := range summary.Changed {
			if _, ok := matched[normaliseAdmissionPath(field.Path)]; !ok {
				summary.Unmatched = append(summary.Unmatched, field)
			}
		}
	}

	return summary
}

// admissionControllerNames lists the controllers that reported a result, in
// the order they ran.
func admissionControllerNames(record *api.JobAdmissionRecord) []string {
	if record == nil {
		return nil
	}
	names := make([]string, 0, len(record.Controllers))
	for _, controller := range record.Controllers {
		if controller != nil && controller.Name != "" {
			names = append(names, controller.Name)
		}
	}
	return names
}

// admissionDropped counts the changes the record's caps left out, so the tab
// can say that the field list is incomplete rather than imply it is whole.
func admissionDropped(record *api.JobAdmissionRecord) int {
	if record == nil {
		return 0
	}
	dropped := 0
	for _, controller := range record.Controllers {
		if controller != nil {
			dropped += controller.ChangesDropped
		}
	}
	return dropped
}

// annotateJobDocument renders the stored job with a marker on every line a
// controller provided. It re-emits the document from its own token stream, so
// the line a marker sits on is the line the path addresses. The second return
// value is the paths it found a line for, so the caller can say what is missing
// from the rendering.
func annotateJobDocument(document []byte, changed []jobspartials.AdmissionField) ([]jobspartials.AdmissionLine, map[string]struct{}) {
	if len(document) == 0 || len(changed) == 0 {
		return nil, nil
	}

	node, err := parseJSONNode(document)
	if err != nil {
		return nil, nil
	}

	printer := &jsonPrinter{
		markers: admissionMarkers(changed),
		matched: map[string]struct{}{},
	}
	printer.value(node, "", "", "")
	printer.flush(noPointer)
	if len(printer.lines) > maxAdmissionMarkedLines {
		return nil, nil
	}
	return printer.lines, printer.matched
}

// admissionMarkers keys the marker text by the path it belongs to. A record
// addresses an unnamed list entry by position and a content fingerprint, which
// is computed over the document the controller patched rather than the stored
// job, so only the position of such a path is matched.
func admissionMarkers(changed []jobspartials.AdmissionField) map[string]jobspartials.AdmissionMarker {
	markers := make(map[string]jobspartials.AdmissionMarker, len(changed))
	for _, field := range changed {
		markers[normaliseAdmissionPath(field.Path)] = jobspartials.AdmissionMarker{
			Kind:       field.Kind,
			Controller: field.Controller,
		}
	}
	return markers
}

// normaliseAdmissionPath drops the content fingerprint from every positional
// token of a path.
func normaliseAdmissionPath(path string) string {
	if !strings.Contains(path, ".") {
		return path
	}
	tokens := strings.Split(path, "/")
	for i, token := range tokens {
		index, _, found := strings.Cut(token, ".")
		if !found {
			continue
		}
		if _, err := strconv.ParseUint(index, 10, 64); err == nil {
			tokens[i] = index
		}
	}
	return strings.Join(tokens, "/")
}

// jsonNode is a decoded JSON document that has kept its key order, so the
// stored job renders the way it was received.
type jsonNode struct {
	kind     byte // 'o' object, 'a' array, 's' scalar
	keys     []string
	children []*jsonNode
	raw      string
}

// parseJSONNode decodes a document into an order-preserving tree.
func parseJSONNode(document []byte) (*jsonNode, error) {
	decoder := json.NewDecoder(bytes.NewReader(document))
	decoder.UseNumber()
	node, err := decodeJSONNode(decoder)
	if err != nil {
		return nil, err
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, fmt.Errorf("trailing content in job document")
	}
	return node, nil
}

func decodeJSONNode(decoder *json.Decoder) (*jsonNode, error) {
	token, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	return decodeJSONNodeFrom(decoder, token)
}

func decodeJSONNodeFrom(decoder *json.Decoder, token json.Token) (*jsonNode, error) {
	delim, isDelim := token.(json.Delim)
	if !isDelim {
		return &jsonNode{kind: 's', raw: scalarJSON(token)}, nil
	}

	switch delim {
	case '{':
		node := &jsonNode{kind: 'o'}
		for {
			key, err := decoder.Token()
			if err != nil {
				return nil, err
			}
			if end, ok := key.(json.Delim); ok && end == '}' {
				return node, nil
			}
			name, ok := key.(string)
			if !ok {
				return nil, fmt.Errorf("object key is not a string")
			}
			child, err := decodeJSONNode(decoder)
			if err != nil {
				return nil, err
			}
			node.keys = append(node.keys, name)
			node.children = append(node.children, child)
		}
	case '[':
		node := &jsonNode{kind: 'a'}
		for {
			next, err := decoder.Token()
			if err != nil {
				return nil, err
			}
			if end, ok := next.(json.Delim); ok && end == ']' {
				return node, nil
			}
			child, err := decodeJSONNodeFrom(decoder, next)
			if err != nil {
				return nil, err
			}
			node.children = append(node.children, child)
		}
	default:
		return nil, fmt.Errorf("unexpected delimiter %q", delim)
	}
}

// scalarJSON renders a scalar the way the document carried it, so a number
// keeps its original precision.
func scalarJSON(token json.Token) string {
	switch value := token.(type) {
	case nil:
		return "null"
	case bool:
		return strconv.FormatBool(value)
	case json.Number:
		return value.String()
	case string:
		encoded, err := json.Marshal(value)
		if err != nil {
			return `""`
		}
		return string(encoded)
	default:
		encoded, err := json.Marshal(value)
		if err != nil {
			return "null"
		}
		return string(encoded)
	}
}

// name reports an object's Name field, which is how the record addresses
// groups, tasks and services.
func (n *jsonNode) name() (string, bool) {
	if n == nil || n.kind != 'o' {
		return "", false
	}
	for i, key := range n.keys {
		if key != "Name" {
			continue
		}
		child := n.children[i]
		if child.kind != 's' || !strings.HasPrefix(child.raw, `"`) {
			return "", false
		}
		var decoded string
		if err := json.Unmarshal([]byte(child.raw), &decoded); err != nil || decoded == "" {
			return "", false
		}
		return decoded, true
	}
	return "", false
}

// jsonPrinter re-emits a decoded document line by line, carrying the pointer
// of what it is printing so that a marker lands on the right line.
type jsonPrinter struct {
	lines   []jobspartials.AdmissionLine
	markers map[string]jobspartials.AdmissionMarker
	matched map[string]struct{}
	current strings.Builder
}

func (p *jsonPrinter) write(text string) { p.current.WriteString(text) }

// flush ends the current line, attaching the marker that path carries.
func (p *jsonPrinter) flush(path string) {
	text := p.current.String()
	p.current.Reset()
	if text == "" {
		return
	}
	line := jobspartials.AdmissionLine{Text: text}
	if marker, ok := p.markers[path]; ok {
		line.Marker = marker
		p.matched[path] = struct{}{}
	}
	p.lines = append(p.lines, line)
}

// value prints one node. prefix is what already stands on the line, indent the
// leading whitespace, and suffix the comma that follows a sibling.
func (p *jsonPrinter) value(node *jsonNode, path, indent, suffix string) {
	switch node.kind {
	case 's':
		p.write(node.raw + suffix)
		p.flush(path)
	case 'o':
		p.write("{")
		if len(node.keys) == 0 {
			p.write("}" + suffix)
			p.flush(path)
			return
		}
		p.flush(path)
		inner := indent + "  "
		for i, key := range node.keys {
			comma := ","
			if i == len(node.keys)-1 {
				comma = ""
			}
			encoded, err := json.Marshal(key)
			if err != nil {
				encoded = []byte(`""`)
			}
			p.write(inner + string(encoded) + ": ")
			p.value(node.children[i], path+"/"+escapePointerToken(key), inner, comma)
		}
		p.write(indent + "}" + suffix)
		p.flush(noPointer)
	case 'a':
		p.write("[")
		if len(node.children) == 0 {
			p.write("]" + suffix)
			p.flush(path)
			return
		}
		p.flush(path)
		inner := indent + "  "
		for i, child := range node.children {
			comma := ","
			if i == len(node.children)-1 {
				comma = ""
			}
			token := strconv.Itoa(i)
			if name, ok := child.name(); ok {
				token = escapePointerToken(name)
			}
			p.write(inner)
			p.value(child, path+"/"+token, inner, comma)
		}
		p.write(indent + "]" + suffix)
		p.flush(noPointer)
	}
}

// escapePointerToken escapes a token for an RFC 6901 pointer.
func escapePointerToken(token string) string {
	return strings.ReplaceAll(strings.ReplaceAll(token, "~", "~0"), "/", "~1")
}
