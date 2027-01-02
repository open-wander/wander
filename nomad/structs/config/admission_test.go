// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package config

import (
	"strings"
	"testing"
	"time"

	"github.com/shoenig/test/must"
)

const (
	sumA = "0000000000000000000000000000000000000000000000000000000000000001"
	sumB = "0000000000000000000000000000000000000000000000000000000000000002"
)

// validConfig is an admission configuration that passes, which each test then
// breaks in one way.
func validConfig() *AdmissionConfig {
	return &AdmissionConfig{
		PluginDir: "/opt/wander/admission",
		Controllers: []*AdmissionControllerConfig{{
			Name:   "nacp",
			Plugin: "nacp",
			SHA256: sumA,
		}},
	}
}

func canonical(t *testing.T, a *AdmissionConfig) *AdmissionConfig {
	t.Helper()
	must.NoError(t, a.Canonicalize())
	return a
}

func TestAdmissionConfig_Defaults(t *testing.T) {
	t.Parallel()

	a := canonical(t, validConfig())
	must.Eq(t, DefaultAdmissionTotalTimeout, a.TotalTimeout)

	c := a.Controllers[0]
	must.Eq(t, DefaultAdmissionTimeout, c.Timeout)
	must.Eq(t, DefaultAdmissionStartupTimeout, c.StartupTimeout)
	must.Eq(t, DefaultAdmissionMaxMessageSize, c.MaxMessageSize)
	must.Eq(t, AdmissionFailurePolicyFail, c.FailurePolicy)

	warnings, err := a.Validate()
	must.NoError(t, err)
	must.SliceEmpty(t, warnings)
}

