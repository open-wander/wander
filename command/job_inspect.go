// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"fmt"
	"strings"

	"github.com/open-wander/wander/api"
	"github.com/open-wander/wander/api/contexts"
	"github.com/posener/complete"
)

type JobInspectCommand struct {
	Meta
}

func (c *JobInspectCommand) Help() string {
	helpText := `
Usage: wander job inspect [options] <job>
Alias: wander inspect

  Inspect is used to see the specification of a submitted job.

  When ACLs are enabled, this command requires a token with the 'read-job'
  capability for the job's namespace. The 'list-jobs' capability is required to
  run the command with a job prefix instead of the exact job ID.

General Options:

  ` + generalOptionsUsage(usageOptsDefault) + `

Inspect Options:

  -version <job version>
    Display the job at the given job version.

  -admission
    Display what the external admission controllers did to this version of the
    job instead of the job itself: which controllers ran, and which fields they
    changed. Field values are never shown.

  -json
    Output the job in its JSON format.

  -t
    Format and display job using a Go template.
`
	return strings.TrimSpace(helpText)
}

func (c *JobInspectCommand) Synopsis() string {
	return "Inspect a submitted job"
}

func (c *JobInspectCommand) AutocompleteFlags() complete.Flags {
	return mergeAutocompleteFlags(c.Meta.AutocompleteFlags(FlagSetClient),
		complete.Flags{
			"-version":   complete.PredictAnything,
			"-admission": complete.PredictNothing,
			"-json":      complete.PredictNothing,
			"-t":         complete.PredictAnything,
		})
}

