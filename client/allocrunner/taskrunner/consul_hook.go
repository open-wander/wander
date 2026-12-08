// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Consul Token Hook
//
// Project: Wander
//
// Hands a task the Consul token its allocation logged in for: in
// secrets/consul_token, and in CONSUL_TOKEN and CONSUL_HTTP_TOKEN. The login
// happens once per allocation, so a restarted task gets the same token.
// -------------------------------------------------------------------------------

package taskrunner

import (
	"context"
	"fmt"
	"os"

	"github.com/open-wander/wander/client/allocrunner/interfaces"
	cstructs "github.com/open-wander/wander/client/structs"
	"github.com/open-wander/wander/helper/users"
	"github.com/open-wander/wander/lib/file"
	"github.com/open-wander/wander/nomad/structs"
)

// consulTokenFile is the token's file in the task's secrets directory.
const consulTokenFile = "consul_token"

// consulHook delivers the task's Consul token. A task whose login Consul
// refused fails here, before it starts.
type consulHook struct {
	owner     structs.WorkloadIdentityOwner
	user      string
	resources *cstructs.AllocHookResources
}

func newConsulHook(task *structs.Task, resources *cstructs.AllocHookResources) *consulHook {
	return &consulHook{owner: structs.TaskIdentityOwner(task.Name), user: task.User, resources: resources}
}

func (*consulHook) Name() string {
	return "consul"
}

// Prestart writes the token and sets its variables. The file is 0640 and owned
// by the task's user when it has one, so the task can read it.
func (h *consulHook) Prestart(_ context.Context, req *interfaces.TaskPrestartRequest, resp *interfaces.TaskPrestartResponse) error {
	login := h.resources.GetConsulLogin(h.owner)
	if login.Err != nil {
		return fmt.Errorf("Consul: login refused: %w", login.Err)
	}
	if login.Token == "" {
		return nil
	}

	uid := -1
	if h.user != "" {
		if id, err := users.UIDforUser(h.user); err == nil {
			uid = id
		}
	}
	if err := writeSecret(req.TaskDir.SecretsDir, consulTokenFile, login.Token, 0o640, uid); err != nil {
		return fmt.Errorf("failed to write Consul token: %w", err)
	}

	resp.Env = map[string]string{"CONSUL_TOKEN": login.Token, "CONSUL_HTTP_TOKEN": login.Token}
	return nil
}

// writeSecret writes contents to name in the task's secrets directory dir,
// replacing any earlier file in one step, so a reader never sees half a token
// and a read-only file left by an earlier run can still be replaced. A uid of
// -1 leaves the file to the agent's user.
func writeSecret(dir, name, contents string, perms os.FileMode, uid int) error {
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	return file.WriteAtomicInRoot(root, name, []byte(contents), 0o755, perms, uid)
}
