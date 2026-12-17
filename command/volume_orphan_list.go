// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"fmt"
	"sort"
	"strings"

	"github.com/posener/complete"
)

type VolumeOrphanListCommand struct {
	Meta
}

func (c *VolumeOrphanListCommand) Help() string {
	helpText := `
Usage: wander volume orphan list [options]

  List the dynamic host volumes that nodes advertise and the servers hold no
  record of. The namespace is that of the client; use -namespace='*' for every
  namespace.

  When ACLs are enabled, this command requires a token with the
  'host-volume-read' capability for the namespace.

General Options:

  ` + generalOptionsUsage(usageOptsDefault) + `

Orphan List Options:

  -node <node id>
    Only list the orphans of this node. The ID is not a prefix.
`
	return strings.TrimSpace(helpText)
}

func (c *VolumeOrphanListCommand) Synopsis() string {
	return "List orphaned host volumes"
}

func (c *VolumeOrphanListCommand) AutocompleteFlags() complete.Flags {
	return mergeAutocompleteFlags(c.Meta.AutocompleteFlags(FlagSetClient),
		complete.Flags{"-node": complete.PredictNothing})
}

func (c *VolumeOrphanListCommand) AutocompleteArgs() complete.Predictor {
	return complete.PredictNothing
}

func (c *VolumeOrphanListCommand) Name() string { return "volume orphan list" }

func (c *VolumeOrphanListCommand) Run(args []string) int {
	var nodeID string

	flags := c.Meta.FlagSet(c.Name(), FlagSetClient)
	flags.Usage = func() { c.Ui.Output(c.Help()) }
	flags.StringVar(&nodeID, "node", "", "")

	if err := flags.Parse(args); err != nil {
		c.Ui.Error(fmt.Sprintf("Error parsing arguments %s", err))
		return 1
	}
	if len(flags.Args()) != 0 {
		c.Ui.Error("This command takes no arguments")
		c.Ui.Error(commandErrorText(c))
		return 1
	}

	client, err := c.Meta.Client()
	if err != nil {
		c.Ui.Error(fmt.Sprintf("Error initializing client: %s", err))
		return 1
	}

	orphans, _, err := client.HostVolumes().ListOrphans(nodeID, nil)
	if err != nil {
		c.Ui.Error(fmt.Sprintf("Error querying orphaned volumes: %s", err))
		return 1
	}
	if len(orphans) == 0 {
		c.Ui.Output("No orphaned host volumes found.")
		return 0
	}

	sort.Slice(orphans, func(i, j int) bool {
		if orphans[i].NodeID != orphans[j].NodeID {
			return orphans[i].NodeID < orphans[j].NodeID
		}
		return orphans[i].VolumeID < orphans[j].VolumeID
	})
	rows := make([]string, len(orphans)+1)
	rows[0] = "Node ID|Volume ID|Name|Namespace"
	for i, o := range orphans {
		rows[i+1] = fmt.Sprintf("%s|%s|%s|%s", o.NodeID, o.VolumeID, o.Name, o.Namespace)
	}
	c.Ui.Output(formatList(rows))
	return 0
}
