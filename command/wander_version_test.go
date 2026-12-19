// Copyright (c) Open Wander contributors
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"testing"

	"github.com/open-wander/wander/api"
	"github.com/shoenig/test/must"
)

func TestWanderVersionHelpers(t *testing.T) {
	cases := []struct {
		name  string
		value string
		want  string
	}{
		{"release", "0.3.0", "0.3.0"},
		{"prerelease", "0.3.0-dev", "0.3.0-dev"},
		{"empty", "", "unknown"},
	}
	for _, tc := range cases {
		t.Run("member/"+tc.name, func(t *testing.T) {
			m := &api.AgentMember{Tags: map[string]string{"wander_version": tc.value}}
			must.Eq(t, tc.want, memberWanderVersion(m))
		})
		t.Run("node/"+tc.name, func(t *testing.T) {
			n := &api.NodeListStub{WanderVersion: tc.value}
			must.Eq(t, tc.want, nodeStubWanderVersion(n))
		})
	}

	t.Run("member/missing tag", func(t *testing.T) {
		must.Eq(t, "unknown", memberWanderVersion(&api.AgentMember{Tags: map[string]string{"build": "1.6.5"}}))
	})
	t.Run("member/nil tags", func(t *testing.T) {
		must.Eq(t, "unknown", memberWanderVersion(&api.AgentMember{}))
	})
	t.Run("nil pointers", func(t *testing.T) {
		must.Eq(t, "unknown", memberWanderVersion(nil))
		must.Eq(t, "unknown", nodeStubWanderVersion(nil))
	})
}
