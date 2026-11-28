// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"strings"

	"github.com/mitchellh/cli"
)

type VolumeClaimCommand struct {
	Meta
}

func (c *VolumeClaimCommand) Name() string { return "claim" }

func (c *VolumeClaimCommand) Run(args []string) int {
	return cli.RunResultHelp
}

func (c *VolumeClaimCommand) Synopsis() string {
	return "Interact with task group host volume claims"
}

func (c *VolumeClaimCommand) Help() string {
	helpText := `
Usage: nomad volume claim <subcommand> [options] [args]

  This command groups subcommands for interacting with the claims that bind a
  task group to a dynamic host volume.

  Display a list of claims:

      $ nomad volume claim list

  Delete a claim:

      $ nomad volume claim delete <claim id>

  Please see the individual subcommand help for detailed usage information.
`
	return strings.TrimSpace(helpText)
}
