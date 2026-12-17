// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"strings"

	"github.com/mitchellh/cli"
)

type VolumeCommand struct {
	Meta
}

func (c *VolumeCommand) Help() string {
	helpText := `
Usage: wander volume <subcommand> [options]

  volume groups commands that interact with volumes.

  Register a new volume or update an existing volume:

      $ wander volume register <input>

  Examine the status of a volume:

      $ wander volume status <id>

  Deregister an unused volume:

      $ wander volume deregister <id>

  Detach an unused volume:

      $ wander volume detach <vol id> <node id>

  Create an external volume and register it:

      $ wander volume create <input>

  Delete an external volume and deregister it:

      $ wander volume delete <external id>

  List the claims that bind task groups to dynamic host volumes, or delete one:

      $ wander volume claim list
      $ wander volume claim delete <claim id>

  List orphaned dynamic host volumes, or remove one from its node:

      $ wander volume orphan list
      $ wander volume orphan delete -mode=<delete|forget> <node id> <volume id>

  Please see the individual subcommand help for detailed usage information.
`
	return strings.TrimSpace(helpText)
}

func (c *VolumeCommand) Name() string {
	return "volume"
}

func (c *VolumeCommand) Synopsis() string {
	return "Interact with volumes"
}

func (c *VolumeCommand) Run(args []string) int {
	return cli.RunResultHelp
}