func TestAdmissionConfig_Validate(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		build func(*AdmissionConfig)
		want  string
	}{
		{
			name:  "no plugin_dir with a controller",
			build: func(a *AdmissionConfig) { a.PluginDir = "" },
			want:  "plugin_dir is required",
		},
		{
			name:  "relative plugin_dir",
			build: func(a *AdmissionConfig) { a.PluginDir = "admission" },
			want:  "must be an absolute path",
		},
		{
			name: "duplicate controller name",
			build: func(a *AdmissionConfig) {
				a.Controllers = append(a.Controllers, &AdmissionControllerConfig{
					Name: "nacp", Plugin: "other", SHA256: sumB,
				})
			},
			want: `admission controller "nacp": configured more than once`,
		},
		{
			name:  "missing sha256",
			build: func(a *AdmissionConfig) { a.Controllers[0].SHA256 = "" },
			want:  "sha256 is required",
		},
		{
			name:  "sha256 that is not hexadecimal",
			build: func(a *AdmissionConfig) { a.Controllers[0].SHA256 = strings.Repeat("z", 64) },
			want:  "is not hexadecimal",
		},
		{
			name:  "sha256 of the wrong length",
			build: func(a *AdmissionConfig) { a.Controllers[0].SHA256 = "abcd" },
			want:  "bytes, not 32",
		},
		{
			name:  "plugin with a path separator",
			build: func(a *AdmissionConfig) { a.Controllers[0].Plugin = "sub/nacp" },
			want:  "is not a file name in plugin_dir",
		},
		{
			name:  "plugin that climbs out of plugin_dir",
			build: func(a *AdmissionConfig) { a.Controllers[0].Plugin = "../nacp" },
			want:  "is not a file name in plugin_dir",
		},
		{
			name:  "plugin that is the parent directory",
			build: func(a *AdmissionConfig) { a.Controllers[0].Plugin = ".." },
			want:  "is not a file name in plugin_dir",
		},
		{
			name:  "plugin with an absolute path",
			build: func(a *AdmissionConfig) { a.Controllers[0].Plugin = "/usr/bin/nacp" },
			want:  "is not a file name in plugin_dir",
		},
		{
			name:  "unknown failure policy",
			build: func(a *AdmissionConfig) { a.Controllers[0].FailurePolicy = "warn" },
			want:  `unknown failure_policy "warn"`,
		},
		{
			name:  "negative timeout",
			build: func(a *AdmissionConfig) { a.Controllers[0].Timeout = -time.Second },
			want:  "timeout must be greater than zero",
		},
		{
			name:  "neither plugin nor address",
			build: func(a *AdmissionConfig) { a.Controllers[0].Plugin = "" },
			want:  "names neither plugin nor address",
		},
		{
			name:  "both plugin and address",
			build: func(a *AdmissionConfig) { a.Controllers[0].Address = "controller:9000" },
			want:  "names both plugin and address",
		},
		{
			name: "address alone is not supported yet",
			build: func(a *AdmissionConfig) {
				a.Controllers[0].Plugin = ""
				a.Controllers[0].SHA256 = ""
				a.Controllers[0].Address = "controller:9000"
			},
			want: "remote controllers are not supported in this release",
		},
		{
			name:  "unknown key in a controller",
			build: func(a *AdmissionConfig) { a.Controllers[0].ExtraKeysHCL = []string{"shaw256"} },
			want:  "unexpected keys shaw256",
		},
		{
			name:  "unknown key in the block",
			build: func(a *AdmissionConfig) { a.ExtraKeysHCL = []string{"plugn_dir"} },
			want:  "unexpected keys plugn_dir",
		},
		{
			name:  "empty skipped namespace",
			build: func(a *AdmissionConfig) { a.Controllers[0].SkipNamespaces = []string{""} },
			want:  "skip_namespaces holds an empty namespace",
		},
		{
			name:  "env name with an equals sign",
			build: func(a *AdmissionConfig) { a.Controllers[0].Env = map[string]string{"A=B": "c"} },
			want:  "holds an = or a null byte",
		},
		{
			name:  "controller name with a slash",
			build: func(a *AdmissionConfig) { a.Controllers[0].Name = "team/nacp" },
			want:  `holds "/"`,
		},
		{
			name:  "controller name starting with a dot",
			build: func(a *AdmissionConfig) { a.Controllers[0].Name = ".nacp" },
			want:  "must start with a letter or a digit",
		},
		{
			name:  "controller name that is too long",
			build: func(a *AdmissionConfig) { a.Controllers[0].Name = strings.Repeat("a", 65) },
			want:  "is longer than 64 characters",
		},
		{
			name:  "total_timeout of zero is refused once set explicitly",
			build: func(a *AdmissionConfig) { a.TotalTimeout = -time.Second },
			want:  "total_timeout must be greater than zero",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			a := validConfig()
			must.NoError(t, a.Canonicalize())
			tc.build(a)

			_, err := a.Validate()
			must.ErrorContains(t, err, tc.want)
		})
	}
}

// TestAdmissionConfig_ValidateReportsEveryProblem checks that an operator
// fixing a configuration file sees all of its problems at once.
func TestAdmissionConfig_ValidateReportsEveryProblem(t *testing.T) {
	t.Parallel()

	a := canonical(t, &AdmissionConfig{
		PluginDir: "relative",
		Controllers: []*AdmissionControllerConfig{{
			Name:          "nacp",
			FailurePolicy: "warn",
		}},
	})

	_, err := a.Validate()
	must.Error(t, err)
	must.ErrorContains(t, err, "must be an absolute path")
	must.ErrorContains(t, err, "names neither plugin nor address")
	must.ErrorContains(t, err, `unknown failure_policy "warn"`)
}

// TestAdmissionConfig_TimeoutSumWarning checks the warning an operator gets
// when the controllers cannot all be called inside one admission.
func TestAdmissionConfig_TimeoutSumWarning(t *testing.T) {
	t.Parallel()

	a := canonical(t, &AdmissionConfig{
		PluginDir:    "/opt/wander/admission",
		TotalTimeout: 3 * time.Second,
		Controllers: []*AdmissionControllerConfig{
			{Name: "a", Plugin: "a", SHA256: sumA, Timeout: 2 * time.Second},
			{Name: "b", Plugin: "b", SHA256: sumB, Timeout: 2 * time.Second},
		},
	})

	warnings, err := a.Validate()
	must.NoError(t, err)
	must.SliceLen(t, 1, warnings)
	must.ErrorContains(t, warnings[0], "above total_timeout")
}

