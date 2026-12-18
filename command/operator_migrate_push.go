// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"filippo.io/age"
	flaghelper "github.com/open-wander/wander/helper/flags"
	"github.com/open-wander/wander/helper/migrate"
	"github.com/posener/complete"
)

type OperatorMigratePushCommand struct {
	Meta
}

func (c *OperatorMigratePushCommand) Help() string {
	helpText := `
Usage: wander operator migrate push [options] <file>

  Loads an export from 'wander operator migrate export' into this Wander
  cluster. The file is decrypted and checked in full before anything is
  created: a file that fails to decrypt or has been changed is refused.

  Objects are created in this order: node pools, namespaces, ACL policies,
  ACL roles, variables, host volume registrations, CSI volume registrations,
  and the jobs asked for. An object that already exists is reported as
  present and left as it is, so push can be run again at any time. The
  built-in node pools and the default namespace are never changed. The source
  cluster is never contacted.

  Jobs are registered only with -job or -jobs all. Each job is registered from
  the job file it was submitted with, parsed with the variables it was
  submitted with, where the source kept one; otherwise from the JSON job.

  A CSI volume is registered once its plugin is healthy on this cluster. The
  plugin runs as a job, so register the plugin jobs with -job, wait for them
  to become healthy, then run push again to register the volumes.

  ACL tokens are never created. Push ends with the list of tokens from the
  source to create on this cluster.

  Variable values, CSI secrets and the passphrase are never printed.

  If ACLs are enabled, this command needs a management token.

General Options:

  ` + generalOptionsUsage(usageOptsNoNamespace) + `

Push Options:

  -identity=<file>
    The private key file to decrypt an export that was encrypted to a public
    key. Push reads from the file which kind of export it is, and asks for the
    passphrase when it needs one.

  -passphrase-file=<path>
    Read the passphrase from this file instead of the terminal. Overrides the
    ` + EnvMigratePassphrase + ` environment variable.

  -job=<name>
    Register this job. Give it as namespace/name when the name is used in
    more than one namespace. Can be given more than once.

  -jobs=all
    Register every job in the export.

  -update-jobs
    Register a selected job again when it already exists on this cluster.
    Without it, an existing job is reported as present and left alone.

  -csi-secrets-file=<path>
    An HCL or JSON file with the secrets of the CSI volumes that need them: a
    map of "namespace/volume-id" to a map of strings.

  -dry-run
    List what would be created, and what cannot be created and why, and
    create nothing.
`
	return strings.TrimSpace(helpText)
}

func (c *OperatorMigratePushCommand) Synopsis() string {
	return "Loads an export into this Wander cluster"
}

func (c *OperatorMigratePushCommand) Name() string { return "operator migrate push" }

func (c *OperatorMigratePushCommand) AutocompleteFlags() complete.Flags {
	return mergeAutocompleteFlags(c.Meta.AutocompleteFlags(FlagSetClient),
		complete.Flags{
			"-identity":         complete.PredictFiles("*"),
			"-passphrase-file":  complete.PredictFiles("*"),
			"-job":              complete.PredictAnything,
			"-jobs":             complete.PredictSet("all"),
			"-update-jobs":      complete.PredictNothing,
			"-csi-secrets-file": complete.PredictFiles("*"),
			"-dry-run":          complete.PredictNothing,
		})
}

func (c *OperatorMigratePushCommand) AutocompleteArgs() complete.Predictor {
	return complete.PredictFiles("*")
}

type migratePushFlags struct {
	identity, passphraseFile, jobs, csiSecretsFile string
	job                                            flaghelper.StringFlag
	updateJobs, dryRun                             bool
}

func (c *OperatorMigratePushCommand) Run(args []string) int {
	var f migratePushFlags
	flags := c.Meta.FlagSet(c.Name(), FlagSetClient)
	flags.Usage = func() { c.Ui.Output(c.Help()) }
	flags.StringVar(&f.identity, "identity", "", "")
	flags.StringVar(&f.passphraseFile, "passphrase-file", "", "")
	flags.Var(&f.job, "job", "")
	flags.StringVar(&f.jobs, "jobs", "", "")
	flags.BoolVar(&f.updateJobs, "update-jobs", false, "")
	flags.StringVar(&f.csiSecretsFile, "csi-secrets-file", "", "")
	flags.BoolVar(&f.dryRun, "dry-run", false, "")
	if err := flags.Parse(args); err != nil {
		return 1
	}
	args = flags.Args()
	if err := f.validate(args); err != nil {
		c.Ui.Error(err.Error())
		c.Ui.Error(commandErrorText(c))
		return 1
	}

	// Everything local is settled, the file verified in full above all,
	// before the first request to the cluster.
	e, err := c.readExport(args[0], &f)
	if err != nil {
		c.Ui.Error(err.Error())
		return 1
	}
	jobs, err := migrate.SelectJobs(e, f.job, f.jobs == "all")
	if err != nil {
		c.Ui.Error("Error selecting jobs: " + err.Error())
		return 1
	}
	var secrets map[string]map[string]string
	if f.csiSecretsFile != "" {
		data, err := os.ReadFile(filepath.Clean(f.csiSecretsFile))
		if err != nil {
			c.Ui.Error(fmt.Sprintf("Error reading the CSI secrets file: %v", err))
			return 1
		}
		if secrets, err = migrate.ParseCSISecrets(data); err != nil {
			c.Ui.Error("Error reading the CSI secrets file: " + err.Error())
			return 1
		}
	}

	client, err := c.Meta.Client()
	if err != nil {
		c.Ui.Error(fmt.Sprintf("Error initializing client: %s", err))
		return 1
	}
	p := &migrate.Pusher{
		Client:     client,
		DryRun:     f.dryRun,
		Jobs:       jobs,
		UpdateJobs: f.updateJobs,
		CSISecrets: secrets,
	}
	rep, err := p.Push(context.Background(), e)
	if err != nil {
		c.Ui.Error(fmt.Sprintf("Error pushing to the cluster: %v", err))
		return 1
	}

	c.printReport(e, rep, &f)
	if rep.Failed() {
		c.Ui.Error("\nThe cluster refused some objects; see the list above.")
		return 1
	}
	return 0
}

