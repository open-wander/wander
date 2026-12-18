// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"fmt"
	"strings"

	"github.com/open-wander/wander/helper/migrate"
	"github.com/posener/complete"
)

type OperatorMigrateKeygenCommand struct {
	Meta
}

func (c *OperatorMigrateKeygenCommand) Help() string {
	helpText := `
Usage: wander operator migrate keygen -out <file>

  Creates an age post-quantum hybrid key pair (ML-KEM-768 with X25519) for
  encrypting a migration export. The private key is written to the file with
  mode 0600 and the public key, which starts with age1pq1, is printed. Pass
  the public key to 'wander operator migrate export -recipient' and keep the
  private key file for the push. An existing file is never overwritten.

Keygen Options:

  -out=<file>
    The file to write the private key to. Required.
`
	return strings.TrimSpace(helpText)
}

func (c *OperatorMigrateKeygenCommand) Synopsis() string {
	return "Creates a key pair for encrypting a migration export"
}

func (c *OperatorMigrateKeygenCommand) Name() string { return "operator migrate keygen" }

func (c *OperatorMigrateKeygenCommand) AutocompleteFlags() complete.Flags {
	return complete.Flags{"-out": complete.PredictFiles("*")}
}

func (c *OperatorMigrateKeygenCommand) AutocompleteArgs() complete.Predictor {
	return complete.PredictNothing
}

func (c *OperatorMigrateKeygenCommand) Run(args []string) int {
	var out string
	flags := c.Meta.FlagSet(c.Name(), FlagSetNone)
	flags.Usage = func() { c.Ui.Output(c.Help()) }
	flags.StringVar(&out, "out", "", "")
	if err := flags.Parse(args); err != nil {
		return 1
	}
	if len(flags.Args()) != 0 {
		c.Ui.Error("This command takes no arguments")
		c.Ui.Error(commandErrorText(c))
		return 1
	}
	if out == "" {
		c.Ui.Error("The -out option is required")
		c.Ui.Error(commandErrorText(c))
		return 1
	}

	pub, err := migrate.WriteIdentityFile(out)
	if err != nil {
		c.Ui.Error(fmt.Sprintf("Error writing the private key: %v", err))
		return 1
	}
	c.Ui.Output(fmt.Sprintf("Private key written to %s (mode 0600). Keep it for the push.", out))
	c.Ui.Output("Public key: " + pub.String())
	return 0
}
