// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Secrets Provider Fingerprint
//
// Project: Wander
//
// Advertises the secrets providers a client can fetch from, so that a task
// using a provider is only placed on a client that has it. The built-in nomad
// and vault providers are always advertised, whether or not the client has a
// vault block.
// -------------------------------------------------------------------------------

package fingerprint

import (
	"fmt"

	"github.com/hashicorp/go-hclog"
	"github.com/open-wander/wander/nomad/structs"
)

// secretsProviderAttribute is the node attribute that advertises a provider.
// The server adds a group constraint on it for each provider a job uses.
const secretsProviderAttribute = "plugins.secrets.%s.version"

// builtinSecretsProviderVersion is the version the built-in providers report,
// the same as Nomad 2.1.1's.
const builtinSecretsProviderVersion = "1.0.0"

// PluginsSecretsFingerprint advertises each secrets provider the client can
// fetch from.
type PluginsSecretsFingerprint struct {
	StaticFingerprinter
}

// NewPluginsSecretsFingerprint returns the secrets provider fingerprinter.
// It needs no logger while only the built-in providers exist.
func NewPluginsSecretsFingerprint(hclog.Logger) Fingerprint {
	return &PluginsSecretsFingerprint{}
}

// Fingerprint advertises the built-in providers. They need no check, since a
// fetch that cannot reach its store waits rather than fails.
func (f *PluginsSecretsFingerprint) Fingerprint(_ *FingerprintRequest, resp *FingerprintResponse) error {
	for _, provider := range []string{structs.SecretProviderNomad, structs.SecretProviderVault} {
		resp.AddAttribute(fmt.Sprintf(secretsProviderAttribute, provider), builtinSecretsProviderVersion)
	}
	resp.Detected = true
	return nil
}
