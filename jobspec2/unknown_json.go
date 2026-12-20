// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package jobspec2

import (
	"bytes"
	"encoding"
	"encoding/json"
	"fmt"
	"iter"
	"maps"
	"reflect"
	"slices"
	"strings"

	"github.com/open-wander/wander/api"
)

var (
	jsonUnmarshalerType = reflect.TypeFor[json.Unmarshaler]()
	textUnmarshalerType = reflect.TypeFor[encoding.TextUnmarshaler]()
	taskGroupType       = reflect.TypeFor[api.TaskGroup]()
	taskType            = reflect.TypeFor[api.Task]()

	// quietJSONFields are keys the api types do not carry that must not warn:
	// keys the servers write into a job they return, such as from
	// GET /v1/job/:id, and job and group Secrets, which Nomad drops too.
	quietJSONFields = map[reflect.Type][]string{
		reflect.TypeFor[api.Service](): {"Namespace"},
		reflect.TypeFor[api.Job]():     {"Secrets"},
		taskGroupType:                  {"Secrets"},
	}
)

// UnknownJSONJobFields returns a warning for each object key in a JSON
// encoded api.Job that encoding/json would drop without a word when decoding
// it. The warnings use the same format as ParseWithUnknownFields, with the
// JSON key names, for example `group "web" -> task "app": unknown field "Foo"`.
// Values of the wrong type are left for the decoder to reject.
func UnknownJSONJobFields(data []byte) ([]string, error) {
	v, err := decodeJSONValue(data)
	if err != nil {
		return nil, err
	}
	return unknownJobFields(v), nil
}

// UnknownJSONRequestJobFields is UnknownJSONJobFields for the job under the
// Job key of a register or plan request body. Other request keys are not
// checked: they are not part of the job.
func UnknownJSONRequestJobFields(data []byte) ([]string, error) {
	v, err := decodeJSONValue(data)
	if err != nil {
		return nil, err
	}
	obj, ok := v.(map[string]any)
	if !ok {
		return nil, nil
	}
	return unknownJobFields(jsonLookup(obj, "Job")), nil
}

func decodeJSONValue(data []byte) (any, error) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	return v, nil
}

func unknownJobFields(job any) []string {
	sink := &unknownFields{}
	walkJSON(job, reflect.TypeFor[api.Job](), nil, sink)
	return sink.warnings()
}

// walkJSON compares a decoded JSON value with the Go type encoding/json would
// decode it into. path already names v; its last element is rewritten for
// slice and map elements.
func walkJSON(v any, t reflect.Type, path []string, sink *unknownFields) {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	// A type with its own decoding decides for itself which keys it accepts.
	ptr := reflect.PointerTo(t)
	if ptr.Implements(jsonUnmarshalerType) || ptr.Implements(textUnmarshalerType) {
		return
	}

	switch t.Kind() {
	case reflect.Struct:
		obj, ok := v.(map[string]any)
		if !ok {
			return
		}
		fields := jsonFieldsOf(t)
		for key, value := range obj {
			field, ok := matchJSONField(fields, key)
			if !ok {
				if !slices.ContainsFunc(quietJSONFields[t], func(name string) bool {
					return strings.EqualFold(name, key)
				}) {
					sink.add(path, key)
				}
				continue
			}
			walkJSON(value, field.typ, append(slices.Clone(path), key), sink)
		}

	case reflect.Slice, reflect.Array:
		arr, ok := v.([]any)
		if !ok {
			return
		}
		for i, elem := range arr {
			walkJSON(elem, t.Elem(), elementPath(path, t.Elem(), elem, fmt.Sprintf("[%d]", i)), sink)
		}

	case reflect.Map:
		obj, ok := v.(map[string]any)
		if !ok {
			return
		}
		for key, elem := range obj {
			walkJSON(elem, t.Elem(), elementPath(path, t.Elem(), elem, fmt.Sprintf("[%q]", key)), sink)
		}
	}
}

// elementPath names an element of a slice or map. Groups and tasks are named
// as in a job file, `group "web"`, because that is how operators find them;
// anything else is the container key with an index, `Services[1]`.
func elementPath(path []string, elemType reflect.Type, elem any, index string) []string {
	for elemType.Kind() == reflect.Pointer {
		elemType = elemType.Elem()
	}
	parent := slices.Clone(path[:max(len(path)-1, 0)])
	last := ""
	if len(path) > 0 {
		last = path[len(path)-1]
	}

	var kind string
	switch elemType {
	case taskGroupType:
		kind = "group"
	case taskType:
		kind = "task"
	}
	if kind != "" {
		if obj, ok := elem.(map[string]any); ok {
			if name, ok := jsonLookup(obj, "Name").(string); ok && name != "" {
				return append(parent, fmt.Sprintf("%s %q", kind, name))
			}
		}
	}
	return append(parent, last+index)
}

// jsonLookup finds a key the way encoding/json matches a struct field.
func jsonLookup(obj map[string]any, name string) any {
	v, _ := foldMatch(maps.All(obj), name)
	return v
}

type jsonField struct {
	name string
	typ  reflect.Type
}

// matchJSONField matches a key against the fields of a struct the way
// encoding/json does.
func matchJSONField(fields []jsonField, key string) (jsonField, bool) {
	return foldMatch(func(yield func(string, jsonField) bool) {
		for _, f := range fields {
			if !yield(f.name, f) {
				return
			}
		}
	}, key)
}

// foldMatch returns the value whose name equals name exactly, or failing
// that the first one equal to it ignoring case, which is how encoding/json
// pairs object keys with struct fields.
func foldMatch[T any](items iter.Seq2[string, T], name string) (T, bool) {
	var folded T
	var found bool
	for k, v := range items {
		if k == name {
			return v, true
		}
		if !found && strings.EqualFold(k, name) {
			folded, found = v, true
		}
	}
	return folded, found
}

// jsonFieldsOf lists the JSON names a struct decodes, including the fields
// promoted from embedded structs. A shallower field hides a deeper one of
// the same name, as in encoding/json.
func jsonFieldsOf(t reflect.Type) []jsonField {
	var out []jsonField
	seen := make(map[string]struct{})
	visited := make(map[reflect.Type]struct{})

	level := []reflect.Type{t}
	for len(level) > 0 {
		var next []reflect.Type
		for _, st := range level {
			if _, ok := visited[st]; ok {
				continue
			}
			visited[st] = struct{}{}

			for i := range st.NumField() {
				sf := st.Field(i)
				tag := sf.Tag.Get("json")
				if tag == "-" {
					continue
				}
				name, _, _ := strings.Cut(tag, ",")

				if sf.Anonymous && name == "" {
					ft := sf.Type
					if ft.Kind() == reflect.Pointer {
						ft = ft.Elem()
					}
					if ft.Kind() == reflect.Struct {
						next = append(next, ft)
						continue
					}
				}
				if !sf.IsExported() {
					continue
				}
				if name == "" {
					name = sf.Name
				}
				if _, ok := seen[name]; ok {
					continue
				}
				seen[name] = struct{}{}
				out = append(out, jsonField{name: name, typ: sf.Type})
			}
		}
		level = next
	}
	return out
}
