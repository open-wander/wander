// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package pprof

import (
	"os"
	"testing"

	"github.com/shoenig/test/must"
)

// Changes os.Args, so it must not run in parallel.
func TestCmdline_HidesSecretFlags(t *testing.T) {
	original := os.Args
	defer func() { os.Args = original }()
	os.Args = []string{"wander", "agent", "-vault-token=shh", "-dev"}

	out, _, err := Cmdline()
	must.NoError(t, err)
	must.EqOp(t, "wander\x00agent\x00-vault-token=<redacted>\x00-dev", string(out))
}
