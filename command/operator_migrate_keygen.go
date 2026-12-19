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
Usage: wander operator migrate keygen [-signing] -out <file>

  Creates an age post-quantum hybrid key pair (ML-KEM-768 with X25519) for
  encrypting a migration export. The private key is written to the file with
  mode 0600 and the public key, which starts with age1pq1, is printed. Pass
  the public key to 'wander operator migrate export -recipient' and keep the
  private key file for the push. An existing file is never overwritten.

  With -signing, creates an Ed25519 signing key instead. An export encrypted
  to a public key must be signed, because anyone holding the public key can
  encrypt to it. The signing key is written to the file with mode 0600 and
  its verify key, which starts with wander-verify1, is printed. Keep the
  signing key file on the machine that runs the export and pass it to
  'wander operator migrate export -sign-key'; pass the verify key to
  'wander operator migrate push -verify-key'.

Keygen Options:

  -out=<file>
    The file to write the private key to. Required.

  -signing
    Create a signing key for the export instead of an encryption key pair.
`
	return strings.TrimSpace(helpText)
}

func (c *OperatorMigrateKeygenCommand) Synopsis() string {
	return "Creates a key pair or a signing key for a migration export"
}

func (c *OperatorMigrateKeygenCommand) Name() string { return "operator migrate keygen" }

func (c *OperatorMigrateKeygenCommand) AutocompleteFlags() complete.Flags {
	return complete.Flags{"-out": complete.PredictFiles("*"), "-signing": complete.PredictNothing}
}

func (c *OperatorMigrateKeygenCommand) AutocompleteArgs() complete.Predictor {
	return complete.PredictNothing
}

func (c *OperatorMigrateKeygenCommand) Run(args []string) int {
	var out string
	var signing bool
	flags := c.Meta.FlagSet(c.Name(), FlagSetNone)
	flags.Usage = func() { c.Ui.Output(c.Help()) }
	flags.StringVar(&out, "out", "", "")
	flags.BoolVar(&signing, "signing", false, "")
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

	if signing {
		pub, err := migrate.WriteSigningKeyFile(out)
		if err != nil {
			c.Ui.Error(fmt.Sprintf("Error writing the signing key: %v", err))
			return 1
		}
		c.Ui.Output(fmt.Sprintf("Signing key written to %s (mode 0600). Keep it for the export.", out))
		c.Ui.Output("Verify key: " + migrate.FormatVerifyKey(pub))
		return 0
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
