// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/mitchellh/cli"
	"github.com/open-wander/wander/api"
	"github.com/open-wander/wander/helper"
)

// hostErrUseDeregister is the text of the server's refusal to delete a
// registered volume.
const hostErrUseDeregister = "volume was registered, use deregister"

func (c *VolumeDeleteCommand) hostDelete(client *api.Client, id string, force, yes bool) int {
	return hostRemove(c.Ui, client, c.isTerminal, id, force, yes, false)
}

func (c *VolumeDeregisterCommand) hostDeregister(client *api.Client, id string, force, yes bool) int {
	return hostRemove(c.Ui, client, c.isTerminal, id, force, yes, true)
}

// hostReadDenied reports whether a host volume read was refused, as it is
// for a token with host-volume-delete but not host-volume-read.
func hostReadDenied(err error) bool {
	var resp api.UnexpectedResponseError
	return errors.As(err, &resp) && resp.StatusCode() == http.StatusForbidden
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
//
// Delete and deregister need only host-volume-delete. When the token cannot
// read, the argument must be a full volume ID, the volume is addressed in the
// namespace of the client, and for delete the server's refusal of a
// registered volume is answered with a deregister.
func hostRemove(ui cli.Ui, client *api.Client, seam func() bool, id string, force, yes, onlyDeregister bool) int {
	vol, unread, code := hostRemoveTarget(ui, client, id)
	if vol == nil {
		return code
	}

	deregister := onlyDeregister
	if !onlyDeregister && !unread {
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
	switch {
	case deregister:
		verb, consequence = "deregister", "This removes the record of the volume only. The directory on the node is kept."
	case unread:
		consequence = "A volume that a plugin created is deleted with its data. A registered volume is deregistered and its directory on the node is kept."
	}
	summary := []string{fmt.Sprintf("Volume:    %s", vol.ID)}
	if unread {
		summary = append(summary, "The token cannot read host volumes, so no details are shown.")
	} else {
		summary = append(summary,
			fmt.Sprintf("Name:      %s", vol.Name),
			fmt.Sprintf("Namespace: %s", vol.Namespace),
			fmt.Sprintf("Node:      %s", vol.NodeID))
	}
	summary = append(summary, consequence)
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
	if !deregister {
		_, err := client.HostVolumes().Delete(vol.ID, force, w)
		if err == nil {
			ui.Output(fmt.Sprintf("Successfully deleted host volume %q", vol.ID))
			return 0
		}
		var resp api.UnexpectedResponseError
		if !unread || !errors.As(err, &resp) || resp.StatusCode() != http.StatusBadRequest ||
			!strings.Contains(resp.Body(), hostErrUseDeregister) {
			ui.Error(fmt.Sprintf("Error deleting volume: %s", err))
			return 1
		}
	}
	if _, err := client.HostVolumes().Deregister(vol.ID, force, w); err != nil {
		ui.Error(fmt.Sprintf("Error deregistering volume: %s", err))
		return 1
	}
	ui.Output(fmt.Sprintf("Successfully deregistered host volume %q; the directory on the node was kept", vol.ID))
	return 0
}

// hostRemoveTarget resolves and reads the volume to remove. When the token
// may not read host volumes, it reports unread and returns a volume that
// holds only the ID, and the namespace when the list could still be read.
// The argument must then be a full ID, because a prefix cannot be resolved.
func hostRemoveTarget(ui cli.Ui, client *api.Client, id string) (vol *api.HostVolume, unread bool, code int) {
	idOnly := func(ns string) (*api.HostVolume, bool, int) {
		if !helper.IsUUID(id) {
			ui.Error("Error querying volumes: the token cannot read host volumes, so the full volume ID is required")
			return nil, true, 1
		}
		return &api.HostVolume{ID: id, Namespace: ns}, true, 0
	}

	stubs, _, err := client.HostVolumes().List(nil, &api.QueryOptions{Prefix: id})
	if err != nil {
		if hostReadDenied(err) {
			return idOnly("")
		}
		ui.Error(fmt.Sprintf("Error querying volumes: %s", err))
		return nil, false, 1
	}
	stub, code := pickHostVolume(ui, stubs, id)
	if stub == nil {
		return nil, false, code
	}
	vol, _, err = client.HostVolumes().Info(stub.ID, &api.QueryOptions{Namespace: stub.Namespace})
	if err != nil {
		if hostReadDenied(err) {
			id = stub.ID
			return idOnly(stub.Namespace)
		}
		ui.Error(fmt.Sprintf("Error querying volume: %s", err))
		return nil, false, 1
	}
	return vol, false, 0
}
