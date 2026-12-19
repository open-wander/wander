// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/mitchellh/cli"
	"github.com/open-wander/wander/helper/migrate"
)

type OperatorMigrateCommand struct {
	Meta
}

func (c *OperatorMigrateCommand) Help() string {
	helpText := `
Usage: wander operator migrate <subcommand> [options]

  Moves the configuration and jobs of a cluster that cannot be upgraded in
  place, for example a later Nomad release, to Wander. A cluster on Nomad 1.6.5
  does not need this: upgrade it in place instead.

  The export reads the source cluster through its public HTTP API only and
  makes no change to it. Push loads the export into a Wander cluster and never
  contacts the source. The export file is always encrypted with age, to a
  passphrase or to a key pair. A file encrypted to a key pair must also be
  signed, because anyone holding the public key can encrypt to it.

  On the machine that runs push, create a key pair to encrypt the export to.
  On the machine that runs export, create a signing key:

      $ wander operator migrate keygen -out migrate-key.txt
      $ wander operator migrate keygen -signing -out migrate-sign.txt

  Export a cluster, with the source token in a file only you can read:

      $ wander operator migrate export -source-address https://nomad.example:4646 \
          -source-token-file source-token.txt \
          -recipient age1pq1... -sign-key migrate-sign.txt -out cluster.age

  Load the export into this Wander cluster, without jobs:

      $ wander operator migrate push -identity migrate-key.txt \
          -verify-key wander-verify1... cluster.age

  Then move jobs across one at a time, or all together:

      $ wander operator migrate push -job web -identity migrate-key.txt \
          -verify-key wander-verify1... cluster.age
      $ wander operator migrate push -jobs all -identity migrate-key.txt \
          -verify-key wander-verify1... cluster.age

  Please see the individual subcommand help for detailed usage information.
`
	return strings.TrimSpace(helpText)
}

func (c *OperatorMigrateCommand) Synopsis() string {
	return "Moves a cluster that cannot be upgraded in place to Wander"
}

func (c *OperatorMigrateCommand) Name() string { return "operator migrate" }

func (c *OperatorMigrateCommand) Run(args []string) int {
	return cli.RunResultHelp
}

// migratePassphrase returns the export passphrase from the file, the
// environment or the terminal, in that order. With confirm, the terminal asks
// twice, as for a new export. No error quotes the passphrase.
func migratePassphrase(ui cli.Ui, file string, confirm bool) (string, error) {
	var passphrase string
	switch {
	case file != "":
		b, err := os.ReadFile(filepath.Clean(file))
		if err != nil {
			return "", fmt.Errorf("Error reading the passphrase file: %v", err)
		}
		// Only the line ending an editor adds is removed; other spaces are
		// part of the passphrase.
		passphrase = strings.TrimSuffix(strings.TrimSuffix(string(b), "\n"), "\r")
	case os.Getenv(EnvMigratePassphrase) != "":
		passphrase = os.Getenv(EnvMigratePassphrase)
	default:
		errTerminal := errors.New("Error reading the passphrase from the terminal; for scripted use, give -passphrase-file or " + EnvMigratePassphrase)
		first, err := ui.AskSecret("Export passphrase:")
		if err != nil {
			return "", errTerminal
		}
		if confirm {
			second, err := ui.AskSecret("Enter the passphrase again:")
			if err != nil {
				return "", errTerminal
			}
			if first != second {
				return "", errors.New("The passphrases do not match")
			}
		}
		passphrase = first
	}
	if passphrase == "" {
		return "", errors.New("The passphrase is empty")
	}
	return passphrase, nil
}

// migrateSourceToken returns the source token from the file, or else from the
// environment. The file must not be readable by group or others. No error
// quotes the token.
func migrateSourceToken(file string) (string, error) {
	if file == "" {
		return os.Getenv(EnvMigrateSourceToken), nil
	}
	b, err := migrate.ReadPrivateFile(file)
	if err != nil {
		return "", fmt.Errorf("Error reading the source token file: %v", err)
	}
	token := strings.TrimSpace(string(b))
	if token == "" {
		return "", errors.New("The source token file is empty")
	}
	return token, nil
}

// migrateRow joins the cells of a table row. Every cell is passed through
// migrate.Printable, and a "|" in a cell is escaped, because the cells hold
// names from the source or the export file and must not add lines or columns
// to the table.
func migrateRow(cells ...string) string {
	for i, c := range cells {
		cells[i] = strings.ReplaceAll(migrate.Printable(c), "|", `\x7c`)
	}
	return strings.Join(cells, "|")
}

// manifestRows describes where an export came from. A source that did not say
// its version is shown as unknown; such an export is still accepted.
func manifestRows(m migrate.Manifest) []string {
	sourceVersion := m.SourceVersion
	if sourceVersion == "" {
		sourceVersion = "unknown"
	}
	return []string{
		migrateRow("Source", m.SourceAddress),
		migrateRow("Source version", sourceVersion),
		migrateRow("Exported at", m.ExportedAt.Format("2006-01-02T15:04:05Z")),
	}
}
