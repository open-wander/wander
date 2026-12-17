// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"fmt"
	"sort"
	"strings"

	"github.com/open-wander/wander/api"
	"github.com/open-wander/wander/api/contexts"
	"github.com/posener/complete"
)

type VolumeDeregisterCommand struct {
	Meta

	// isTerminal reports whether a question can be asked. Nil means the real
	// standard streams; tests set it.
	isTerminal func() bool
}

func (c *VolumeDeregisterCommand) Help() string {
	helpText := `
Usage: wander volume deregister [options] <id>

  Remove an unused volume from Wander.

  With -type host, the argument is the ID or ID prefix of a dynamic host
  volume. Only the record is removed; the directory on the node is kept. A
  prefix that matches several volumes lists them and changes nothing. The
  command asks for confirmation on a terminal and refuses without one unless
  -y is given.

  When ACLs are enabled, this command requires a token with the
  'csi-write-volume' capability for the volume's namespace. For a host volume
  it requires 'host-volume-delete' or 'host-volume-write'. Without
  'host-volume-read' the argument must be the full volume ID, the volume is
  looked up in the namespace of the command and its details are not shown.

General Options:

  ` + generalOptionsUsage(usageOptsDefault) + `

Volume Deregister Options:

  -type <type>
    The type of volume: "csi" (the default) or "host".

  -y
    Host volumes only. Do not ask for confirmation. The CSI -force prompt is
    unchanged.

  -force
    Force deregistration of the volume and immediately drop claims for
    terminal allocations. Returns an error if the volume has running
    allocations. This does not detach the volume from client nodes.
`
	return strings.TrimSpace(helpText)
}

func (c *VolumeDeregisterCommand) AutocompleteFlags() complete.Flags {
	return mergeAutocompleteFlags(c.Meta.AutocompleteFlags(FlagSetClient),
		complete.Flags{
			"-force": complete.PredictNothing,
			"-type":  predictVolumeTypes,
			"-y":     complete.PredictNothing,
		})
}

func (c *VolumeDeregisterCommand) AutocompleteArgs() complete.Predictor {
	return complete.PredictFunc(func(a complete.Args) []string {
		client, err := c.Meta.Client()
		if err != nil {
			return nil
		}

		// When multiple volume types are implemented, this search should merge contexts
		resp, _, err := client.Search().PrefixSearch(a.Last, contexts.Volumes, nil)
		if err != nil {
			return []string{}
		}
		return resp.Matches[contexts.Volumes]
	})
}

func (c *VolumeDeregisterCommand) Synopsis() string {
	return "Remove a volume"
}

func (c *VolumeDeregisterCommand) Name() string { return "volume deregister" }

func (c *VolumeDeregisterCommand) Run(args []string) int {
	var force, yes bool
	var typeArg string
	flags := c.Meta.FlagSet(c.Name(), FlagSetClient)
	flags.Usage = func() { c.Ui.Output(c.Help()) }
	flags.StringVar(&typeArg, "type", "", "")
	flags.BoolVar(&yes, "y", false, "")
	flags.BoolVar(&force, "force", false, "Force deregister and drop claims")

	if err := flags.Parse(args); err != nil {
		c.Ui.Error(fmt.Sprintf("Error parsing arguments %s", err))
		return 1
	}

	// Check that we get exactly one argument
	args = flags.Args()
	if l := len(args); l != 1 {
		c.Ui.Error("This command takes one argument: <id>")
		c.Ui.Error(commandErrorText(c))
		return 1
	}
	volID := args[0]

	volType, ok := parseVolumeTypeFlag(typeArg, volumeTypeCSI)
	if !ok {
		c.Ui.Error(errVolumeType)
		return 1
	}

	// Get the HTTP client
	client, err := c.Meta.Client()
	if err != nil {
		c.Ui.Error(fmt.Sprintf("Error initializing client: %s", err))
		return 1
	}

	if volType == volumeTypeHost {
		return c.hostDeregister(client, volID, force, yes)
	}

	// Prefix search for the volume
	vols, _, err := client.CSIVolumes().List(&api.QueryOptions{Prefix: volID})
	if err != nil {
		c.Ui.Error(fmt.Sprintf("Error querying volumes: %s", err))
		return 1
	}
	if len(vols) == 0 {
		c.Ui.Error(fmt.Sprintf("No volumes(s) with prefix or ID %q found", volID))
		return 1
	}
	if len(vols) > 1 {
		if (volID != vols[0].ID) || (c.allNamespaces() && vols[0].ID == vols[1].ID) {
			sort.Slice(vols, func(i, j int) bool { return vols[i].ID < vols[j].ID })
			out, err := csiFormatSortedVolumes(vols)
			if err != nil {
				c.Ui.Error(fmt.Sprintf("Error formatting: %s", err))
				return 1
			}
			c.Ui.Error(fmt.Sprintf("Prefix matched multiple volumes\n\n%s", out))
			return 1
		}
	}
	volID = vols[0].ID

	// Confirm the -force flag
	if force {
		question := fmt.Sprintf("Are you sure you want to force deregister volume %q? [y/N]", volID)
		if proceed, code := confirmExactY(c.Ui, question, "Cancelling volume deregister"); !proceed {
			return code
		}
	}

	// Deregister only works on CSI volumes, but could be extended to support other
	// network interfaces or host volumes
	err = client.CSIVolumes().Deregister(volID, force, nil)
	if err != nil {
		c.Ui.Error(fmt.Sprintf("Error deregistering volume: %s", err))
		return 1
	}

	c.Ui.Output(fmt.Sprintf("Successfully deregistered volume %q!", volID))
	return 0
}
