// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package nomad

import (
	"bytes"
	"strings"
	"testing"

	"github.com/hashicorp/go-hclog"
	"github.com/hashicorp/go-version"
	"github.com/hashicorp/serf/serf"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/shoenig/test/must"
)

// TestServersMeetMinimumWanderVersion_AllRegions checks that AllRegions counts
// every region's servers, so one old server anywhere blocks.
func TestServersMeetMinimumWanderVersion_AllRegions(t *testing.T) {
	ci.Parallel(t)
	min := version.Must(version.NewVersion("0.3.0"))
	alive := serf.StatusAlive

	upgraded := []serf.Member{gateMember("a", "global", "0.3.0", alive), gateMember("b", "eu", "0.3.0-dev", alive)}
	must.True(t, ServersMeetMinimumWanderVersion(upgraded, AllRegions, min))

	oldElsewhere := []serf.Member{gateMember("a", "global", "0.3.0", alive), gateMember("b", "eu", "0.2.0", alive)}
	must.False(t, ServersMeetMinimumWanderVersion(oldElsewhere, AllRegions, min))
	must.True(t, ServersMeetMinimumWanderVersion(oldElsewhere, "global", min))
}

// TestCheckPolicyOverrideName covers both names of the policy override
// capability against an upgraded cluster and one with a 0.2.0 server in
// another region. The current name is refused only while that server remains;
// the legacy name always passes and logs a deprecation warning.
func TestCheckPolicyOverrideName(t *testing.T) {
	ci.Parallel(t)
	alive := serf.StatusAlive
	upgraded := []serf.Member{gateMember("a", "global", "0.3.0", alive), gateMember("b", "eu", "0.3.0", alive)}
	mixed := []serf.Member{gateMember("a", "global", "0.3.0", alive), gateMember("b", "eu", "0.2.0", alive)}

	rules := func(capability string) string {
		return `namespace "default" { capabilities = ["` + capability + `"] }`
	}

	cases := []struct {
		name    string
		rules   string
		members []serf.Member
		wantErr string
		warn    bool
	}{
		{name: "current name, upgraded", rules: rules("policy-override"), members: upgraded},
		{name: "current name, old server in another region", rules: rules("policy-override"), members: mixed,
			wantErr: `uses "policy-override", which needs every server in every region on Wander 0.3.0 or later`},
		{name: "legacy name, upgraded", rules: rules("sentinel-override"), members: upgraded, warn: true},
		{name: "legacy name, old server", rules: rules("sentinel-override"), members: mixed, warn: true},
		{name: "neither name", rules: rules("read-job"), members: mixed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			logger := hclog.New(&hclog.LoggerOptions{Output: &buf, Level: hclog.Warn})
			err := checkPolicyRules(logger, tc.members, 0, &structs.ACLPolicy{Name: "p", Rules: tc.rules})
			if tc.wantErr != "" {
				must.ErrorContains(t, err, tc.wantErr)
			} else {
				must.NoError(t, err)
			}
			must.Eq(t, tc.warn, strings.Contains(buf.String(), "deprecated capability name"))
		})
	}
}

func TestCheckPolicyRules_OperatorCapabilities(t *testing.T) {
	ci.Parallel(t)

	upgraded := []serf.Member{gateMember("a", "global", "0.4.0", serf.StatusAlive)}
	mixed := append(upgraded[:1:1], gateMember("b", "eu", "0.3.1", serf.StatusAlive))
	cases := []struct {
		name    string
		rules   string
		members []serf.Member
		err     string
		warn    bool
	}{
		{name: "capabilities alone, upgraded", rules: `operator { capabilities = ["snapshot-save"] }`, members: upgraded},
		{
			name: "capabilities alone, old server", rules: `operator { capabilities = ["snapshot-save"] }`, members: mixed,
			err: "needs every server in every region on Wander 0.4.0 or later",
		},
		{name: "with a policy, old server", rules: "operator {\n policy = \"read\"\n capabilities = [\"snapshot-save\"]\n}", members: mixed},
		{name: "unknown with a policy", rules: "operator {\n policy = \"read\"\n capabilities = [\"license-read\"]\n}", members: upgraded, warn: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var buf bytes.Buffer
			logger := hclog.New(&hclog.LoggerOptions{Output: &buf, Level: hclog.Warn})
			err := checkPolicyRules(logger, tc.members, 0, &structs.ACLPolicy{Name: "p", Rules: tc.rules})
			if tc.err != "" {
				must.ErrorContains(t, err, tc.err)
			} else {
				must.NoError(t, err)
			}
			must.Eq(t, tc.warn, strings.Contains(buf.String(), "grant nothing"))
		})
	}
}
