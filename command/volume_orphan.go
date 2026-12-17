// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"strings"

	"github.com/mitchellh/cli"
)

type VolumeOrphanCommand struct {
	Meta
}

func (c *VolumeOrphanCommand) Name() string { return "orphan" }

func (c *VolumeOrphanCommand) Run(args []string) int {
	return cli.RunResultHelp
}

func (c *VolumeOrphanCommand) Synopsis() string {
	return "Interact with orphaned host volumes"
}

func (c *VolumeOrphanCommand) Help() string {
	helpText := `
Usage: wander volume orphan <subcommand> [options] [args]

  This command groups subcommands for interacting with orphaned dynamic host
  volumes: volumes that a node advertises and the servers hold no record of.

  Display a list of orphaned volumes:

      $ wander volume orphan list

  Remove an orphaned volume from its node:

      $ wander volume orphan delete -mode=<delete|forget> <node id> <volume id>

  Please see the individual subcommand help for detailed usage information.
`
	return strings.TrimSpace(helpText)
}
