// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"strings"

	"github.com/mitchellh/cli"
)

type ACLTokenCommand struct {
	Meta
}

func (f *ACLTokenCommand) Help() string {
	helpText := `
Usage: wander acl token <subcommand> [options] [args]

  This command groups subcommands for interacting with ACL tokens. Wander's ACL
  system can be used to control access to data and APIs. ACL tokens are
  associated with one or more ACL policies which grant specific capabilities.
  For a full guide see: https://openwander.org/wander/guides/acl.html

  Create an ACL token:

      $ wander acl token create -name "my-token" -policy foo -policy bar

  Lookup a token and display its associated policies:

      $ wander acl policy info <token_accessor_id>

  Revoke an ACL token:

      $ wander acl policy delete <token_accessor_id>

  Please see the individual subcommand help for detailed usage information.
`
	return strings.TrimSpace(helpText)
}

func (f *ACLTokenCommand) Synopsis() string {
	return "Interact with ACL tokens"
}

func (f *ACLTokenCommand) Name() string { return "acl token" }

func (f *ACLTokenCommand) Run(args []string) int {
	return cli.RunResultHelp
}
