// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package hostvolume

import (
	"context"
	"fmt"
	"os"
	"testing"

	"github.com/shoenig/test/must"
)

// A plugin runs as the user of the agent: the runner sets no credentials, so
// it never gains or drops a user or group.
func TestRunPlugin_RunsAsAgentUser(t *testing.T) {
	dir := t.TempDir()
	p := writePlugin(t, dir, "plug", `echo "$(id -u) $(id -g)"`, 0o755)
	res, err := runPlugin(context.Background(), p, nil, []string{"PATH=" + pluginPath}, Limits{Stdout: 64, Stderr: 64})
	must.NoError(t, err)
	must.Eq(t, fmt.Sprintf("%d %d\n", os.Getuid(), os.Getgid()), string(res.Stdout))
}
