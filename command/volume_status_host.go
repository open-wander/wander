// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/open-wander/wander/api"
)

func (c *VolumeStatusCommand) hostBanner() {
	if !(c.json || len(c.template) > 0) {
		c.Ui.Output(c.Colorize().Color("[bold]Dynamic Host Volumes[reset]"))
	}
}

// hostQueryOptional reports whether a host volume query error leaves the host
// section out when no type was asked for. A token with CSI read but no host
// volume read gets 403 and a server without the host volume endpoints gets
// 404; neither may change the output or exit code of the inherited CSI
// command. Every other error is reported.
func hostQueryOptional(err error) bool {
	var resp api.UnexpectedResponseError
	if !errors.As(err, &resp) {
		return false
	}
	switch resp.StatusCode() {
	case http.StatusForbidden, http.StatusNotFound:
		return true
	}
	return false
}

// hostList lists the dynamic host volumes of the namespace of the client, or
// of every namespace for the wildcard, filtered on the server by -node and
// -node-pool. The API has no plugin filter for host volumes and the command
// offers none. When optional is set, which is when no
// type was asked for, a refusal or a missing endpoint prints nothing, not even
// the banner.
func (c *VolumeStatusCommand) hostList(client *api.Client, optional bool) int {
	stubs, _, err := client.HostVolumes().List(&api.HostVolumeListRequest{NodeID: c.nodeID, NodePool: c.nodePool}, nil)
	if err != nil && optional && hostQueryOptional(err) {
		return 0
	}
	c.hostBanner()
	if err != nil {
		c.Ui.Error(fmt.Sprintf("Error querying volumes: %s", err))
		return 1
	}
	if len(stubs) == 0 {
		c.Ui.Error("No dynamic host volumes")
		return 0
	}
	str, err := c.hostFormatStubs(stubs, c.length)
	if err != nil {
		c.Ui.Error(fmt.Sprintf("Error formatting: %s", err))
		return 1
	}
	c.Ui.Output(str)
	return 0
}

func (c *VolumeStatusCommand) hostFormatStubs(stubs []*api.HostVolumeStub, length int) (string, error) {
	if c.json || len(c.template) > 0 {
		out, err := Format(c.json, c.template, stubs)
		if err != nil {
			return "", fmt.Errorf("format error: %v", err)
		}
		return out, nil
	}
	return formatHostStubs(stubs, length), nil
}

// status shows one volume for an ID or prefix, looked up among the volume
// types the type flag allows. Both types are resolved before anything is
// printed: one match shows its detail, no match or several matches exit with
// status 1, and a prefix that matches one host and one CSI volume is
// ambiguous. A query that fails for one type is reported and does not hide a
// match of the other, but the exit status is then 1 because the answer may be
// incomplete. With no type flag, a host query that is refused or not served
// counts as no host match and is not reported, so the answer is the inherited
// CSI one.
func (c *VolumeStatusCommand) status(client *api.Client, id, volType string) int {
	if volType == volumeTypeCSI {
		return c.csiStatus(client, id)
	}

	failed := false
	var hostStubs []*api.HostVolumeStub
	var csiVols []*api.CSIVolumeListStub
	var err error

	hostStubs, _, err = client.HostVolumes().List(nil, &api.QueryOptions{Prefix: id})
	if err != nil {
		hostStubs = nil
		if volType != "" || !hostQueryOptional(err) {
			c.Ui.Error(fmt.Sprintf("Error querying volumes: %s", err))
			failed = true
		}
	}
	if volType != volumeTypeHost {
		csiVols, _, err = client.CSIVolumes().List(&api.QueryOptions{Prefix: id})
		if err != nil {
			c.Ui.Error(fmt.Sprintf("Error querying volumes: %s", err))
			csiVols, failed = nil, true
		}
	}

	if len(hostStubs)+len(csiVols) == 0 {
		if !failed {
			c.Ui.Error(fmt.Sprintf("No volumes(s) with prefix or ID %q found", id))
		}
		return 1
	}

	hostPick, csiPick := pickVolume(hostStubs, csiVols, id)
	var code int
	switch {
	case hostPick != nil:
		code = c.hostDetail(client, hostPick)
	case csiPick != nil:
		code = c.csiDetail(client, csiPick.ID, csiPick.Namespace)
	default:
		return c.volumesAmbiguous(hostStubs, csiVols)
	}
	if failed && code == 0 {
		code = 1
	}
	return code
}

// pickVolume applies the rule for CSI volumes across both types: a single
// match, or exactly one match whose ID equals the argument. At most one of the
// results is set.
func pickVolume(hosts []*api.HostVolumeStub, csis []*api.CSIVolumeListStub, id string) (*api.HostVolumeStub, *api.CSIVolumeListStub) {
	if len(hosts)+len(csis) == 1 {
		if len(hosts) == 1 {
			return hosts[0], nil
		}
		return nil, csis[0]
	}
	var hostPick *api.HostVolumeStub
	var csiPick *api.CSIVolumeListStub
	exact := 0
	for _, h := range hosts {
		if h.ID == id {
			hostPick, exact = h, exact+1
		}
	}
	for _, v := range csis {
		if v.ID == id {
			csiPick, exact = v, exact+1
		}
	}
	if exact != 1 {
		return nil, nil
	}
	return hostPick, csiPick
}

func (c *VolumeStatusCommand) volumesAmbiguous(hosts []*api.HostVolumeStub, csis []*api.CSIVolumeListStub) int {
	var sections []string
	if len(hosts) > 0 {
		out, err := c.hostFormatStubs(hosts, fullId)
		if err != nil {
			c.Ui.Error(fmt.Sprintf("Error formatting: %s", err))
			return 1
		}
		sections = append(sections, out)
	}
	if len(csis) > 0 {
		out, err := c.csiFormatVolumes(csis)
		if err != nil {
			c.Ui.Error(fmt.Sprintf("Error formatting: %s", err))
			return 1
		}
		sections = append(sections, out)
	}
	if len(hosts) > 0 && len(csis) > 0 && !(c.json || len(c.template) > 0) {
		sections[0] = "Dynamic Host Volumes\n" + sections[0]
		sections[1] = "Container Storage Interface\n" + sections[1]
	}
	c.Ui.Error(fmt.Sprintf("Prefix matched multiple volumes\n\n%s", strings.Join(sections, "\n\n")))
	return 1
}

// hostDetail prints one host volume. It is read in the namespace the listing
// returned, never the namespace of the client, which may be the wildcard, and
// the client is not changed.
func (c *VolumeStatusCommand) hostDetail(client *api.Client, stub *api.HostVolumeStub) int {
	vol, _, err := client.HostVolumes().Info(stub.ID, &api.QueryOptions{Namespace: stub.Namespace})
	if err != nil {
		c.Ui.Error(fmt.Sprintf("Error querying volume: %s", err))
		return 1
	}
	if c.json || len(c.template) > 0 {
		out, err := Format(c.json, c.template, vol)
		if err != nil {
			c.Ui.Error(fmt.Sprintf("Error formatting volume: format error: %v", err))
			return 1
		}
		c.Ui.Output(out)
		return 0
	}
	c.Ui.Output(c.formatHostVolume(vol, c.verbose, c.short))
	return 0
}
