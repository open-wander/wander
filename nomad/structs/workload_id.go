// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/hashicorp/go-multierror"
)

// WorkloadIdentityDefaultName names the identity that authenticates a task to
// the API, and WorkloadIdentityDefaultAudience is that identity's fixed audience,
// the reference binary's, so roles written for its tokens accept Wander's.
const (
	WorkloadIdentityDefaultName     = "default"
	WorkloadIdentityDefaultAudience = "nomadproject.io"
)

// WorkloadIdentityMinTTL is the shortest ttl a named identity may have. Every
// renewal is a Raft write, and clients renew at about half the ttl.
const WorkloadIdentityMinTTL = time.Minute

// validIdentityName is the pattern every identity name must match.
var validIdentityName = regexp.MustCompile(`^[a-zA-Z0-9-_]{1,128}$`)

// WorkloadIdentity is the jobspec block which determines if and how a workload
// identity is exposed to tasks similar to the Vault block.
type WorkloadIdentity struct {
	// Env injects the Workload Identity into the Task's environment if
	// set.
	Env bool

	// File writes the Workload Identity into the Task's secrets directory
	// if set.
	File bool

	Name         string
	Audience     []string
	ChangeMode   string
	ChangeSignal string
	Filepath     string
	TTL          time.Duration
}

func (wi *WorkloadIdentity) Copy() *WorkloadIdentity {
	if wi == nil {
		return nil
	}
	cp := *wi
	cp.Audience = slices.Clone(wi.Audience)
	return &cp
}

func (wi *WorkloadIdentity) Equal(other *WorkloadIdentity) bool {
	if wi == nil || other == nil {
		return wi == other
	}

	return wi.Name == other.Name &&
		slices.Equal(wi.Audience, other.Audience) &&
		wi.ChangeMode == other.ChangeMode &&
		wi.ChangeSignal == other.ChangeSignal &&
		wi.Env == other.Env &&
		wi.File == other.File &&
		wi.Filepath == other.Filepath &&
		wi.TTL == other.TTL
}

// Validate returns every problem with one identity's own fields. An unnamed
// identity counts as the default, a named one must have an audience, and rules
// that span identities live on the task.
func (wi *WorkloadIdentity) Validate() error {
	var mErr multierror.Error
	if wi.isDefault() {
		if wi.TTL > 0 {
			mErr.Errors = append(mErr.Errors, errors.New("ttl for default identity not yet supported"))
		}
	} else if !validIdentityName.MatchString(wi.Name) {
		mErr.Errors = append(mErr.Errors, fmt.Errorf("invalid name %q. Must match regex %s", wi.Name, validIdentityName))
	}
	if !wi.isDefault() && len(wi.Audience) == 0 {
		mErr.Errors = append(mErr.Errors, errors.New("aud must be set on a named identity"))
	}
	if !wi.isDefault() && wi.TTL != 0 && wi.TTL < WorkloadIdentityMinTTL {
		mErr.Errors = append(mErr.Errors, fmt.Errorf("ttl must be at least %s", WorkloadIdentityMinTTL))
	}

	switch wi.ChangeMode {
	case "", ChangeModeNoop, ChangeModeRestart:
	case ChangeModeSignal:
		if wi.ChangeSignal == "" {
			mErr.Errors = append(mErr.Errors, fmt.Errorf("change_signal must be specified when using change_mode=%q", ChangeModeSignal))
		}
	default:
		mErr.Errors = append(mErr.Errors, fmt.Errorf("invalid change_mode %q: must be one of %s, %s, %s",
			wi.ChangeMode, ChangeModeNoop, ChangeModeRestart, ChangeModeSignal))
	}

	// The client writes the token through a root on the task directory, so it must stay inside it
	if wi.Filepath != "" && !filepath.IsLocal(strings.TrimLeft(filepath.ToSlash(wi.Filepath), "/")) {
		mErr.Errors = append(mErr.Errors, errors.New("filepath must stay inside the task directory"))
	}
	return mErr.ErrorOrNil()
}

// Warnings returns the reference binary's warnings for a named identity with no
// expiry, or with env and no restart. The default identity never warns.
func (wi *WorkloadIdentity) Warnings() error {
	if wi.isDefault() {
		return nil
	}

	var mErr multierror.Error
	if wi.TTL == 0 {
		mErr.Errors = append(mErr.Errors, errors.New("identities without an expiration are insecure"))
	}
	if wi.Env && wi.ChangeMode != ChangeModeRestart {
		mErr.Errors = append(mErr.Errors, fmt.Errorf("using env=true without change_mode=%q may result in task not getting updated identity", ChangeModeRestart))
	}
	return mErr.ErrorOrNil()
}

// isDefault reports whether the identity is the default one, either unnamed or
// named "default".
func (wi *WorkloadIdentity) isDefault() bool {
	return wi.Name == "" || wi.Name == WorkloadIdentityDefaultName
}

// identityErrors validates the task's default and named identities, wrapping
// each identity's problems with its name. A named identity may not be a second
// default or repeat another's name.
func (t *Task) identityErrors() []error {
	var errs []error
	if t.Identity != nil {
		if err := t.Identity.Validate(); err != nil {
			errs = append(errs, fmt.Errorf("Identity %q is invalid: %w", WorkloadIdentityDefaultName, err))
		}
	}

	seen := make(map[string]bool, len(t.Identities))
	for _, wi := range t.Identities {
		switch {
		case wi.isDefault():
			errs = append(errs, fmt.Errorf("only one default identity is allowed, unnamed or named %q", WorkloadIdentityDefaultName))
		case seen[wi.Name]:
			errs = append(errs, fmt.Errorf("identity %q is declared more than once", wi.Name))
		default:
			seen[wi.Name] = true
			if err := wi.Validate(); err != nil {
				errs = append(errs, fmt.Errorf("Identity %q is invalid: %w", wi.Name, err))
			}
		}
	}
	return errs
}

// GetIdentity returns the task's identity with the given name, checking the
// default identity and then the named ones. It returns nil when there is none.
func (t *Task) GetIdentity(name string) *WorkloadIdentity {
	if t == nil {
		return nil
	}
	if t.Identity != nil && t.Identity.Name == name {
		return t.Identity
	}
	for _, wi := range t.Identities {
		if wi != nil && wi.Name == name {
			return wi
		}
	}
	return nil
}
