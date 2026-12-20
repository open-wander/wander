// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Job Secrets
//
// Project: Wander
//
// A task's secret block names a secret that the client fetches from a provider
// when the task starts. Job and group blocks are copied into each task when the
// job file is parsed, so only tasks hold secrets.
// -------------------------------------------------------------------------------

package structs

import (
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"

	"github.com/open-wander/wander/helper"
)

const (
	SecretProviderNomad = "nomad"
	SecretProviderVault = "vault"
)

// validSecretName keeps names usable in ${secret.<name>.<key>}.
var validSecretName = regexp.MustCompile(`^[a-zA-Z0-9_]{1,128}$`)

// Secret is a secret a task fetches from Nomad Variables, Vault or a secrets
// provider plugin.
type Secret struct {
	Name     string
	Provider string
	Path     string
	Config   map[string]any
	Env      map[string]string
}

// Copy returns a deep copy of the secret, or nil for a nil secret, so a task's
// copy shares no maps with the original.
func (s *Secret) Copy() *Secret {
	if s == nil {
		return nil
	}
	ns := *s
	ns.Config = copyConfig(s.Config)
	ns.Env = maps.Clone(s.Env)
	return &ns
}

// Equal reports whether s and o declare the same secret, comparing config
// values by their contents.
func (s *Secret) Equal(o *Secret) bool {
	if s == nil || o == nil {
		return s == o
	}
	return s.Name == o.Name &&
		s.Provider == o.Provider &&
		s.Path == o.Path &&
		helper.OpaqueMapsEqual(s.Config, o.Config) &&
		maps.Equal(s.Env, o.Env)
}

// Validate returns the first problem with the secret's provider, path or name,
// with the message Nomad gives. Task validation wraps it with the secret's name.
func (s *Secret) Validate() error {
	switch {
	case s.Provider == "":
		return errors.New("secret provider cannot be empty")
	case s.Path == "":
		return errors.New("secret path cannot be empty")
	case !validSecretName.MatchString(s.Name):
		return fmt.Errorf("secret name must match regex %s", validSecretName)
	}
	return nil
}

// builtIn reports whether the secret uses a provider built into the client,
// rather than a secrets provider plugin.
func (s *Secret) builtIn() bool {
	return s.Provider == SecretProviderNomad || s.Provider == SecretProviderVault
}

// secretErrors validates the task's secrets with Nomad's messages. Built-in
// providers take config and plugins take env, and the vault provider reads with
// the token of the task's vault block.
func (t *Task) secretErrors() []error {
	var errs []error
	seen := make(map[string]bool, len(t.Secrets))
	for i, s := range t.Secrets {
		if s == nil {
			errs = append(errs, fmt.Errorf("Secret %d is empty", i))
			continue
		}
		if seen[s.Name] {
			errs = append(errs, fmt.Errorf("Duplicate secret %q found", s.Name))
			continue
		}
		seen[s.Name] = true
		if err := s.Validate(); err != nil {
			errs = append(errs, fmt.Errorf("Secret %q is invalid: %w", s.Name, err))
		}
		switch {
		case s.Provider == "":
		case !s.builtIn() && len(s.Config) > 0:
			errs = append(errs, fmt.Errorf("custom plugin provider %s cannot use the config block", s.Provider))
		case s.builtIn() && len(s.Env) > 0:
			errs = append(errs, fmt.Errorf("%s provider cannot use the env block", s.Provider))
		}
		if s.Provider == SecretProviderVault && t.Vault == nil {
			errs = append(errs, fmt.Errorf("Secret %q has provider %q but no vault block", s.Name, s.Provider))
		}
	}
	return errs
}

// SecretProviders returns the providers the group's tasks read secrets from,
// sorted and without repeats.
func (tg *TaskGroup) SecretProviders() []string {
	var providers []string
	for _, task := range tg.Tasks {
		if task == nil {
			continue
		}
		for _, s := range task.Secrets {
			if s != nil {
				providers = append(providers, s.Provider)
			}
		}
	}
	slices.Sort(providers)
	return slices.Compact(providers)
}
