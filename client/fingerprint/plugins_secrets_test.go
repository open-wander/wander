// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Secrets Provider Fingerprint Tests
//
// Project: Wander
//
// Covers advertising the built-in providers on clients with and without a
// vault block.
// -------------------------------------------------------------------------------

package fingerprint

import (
	"testing"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/client/config"
	"github.com/open-wander/wander/helper/testlog"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/shoenig/test/must"
)

// Nomad 2.1.1 advertises both built-in providers at 1.0.0, on a client with
// no vault block too.
func TestPluginsSecretsFingerprint(t *testing.T) {
	ci.Parallel(t)

	withVault := config.DefaultConfig()
	withVault.VaultConfig.Enabled = new(true)
	withoutVault := config.DefaultConfig()
	withoutVault.VaultConfig = nil

	cases := map[string]*config.Config{
		"vault enabled":  withVault,
		"no vault block": withoutVault,
	}
	for name, conf := range cases {
		t.Run(name, func(t *testing.T) {
			fp := NewPluginsSecretsFingerprint(testlog.HCLogger(t))
			req := &FingerprintRequest{Config: conf, Node: &structs.Node{}}
			var resp FingerprintResponse
			must.NoError(t, fp.Fingerprint(req, &resp))
			must.True(t, resp.Detected)
			must.Eq(t, map[string]string{
				"plugins.secrets.nomad.version": "1.0.0",
				"plugins.secrets.vault.version": "1.0.0",
			}, resp.Attributes)
		})
	}
}
