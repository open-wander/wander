// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"strings"

	"github.com/mitchellh/cli"
)

type OperatorMigrateCommand struct {
	Meta
}

func (c *OperatorMigrateCommand) Help() string {
	helpText := `
Usage: wander operator migrate <subcommand> [options]

  Moves the configuration and jobs of a cluster that cannot be upgraded in
  place, for example a later Nomad release, to Wander. A cluster on Nomad 1.6.5
  does not need this: upgrade it in place instead.

  The export reads the source cluster through its public HTTP API only and
  makes no change to it. The export file is always encrypted with age, to a
  passphrase or to a key pair.

  Create a key pair to encrypt the export to:

      $ wander operator migrate keygen -out migrate-key.txt

  Export a cluster:

      $ wander operator migrate export -source-address https://nomad.example:4646 \
          -out cluster.age

  Please see the individual subcommand help for detailed usage information.
`
	return strings.TrimSpace(helpText)
}

func (c *OperatorMigrateCommand) Synopsis() string {
	return "Moves a cluster that cannot be upgraded in place to Wander"
}

func (c *OperatorMigrateCommand) Name() string { return "operator migrate" }

func (c *OperatorMigrateCommand) Run(args []string) int {
	return cli.RunResultHelp
}
