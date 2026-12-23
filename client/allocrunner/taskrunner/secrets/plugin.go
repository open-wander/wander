// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Plugin Secrets
//
// Project: Wander
//
// Fetches secrets from plugins an operator installs on the client, with the
// error texts of Nomad 2.1.1. An error a plugin reports is redacted of the
// secret values the plugin was given or could have read, and bounded, before
// it reaches a task event.
// -------------------------------------------------------------------------------

package secrets

import (
	"context"
	"errors"
	"fmt"

	"github.com/hashicorp/go-multierror"
	"github.com/open-wander/wander/client/execplugin"
	"github.com/open-wander/wander/client/secretsplugin"
	"github.com/open-wander/wander/helper/redact"
	"github.com/open-wander/wander/nomad/structs"
)

// Split separates the secrets the client fetches itself from those it asks a
// plugin for, keeping the task's order in each.
func Split(secrets []*structs.Secret) (builtIn, plugin []*structs.Secret) {
	for _, s := range secrets {
		if s.BuiltIn() {
			builtIn = append(builtIn, s)
		} else {
			plugin = append(plugin, s)
		}
	}
	return builtIn, plugin
}

// LookupPlugins finds the plugin of each plugin secret in dir, keyed by
// provider. Every missing plugin is named in one error, worded as Nomad 2.1.1
// words it.
func LookupPlugins(dir string, secrets []*structs.Secret) (map[string]execplugin.Candidate, error) {
	found := make(map[string]execplugin.Candidate)
	missing := make(map[string]bool)
	var mErr *multierror.Error
	for _, s := range secrets {
		if _, ok := found[s.Provider]; ok || missing[s.Provider] {
			continue
		}
		c, err := secretsplugin.Lookup(dir, s.Provider)
		if err != nil {
			missing[s.Provider] = true
			mErr = multierror.Append(mErr, fmt.Errorf("plugin not found: %q", s.Provider))
			continue
		}
		found[s.Provider] = c
	}
	return found, mErr.ErrorOrNil()
}

// FetchPlugin fetches one secret from its plugin. known holds the values the
// plugin was given or could have read, which are removed from an error the
// plugin reports before the error is returned.
func FetchPlugin(ctx context.Context, c execplugin.Candidate, s *structs.Secret, req secretsplugin.FetchRequest, known []string) (map[string]string, error) {
	values, err := secretsplugin.Runner{}.Fetch(ctx, c, req)
	switch {
	case err == nil:
		return values, nil
	case ctx.Err() != nil:
		return nil, ctx.Err()
	}
	if re, ok := errors.AsType[*secretsplugin.ResponseError](err); ok {
		msg := execplugin.Sanitize([]byte(redact.String(re.Message, known)))
		return nil, fmt.Errorf("provider %q for secret %q response contained error: %q", s.Provider, s.Name, msg)
	}
	return nil, fmt.Errorf("failed executing plugin %q for secret %q: %w", s.Provider, s.Name, err)
}
