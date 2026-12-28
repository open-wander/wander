// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package paginator

import (
	"fmt"
	"strings"

	"github.com/hashicorp/go-bexpr"
)

// A filter expression is evaluated on the stored object, so comparing with a
// field the caller may not read would reveal it one guess at a time. Struct
// fields tagged `<name>:"-"` cannot be selected by an evaluator reading that
// tag name. These names are separate from the go-bexpr default because other
// evaluators, one of them inside Raft apply, must keep selecting the same
// fields on every server.
const (
	// fullViewTag hides a field from every caller.
	fullViewTag = "filter"
	// listViewTag hides a field from a caller who may list an object but not
	// read it. A field hidden from every caller carries both tags.
	listViewTag = "filter_list"
)

// NewFullReadEvaluator returns an evaluator for the filter expression of a
// caller who may read every row, for use outside a Paginator. It still cannot
// select the fields hidden from every caller.
func NewFullReadEvaluator(expression string) (*bexpr.Evaluator, error) {
	return bexpr.CreateEvaluator(expression, bexpr.WithTagName(fullViewTag))
}

// IsHiddenFieldError reports whether an evaluation failed because the
// expression selects a hidden field. The library returns no typed error.
func IsHiddenFieldError(err error) bool {
	return err != nil && strings.HasSuffix(err.Error(), "is ignored and cannot be used")
}

// Option changes how a Paginator applies the filter expression.
type Option func(*expressionFilter)

// WithFullRead evaluates the rows for which fn returns true against the fields
// their reader may see, instead of those a list-only caller may see.
func WithFullRead(fn func(raw any) bool) Option {
	return func(f *expressionFilter) { f.fullRead = fn }
}

// WithFilterView substitutes the object the filter expression sees, for rows
// whose content depends on the caller. It does not affect the other filters, the
// page token or the append function. fn must not modify raw.
func WithFilterView(fn func(raw any) (any, error)) Option {
	return func(f *expressionFilter) { f.view = fn }
}

// expressionFilter applies the user's filter expression.
type expressionFilter struct {
	list *bexpr.Evaluator
	full *bexpr.Evaluator

	fullRead func(any) bool
	view     func(any) (any, error)

	expression string
}

func newExpressionFilter(expression string, opts []Option) (*expressionFilter, error) {
	f := &expressionFilter{expression: expression}
	for _, opt := range opts {
		opt(f)
	}

	var err error
	if f.list, err = bexpr.CreateEvaluator(expression, bexpr.WithTagName(listViewTag)); err != nil {
		return nil, err
	}
	if f.fullRead != nil {
		f.full, err = NewFullReadEvaluator(expression)
	}
	return f, err
}

func (f *expressionFilter) Evaluate(raw any) (match bool, err error) {
	evaluator := f.list
	if f.fullRead != nil && f.fullRead(raw) {
		evaluator = f.full
	}
	if f.view != nil {
		if raw, err = f.view(raw); err != nil {
			return false, err
		}
	}
	// The library panics on some expressions it accepts, such as "is empty"
	// applied to a struct, and the expression is the caller's.
	defer func() {
		if p := recover(); p != nil {
			match, err = false, fmt.Errorf("filter %q cannot be evaluated: %v", f.expression, p)
		}
	}()
	return evaluator.Evaluate(raw)
}
