// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/open-wander/wander/ci"
	"github.com/shoenig/test/must"
)

func TestConfig_HostVolumeRegisterAllowedPaths(t *testing.T) {
	ci.Parallel(t)

	cases := map[string]string{
		"a.hcl":  "client {\n  host_volume_register_allowed_paths = [\"/srv\", \"/data\"]\n}\n",
		"a.json": `{"client": {"host_volume_register_allowed_paths": ["/srv", "/data"]}}`,
	}
	for name, content := range cases {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), name)
			must.NoError(t, os.WriteFile(path, []byte(content), 0o600))
			c, err := ParseConfigFile(path)
			must.NoError(t, err)
			must.Eq(t, []string{"/srv", "/data"}, c.Client.HostVolumeRegisterAllowedPaths)
			must.SliceEmpty(t, c.Client.ExtraKeysHCL)

			// A later source without the key keeps the list; one with it
			// replaces the list.
			must.Eq(t, []string{"/srv", "/data"}, c.Client.Merge(&ClientConfig{}).HostVolumeRegisterAllowedPaths)
			later := &ClientConfig{HostVolumeRegisterAllowedPaths: []string{"/other"}}
			must.Eq(t, []string{"/other"}, c.Client.Merge(later).HostVolumeRegisterAllowedPaths)
		})
	}

	bad := &ClientConfig{HostVolumeRegisterAllowedPaths: []string{"relative"}}
	must.ErrorContains(t, bad.validateClientDirs(), "absolute")
}
