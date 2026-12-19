// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"context"
	"crypto/ed25519"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"

	"filippo.io/age"
	"github.com/open-wander/wander/api"
	"github.com/open-wander/wander/helper/migrate"
	"github.com/open-wander/wander/version"
	"github.com/posener/complete"
)

const (
	// EnvMigrateSourceToken holds the ACL token for the source cluster. It is
	// separate from WANDER_TOKEN so that a token for the Wander cluster is
	// never sent to the source, nor the other way round.
	EnvMigrateSourceToken = "WANDER_MIGRATE_SOURCE_TOKEN"

	// EnvMigratePassphrase holds the export passphrase for scripted use.
	EnvMigratePassphrase = "WANDER_MIGRATE_PASSPHRASE"
)

type OperatorMigrateExportCommand struct {
	Meta
}

func (c *OperatorMigrateExportCommand) Help() string {
	helpText := `
Usage: wander operator migrate export -source-address <url> -out <file> [options]

  Reads namespaces, node pools, ACL policies and roles, variables with their
  values, host and CSI volume registrations, and jobs from a source cluster
  through its public HTTP API, and writes them to one encrypted file. Only GET
  requests are sent: the source is not changed. Every namespace the token can
  see is read.

  Each job is saved with the job file it was submitted with, where the source
  kept one, and also as the JSON job the API returns. ACL tokens are never
  migrated: the file lists each token's name, type, policies, roles, whether it
  is global and its expiry, without accessor or secret IDs. CSI volume secrets
  are not exported; the volumes that had secrets are listed. CSI plugins run as
  jobs and arrive with the jobs.

  An object the token cannot read, or that the source does not offer, is
  listed with the reason and does not stop the export.

  The file is encrypted with age and never written unencrypted. By default the
  passphrase is asked for twice on the terminal. With -recipient the file is
  encrypted to a public key from 'wander operator migrate keygen' instead,
  and must be signed with -sign-key: anyone holding the public key can
  encrypt to it, so push only trusts such a file when its signature verifies.

  The source token is read from -source-token-file or the
  ` + EnvMigrateSourceToken + ` environment variable, never from the
  command line, where it would show in the shell history and the process
  list. Each response from the source is limited to ` + strconv.Itoa(migrate.MaxResponseSize>>20) + ` MiB, and the
  export to ` + strconv.Itoa(migrate.MaxPayloadSize>>20) + ` MiB.

  Variable values, secrets, the token and the passphrase are never printed.

Source Options:

  -source-address=<url>
    The HTTP API address of the source cluster. Required. When the source has
    no TLS, run the export on a source server against http://127.0.0.1, so
    that the token and the variables do not cross the network in clear text.

  -source-token-file=<path>
    Read the ACL token for the source cluster from this file. Surrounding
    whitespace is removed. The file must not be readable by group or others.
    Overrides the ` + EnvMigrateSourceToken + ` environment variable.
    WANDER_TOKEN is not used, so that a token for one cluster is never sent to
    the other.

  -source-ca-cert=<path>
    Path to a PEM-encoded CA certificate to verify the source's certificate.

  -source-ca-path=<path>
    Path to a directory of PEM-encoded CA certificates to verify the source's
    certificate.

  -source-client-cert=<path>
    Path to a PEM-encoded client certificate for TLS authentication to the
    source. -source-client-key must also be given.

  -source-client-key=<path>
    Path to the unencrypted PEM-encoded private key matching the client
    certificate.

  -source-tls-server-name=<value>
    The server name to use as the SNI host when connecting to the source.

  -source-tls-skip-verify
    Do not verify the source's TLS certificate. This is highly discouraged.

Export Options:

  -out=<file>
    The file to write the encrypted export to. It must not exist. Required
    unless -dry-run is given.

  -recipient=<public key>
    Encrypt to this age public key instead of a passphrase. A post-quantum
    hybrid key from 'wander operator migrate keygen' (age1pq1...) is
    recommended; an existing X25519 age key (age1...) is also accepted.
    Requires -sign-key.

  -sign-key=<file>
    Sign the export with the signing key in this file, from
    'wander operator migrate keygen -signing'. Required with -recipient and
    optional with a passphrase. The signature is inside the encryption. The
    file must not be readable by group or others.

  -passphrase-file=<path>
    Read the passphrase from this file instead of the terminal. Overrides the
    ` + EnvMigratePassphrase + ` environment variable.

  -dry-run
    Read the source and print the counts and the list of unreadable objects,
    and write nothing.
`
	return strings.TrimSpace(helpText)
}

