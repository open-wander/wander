// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"fmt"
	"strings"

	"github.com/open-wander/wander/api/contexts"
	"github.com/posener/complete"
)

type VolumeStatusCommand struct {
	Meta
	length   int
	short    bool
	verbose  bool
	json     bool
	template string

	// nodeID and nodePool filter the host volume list on the server.
	nodeID   string
	nodePool string
}

func (c *VolumeStatusCommand) Help() string {
	helpText := `
Usage: wander volume status [options] <id>

  Display status information about a CSI or dynamic host volume. If no volume
  id is given, a list of all volumes will be displayed: dynamic host volumes
  first, then CSI volumes. The id may be a prefix. A prefix that matches more
  than one volume lists the matches and exits with status 1.

  When ACLs are enabled, this command requires a token with the
  'csi-read-volume' and 'csi-list-volumes' capability for a CSI volume's
  namespace, and the 'host-volume-read' capability for a host volume's
  namespace.

General Options:

  ` + generalOptionsUsage(usageOptsDefault) + `

Status Options:

  -type <type>
    List only volumes of type <type>: "csi" or "host". By default both are
    listed. With -json or -t and no -type, a list shows CSI volumes only, so
    that the output is one document; use -type host for host volumes.

  -node <node id>
    List only the host volumes on the node with this full ID. Implies
    -type host.

  -node-pool <name>
    List only the host volumes in this node pool. Implies -type host.

  -short
    Display short output. Used only when a single volume is being
    queried, and drops verbose information about allocations.

  -verbose
    Display full volumes information.

  -json
    Output the volumes in JSON format.

  -t
    Format and display volumes using a Go template.
`
	return strings.TrimSpace(helpText)
}

func (c *VolumeStatusCommand) Synopsis() string {
	return "Display status information about a volume"
}

func (c *VolumeStatusCommand) AutocompleteFlags() complete.Flags {
	return mergeAutocompleteFlags(c.Meta.AutocompleteFlags(FlagSetClient),
		complete.Flags{
			"-type":      predictVolumeTypes,
			"-node":      complete.PredictAnything,
			"-node-pool": complete.PredictAnything,
			"-short":     complete.PredictNothing,
			"-verbose":   complete.PredictNothing,
			"-json":      complete.PredictNothing,
			"-t":         complete.PredictAnything,
		})
}

func (c *VolumeStatusCommand) AutocompleteArgs() complete.Predictor {
	return complete.PredictFunc(func(a complete.Args) []string {
		client, err := c.Meta.Client()
		if err != nil {
			return nil
		}

		resp, _, err := client.Search().PrefixSearch(a.Last, contexts.Volumes, nil)
		if err != nil {
			return []string{}
		}
		return resp.Matches[contexts.Volumes]
	})
}

func (c *VolumeStatusCommand) Name() string { return "volume status" }

func (c *VolumeStatusCommand) Run(args []string) int {
	var typeArg string

	flags := c.Meta.FlagSet(c.Name(), FlagSetClient)
	flags.Usage = func() { c.Ui.Output(c.Help()) }
	flags.StringVar(&typeArg, "type", "", "")
	flags.BoolVar(&c.short, "short", false, "")
	flags.BoolVar(&c.verbose, "verbose", false, "")
	flags.BoolVar(&c.json, "json", false, "")
	flags.StringVar(&c.template, "t", "", "")
	flags.StringVar(&c.nodeID, "node", "", "")
	flags.StringVar(&c.nodePool, "node-pool", "", "")

	if err := flags.Parse(args); err != nil {
		c.Ui.Error(fmt.Sprintf("Error parsing arguments %s", err))
		return 1
	}

	// Check that we either got no arguments or exactly one
	args = flags.Args()
	if len(args) > 1 {
		c.Ui.Error("This command takes either no arguments or one: <id>")
		c.Ui.Error(commandErrorText(c))
		return 1
	}

	volType, ok := parseVolumeTypeFlag(typeArg, "")
	if !ok {
		c.Ui.Error(errVolumeType)
		return 1
	}

	// The node filters exist for host volumes only, and only for a list.
	if c.nodeID != "" || c.nodePool != "" {
		if volType == volumeTypeCSI || len(args) == 1 {
			c.Ui.Error("-node and -node-pool filter the host volume list; they take no volume ID and no -type csi")
			return 1
		}
		volType = volumeTypeHost
	}

	// Truncate alloc and node IDs unless full length is requested
	c.length = shortId
	if c.verbose {
		c.length = fullId
	}

	// Get the HTTP client
	client, err := c.Meta.Client()
	if err != nil {
		c.Ui.Error(fmt.Sprintf("Error initializing client: %s", err))
		return 1
	}

	id := ""
	if len(args) == 1 {
		id = args[0]
	}

	if id != "" {
		return c.status(client, id, volType)
	}

	// A list of both types prints two documents, so with -json or -t the
	// default stays the CSI list that this command always printed.
	if volType == "" && (c.json || len(c.template) > 0) {
		volType = volumeTypeCSI
	}
	code := 0
	if volType != volumeTypeCSI {
		code = c.hostList(client, volType == "")
	}
	if volType != volumeTypeHost {
		// A host listing that failed does not hide the CSI volumes.
		if csiCode := c.csiStatus(client, ""); csiCode != 0 {
			code = csiCode
		}
	}
	return code
}
