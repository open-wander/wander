// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package admission

import (
	"errors"
	"os/exec"
)

// agentIsRoot has no meaning on Windows, where the server does not switch a
// child process to another account.
func agentIsRoot() bool {
	return false
}

// setPluginUser always fails on Windows: refusing is safer than silently
// running a controller as the server's own account when the configuration
// asked for another one.
func setPluginUser(_ *exec.Cmd, _ string) error {
	return errors.New("running a controller as another user is not supported on this platform")
}
