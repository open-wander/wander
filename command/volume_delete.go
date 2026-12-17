// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"fmt"
	"strings"

	"github.com/open-wander/wander/api"
	"github.com/open-wander/wander/api/contexts"
	flaghelper "github.com/open-wander/wander/helper/flags"
	"github.com/posener/complete"
)

type VolumeDeleteCommand struct {
	Meta
	Secrets string

	// isTerminal reports whether a question can be asked. Nil means the real
	// standard streams; tests set it.
	isTerminal func() bool
}

func (c *VolumeDeleteCommand) Help() string {
	helpText := `
Usage: wander volume delete [options] <vol id>

  Delete a volume from an external storage provider. The volume must still be
  registered with Wander in order to be deleted. Deleting will fail if the
  volume is still in use by an allocation or in the process of being
  unpublished. If the volume no longer exists, this command will silently
  return without an error.

  With -type host, the argument is the ID or ID prefix of a dynamic host
  volume. A volume that a plugin created is deleted through the plugin,
  together with its data. A registered volume is deregistered and its
  directory on the node is kept. A prefix that matches several volumes lists
  them and changes nothing. The command shows the volume and what will happen
  and asks for confirmation on a terminal. Without a terminal it refuses
  unless -y is given. A volume that is in use is refused by the server.

  When ACLs are enabled, this command requires a token with the
  'csi-write-volume' and 'csi-read-volume' capabilities for the volume's
  namespace. For a host volume it requires 'host-volume-delete' or
  'host-volume-write'. Without 'host-volume-read' the argument must be the
  full volume ID, the volume is looked up in the namespace of the command and
  its details are not shown.

General Options:

  ` + generalOptionsUsage(usageOptsDefault) + `

Delete Options:

  -type <type>
    The type of volume: "csi" (the default) or "host".

  -force
    Host volumes only. When the node of the volume is down, disconnected or
    unknown, remove the volume without waiting for the client. Allocations
    and task group claims still block the delete.

  -y
    Host volumes only. Do not ask for confirmation.

  -secret
    Secrets to pass to the plugin to delete the snapshot. Accepts multiple
    flags in the form -secret key=value
`
	return strings.TrimSpace(helpText)
}

func (c *VolumeDeleteCommand) AutocompleteFlags() complete.Flags {
	return mergeAutocompleteFlags(c.Meta.AutocompleteFlags(FlagSetClient),
		complete.Flags{
			"-type":  predictVolumeTypes,
			"-force": complete.PredictNothing,
			"-y":     complete.PredictNothing,
		})
}

func (c *VolumeDeleteCommand) AutocompleteArgs() complete.Predictor {
	return complete.PredictFunc(func(a complete.Args) []string {
		client, err := c.Meta.Client()
		if err != nil {
			return nil
		}

		resp, _, err := client.Search().PrefixSearch(a.Last, contexts.Volumes, nil)
		if err != nil {
			return []string{}
		}
		matches := resp.Matches[contexts.Volumes]

		resp, _, err = client.Search().PrefixSearch(a.Last, contexts.Nodes, nil)
		if err != nil {
			return []string{}
		}
		matches = append(matches, resp.Matches[contexts.Nodes]...)
		return matches
	})
}

func (c *VolumeDeleteCommand) Synopsis() string {
	return "Delete a volume"
}

func (c *VolumeDeleteCommand) Name() string { return "volume delete" }

func (c *VolumeDeleteCommand) Run(args []string) int {
	var secretsArgs flaghelper.StringFlag
	var typeArg string
	var force, yes bool
	flags := c.Meta.FlagSet(c.Name(), FlagSetClient)
	flags.Usage = func() { c.Ui.Output(c.Help()) }
	flags.StringVar(&typeArg, "type", "", "")
	flags.BoolVar(&force, "force", false, "")
	flags.BoolVar(&yes, "y", false, "")
	flags.Var(&secretsArgs, "secret", "secrets for snapshot, ex. -secret key=value")

	if err := flags.Parse(args); err != nil {
		c.Ui.Error(fmt.Sprintf("Error parsing arguments %s", err))
		return 1
	}

	// Check that we get exactly two arguments
	args = flags.Args()
	if l := len(args); l < 1 {
		c.Ui.Error("This command takes at least one argument: <vol id>")
		c.Ui.Error(commandErrorText(c))
		return 1
	}
	volID := args[0]

	volType, ok := parseVolumeTypeFlag(typeArg, volumeTypeCSI)
	if !ok {
		c.Ui.Error(errVolumeType)
		return 1
	}
	if volType == volumeTypeCSI && force {
		c.Ui.Error("The -force flag is only valid with -type host")
		return 1
	}

	// Get the HTTP client
	client, err := c.Meta.Client()
	if err != nil {
		c.Ui.Error(fmt.Sprintf("Error initializing client: %s", err))
		return 1
	}

	if volType == volumeTypeHost {
		return c.hostDelete(client, volID, force, yes)
	}

	secrets := api.CSISecrets{}
	for _, kv := range secretsArgs {
		if key, value, found := strings.Cut(kv, "="); found {
			secrets[key] = value
		} else {
			c.Ui.Error("Secret must be in the format: -secret key=value")
			return 1
		}
	}

	err = client.CSIVolumes().DeleteOpts(&api.CSIVolumeDeleteRequest{
		ExternalVolumeID: volID,
		Secrets:          secrets,
	}, nil)
	if err != nil {
		c.Ui.Error(fmt.Sprintf("Error deleting volume: %s", err))
		return 1
	}

	c.Ui.Output(fmt.Sprintf("Successfully deleted volume %q!", volID))
	return 0
}