func (c *OperatorMigrateExportCommand) Synopsis() string {
	return "Exports a cluster to an encrypted file"
}

func (c *OperatorMigrateExportCommand) Name() string { return "operator migrate export" }

func (c *OperatorMigrateExportCommand) AutocompleteFlags() complete.Flags {
	return complete.Flags{
		"-source-address":         complete.PredictAnything,
		"-source-token-file":      complete.PredictFiles("*"),
		"-source-ca-cert":         complete.PredictFiles("*"),
		"-source-ca-path":         complete.PredictDirs("*"),
		"-source-client-cert":     complete.PredictFiles("*"),
		"-source-client-key":      complete.PredictFiles("*"),
		"-source-tls-server-name": complete.PredictAnything,
		"-source-tls-skip-verify": complete.PredictNothing,
		"-out":                    complete.PredictFiles("*"),
		"-recipient":              complete.PredictAnything,
		"-sign-key":               complete.PredictFiles("*"),
		"-passphrase-file":        complete.PredictFiles("*"),
		"-dry-run":                complete.PredictNothing,
	}
}

func (c *OperatorMigrateExportCommand) AutocompleteArgs() complete.Predictor {
	return complete.PredictNothing
}

type migrateExportFlags struct {
	address, tokenFile, out, recipient, signKey, passphraseFile string
	tls                                                         api.TLSConfig
	dryRun                                                      bool
}

func (c *OperatorMigrateExportCommand) Run(args []string) int {
	var f migrateExportFlags
	flags := c.Meta.FlagSet(c.Name(), FlagSetNone)
	flags.Usage = func() { c.Ui.Output(c.Help()) }
	flags.StringVar(&f.address, "source-address", "", "")
	flags.StringVar(&f.tokenFile, "source-token-file", "", "")
	flags.StringVar(&f.tls.CACert, "source-ca-cert", "", "")
	flags.StringVar(&f.tls.CAPath, "source-ca-path", "", "")
	flags.StringVar(&f.tls.ClientCert, "source-client-cert", "", "")
	flags.StringVar(&f.tls.ClientKey, "source-client-key", "", "")
	flags.StringVar(&f.tls.TLSServerName, "source-tls-server-name", "", "")
	flags.BoolVar(&f.tls.Insecure, "source-tls-skip-verify", false, "")
	flags.StringVar(&f.out, "out", "", "")
	flags.StringVar(&f.recipient, "recipient", "", "")
	flags.StringVar(&f.signKey, "sign-key", "", "")
	flags.StringVar(&f.passphraseFile, "passphrase-file", "", "")
	flags.BoolVar(&f.dryRun, "dry-run", false, "")
	if err := flags.Parse(args); err != nil {
		return 1
	}
	if err := c.validate(&f, flags.Args()); err != nil {
		c.Ui.Error(err.Error())
		c.Ui.Error(commandErrorText(c))
		return 1
	}
	token, err := migrateSourceToken(f.tokenFile)
	if err != nil {
		c.Ui.Error(err.Error())
		return 1
	}

	// The output, the signing key and the encryption are settled before the
	// source is read, so that a long export does not end in a refusal.
	var recipient age.Recipient
	var signKey ed25519.PrivateKey
	if !f.dryRun {
		if err := migrate.CheckOutput(f.out); err != nil {
			c.Ui.Error(fmt.Sprintf("Error with the output file: %v", err))
			return 1
		}
		if f.signKey != "" {
			if signKey, err = migrate.ReadSigningKeyFile(f.signKey); err != nil {
				c.Ui.Error(fmt.Sprintf("Error reading the signing key: %v", err))
				return 1
			}
		}
		if recipient, err = c.recipient(&f); err != nil {
			c.Ui.Error(err.Error())
			return 1
		}
	}

	tls := f.tls
	x := &migrate.Exporter{
		Config: &api.Config{
			Address:   f.address,
			SecretID:  token,
			TLSConfig: &tls,
		},
		ExporterVersion: version.GetVersion().VersionNumber(),
	}
	e, err := x.Export(context.Background())
	if err != nil {
		c.Ui.Error(migrate.Printable(fmt.Sprintf("Error reading the source: %v", err)))
		return 1
	}

	c.printSummary(e)
	if f.dryRun {
		c.Ui.Output("\nDry run: nothing was written.")
		return 0
	}
	if err := migrate.WriteFile(f.out, e, signKey, recipient); err != nil {
		c.Ui.Error(fmt.Sprintf("Error writing the export: %v", err))
		return 1
	}
	if signKey != nil {
		c.Ui.Output(fmt.Sprintf("\nSigned and encrypted export written to %s", f.out))
	} else {
		c.Ui.Output(fmt.Sprintf("\nEncrypted export written to %s", f.out))
	}
	c.Ui.Output("Delete it once the push is done; it holds every variable value of the source.")
	return 0
}

