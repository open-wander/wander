// Copyright (c) Open Wander contributors
// SPDX-License-Identifier: MPL-2.0

package version

import (
	"testing"

	"github.com/shoenig/test/must"
)

func TestPublicAndCompatibilityVersionsAreIndependent(t *testing.T) {
	must.Eq(t, "0.3.0-dev", GetVersion().VersionNumber())
	must.Eq(t, "1.6.5", ClusterCompatibilityVersion)
}

func TestWanderVersionConstantsArePinned(t *testing.T) {
	// Older Wander servers read this tag in the minimum-version gate, so its
	// name must never change.
	must.Eq(t, "wander_version", WanderVersionTag)
	must.Eq(t, "unknown", UnknownWanderVersion)
}
