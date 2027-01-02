// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package jobconv

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"

	api "github.com/open-wander/wander/api"
	"github.com/open-wander/wander/nomad/structs"
)

// maxConversionDepth bounds the walk of a job. The deepest nesting an api.Job
// has is well under this, so a job that reaches it is cyclic or hostile rather
// than merely large, and the walk reports that instead of running out of
// stack.
const maxConversionDepth = 64

// ApiJobToStructJobStrict converts an api.Job as ApiJobToStructJob does, but
// returns an error where the lenient conversion would panic or silently drop
// something.
//
// Use it for a job that came back from outside the agent — an admission
// controller's patched document, for instance — where a caller who sent a
// document the HTTP handlers would never produce must be answered with an
// error rather than crashing the server or quietly losing a block.
//
// Three things differ from the lenient conversion:
//
//   - a nil entry in any list or map of the job is an error, where the lenient
//     conversion either skips it or dereferences it;
//   - a task group volume whose type is neither host nor csi is an error,
//     where the lenient conversion drops it, so that a volume_mount naming it
//     fails later as undefined rather than as a typo nobody reported;
//   - a nil pointer that the conversion dereferences, which api.Job's
//     Canonicalize does not default, is an error rather than a panic.
//
// The returned job is otherwise exactly what ApiJobToStructJob returns, and
// the conversion still carries only the fields it ever did: a caller that
// round-trips a stored job has to copy the rest back itself.
func ApiJobToStructJobStrict(job *api.Job) (converted *structs.Job, err error) {
	if job == nil {
		return nil, fmt.Errorf("no job")
	}

	// The structural check runs before Canonicalize, which itself walks the
	// task groups and would dereference a nil entry.
	if err := checkConvertible(job); err != nil {
		return nil, err
	}

	// A nil pointer the conversion dereferences is a panic rather than an
	// error, and the list of fields Canonicalize defaults is long enough that
	// enumerating it here would go stale. Recovering keeps a malformed
	// document from taking the server down, whatever the list says today.
	defer func() {
		if r := recover(); r != nil {
			converted, err = nil, fmt.Errorf("the job cannot be converted: %v", r)
		}
	}()

	return ApiJobToStructJob(job), nil
}

// checkConvertible reports the first thing about a job that would make the
// lenient conversion panic or drop a block. It walks the whole job reflectively
// so that a list added to api.Job later is covered without a change here.
func checkConvertible(job *api.Job) error {
	seen := make(map[uintptr]struct{})
	return walkConvertible(reflect.ValueOf(job), "", 0, seen)
}

func walkConvertible(v reflect.Value, path string, depth int, seen map[uintptr]struct{}) error {
	if depth > maxConversionDepth {
		return fmt.Errorf("%s: the job is nested too deeply to convert", pathOrJob(path))
	}

	switch v.Kind() {
	case reflect.Pointer:
		if v.IsNil() {
			return nil
		}
		// A job that points at itself would otherwise be walked forever. Only
		// pointers are tracked: a slice or map is reached through one.
		if _, ok := seen[v.Pointer()]; ok {
			return fmt.Errorf("%s: the job refers to itself", pathOrJob(path))
		}
		seen[v.Pointer()] = struct{}{}
		defer delete(seen, v.Pointer())
		return walkConvertible(v.Elem(), path, depth+1, seen)

	case reflect.Interface:
		if v.IsNil() {
			return nil
		}
		return walkConvertible(v.Elem(), path, depth+1, seen)

	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			entry := v.Index(i)
			entryPath := path + "[" + strconv.Itoa(i) + "]"
			if isNilPointer(entry) {
				return fmt.Errorf("%s is null", pathOrJob(entryPath))
			}
			if err := walkConvertible(entry, entryPath, depth+1, seen); err != nil {
				return err
			}
		}
		return nil

	case reflect.Map:
		iter := v.MapRange()
		for iter.Next() {
			entry := iter.Value()
			entryPath := path + "[" + fmt.Sprintf("%v", iter.Key().Interface()) + "]"
			if isNilPointer(entry) {
				return fmt.Errorf("%s is null", pathOrJob(entryPath))
			}
			if err := walkConvertible(entry, entryPath, depth+1, seen); err != nil {
				return err
			}
		}
		return nil

	case reflect.Struct:
		if err := checkStruct(v, path); err != nil {
			return err
		}
		t := v.Type()
		for i := range v.NumField() {
			if !t.Field(i).IsExported() {
				continue
			}
			fieldPath := fieldName(t.Field(i))
			if fieldPath == "" {
				continue
			}
			if path != "" {
				fieldPath = path + "." + fieldPath
			}
			if err := walkConvertible(v.Field(i), fieldPath, depth+1, seen); err != nil {
				return err
			}
		}
		return nil

	default:
		return nil
	}
}

// checkStruct holds a value to the rules the conversion itself cannot report,
// because it has no way to return an error. Only the volume request has one
// today.
func checkStruct(v reflect.Value, path string) error {
	vol, ok := v.Interface().(api.VolumeRequest)
	if !ok {
		return nil
	}
	if vol.Type != structs.VolumeTypeHost && vol.Type != structs.VolumeTypeCSI {
		return fmt.Errorf("%s has the unknown volume type %q; it must be %q or %q",
			pathOrJob(path), vol.Type, structs.VolumeTypeHost, structs.VolumeTypeCSI)
	}
	return nil
}

// fieldName is the name a field has in the JSON document a controller sent,
// so an error names what the author wrote rather than the Go field. A field
// the encoding skips returns an empty name and is not walked.
func fieldName(f reflect.StructField) string {
	tag, ok := f.Tag.Lookup("json")
	if !ok {
		return f.Name
	}
	name, _, _ := strings.Cut(tag, ",")
	switch name {
	case "-":
		return ""
	case "":
		return f.Name
	}
	return name
}

// isNilPointer reports whether a list or map entry is a nil pointer, which is
// what a JSON null decodes to in a typed list such as []*api.TaskGroup and
// which the lenient conversion would dereference.
//
// A nil interface is not one of these. It is what a JSON null decodes to inside
// an untyped bag such as a task's Config or a scaling policy, which the lenient
// conversion copies as it stands and a driver or a policy reader is entitled to
// see. Refusing it would turn a job the HTTP API accepts into a refused patch
// as soon as any controller touched an unrelated field.
func isNilPointer(v reflect.Value) bool {
	return v.Kind() == reflect.Pointer && v.IsNil()
}

// pathOrJob names the job itself when the path is empty, so an error always
// says what it is about.
func pathOrJob(path string) string {
	if path == "" {
		return "the job"
	}
	return strings.TrimPrefix(path, ".")
}
