// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"fmt"
	"sort"
	"strings"

	"github.com/open-wander/wander/api"
	"github.com/posener/complete"
)

type VolumeClaimListCommand struct {
	Meta
}

func (c *VolumeClaimListCommand) Help() string {
	helpText := `
Usage: wander volume claim list [options] [claim id]

  List the claims that bind task groups to dynamic host volumes. The optional
  argument is a claim ID or ID prefix. When it matches one claim, the claim is
  shown in full.

  When ACLs are enabled, this command requires a token with the
  'host-volume-read' capability for the namespace of the claims.

General Options:

  ` + generalOptionsUsage(usageOptsDefault) + `

Claim List Options:

  -job <job id>
    Only list the claims of this job.

  -group <task group>
    Only list the claims of this task group.

  -volume-name <name>
    Only list the claims of the volume name in the job's volume block.

  -verbose
    Show full IDs.
`
	return strings.TrimSpace(helpText)
}

func (c *VolumeClaimListCommand) Synopsis() string {
	return "List task group host volume claims"
}

func (c *VolumeClaimListCommand) AutocompleteFlags() complete.Flags {
	return mergeAutocompleteFlags(c.Meta.AutocompleteFlags(FlagSetClient),
		complete.Flags{
			"-job":         complete.PredictNothing,
			"-group":       complete.PredictNothing,
			"-volume-name": complete.PredictNothing,
			"-verbose":     complete.PredictNothing,
		})
}

func (c *VolumeClaimListCommand) AutocompleteArgs() complete.Predictor {
	return complete.PredictNothing
}

func (c *VolumeClaimListCommand) Name() string { return "volume claim list" }

func (c *VolumeClaimListCommand) Run(args []string) int {
	var job, group, volumeName string
	var verbose bool

	flags := c.Meta.FlagSet(c.Name(), FlagSetClient)
	flags.Usage = func() { c.Ui.Output(c.Help()) }
	flags.StringVar(&job, "job", "", "")
	flags.StringVar(&group, "group", "", "")
	flags.StringVar(&volumeName, "volume-name", "", "")
	flags.BoolVar(&verbose, "verbose", false, "")

	if err := flags.Parse(args); err != nil {
		c.Ui.Error(fmt.Sprintf("Error parsing arguments %s", err))
		return 1
	}

	args = flags.Args()
	if len(args) > 1 {
		c.Ui.Error("This command takes no arguments or one: <claim id>")
		c.Ui.Error(commandErrorText(c))
		return 1
	}
	claimID := ""
	if len(args) == 1 {
		claimID = args[0]
	}

	client, err := c.Meta.Client()
	if err != nil {
		c.Ui.Error(fmt.Sprintf("Error initializing client: %s", err))
		return 1
	}

	// The prefix goes in ClaimID alone: the client refuses a different prefix.
	claims, _, err := client.HostVolumes().ListClaims(&api.HostVolumeClaimListRequest{
		ClaimID:    claimID,
		JobID:      job,
		TaskGroup:  group,
		VolumeName: volumeName,
	}, nil)
	if err != nil {
		c.Ui.Error(fmt.Sprintf("Error querying claims: %s", err))
		return 1
	}
	if len(claims) == 0 {
		c.Ui.Output("No task group host volume claims found.")
		return 0
	}

	if claimID != "" && len(claims) == 1 {
		c.Ui.Output(formatHostClaim(claims[0]))
		return 0
	}

	length := shortId
	if verbose {
		length = fullId
	}
	c.Ui.Output(formatHostClaims(claims, length))
	return 0
}

// formatHostClaims lists claims sorted by ID.
func formatHostClaims(claims []*api.HostVolumeClaim, length int) string {
	sort.Slice(claims, func(i, j int) bool { return claims[i].ID < claims[j].ID })
	rows := make([]string, len(claims)+1)
	rows[0] = "ID|Namespace|Job ID|Volume ID|Volume Name"
	for i, cl := range claims {
		rows[i+1] = fmt.Sprintf("%s|%s|%s|%s|%s",
			limit(cl.ID, length), cl.Namespace, cl.JobID, limit(cl.VolumeID, length), cl.VolumeName)
	}
	return formatList(rows)
}

// formatHostClaim shows one claim in full.
func formatHostClaim(cl *api.HostVolumeClaim) string {
	return formatKV([]string{
		fmt.Sprintf("ID|%s", cl.ID),
		fmt.Sprintf("Namespace|%s", cl.Namespace),
		fmt.Sprintf("Job ID|%s", cl.JobID),
		fmt.Sprintf("Task Group|%s", cl.TaskGroupName),
		fmt.Sprintf("Allocation ID|%s", cl.AllocID),
		fmt.Sprintf("Volume ID|%s", cl.VolumeID),
		fmt.Sprintf("Volume Name|%s", cl.VolumeName),
	})
}
