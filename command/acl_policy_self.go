// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"fmt"
	"strings"

	"github.com/open-wander/wander/api"
	"github.com/posener/complete"
)

// ACLPolicySelfCommand lists the policies of the caller.
type ACLPolicySelfCommand struct {
	Meta
}

func (c *ACLPolicySelfCommand) Help() string {
	helpText := `
Usage: wander acl policy self [options]

  Self lists the ACL policies that apply to the request's ACL token or workload
  identity. For a token these are its own policies and those of its roles. For a
  workload identity these are the policies attached to its job, group or task.
  The columns after the name show what a policy is attached to.

  A management token is not limited by policies, so none are listed for it.

General Options:

  ` + generalOptionsUsage(usageOptsDefault|usageOptsNoNamespace) + `

Self Options:

  -json
    Output the ACL policies in a JSON format.

  -t
    Format and display the ACL policies using a Go template.
`
	return strings.TrimSpace(helpText)
}

func (c *ACLPolicySelfCommand) AutocompleteFlags() complete.Flags {
	return mergeAutocompleteFlags(c.Meta.AutocompleteFlags(FlagSetClient),
		complete.Flags{
			"-json": complete.PredictNothing,
			"-t":    complete.PredictAnything,
		})
}

func (c *ACLPolicySelfCommand) AutocompleteArgs() complete.Predictor { return complete.PredictNothing }

func (c *ACLPolicySelfCommand) Synopsis() string {
	return "List the ACL policies of the current token or workload identity"
}

func (c *ACLPolicySelfCommand) Name() string { return "acl policy self" }

func (c *ACLPolicySelfCommand) Run(args []string) int {
	var json bool
	var tmpl string

	flags := c.Meta.FlagSet(c.Name(), FlagSetClient)
	flags.Usage = func() { c.Ui.Output(c.Help()) }
	flags.BoolVar(&json, "json", false, "")
	flags.StringVar(&tmpl, "t", "", "")
	if err := flags.Parse(args); err != nil {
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
	policies, _, err := client.ACLPolicies().Self(nil)
	if err != nil {
		c.Ui.Error(fmt.Sprintf("Error listing ACL policies: %s", err))
		return 1
	}

	if json || tmpl != "" {
		out, err := Format(json, tmpl, policies)
		if err != nil {
			c.Ui.Error(err.Error())
			return 1
		}
		c.Ui.Output(out)
		return 0
	}
	c.Ui.Output(formatSelfPolicies(policies))
	return 0
}

func formatSelfPolicies(policies []*api.ACLPolicySelfStub) string {
	if len(policies) == 0 {
		return "No policies found"
	}
	output := []string{"Name|Job ID|Group Name|Task Name"}
	for _, p := range policies {
		var job api.JobACL
		if p.JobACL != nil {
			job = *p.JobACL
		}
		output = append(output, fmt.Sprintf("%s|%s|%s|%s", p.Name, job.JobID, job.Group, job.Task))
	}
	return formatList(output)
}
