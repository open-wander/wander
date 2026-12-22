// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"path/filepath"
	"testing"

	"github.com/open-wander/wander/ci"
	"github.com/shoenig/test/must"
)

func TestClientConfig_Merge_CommonPluginDir(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name string
		a, b ClientConfig
		want string
	}{
		{"set in A, empty in B", ClientConfig{CommonPluginDir: "/a/c"}, ClientConfig{}, "/a/c"},
		{"empty in A, set in B", ClientConfig{}, ClientConfig{CommonPluginDir: "/b/c"}, "/b/c"},
		{"both set, B wins", ClientConfig{CommonPluginDir: "/a/c"}, ClientConfig{CommonPluginDir: "/b/c"}, "/b/c"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			must.Eq(t, tc.want, tc.a.Merge(&tc.b).CommonPluginDir)
		})
	}
}

func TestAgent_ClientConfig_CommonPluginDir(t *testing.T) {
	ci.Parallel(t)

	dataDir := t.TempDir()
	cases := []struct {
		name       string
		dataDir    string
		common     string
		hostPlugin string
		want       string
		wantErr    string
	}{
		{name: "data_dir only", dataDir: dataDir, want: filepath.Join(dataDir, "common_plugins")},
		{name: "explicit", dataDir: dataDir, common: "/x/c", want: "/x/c"},
		{name: "nothing set", want: ""},
		{name: "explicit without data_dir", common: "/x/c", want: "/x/c"},
		{name: "derived secrets dir equals host volume plugin dir", dataDir: dataDir,
			hostPlugin: filepath.Join(dataDir, "common_plugins", "secrets"),
			wantErr:    "host_volume_plugin_dir and common_plugin_dir/secrets must be different directories"},
		{name: "unclean common plugin dir", dataDir: dataDir,
			common: dataDir + "/y/../p/", hostPlugin: filepath.Join(dataDir, "p", "secrets"),
			wantErr: "must be different directories"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			conf := DefaultConfig()
			conf.DataDir = tc.dataDir
			conf.Client.Enabled = true
			conf.Client.CommonPluginDir = tc.common
			conf.Client.HostVolumePluginDir = tc.hostPlugin
			c, err := convertClientConfig(conf)
			if tc.wantErr != "" {
				must.ErrorContains(t, err, tc.wantErr)
				return
			}
			must.NoError(t, err)
			must.Eq(t, tc.want, c.CommonPluginDir)
		})
	}
}
