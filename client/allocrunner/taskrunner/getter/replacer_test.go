// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package getter

import (
	"path/filepath"
	"strings"

	"github.com/open-wander/wander/client/interfaces"
	"github.com/open-wander/wander/helper/escapingfs"
)

// noopReplacer is a noop version of taskenv.TaskEnv.ReplaceEnvAndSecrets.
type noopReplacer struct {
	taskDir string
}

// noopTaskEnv creates a new noopReplacer with the given taskDir.
func noopTaskEnv(taskDir string) interfaces.EnvReplacer {
	return &noopReplacer{taskDir: taskDir}
}

func (*noopReplacer) ReplaceEnvAndSecrets(s string) string {
	return s
}

func (r *noopReplacer) ClientPath(p string, join bool) (string, bool) {
	path, escapes := clientPath(r.taskDir, r.ReplaceEnvAndSecrets(p), join)
	return path, escapes
}

func (*noopReplacer) SecretValues() []string {
	return nil
}

// secretReplacer is a noopReplacer for a task with secrets. It replaces
// ${<name>} with vars[name].
type secretReplacer struct {
	noopReplacer
	secrets []string
	vars    map[string]string
}

func (r *secretReplacer) ReplaceEnvAndSecrets(s string) string {
	for name, value := range r.vars {
		s = strings.ReplaceAll(s, "${"+name+"}", value)
	}
	return s
}

func (r *secretReplacer) SecretValues() []string {
	return r.secrets
}

// type upReplacer is a version of taskenv.TaskEnv.ReplaceEnvAndSecrets
// that uppercases all the things.
type upReplacer struct {
	taskDir string
}

// upTaskEnv creates a new noopReplacer with the given taskDir.
func upTaskEnv(taskDir string) interfaces.EnvReplacer {
	return &upReplacer{taskDir: taskDir}
}

func (*upReplacer) ReplaceEnvAndSecrets(s string) string {
	return strings.ToUpper(s)
}

func (r *upReplacer) ClientPath(p string, join bool) (string, bool) {
	path, escapes := clientPath(r.taskDir, r.ReplaceEnvAndSecrets(p), join)
	return path, escapes
}

func (*upReplacer) SecretValues() []string {
	return nil
}

func clientPath(taskDir, path string, join bool) (string, bool) {
	if !filepath.IsAbs(path) || (escapingfs.PathEscapesSandbox(taskDir, path) && join) {
		path = filepath.Join(taskDir, path)
	}
	path = filepath.Clean(path)
	if taskDir != "" && !escapingfs.PathEscapesSandbox(taskDir, path) {
		return path, false
	}
	return path, true
}
