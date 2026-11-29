// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"fmt"
	"sort"
	"strings"
	"time"

	humanize "github.com/dustin/go-humanize"
	"github.com/mitchellh/cli"
	"github.com/open-wander/wander/api"
	"github.com/posener/complete"
)

const (
	volumeTypeCSI  = "csi"
	volumeTypeHost = "host"

	// errVolumeType is fixed text: it never echoes the value it refuses.
	errVolumeType = `Volume type must be "csi" or "host"`

	// errNoTerminal is the refusal when a destructive command has neither a
	// terminal to ask on nor -y.
	errNoTerminal = "No terminal is available to confirm this action. Use -y to confirm it without a prompt."

	hostTimeLayout = "2006/01/02 15:04:05"
)

// predictVolumeTypes completes the -type flag of the volume commands.
var predictVolumeTypes = complete.PredictSet(volumeTypeCSI, volumeTypeHost)

// parseVolumeTypeFlag normalises a -type value. The match is case-insensitive
// and an empty value is the given default.
func parseVolumeTypeFlag(value, def string) (string, bool) {
	switch t := strings.ToLower(value); t {
	case "":
		return def, true
	case volumeTypeCSI, volumeTypeHost:
		return t, true
	}
	return "", false
}

// hasTerminal reports whether the command can ask a question. A nil seam means
// the real standard streams.
func hasTerminal(seam func() bool) bool {
	if seam != nil {
		return seam()
	}
	return isTty()
}

// confirmExactY asks the question and accepts only an exact "y". It returns
// whether to go on and, if not, the exit code. The answers and texts are those
// the inherited deregister command always used.
func confirmExactY(ui cli.Ui, question, cancelled string) (bool, int) {
	answer, err := ui.Ask(question)
	if err != nil {
		ui.Error(fmt.Sprintf("Failed to parse answer: %v", err))
		return false, 1
	}

	if answer == "" || strings.ToLower(answer)[0] == 'n' {
		// No case
		ui.Output(cancelled)
		return false, 0
	} else if strings.ToLower(answer)[0] == 'y' && len(answer) > 1 {
		// Non exact match yes
		ui.Output("For confirmation, an exact ‘y’ is required.")
		return false, 0
	} else if answer != "y" {
		ui.Output("No confirmation detected. For confirmation, an exact 'y' is required.")
		return false, 1
	}
	return true, 0
}

// confirmHostAction guards a destructive host volume command. With -y it goes
// on without asking. Without a terminal it refuses and never asks, so a script
// cannot hang or confirm by accident.
func confirmHostAction(ui cli.Ui, seam func() bool, yes bool, question, cancelled string) (bool, int) {
	if yes {
		return true, 0
	}
	if !hasTerminal(seam) {
		ui.Error(errNoTerminal)
		return false, 1
	}
	return confirmExactY(ui, question, cancelled)
}

// formatHostStubs lists volumes sorted by ID. A length of fullId shows whole
// IDs.
func formatHostStubs(stubs []*api.HostVolumeStub, length int) string {
	sort.Slice(stubs, func(i, j int) bool { return stubs[i].ID < stubs[j].ID })
	rows := make([]string, len(stubs)+1)
	rows[0] = "ID|Name|Namespace|Plugin ID|Node ID|Node Pool|State"
	for i, v := range stubs {
		rows[i+1] = fmt.Sprintf("%s|%s|%s|%s|%s|%s|%s",
			limit(v.ID, length), v.Name, v.Namespace, v.PluginID,
			limit(v.NodeID, length), v.NodePool, v.State)
	}
	return formatList(rows)
}

// resolveHostVolume turns an ID or ID prefix into one volume. The server does
// the prefix match, in the namespace of the client or in every namespace for
// the wildcard. As for CSI volumes, one match, or exactly one match whose ID
// equals the argument, selects the volume. Anything else prints the matches
// and selects nothing, so no caller mutates on an ambiguous prefix.
func resolveHostVolume(ui cli.Ui, client *api.Client, id string) (*api.HostVolumeStub, int) {
	stubs, _, err := client.HostVolumes().List(nil, &api.QueryOptions{Prefix: id})
	if err != nil {
		ui.Error(fmt.Sprintf("Error querying volumes: %s", err))
		return nil, 1
	}
	if len(stubs) == 0 {
		ui.Error(fmt.Sprintf("No volumes(s) with prefix or ID %q found", id))
		return nil, 1
	}
	if stub := pickHostStub(stubs, id); stub != nil {
		return stub, 0
	}
	ui.Error(fmt.Sprintf("Prefix matched multiple volumes\n\n%s", formatHostStubs(stubs, fullId)))
	return nil, 1
}

// pickHostStub applies the one-match and exact-match rule.
func pickHostStub(stubs []*api.HostVolumeStub, id string) *api.HostVolumeStub {
	if len(stubs) == 1 {
		return stubs[0]
	}
	var exact *api.HostVolumeStub
	count := 0
	for _, s := range stubs {
		if s.ID == id {
			exact = s
			count++
		}
	}
	if count == 1 {
		return exact
	}
	return nil
}

// hostTime formats a nanosecond timestamp: in full for -verbose and as an age
// otherwise. An unset time is empty.
func hostTime(nanos int64, verbose bool) string {
	if nanos <= 0 {
		return ""
	}
	t := time.Unix(0, nanos)
	if verbose {
		return t.Format(hostTimeLayout)
	}
	return prettyTimeDiff(t, time.Now()) + " ago"
}

// formatHostVolume is the detail of one volume, for status and for
// create -verbose. verbose shows full IDs and times; short leaves out the
// allocations. It prints what the server returned, host path included, and is
// never used in an error or a prompt.
func (m *Meta) formatHostVolume(vol *api.HostVolume, verbose, short bool) string {
	length := shortId
	if verbose {
		length = fullId
	}
	output := formatKV([]string{
		fmt.Sprintf("ID|%s", vol.ID),
		fmt.Sprintf("Name|%s", vol.Name),
		fmt.Sprintf("Namespace|%s", vol.Namespace),
		fmt.Sprintf("Plugin ID|%s", vol.PluginID),
		fmt.Sprintf("Node ID|%s", vol.NodeID),
		fmt.Sprintf("Node Pool|%s", vol.NodePool),
		fmt.Sprintf("Host Path|%s", vol.HostPath),
		fmt.Sprintf("Capacity|%s", humanize.IBytes(uint64(max(vol.CapacityBytes, 0)))),
		fmt.Sprintf("Origin|%s", vol.Origin),
		fmt.Sprintf("State|%s", vol.State),
		fmt.Sprintf("Description|%s", vol.StatusDescription),
		fmt.Sprintf("Created|%s", hostTime(vol.CreateTime, verbose)),
		fmt.Sprintf("Modified|%s", hostTime(vol.ModifyTime, verbose)),
	})
	if short {
		return output
	}

	banner := m.Colorize().Color("\n[bold]Allocations[reset]")
	if len(vol.Attachments) == 0 {
		return strings.Join([]string{output, banner, "No allocations"}, "\n")
	}
	rows := make([]string, len(vol.Attachments)+1)
	rows[0] = "Allocation ID|Node ID|Access Mode|Attachment Mode|Read Only"
	for i, a := range vol.Attachments {
		rows[i+1] = fmt.Sprintf("%s|%s|%s|%s|%t",
			limit(a.AllocationID, length), limit(a.NodeID, length), a.AccessMode, a.AttachmentMode, a.ReadOnly)
	}
	return strings.Join([]string{output, banner, formatList(rows)}, "\n")
}