func TestAdmissionConfig_Canonicalize_BadValues(t *testing.T) {
	t.Parallel()

	cases := []struct {
		name  string
		build func(*AdmissionConfig)
		want  string
	}{
		{
			name:  "total_timeout that is not a duration",
			build: func(a *AdmissionConfig) { a.TotalTimeoutHCL = "soon" },
			want:  "total_timeout \"soon\" is not a duration",
		},
		{
			name:  "timeout that is not a duration",
			build: func(a *AdmissionConfig) { a.Controllers[0].TimeoutHCL = "soon" },
			want:  "timeout \"soon\" is not a duration",
		},
		{
			name:  "startup_timeout that is not a duration",
			build: func(a *AdmissionConfig) { a.Controllers[0].StartupTimeoutHCL = "soon" },
			want:  "startup_timeout \"soon\" is not a duration",
		},
		{
			name:  "max_message_size that is not a size",
			build: func(a *AdmissionConfig) { a.Controllers[0].MaxMessageSizeHCL = "plenty" },
			want:  "is not a size",
		},
		{
			name:  "max_message_size above the limit",
			build: func(a *AdmissionConfig) { a.Controllers[0].MaxMessageSizeHCL = "1GB" },
			want:  "is above the",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			a := validConfig()
			tc.build(a)
			must.ErrorContains(t, a.Canonicalize(), tc.want)
		})
	}
}

