// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"fmt"
	"os"
	"strings"

	"github.com/open-wander/wander/api"
	"github.com/open-wander/wander/api/contexts"
	"github.com/posener/complete"
)

// JobStartCommand starts a stopped job again.
type JobStartCommand struct {
	Meta
}

func (c *JobStartCommand) Help() string {
	helpText := `
Usage: wander job start [options] <job>

  Start a stopped job again. The job is registered as a new version with the
  definition it had when it was stopped. The command fails if the job does not
  exist or is not stopped. A job that was purged or garbage collected no longer
  exists and has to be run from its job file.

  Upon successful registration, an interactive monitor session will start to
  display log lines as the job starts its allocations. It is safe to exit the
  monitor early using ctrl+c.

  When ACLs are enabled, this command requires a token with the 'submit-job'
  and 'read-job' capabilities for the job's namespace. The 'list-jobs'
  capability is required to run the command with a job prefix instead of the
  exact job ID.

General Options:

  ` + generalOptionsUsage(usageOptsDefault) + `

Start Options:

  -detach
    Return immediately instead of entering monitor mode. After the job is
    registered, the new evaluation ID is printed to the screen, which can be
    used to examine the evaluation using the eval status command.

  -consul-token
    The Consul token used to verify that the caller has access to the Service
    Identity policies associated with the job. This overrides the token set in
    the $CONSUL_HTTP_TOKEN environment variable.

  -vault-token
    The Vault token used to verify that the caller has access to the Vault
    policies in the job. This overrides the token set in the $VAULT_TOKEN
    environment variable.

  -verbose
    Display full information.
`
	return strings.TrimSpace(helpText)
}

func (c *JobStartCommand) Synopsis() string { return "Start a stopped job" }

func (c *JobStartCommand) AutocompleteFlags() complete.Flags {
	return mergeAutocompleteFlags(c.Meta.AutocompleteFlags(FlagSetClient),
		complete.Flags{
			"-detach":       complete.PredictNothing,
			"-consul-token": complete.PredictNothing,
			"-vault-token":  complete.PredictNothing,
			"-verbose":      complete.PredictNothing,
		})
}

func (c *JobStartCommand) AutocompleteArgs() complete.Predictor {
	return complete.PredictFunc(func(a complete.Args) []string {
		client, err := c.Meta.Client()
		if err != nil {
			return nil
		}
		resp, _, err := client.Search().PrefixSearch(a.Last, contexts.Jobs, nil)
		if err != nil {
			return []string{}
		}
		return resp.Matches[contexts.Jobs]
	})
}

func (c *JobStartCommand) Name() string { return "job start" }

func (c *JobStartCommand) Run(args []string) int {
	var detach, verbose bool
	var consulToken, vaultToken string

	flags := c.Meta.FlagSet(c.Name(), FlagSetClient)
	flags.Usage = func() { c.Ui.Output(c.Help()) }
	flags.BoolVar(&detach, "detach", false, "")
	flags.BoolVar(&verbose, "verbose", false, "")
	flags.StringVar(&consulToken, "consul-token", os.Getenv("CONSUL_HTTP_TOKEN"), "")
	flags.StringVar(&vaultToken, "vault-token", os.Getenv("VAULT_TOKEN"), "")
	if err := flags.Parse(args); err != nil {
		return 1
	}

	args = flags.Args()
	if len(args) != 1 {
		c.Ui.Error("This command takes one argument: <job>")
		c.Ui.Error(commandErrorText(c))
		return 1
	}

	client, err := c.Meta.Client()
	if err != nil {
		c.Ui.Error(fmt.Sprintf("Error initializing client: %s", err))
		return 1
	}
	job, err := c.JobByPrefix(client, strings.TrimSpace(args[0]), nil)
	if err != nil {
		c.Ui.Error(err.Error())
		return 1
	}
	if job.Stop == nil || !*job.Stop {
		c.Ui.Error(fmt.Sprintf("Job %q is not stopped", *job.ID))
		return 1
	}

	opts := &api.RegisterOptions{
		// Refuse to overwrite a job that somebody else has changed since
		EnforceIndex: true,
		ModifyIndex:  *job.JobModifyIndex,
		Submission:   stoppedJobSubmission(client, job),
	}
	job.Stop = new(false)
	job.ConsulToken = &consulToken
	job.VaultToken = &vaultToken
	resp, _, err := client.Jobs().RegisterOpts(job, opts, &api.WriteOptions{Namespace: *job.Namespace})
	if err != nil {
		c.Ui.Error(fmt.Sprintf("Error starting job: %s", err))
		return 1
	}
	if resp.Warnings != "" {
		c.Ui.Output(c.Colorize().Color(fmt.Sprintf("[bold][yellow]Job Warnings:\n%s[reset]\n", resp.Warnings)))
	}

	// Periodic and parameterized jobs have no evaluation of their own
	if resp.EvalID == "" {
		c.Ui.Output(fmt.Sprintf("Job %q started", *job.ID))
		return 0
	}
	if detach {
		c.Ui.Output("Evaluation ID: " + resp.EvalID)
		return 0
	}

	length := shortId
	if verbose {
		length = fullId
	}
	return newMonitor(c.Ui, client, length).monitor(resp.EvalID)
}

// stoppedJobSubmission returns the source a stopped job was submitted with, so
// that the new version keeps it, or nil when the servers have none. A stop makes
// a version without a source, so the last version before the stop is read too.
func stoppedJobSubmission(client *api.Client, job *api.Job) *api.JobSubmission {
	q := &api.QueryOptions{Namespace: *job.Namespace}
	versions, _, _, err := client.Jobs().Versions(*job.ID, false, q)
	if err != nil {
		return nil
	}
	for _, v := range versions {
		sub, _, err := client.Jobs().Submission(*job.ID, int(*v.Version), q) // #nosec G115 -- job versions are far below 2^63
		if err == nil && sub != nil && sub.Source != "" {
			return sub
		}
		if v.Stop == nil || !*v.Stop {
			return nil
		}
	}
	return nil
}
