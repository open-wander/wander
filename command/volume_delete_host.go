// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"fmt"

	"github.com/mitchellh/cli"
	"github.com/open-wander/wander/api"
)

func (c *VolumeDeleteCommand) hostDelete(client *api.Client, id string, force, yes bool) int {
	return hostRemove(c.Ui, client, c.isTerminal, id, force, yes, false)
}

func (c *VolumeDeregisterCommand) hostDeregister(client *api.Client, id string, force, yes bool) int {
	return hostRemove(c.Ui, client, c.isTerminal, id, force, yes, true)
}

// hostRemove removes a host volume after the user has confirmed it. The ID or
// prefix is resolved first; an ambiguous prefix prints the matches and sends
// nothing. The volume is then read in its own namespace, because the
// namespace of the client may be the wildcard. Its origin decides the call
// for delete: a registered volume is deregistered and its directory kept, a
// plugin-created one is deleted through the plugin. The server decides again
// when the call arrives, so a change between the read and the call is refused
// there; the command takes no lock. With onlyDeregister the volume is
// deregistered whatever its origin. A refusal such as a volume in use is
// printed as the server sent it.
func hostRemove(ui cli.Ui, client *api.Client, seam func() bool, id string, force, yes, onlyDeregister bool) int {
	stub, code := resolveHostVolume(ui, client, id)
	if stub == nil {
		return code
	}
	vol, _, err := client.HostVolumes().Info(stub.ID, &api.QueryOptions{Namespace: stub.Namespace})
	if err != nil {
		ui.Error(fmt.Sprintf("Error querying volume: %s", err))
		return 1
	}

	deregister := onlyDeregister
	if !onlyDeregister {
		switch vol.Origin {
		case api.HostVolumeOriginRegistered:
			deregister = true
		case api.HostVolumeOriginPluginCreated:
		default:
			ui.Error("Error deleting volume: the volume origin is unknown")
			return 1
		}
	}

	// The summary names the target and the consequence and holds no host path
	// or parameter.
	verb, consequence := "delete", fmt.Sprintf("This deletes the volume and its data through plugin %q.", vol.PluginID)
	if deregister {
		verb, consequence = "deregister", "This removes the record of the volume only. The directory on the node is kept."
	}
	summary := []string{
		fmt.Sprintf("Volume:    %s", vol.ID),
		fmt.Sprintf("Name:      %s", vol.Name),
		fmt.Sprintf("Namespace: %s", vol.Namespace),
		fmt.Sprintf("Node:      %s", vol.NodeID),
		consequence,
	}
	if force {
		summary = append(summary, "The force option is set: if the node is down, the server removes the volume without waiting for the client. Claims and allocations still block it.")
	}
	for _, line := range summary {
		ui.Output(line)
	}

	question := fmt.Sprintf("Are you sure you want to %s host volume %q? [y/N]", verb, vol.ID)
	if proceed, code := confirmHostAction(ui, seam, yes, question, "Cancelling volume "+verb); !proceed {
		return code
	}

	w := &api.WriteOptions{Namespace: vol.Namespace}
	if deregister {
		if _, err := client.HostVolumes().Deregister(vol.ID, force, w); err != nil {
			ui.Error(fmt.Sprintf("Error deregistering volume: %s", err))
			return 1
		}
		ui.Output(fmt.Sprintf("Successfully deregistered host volume %q; the directory on the node was kept", vol.ID))
		return 0
	}
	if _, err := client.HostVolumes().Delete(vol.ID, force, w); err != nil {
		ui.Error(fmt.Sprintf("Error deleting volume: %s", err))
		return 1
	}
	ui.Output(fmt.Sprintf("Successfully deleted host volume %q", vol.ID))
	return 0
}
