// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"strings"
	"testing"

	"github.com/open-wander/wander/ci"
	"github.com/shoenig/test/must"
)

// TestVolumeCommands_NoUpdate checks that the volume commands have no update
// command: a host volume is updated by `volume create` or `volume register`
// with an ID in the specification.
func TestVolumeCommands_NoUpdate(t *testing.T) {
	ci.Parallel(t)

	cmds := Commands(nil, nil)
	var volume []string
	for name := range cmds {
		if strings.HasPrefix(name, "volume ") && strings.Count(name, " ") == 1 {
			volume = append(volume, name)
		}
	}
	must.SliceContains(t, volume, "volume create")
	must.SliceContains(t, volume, "volume register")
	for _, name := range volume {
		must.StrNotContains(t, name, "update")
	}
	must.MapNotContainsKey(t, cmds, "volume update")
	must.MapNotContainsKey(t, cmds, "volume host update")
}
