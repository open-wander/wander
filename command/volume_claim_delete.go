// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"fmt"
	"strings"

	"github.com/open-wander/wander/api"
	"github.com/posener/complete"
)

type VolumeClaimDeleteCommand struct {
	Meta

	// isTerminal reports whether a question can be asked. Nil means the real
	// standard streams; tests set it.
	isTerminal func() bool
}

func (c *VolumeClaimDeleteCommand) Help() string {
	helpText := `
Usage: wander volume claim delete [options] <claim id>

  Delete a claim that binds a task group to a dynamic host volume. The
  argument is a claim ID or ID prefix. A prefix that matches several claims
  lists them and deletes nothing.

  After the claim is deleted, the allocation will no longer stick to the
  volume on its next reschedule or migration. The command asks for
  confirmation on a terminal and refuses without one unless -y is given.

  When ACLs are enabled, this command requires a token with the
  'host-volume-write' capability for the namespace of the claim.

General Options:

  ` + generalOptionsUsage(usageOptsDefault) + `

Claim Delete Options:

  -y
    Do not ask for confirmation.
`
	return strings.TrimSpace(helpText)
}

func (c *VolumeClaimDeleteCommand) Synopsis() string {
	return "Delete a task group host volume claim"
}

func (c *VolumeClaimDeleteCommand) AutocompleteFlags() complete.Flags {
	return mergeAutocompleteFlags(c.Meta.AutocompleteFlags(FlagSetClient),
		complete.Flags{"-y": complete.PredictNothing})
}

func (c *VolumeClaimDeleteCommand) AutocompleteArgs() complete.Predictor {
	return complete.PredictNothing
}

func (c *VolumeClaimDeleteCommand) Name() string { return "volume claim delete" }

func (c *VolumeClaimDeleteCommand) Run(args []string) int {
	var yes bool

	flags := c.Meta.FlagSet(c.Name(), FlagSetClient)
	flags.Usage = func() { c.Ui.Output(c.Help()) }
	flags.BoolVar(&yes, "y", false, "")

	if err := flags.Parse(args); err != nil {
		c.Ui.Error(fmt.Sprintf("Error parsing arguments %s", err))
		return 1
	}

	args = flags.Args()
	if len(args) != 1 {
		c.Ui.Error("This command takes one argument: <claim id>")
		c.Ui.Error(commandErrorText(c))
		return 1
	}
	id := args[0]

	client, err := c.Meta.Client()
	if err != nil {
		c.Ui.Error(fmt.Sprintf("Error initializing client: %s", err))
		return 1
	}

	claims, _, err := client.HostVolumes().ListClaims(&api.HostVolumeClaimListRequest{ClaimID: id}, nil)
	if err != nil {
		c.Ui.Error(fmt.Sprintf("Error querying claims: %s", err))
		return 1
	}
	if len(claims) == 0 {
		c.Ui.Error(fmt.Sprintf("No claims with prefix or ID %q found", id))
		return 1
	}
	claim := pickClaim(claims, id)
	if claim == nil {
		c.Ui.Error(fmt.Sprintf("Prefix matched multiple claims\n\n%s", formatHostClaims(claims, fullId)))
		return 1
	}

	c.Ui.Output(formatHostClaim(claim))
	c.Ui.Output("\nThe allocation will no longer stick to the volume on its next reschedule or migration.")

	question := fmt.Sprintf("Are you sure you want to delete claim %q? [y/N]", claim.ID)
	if proceed, code := confirmHostAction(c.Ui, c.isTerminal, yes, question, "Cancelling claim delete"); !proceed {
		return code
	}

	// The claim is deleted in its own namespace, not that of the client.
	if _, err := client.HostVolumes().DeleteClaim(claim.ID, &api.WriteOptions{Namespace: claim.Namespace}); err != nil {
		c.Ui.Error(fmt.Sprintf("Error deleting claim: %s", err))
		return 1
	}
	c.Ui.Output(fmt.Sprintf("Task group host volume claim %s successfully deleted", claim.ID))
	return 0
}

// pickClaim applies the rule for volumes: one match, or exactly one match
// whose ID equals the argument.
func pickClaim(claims []*api.HostVolumeClaim, id string) *api.HostVolumeClaim {
	if len(claims) == 1 {
		return claims[0]
	}
	var exact *api.HostVolumeClaim
	count := 0
	for _, cl := range claims {
		if cl.ID == id {
			exact = cl
			count++
		}
	}
	if count == 1 {
		return exact
	}
	return nil
}
