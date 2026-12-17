// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"strings"

	"github.com/mitchellh/cli"
)

// Ensure OperatorSchedulerCommand satisfies the cli.Command interface.
var _ cli.Command = &OperatorSchedulerCommand{}

type OperatorSchedulerCommand struct {
	Meta
}

func (o *OperatorSchedulerCommand) Help() string {
	helpText := `
Usage: wander operator scheduler <subcommand> [options]

  This command groups subcommands for interacting with Wander's scheduler
  subsystem.

  Get the scheduler configuration:

      $ wander operator scheduler get-config

  Set the scheduler to use the spread algorithm:

      $ wander operator scheduler set-config -scheduler-algorithm=spread

  Please see the individual subcommand help for detailed usage information.
`
	return strings.TrimSpace(helpText)
}

func (o *OperatorSchedulerCommand) Synopsis() string {
	return "Provides access to the scheduler configuration"
}

func (o *OperatorSchedulerCommand) Name() string { return "operator scheduler" }

func (o *OperatorSchedulerCommand) Run(_ []string) int { return cli.RunResultHelp }