func (c *JobInspectCommand) AutocompleteArgs() complete.Predictor {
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

func (c *JobInspectCommand) Name() string { return "job inspect" }

func (c *JobInspectCommand) Run(args []string) int {
	var json, admissionOnly bool
	var tmpl, versionStr string

	flags := c.Meta.FlagSet(c.Name(), FlagSetClient)
	flags.Usage = func() { c.Ui.Output(c.Help()) }
	flags.BoolVar(&json, "json", false, "")
	flags.BoolVar(&admissionOnly, "admission", false, "")
	flags.StringVar(&tmpl, "t", "", "")
	flags.StringVar(&versionStr, "version", "", "")

	if err := flags.Parse(args); err != nil {
		return 1
	}
	args = flags.Args()

	// Get the HTTP client
	client, err := c.Meta.Client()
	if err != nil {
		c.Ui.Error(fmt.Sprintf("Error initializing client: %s", err))
		return 1
	}

	// If args not specified but output format is specified, format and output the jobs data list
	if len(args) == 0 && (json || len(tmpl) > 0) {
		jobs, _, err := client.Jobs().List(nil)
		if err != nil {
			c.Ui.Error(fmt.Sprintf("Error querying jobs: %v", err))
			return 1
		}

		out, err := Format(json, tmpl, jobs)
		if err != nil {
			c.Ui.Error(err.Error())
			return 1
		}

		c.Ui.Output(out)
		return 0
	}

	// Check that we got exactly one job
	if len(args) != 1 {
		c.Ui.Error("This command takes one argument: <job>")
		c.Ui.Error(commandErrorText(c))
		return 1
	}

	// Check if the job exists
	jobIDPrefix := strings.TrimSpace(args[0])
	jobID, namespace, err := c.JobIDByPrefix(client, jobIDPrefix, nil)
	if err != nil {
		c.Ui.Error(err.Error())
		return 1
	}

	var version *uint64
	if versionStr != "" {
		v, _, err := parseVersion(versionStr)
		if err != nil {
			c.Ui.Error(fmt.Sprintf("Error parsing version value %q: %v", versionStr, err))
			return 1
		}

		version = &v
	}

	if admissionOnly {
		return c.inspectAdmission(client, namespace, jobID, version, json, tmpl)
	}

	// Prefix lookup matched a single job
	job, err := getJob(client, namespace, jobID, version)
	if err != nil {
		c.Ui.Error(fmt.Sprintf("Error inspecting job: %s", err))
		return 1
	}

	// A note rather than part of the output: whatever a reader's tooling does
	// with the job, it reads the job the cluster is running, which is what this
	// command has always printed.
	c.noteAdmission(client, namespace, jobID, version, json || len(tmpl) > 0)

	// If output format is specified, format and output the data
	if json || len(tmpl) > 0 {
		out, err := Format(json, tmpl, job)
		if err != nil {
			c.Ui.Error(err.Error())
			return 1
		}

		c.Ui.Output(out)
		return 0
	}

	// Print the contents of the job
	req := struct {
		Job *api.Job
	}{
		Job: job,
	}
	f, err := DataFormat("json", "")
	if err != nil {
		c.Ui.Error(fmt.Sprintf("Error getting formatter: %s", err))
		return 1
	}

	out, err := f.TransformData(req)
	if err != nil {
		c.Ui.Error(fmt.Sprintf("Error formatting the data: %s", err))
		return 1
	}
	c.Ui.Output(out)
	return 0
}

// inspectAdmission prints what the controllers did to this version of the job.
func (c *JobInspectCommand) inspectAdmission(client *api.Client, namespace, jobID string, version *uint64, json bool, tmpl string) int {
	admission, err := getJobAdmission(client, namespace, jobID, version)
	if err != nil {
		c.Ui.Error(fmt.Sprintf("Error inspecting job admission: %s", err))
		return 1
	}
	if admission == nil {
		if json || len(tmpl) > 0 {
			out, err := Format(json, tmpl, admission)
			if err != nil {
				c.Ui.Error(err.Error())
				return 1
			}
			c.Ui.Output(out)
			return 0
		}
		c.Ui.Output("No admission controller ran over this version of the job.")
		return 0
	}

	if json || len(tmpl) > 0 {
		out, err := Format(json, tmpl, admission)
		if err != nil {
			c.Ui.Error(err.Error())
			return 1
		}
		c.Ui.Output(out)
		return 0
	}

	c.Ui.Output(formatJobAdmission(admission))
	return 0
}

// noteAdmission writes a one-line note to stderr when the controllers changed
// this version of the job. It goes to stderr so that a script reading the job
// off stdout is unaffected, and it is skipped entirely for -json and -t, whose
// output a reader is parsing.
//
// Every failure is ignored: an older server has no such endpoint, a token may
// read the job but not hold read-job on this path, and a version may have no
// record. None of those is a reason to fail a command that was asked to print a
// job and has printed it.
func (c *JobInspectCommand) noteAdmission(client *api.Client, namespace, jobID string, version *uint64, quiet bool) {
	if quiet {
		return
	}
	admission, err := getJobAdmission(client, namespace, jobID, version)
	if err != nil || !admission.Changed() {
		return
	}

	controllers := make([]string, 0, len(admission.Changes))
	seen := make(map[string]struct{}, len(admission.Changes))
	for _, change := range admission.Changes {
		if _, ok := seen[change.Controller]; ok {
			continue
		}
		seen[change.Controller] = struct{}{}
		controllers = append(controllers, change.Controller)
	}

	c.Ui.Warn(fmt.Sprintf(
		"%d %s of this job version %s set by admission %s (%s); run with -admission to see which",
		len(admission.Changes),
		englishPlural(len(admission.Changes), "field", "fields"),
		englishPlural(len(admission.Changes), "was", "were"),
		englishPlural(len(controllers), "controller", "controllers"),
		strings.Join(controllers, ", ")))
}

func englishPlural(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

// getJobAdmission reads the admission record of a job version, answering nil
// when the version has none.
func getJobAdmission(client *api.Client, namespace, jobID string, version *uint64) (*api.JobAdmission, error) {
	var q *api.QueryOptions
	if namespace != "" {
		q = &api.QueryOptions{Namespace: namespace}
	}
	admission, _, err := client.Jobs().Admission(jobID, version, q)
	if err != nil {
		if strings.Contains(err.Error(), "not found") {
			return nil, nil
		}
		return nil, err
	}
	return admission, nil
}

// getJob retrieves the job optionally at a particular version.
func getJob(client *api.Client, namespace, jobID string, version *uint64) (*api.Job, error) {
	var q *api.QueryOptions
	if namespace != "" {
		q = &api.QueryOptions{Namespace: namespace}
	}
	if version == nil {
		job, _, err := client.Jobs().Info(jobID, q)
		return job, err
	}

	versions, _, _, err := client.Jobs().Versions(jobID, false, q)
	if err != nil {
		return nil, err
	}

	for _, j := range versions {
		if *j.Version != *version {
			continue
		}
		return j, nil
	}

	return nil, fmt.Errorf("job %q with version %d couldn't be found", jobID, *version)
}
