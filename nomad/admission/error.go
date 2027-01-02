// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package admission

import (
	"fmt"
	"net/http"
	"strings"
)

// Codes the server itself reports, as opposed to a code a controller chose.
// They are stable: an operator's alerting reads them.
const (
	// CodePatchRefused means the controller's patch was not applied, because
	// of what it would have changed or because it could not be applied at all.
	CodePatchRefused = "wander.patch_refused"

	// CodeControllerUnavailable means the controller could not be asked, and
	// its failure policy is to refuse the job.
	CodeControllerUnavailable = "wander.controller_unavailable"

	// CodeJobTooLarge means the job does not fit in one message to the
	// controller. The controller was not asked and no failure policy excuses
	// it: a job nobody could look at is not a job anybody allowed.
	CodeJobTooLarge = "wander.job_too_large"
)

// Violation is one reason a job was refused. The code is stable and meant to
// be matched on; the message is for a person.
type Violation struct {
	// Controller is the configured name of the controller that refused, or
	// that returned the patch the server refused.
	Controller string

	// Code is the controller's own code, or one of the Code constants above
	// when the server is the one refusing.
	Code string

	// Message says why, in words.
	Message string
}

func (v Violation) String() string {
	switch {
	case v.Code != "" && v.Message != "":
		return fmt.Sprintf("%s: %s: %s", v.Controller, v.Code, v.Message)
	case v.Code != "":
		return fmt.Sprintf("%s: %s", v.Controller, v.Code)
	default:
		return fmt.Sprintf("%s: %s", v.Controller, v.Message)
	}
}

// ControllerFailure is a controller that could not be asked, where its failure
// policy is to refuse the job. It is the server's problem rather than the
// caller's, which is why it is kept apart from a violation.
type ControllerFailure struct {
	Controller string
	Operation  string
	Err        error
}

func (f ControllerFailure) String() string {
	return fmt.Sprintf("%s: %s failed: %v", f.Controller, f.Operation, f.Err)
}

// Error is what admission refuses a job with. It carries every reason at once,
// so a caller does not have to fix one rule, resubmit and find the next.
type Error struct {
	// Violations are the job's own problems: a controller said no, or the
	// server refused the change a controller asked for.
	Violations []Violation

	// Failures are controllers that could not be asked at all.
	Failures []ControllerFailure
}

// StatusCode is the HTTP status this error should be answered with. A
// controller that cannot be reached is the operator's problem and not the
// caller's, so it is a server error however many violations came with it.
func (e *Error) StatusCode() int {
	if len(e.Failures) > 0 {
		return http.StatusInternalServerError
	}
	return http.StatusBadRequest
}

func (e *Error) Error() string {
	var sb strings.Builder
	if len(e.Violations) > 0 {
		sb.WriteString("the job was refused by admission control:")
		for _, v := range e.Violations {
			sb.WriteString("\n  " + v.String())
		}
	}
	if len(e.Failures) > 0 {
		if sb.Len() > 0 {
			sb.WriteString("\n")
		}
		sb.WriteString("the job could not be admitted:")
		for _, f := range e.Failures {
			sb.WriteString("\n  " + f.String())
		}
	}
	if sb.Len() == 0 {
		return "the job was refused by admission control"
	}
	return sb.String()
}

// Unwrap exposes the first underlying failure, so that a caller can test for a
// transport error without reaching into the slice.
func (e *Error) Unwrap() error {
	if len(e.Failures) > 0 {
		return e.Failures[0].Err
	}
	return nil
}

// Empty reports whether anything is actually wrong.
func (e *Error) Empty() bool {
	return e == nil || (len(e.Violations) == 0 && len(e.Failures) == 0)
}

// rejected builds an error for a job the server itself refused on a
// controller's behalf.
func rejected(controller, code, format string, args ...any) *Error {
	return &Error{Violations: []Violation{{
		Controller: controller,
		Code:       code,
		Message:    fmt.Sprintf(format, args...),
	}}}
}
