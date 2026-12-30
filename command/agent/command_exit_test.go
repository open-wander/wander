// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"os"
	"strings"
	"syscall"
	"testing"

	"github.com/open-wander/wander/ci"
	"github.com/shoenig/test/must"
)

// TestSignalExitStatus checks the statuses against the packaged unit, which has
// to list them for a stop not to be recorded as a failure.
func TestSignalExitStatus(t *testing.T) {
	ci.Parallel(t)

	must.Eq(t, 130, signalExitStatus(os.Interrupt))
	must.Eq(t, 143, signalExitStatus(syscall.SIGTERM))

	unit, err := os.ReadFile("../../.release/linux/package/usr/lib/systemd/system/wander.service")
	must.NoError(t, err)
	must.True(t, strings.Contains(string(unit), "\nSuccessExitStatus=130 143\n"))
}
