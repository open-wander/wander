// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

//go:build !windows

package admission

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"syscall"

	"github.com/open-wander/wander/helper/users"
)

// agentIsRoot reports whether the server process itself runs as root. A root
// server that launched a controller without a user would hand the controller
// root as well, which is why that combination is refused outright.
func agentIsRoot() bool {
	return os.Geteuid() == 0
}

// setPluginUser makes cmd run as username. A controller is third-party code
// that reads every job submitted to the region, so it never runs as root, no
// matter who asked for it.
func setPluginUser(cmd *exec.Cmd, username string) error {
	u, err := users.Lookup(username)
	if err != nil {
		return fmt.Errorf("cannot look up user %q: %w", username, err)
	}

	// Narrowed here rather than in pluginCredential so that the bound the
	// parse enforces stays next to the conversion that relies on it.
	parsedUID, err := strconv.ParseUint(u.Uid, 10, 32)
	if err != nil {
		return fmt.Errorf("cannot parse the uid of user %q: %w", username, err)
	}
	uid := uint32(parsedUID)

	parsedGID, err := strconv.ParseUint(u.Gid, 10, 32)
	if err != nil {
		return fmt.Errorf("cannot parse the gid of user %q: %w", username, err)
	}
	gid := uint32(parsedGID)

	groupStrings, err := u.GroupIds()
	if err != nil {
		return fmt.Errorf("cannot look up the groups of user %q: %w", username, err)
	}

	credential, err := pluginCredential(username, uid, gid, groupStrings)
	if err != nil {
		return err
	}

	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.Credential = credential
	return nil
}

// pluginCredential builds the credential a controller process runs with, or
// refuses the user.
//
// The supplementary groups are checked as well as the primary one. A user who
// is a member of group 0 reads and writes everything that group owns, which on
// a server is the agent's own configuration and its plugin directory, so such a
// user is no safer to run a controller as than root itself. It is refused
// rather than quietly dropped from the list, because an operator who named that
// user meant something by it and should hear that it cannot be done.
func pluginCredential(username string, uid, gid uint32, groupIDs []string) (*syscall.Credential, error) {
	if uid == 0 || gid == 0 {
		return nil, fmt.Errorf("user %q is root; a controller never runs as root", username)
	}

	groups := make([]uint32, 0, len(groupIDs))
	for _, s := range groupIDs {
		g, err := strconv.ParseUint(s, 10, 32)
		if err != nil {
			return nil, fmt.Errorf("cannot parse a group of user %q: %w", username, err)
		}
		if g == 0 {
			return nil, fmt.Errorf(
				"user %q is a member of group 0; a controller never runs with the root group",
				username)
		}
		groups = append(groups, uint32(g))
	}

	return &syscall.Credential{
		Uid:    uid,
		Gid:    gid,
		Groups: groups,
	}, nil
}