func TestAdmissionConfig_Fingerprint(t *testing.T) {
	t.Parallel()

	base := canonical(t, validConfig())
	fp := base.Fingerprint()
	must.StrHasPrefix(t, "", fp)
	must.Eq(t, 64, len(fp))
	must.Eq(t, fp[:16], base.GossipFingerprint())

	// A server with no controller publishes no fingerprint, so a peer can tell
	// "no controllers" from "different controllers".
	must.Eq(t, "", DefaultAdmissionConfig().Fingerprint())
	must.Eq(t, "", (*AdmissionConfig)(nil).Fingerprint())
	must.Eq(t, "", DefaultAdmissionConfig().GossipFingerprint())

	differs := []struct {
		name  string
		build func(*AdmissionConfig)
	}{
		{"a different controller name", func(a *AdmissionConfig) { a.Controllers[0].Name = "other" }},
		{"a different plugin", func(a *AdmissionConfig) { a.Controllers[0].Plugin = "other" }},
		{"a different checksum", func(a *AdmissionConfig) { a.Controllers[0].SHA256 = sumB }},
		{"a different user", func(a *AdmissionConfig) { a.Controllers[0].User = "other" }},
		{"a different timeout", func(a *AdmissionConfig) { a.Controllers[0].Timeout = time.Minute }},
		{"a different startup timeout", func(a *AdmissionConfig) { a.Controllers[0].StartupTimeout = time.Minute }},
		{"a different failure policy", func(a *AdmissionConfig) {
			a.Controllers[0].FailurePolicy = AdmissionFailurePolicyIgnore
		}},
		{"a different message size", func(a *AdmissionConfig) { a.Controllers[0].MaxMessageSize = 1024 }},
		{"a different total timeout", func(a *AdmissionConfig) { a.TotalTimeout = time.Minute }},
		{"a skipped namespace", func(a *AdmissionConfig) { a.Controllers[0].SkipNamespaces = []string{"ops"} }},
		{"a different env value", func(a *AdmissionConfig) {
			a.Controllers[0].Env = map[string]string{"NACP_CONFIG": "/etc/other.hcl"}
		}},
		{"a second controller", func(a *AdmissionConfig) {
			a.Controllers = append(a.Controllers, &AdmissionControllerConfig{
				Name: "second", Plugin: "second", SHA256: sumB,
				Timeout: DefaultAdmissionTimeout, StartupTimeout: DefaultAdmissionStartupTimeout,
				FailurePolicy: AdmissionFailurePolicyFail, MaxMessageSize: DefaultAdmissionMaxMessageSize,
			})
		}},
	}

	for _, tc := range differs {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			other := canonical(t, validConfig())
			tc.build(other)
			must.NotEq(t, fp, other.Fingerprint(),
				must.Sprintf("%s should change the fingerprint", tc.name))
		})
	}

	// The published fingerprint is what a peer and a record reader see, so it
	// must not let anyone test guesses for a secret in env.
	t.Run("the published fingerprint hides env values", func(t *testing.T) {
		t.Parallel()

		withValue := canonical(t, validConfig())
		withValue.Controllers[0].Env = map[string]string{"POLICY_TOKEN": "s.badc0de"}
		withOther := canonical(t, validConfig())
		withOther.Controllers[0].Env = map[string]string{"POLICY_TOKEN": "s.0therc0de"}
		withName := canonical(t, validConfig())
		withName.Controllers[0].Env = map[string]string{"POLICY_URL": "s.badc0de"}

		// The value changes the internal digest, which is what a reload reads.
		must.NotEq(t, withValue.Fingerprint(), withOther.Fingerprint())
		// It does not change the published one. The name does.
		must.Eq(t, withValue.PublishedFingerprint(), withOther.PublishedFingerprint())
		must.NotEq(t, withValue.PublishedFingerprint(), withName.PublishedFingerprint())
		must.Eq(t, withValue.PublishedFingerprint()[:16], withValue.GossipFingerprint())

		// A reader of the published digest cannot confirm a guess with it.
		must.NotEq(t, withValue.Fingerprint(), withValue.PublishedFingerprint())

		must.Eq(t, "", DefaultAdmissionConfig().PublishedFingerprint())
		must.Eq(t, "", (*AdmissionConfig)(nil).PublishedFingerprint())
	})

	// The same rules written differently are the same rules.
	same := []struct {
		name  string
		build func(*AdmissionConfig)
	}{
		{"a different plugin directory", func(a *AdmissionConfig) { a.PluginDir = "/srv/admission" }},
		{"the checksum in capitals", func(a *AdmissionConfig) { a.Controllers[0].SHA256 = strings.ToUpper(sumA) }},
	}
	for _, tc := range same {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			other := canonical(t, validConfig())
			tc.build(other)
			must.Eq(t, fp, other.Fingerprint(),
				must.Sprintf("%s should not change the fingerprint", tc.name))
		})
	}

	// Skipped namespaces are a set: two servers that list them in a different
	// order enforce the same rules.
	first := canonical(t, validConfig())
	first.Controllers[0].SkipNamespaces = []string{"ops", "system"}
	second := canonical(t, validConfig())
	second.Controllers[0].SkipNamespaces = []string{"system", "ops"}
	must.Eq(t, first.Fingerprint(), second.Fingerprint())

	// The order of the controllers is not: one mutator may read what an
	// earlier one set.
	ordered := canonical(t, &AdmissionConfig{
		PluginDir: "/opt/wander/admission",
		Controllers: []*AdmissionControllerConfig{
			{Name: "a", Plugin: "a", SHA256: sumA},
			{Name: "b", Plugin: "b", SHA256: sumB},
		},
	})
	reversed := canonical(t, &AdmissionConfig{
		PluginDir: "/opt/wander/admission",
		Controllers: []*AdmissionControllerConfig{
			{Name: "b", Plugin: "b", SHA256: sumB},
			{Name: "a", Plugin: "a", SHA256: sumA},
		},
	})
	must.NotEq(t, ordered.Fingerprint(), reversed.Fingerprint())
}