func (f *migratePushFlags) validate(args []string) error {
	if len(args) != 1 {
		return errors.New("This command takes one argument: <file>")
	}
	if f.jobs != "" && f.jobs != "all" {
		return errors.New("The -jobs option only accepts \"all\"; give single jobs with -job")
	}
	if f.jobs == "all" && len(f.job) > 0 {
		return errors.New("The -job and -jobs options cannot be used together")
	}
	if f.identity != "" && f.passphraseFile != "" {
		return errors.New("The -identity and -passphrase-file options cannot be used together")
	}
	return nil
}

// readExport decrypts and verifies the whole file. The age header says
// whether it needs a passphrase or a private key, so the operator is asked
// only for what the file needs.
func (c *OperatorMigratePushCommand) readExport(path string, f *migratePushFlags) (*migrate.Export, error) {
	enc, err := migrate.DetectFileEncryption(path)
	if err != nil {
		return nil, fmt.Errorf("Error reading the export: %v", err)
	}
	var ids []age.Identity
	switch enc {
	case migrate.EncryptedToKey:
		if f.identity == "" {
			return nil, errors.New("The export is encrypted to a public key; give its private key with -identity")
		}
		if ids, err = migrate.ReadIdentityFile(f.identity); err != nil {
			return nil, fmt.Errorf("Error reading the identity file: %v", err)
		}
	case migrate.EncryptedToPassphrase:
		if f.identity != "" {
			return nil, errors.New("The export is encrypted to a passphrase, not a key; leave out -identity")
		}
		passphrase, err := migratePassphrase(c.Ui, f.passphraseFile, false)
		if err != nil {
			return nil, err
		}
		id, err := migrate.PassphraseIdentity(passphrase)
		if err != nil {
			return nil, err
		}
		ids = []age.Identity{id}
	}
	e, err := migrate.ReadFile(path, ids...)
	if err != nil {
		return nil, fmt.Errorf("Error reading the export: %v", err)
	}
	return e, nil
}

// printReport prints names, statuses and reasons only, never an object's
// content.
func (c *OperatorMigratePushCommand) printReport(e *migrate.Export, rep *migrate.Report, f *migratePushFlags) {
	c.Ui.Output(formatKV(manifestRows(e.Manifest)))

	rows := []string{"Kind|Namespace|Name|Status|Detail"}
	counts := map[migrate.Status]int{}
	for _, r := range rep.Results {
		rows = append(rows, fmt.Sprintf("%s|%s|%s|%s|%s", r.Kind, r.Namespace, r.Name, r.Status, r.Detail))
		counts[r.Status]++
	}
	c.Ui.Output("\nObjects:")
	c.Ui.Output(formatList(rows))

	for _, r := range rep.Results {
		if r.Warnings != "" {
			c.Ui.Warn(fmt.Sprintf("\nWarnings for job %s/%s:\n%s", r.Namespace, r.Name, r.Warnings))
		}
	}

	if len(f.job) == 0 && f.jobs == "" && len(e.Jobs) > 0 {
		c.Ui.Output(fmt.Sprintf("\nNo job was registered. The export holds %d jobs; register them with -job <name> or -jobs all.", len(e.Jobs)))
	}
	if counts[migrate.StatusPending] > 0 {
		c.Ui.Output("\nCSI volumes are pending until their plugin is healthy: register the plugin jobs, then run push again.")
	}

	if len(e.Tokens) > 0 {
		rows := []string{"Name|Type|Policies|Roles|Global|Expiry"}
		for _, t := range e.Tokens {
			expiry := "never"
			if t.ExpirationTime != nil {
				expiry = t.ExpirationTime.UTC().Format("2006-01-02T15:04:05Z")
			}
			rows = append(rows, fmt.Sprintf("%s|%s|%s|%s|%t|%s", t.Name, t.Type,
				strings.Join(t.Policies, ","), strings.Join(t.Roles, ","), t.Global, expiry))
		}
		c.Ui.Output("\nACL tokens to create on this cluster (none was created):")
		c.Ui.Output(formatList(rows))
	}

	var summary []string
	for _, s := range []migrate.Status{
		migrate.StatusCreated, migrate.StatusWouldCreate, migrate.StatusUpdated, migrate.StatusWouldUpdate,
		migrate.StatusPresent, migrate.StatusPending, migrate.StatusNotCreated, migrate.StatusFailed,
	} {
		if counts[s] > 0 {
			summary = append(summary, fmt.Sprintf("%d %s", counts[s], s))
		}
	}
	c.Ui.Output("\nSummary: " + strings.Join(summary, ", "))
	if f.dryRun {
		c.Ui.Output("Dry run: nothing was created.")
	}
}