func (c *OperatorMigrateExportCommand) validate(f *migrateExportFlags, args []string) error {
	if len(args) != 0 {
		return errors.New("This command takes no arguments")
	}
	if f.address == "" {
		return errors.New("The -source-address option is required")
	}
	u, err := url.Parse(f.address)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		// The address is not echoed: it might carry a credential.
		return errors.New("The -source-address option must be an http or https URL")
	}
	if u.User != nil {
		return errors.New("The -source-address option must not carry user information; give the token with " +
			"-source-token-file or " + EnvMigrateSourceToken)
	}
	if f.dryRun {
		return nil
	}
	if f.out == "" {
		return errors.New("The -out option is required unless -dry-run is given")
	}
	if f.recipient != "" && f.passphraseFile != "" {
		return errors.New("The -recipient and -passphrase-file options cannot be used together")
	}
	if f.recipient != "" && f.signKey == "" {
		return errors.New("The -recipient option requires -sign-key: anyone holding the public key can " +
			"encrypt to it, so push only trusts a file encrypted to a key when it is signed. Create a " +
			"signing key with 'wander operator migrate keygen -signing -out <file>'")
	}
	return nil
}

// recipient returns the public key recipient, or a passphrase recipient with
// the passphrase from the file, the environment or the terminal, in that
// order. No error here quotes the passphrase.
func (c *OperatorMigrateExportCommand) recipient(f *migrateExportFlags) (age.Recipient, error) {
	if f.recipient != "" {
		return migrate.ParseRecipient(f.recipient)
	}

	passphrase, err := migratePassphrase(c.Ui, f.passphraseFile, true)
	if err != nil {
		return nil, err
	}
	return migrate.PassphraseRecipient(passphrase)
}

// printSummary prints the manifest and the unreadable list. It prints names,
// paths and IDs only, never an object's content, and escapes what came from
// the source.
func (c *OperatorMigrateExportCommand) printSummary(e *migrate.Export) {
	m := e.Manifest
	n := m.Counts
	c.Ui.Output(formatKV(append(manifestRows(m),
		fmt.Sprintf("Namespaces|%d", n.Namespaces),
		fmt.Sprintf("Node pools|%d", n.NodePools),
		fmt.Sprintf("ACL policies|%d", n.ACLPolicies),
		fmt.Sprintf("ACL roles|%d", n.ACLRoles),
		fmt.Sprintf("Variables|%d", n.Variables),
		fmt.Sprintf("Host volumes|%d", n.HostVolumes),
		fmt.Sprintf("CSI volumes|%d", n.CSIVolumes),
		fmt.Sprintf("Jobs|%d", n.Jobs),
		fmt.Sprintf("Child jobs skipped|%d", n.SkippedChildJobs),
		fmt.Sprintf("ACL tokens listed|%d", n.Tokens),
		fmt.Sprintf("Unreadable|%d", n.Unreadable),
	)))

	if len(e.Unreadable) > 0 {
		rows := []string{"Kind|Namespace|Name|Reason"}
		for _, u := range e.Unreadable {
			rows = append(rows, migrateRow(u.Kind, u.Namespace, u.Name, u.Reason))
		}
		c.Ui.Output("\nUnreadable objects:")
		c.Ui.Output(formatList(rows))
	}

	if n.CSIVolumesWithSecrets > 0 {
		rows := []string{"Namespace|ID"}
		for _, v := range e.CSIVolumes {
			if v.SecretsRequired {
				rows = append(rows, migrateRow(v.Namespace, v.ID))
			}
		}
		c.Ui.Output("\nCSI volumes whose secrets were not exported and must be supplied on push:")
		c.Ui.Output(formatList(rows))
	}

	for _, note := range m.Notes {
		c.Ui.Output("\nNote: " + migrate.Printable(note))
	}
}