func TestAdmissionControllerConfig_NeedsRestart(t *testing.T) {
	t.Parallel()

	base := func() *AdmissionControllerConfig {
		return &AdmissionControllerConfig{
			Name:           "nacp",
			Plugin:         "nacp",
			SHA256:         sumA,
			User:           "wander-admission",
			StartupTimeout: DefaultAdmissionStartupTimeout,
			Env:            map[string]string{"NACP_CONFIG": "/etc/nacp.hcl"},
			Timeout:        DefaultAdmissionTimeout,
			FailurePolicy:  AdmissionFailurePolicyFail,
			MaxMessageSize: DefaultAdmissionMaxMessageSize,
		}
	}

	restarts := map[string]func(*AdmissionControllerConfig){
		"a different plugin":         func(c *AdmissionControllerConfig) { c.Plugin = "other" },
		"a different checksum":       func(c *AdmissionControllerConfig) { c.SHA256 = sumB },
		"a different user":           func(c *AdmissionControllerConfig) { c.User = "other" },
		"a different env value":      func(c *AdmissionControllerConfig) { c.Env["NACP_CONFIG"] = "/etc/other.hcl" },
		"an added env variable":      func(c *AdmissionControllerConfig) { c.Env["EXTRA"] = "1" },
		"a removed env variable":     func(c *AdmissionControllerConfig) { delete(c.Env, "NACP_CONFIG") },
		"a different startup window": func(c *AdmissionControllerConfig) { c.StartupTimeout = time.Minute },
	}
	for name, change := range restarts {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			other := base()
			change(other)
			must.True(t, base().NeedsRestart(other), must.Sprintf("%s should restart the plugin", name))
		})
	}

	// These apply in place, which is what keeps the recovery runbook from
	// disturbing the controllers that are working.
	inPlace := map[string]func(*AdmissionControllerConfig){
		"a different call timeout":   func(c *AdmissionControllerConfig) { c.Timeout = time.Minute },
		"a different failure policy": func(c *AdmissionControllerConfig) { c.FailurePolicy = AdmissionFailurePolicyIgnore },
		"a different message size":   func(c *AdmissionControllerConfig) { c.MaxMessageSize = 1024 },
		"a skipped namespace":        func(c *AdmissionControllerConfig) { c.SkipNamespaces = []string{"ops"} },
		"the checksum in capitals":   func(c *AdmissionControllerConfig) { c.SHA256 = strings.ToUpper(sumA) },
	}
	for name, change := range inPlace {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			other := base()
			change(other)
			must.False(t, base().NeedsRestart(other), must.Sprintf("%s should apply in place", name))
		})
	}

	must.False(t, base().NeedsRestart(base()))
	must.True(t, base().NeedsRestart(nil))
	must.True(t, (*AdmissionControllerConfig)(nil).NeedsRestart(base()))
	must.False(t, (*AdmissionControllerConfig)(nil).NeedsRestart(nil))
}

func TestAdmissionConfig_CopyAndMerge(t *testing.T) {
	t.Parallel()

	a := canonical(t, validConfig())
	a.Controllers[0].Env = map[string]string{"A": "1"}
	a.Controllers[0].SkipNamespaces = []string{"ops"}

	clone := a.Copy()
	must.Eq(t, a.Fingerprint(), clone.Fingerprint())

	// A copy shares nothing, so a reload cannot mutate the running
	// configuration through it.
	clone.Controllers[0].Env["A"] = "2"
	clone.Controllers[0].SkipNamespaces[0] = "other"
	must.Eq(t, "1", a.Controllers[0].Env["A"])
	must.Eq(t, "ops", a.Controllers[0].SkipNamespaces[0])

	must.Nil(t, (*AdmissionConfig)(nil).Copy())
	must.Nil(t, (*AdmissionControllerConfig)(nil).Copy())

	// Merging nothing in keeps what there was.
	must.Eq(t, a.Fingerprint(), a.Merge(nil).Fingerprint())

	// Merging into nothing takes the other side whole.
	merged := (*AdmissionConfig)(nil).Merge(a)
	must.SliceLen(t, 1, merged.Controllers)
	must.Eq(t, "/opt/wander/admission", merged.PluginDir)
}

func TestAdmissionConfig_Controller(t *testing.T) {
	t.Parallel()

	a := canonical(t, validConfig())
	must.NotNil(t, a.Controller("nacp"))
	must.Nil(t, a.Controller("absent"))
	must.Nil(t, (*AdmissionConfig)(nil).Controller("nacp"))
}

func TestAdmissionControllerConfig_SkipsNamespace(t *testing.T) {
	t.Parallel()

	c := &AdmissionControllerConfig{SkipNamespaces: []string{"ops"}}
	must.True(t, c.SkipsNamespace("ops"))
	must.False(t, c.SkipsNamespace("default"))
	must.False(t, (*AdmissionControllerConfig)(nil).SkipsNamespace("ops"))
}
