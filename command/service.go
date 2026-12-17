// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"strings"

	"github.com/mitchellh/cli"
)

type ServiceCommand struct {
	Meta
}

func (c *ServiceCommand) Help() string {
	helpText := `
Usage: wander service <subcommand> [options]

  This command groups subcommands for interacting with the services API.

  List services:

      $ wander service list

  Detail an individual service:

      $ wander service info <service_name>

  Delete an individual service registration:

      $ wander service delete <service_name> <service_id>

  Please see the individual subcommand help for detailed usage information.
`
	return strings.TrimSpace(helpText)
}

func (c *ServiceCommand) Name() string { return "service" }

func (c *ServiceCommand) Synopsis() string { return "Interact with registered services" }

func (c *ServiceCommand) Run(_ []string) int { return cli.RunResultHelp }
