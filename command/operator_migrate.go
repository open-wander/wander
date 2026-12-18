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
  passphrase or to a key pair.

  Create a key pair to encrypt the export to:

      $ wander operator migrate keygen -out migrate-key.txt

  Export a cluster:

      $ wander operator migrate export -source-address https://nomad.example:4646 \
          -out cluster.age

  Load the export into this Wander cluster, without jobs:

      $ wander operator migrate push cluster.age

  Then move jobs across one at a time, or all together:

      $ wander operator migrate push -job web cluster.age
      $ wander operator migrate push -jobs all cluster.age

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

// manifestRows describes where an export came from. A source that did not say
// its version is shown as unknown; such an export is still accepted.
func manifestRows(m migrate.Manifest) []string {
	sourceVersion := m.SourceVersion
	if sourceVersion == "" {
		sourceVersion = "unknown"
	}
	return []string{
		"Source|" + m.SourceAddress,
		"Source version|" + sourceVersion,
		"Exported at|" + m.ExportedAt.Format("2006-01-02T15:04:05Z"),
	}
}
