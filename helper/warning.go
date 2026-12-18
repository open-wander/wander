// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package helper

import (
	"errors"
	"fmt"
	"regexp"
	"strings"

	"github.com/hashicorp/go-multierror"
)

// MergeMultierrorWarnings takes warnings and merges them into a returnable
// string. This method is used to return API and CLI errors.
func MergeMultierrorWarnings(errs ...error) string {
	if len(errs) == 0 {
		return ""
	}

	var mErr multierror.Error
	_ = multierror.Append(&mErr, errs...)
	mErr.ErrorFormat = warningsFormatter

	return mErr.Error()
}

// warningsFormatter is used to format warnings.
func warningsFormatter(es []error) string {
	sb := strings.Builder{}

	switch len(es) {
	case 0:
		return ""
	case 1:
		sb.WriteString("1 warning:\n")
	default:
		sb.WriteString(fmt.Sprintf("%d warnings:\n", len(es)))
	}

	for _, err := range es {
		sb.WriteString(fmt.Sprintf("\n* %s", strings.TrimSpace(err.Error())))
	}

	return sb.String()
}

// MergeWarnings formats warning strings the way MergeMultierrorWarnings
// formats errors.
func MergeWarnings(warnings ...string) string {
	errs := make([]error, 0, len(warnings))
	for _, w := range warnings {
		errs = append(errs, errors.New(w))
	}
	return MergeMultierrorWarnings(errs...)
}

// warningsHeader matches the first line warningsFormatter writes.
var warningsHeader = regexp.MustCompile(`^\d+ warnings?:$`)

// SplitWarnings reverses MergeMultierrorWarnings, so that warnings returned
// by a server can be merged with more of them. Text not in that format comes
// back as a single warning.
func SplitWarnings(warnings string) []string {
	if strings.TrimSpace(warnings) == "" {
		return nil
	}
	header, body, ok := strings.Cut(warnings, "\n")
	if !ok || !warningsHeader.MatchString(header) {
		return []string{warnings}
	}
	var out []string
	for item := range strings.SplitSeq(body, "\n* ") {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}
