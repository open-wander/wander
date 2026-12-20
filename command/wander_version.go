// Copyright (c) Open Wander contributors
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"github.com/open-wander/wander/api"
	"github.com/open-wander/wander/version"
)

// memberWanderVersion returns the Wander release a server advertises in its
// serf tags, or the placeholder for Nomad 1.6.5 servers that carry no tag.
func memberWanderVersion(m *api.AgentMember) string {
	if m == nil {
		return version.UnknownWanderVersion
	}
	return orVersionUnknown(m.Tags[version.WanderVersionTag])
}

// nodeStubWanderVersion returns the Wander release a client reported, or the
// placeholder when it reported none.
func nodeStubWanderVersion(n *api.NodeListStub) string {
	if n == nil {
		return version.UnknownWanderVersion
	}
	return orVersionUnknown(n.WanderVersion)
}

func orVersionUnknown(s string) string {
	if s == "" {
		return version.UnknownWanderVersion
	}
	return s
}
