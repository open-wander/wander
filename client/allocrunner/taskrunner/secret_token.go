// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Secret Token File
//
// Project: Wander
//
// A token a hook keeps for a task, such as the Vault token: always in the
// task's private directory, where the hook recovers it after a client
// restart, and in the secrets directory unless the task turns that file off.
// -------------------------------------------------------------------------------

package taskrunner

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/open-wander/wander/lib/file"
)

// -------------------------------------------------------------------------
// TYPES
// -------------------------------------------------------------------------

// secretTokenFile names where a hook keeps one token for a task. privatePath
// is the copy the hook recovers; secretsPath is the copy the task reads.
type secretTokenFile struct {
	privatePath string
	secretsPath string
}

// -------------------------------------------------------------------------
// METHODS
// -------------------------------------------------------------------------

// write replaces the token atomically: mode 0600 in the private directory and
// 0644 in the secrets directory when toSecrets. A task whose private directory
// does not exist, from before it was introduced, keeps the token in secrets.
func (f secretTokenFile) write(token string, toSecrets bool) error {
	if _, err := os.Stat(filepath.Dir(f.privatePath)); errors.Is(err, fs.ErrNotExist) {
		if err := file.WriteAtomicWithPerms(f.secretsPath, []byte(token), 0o700, 0o644); err != nil {
			return fmt.Errorf("failed to write token to secrets dir: %w", err)
		}
		return nil
	}

	if err := file.WriteAtomicWithPerms(f.privatePath, []byte(token), 0o700, 0o600); err != nil {
		return fmt.Errorf("failed to write token: %w", err)
	}
	if toSecrets {
		if err := file.WriteAtomicWithPerms(f.secretsPath, []byte(token), 0o700, 0o644); err != nil {
			return fmt.Errorf("failed to write token to secrets dir: %w", err)
		}
	}
	return nil
}

// recover reads the token back, from the private copy first and then the
// secrets copy. It returns an empty token when neither exists.
func (f secretTokenFile) recover() (string, error) {
	for _, path := range []string{f.privatePath, f.secretsPath} {
		data, err := os.ReadFile(path) // #nosec G304 -- path is one of the two agent-built token paths in the task private and secrets dirs
		if err == nil {
			return string(data), nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("failed to recover token from %s: %w", path, err)
		}
	}
	return "", nil
}
