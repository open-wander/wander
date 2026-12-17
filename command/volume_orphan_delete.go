// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"fmt"
	"strings"

	"github.com/open-wander/wander/api"
	"github.com/posener/complete"
)

// errOrphanWildcardNamespace is fixed text. The removal is made in the
// namespace of the client and the server refuses the wildcard there, so the
// command refuses it first rather than after the prompt.
const errOrphanWildcardNamespace = "An orphaned volume cannot be removed in the wildcard namespace. Use -namespace to give the namespace of the volume."

type VolumeOrphanDeleteCommand struct {
	Meta

	// isTerminal reports whether a question can be asked. Nil means the real
	// standard streams; tests set it.
	isTerminal func() bool
}

func (c *VolumeOrphanDeleteCommand) Help() string {
	helpText := `
Usage: wander volume orphan delete [options] -mode=<delete|forget> <node id> <volume id>

  Remove an orphaned dynamic host volume from its node. Both IDs are full IDs:
  orphans have no prefix lookup. The mode is required and has no default.

  With -mode=delete the plugin deletes the volume and its data, and the node
  drops its record. With -mode=forget only the record of the node is dropped
  and the directory is kept. The command shows the node, the volume and the
  consequence, and asks for confirmation on a terminal. Without a terminal it
  refuses unless -y is given.

  When ACLs are enabled, this command requires a token with the
  'host-volume-delete' or 'host-volume-write' capability for the namespace.

General Options:

  ` + generalOptionsUsage(usageOptsDefault) + `

Orphan Delete Options:

  -mode <delete|forget>
    What to remove. Required.

  -y
    Do not ask for confirmation.
`
	return strings.TrimSpace(helpText)
}

func (c *VolumeOrphanDeleteCommand) Synopsis() string {
	return "Remove an orphaned host volume from its node"
}

func (c *VolumeOrphanDeleteCommand) AutocompleteFlags() complete.Flags {
	return mergeAutocompleteFlags(c.Meta.AutocompleteFlags(FlagSetClient),
		complete.Flags{
			"-mode": complete.PredictSet("delete", "forget"),
			"-y":    complete.PredictNothing,
		})
}

func (c *VolumeOrphanDeleteCommand) AutocompleteArgs() complete.Predictor {
	return complete.PredictNothing
}

func (c *VolumeOrphanDeleteCommand) Name() string { return "volume orphan delete" }

func (c *VolumeOrphanDeleteCommand) Run(args []string) int {
	var modeArg string
	var yes bool

	flags := c.Meta.FlagSet(c.Name(), FlagSetClient)
	flags.Usage = func() { c.Ui.Output(c.Help()) }
	flags.StringVar(&modeArg, "mode", "", "")
	flags.BoolVar(&yes, "y", false, "")

	if err := flags.Parse(args); err != nil {
		c.Ui.Error(fmt.Sprintf("Error parsing arguments %s", err))
		return 1
	}

	// The mode is checked before anything else, and its text never echoes the
	// value.
	var mode api.HostVolumeOrphanMode
	switch strings.ToLower(modeArg) {
	case string(api.HostVolumeOrphanModeDelete):
		mode = api.HostVolumeOrphanModeDelete
	case string(api.HostVolumeOrphanModeForget):
		mode = api.HostVolumeOrphanModeForget
	default:
		c.Ui.Error(`Mode must be "delete" or "forget"`)
		return 1
	}

	args = flags.Args()
	if len(args) != 2 {
		c.Ui.Error("This command takes two arguments: <node id> <volume id>")
		c.Ui.Error(commandErrorText(c))
		return 1
	}
	nodeID, volumeID := args[0], args[1]

	// The flag and the environment both set the namespace, so the check is on
	// the resolved one, before any request and before the prompt.
	if c.allNamespaces() {
		c.Ui.Error(errOrphanWildcardNamespace)
		return 1
	}

	client, err := c.Meta.Client()
	if err != nil {
		c.Ui.Error(fmt.Sprintf("Error initializing client: %s", err))
		return 1
	}

	consequence := "The plugin deletes the volume and its data, and the node drops its record."
	if mode == api.HostVolumeOrphanModeForget {
		consequence = "The node drops its record of the volume only. The directory is kept."
	}
	c.Ui.Output(fmt.Sprintf("Node:   %s", nodeID))
	c.Ui.Output(fmt.Sprintf("Volume: %s", volumeID))
	c.Ui.Output(fmt.Sprintf("Mode:   %s", mode))
	c.Ui.Output(consequence)

	question := fmt.Sprintf("Are you sure you want to %s orphaned volume %q on node %q? [y/N]", mode, volumeID, nodeID)
	if proceed, code := confirmHostAction(c.Ui, c.isTerminal, yes, question, "Cancelling orphan delete"); !proceed {
		return code
	}

	if _, err := client.HostVolumes().RemoveOrphan(nodeID, volumeID, mode, nil); err != nil {
		c.Ui.Error(fmt.Sprintf("Error removing orphaned volume: %s", err))
		return 1
	}
	if mode == api.HostVolumeOrphanModeForget {
		c.Ui.Output(fmt.Sprintf("Forgot orphaned host volume %q on node %q; the directory was kept", volumeID, nodeID))
		return 0
	}
	c.Ui.Output(fmt.Sprintf("Deleted orphaned host volume %q on node %q; its data was removed through the plugin", volumeID, nodeID))
	return 0
}
