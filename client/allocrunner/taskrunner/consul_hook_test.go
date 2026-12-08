// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package taskrunner

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/shoenig/test/must"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/client/allocdir"
	"github.com/open-wander/wander/client/allocrunner/interfaces"
	cstructs "github.com/open-wander/wander/client/structs"
	"github.com/open-wander/wander/nomad/structs"
)

// TestConsulHook_Prestart runs the hook after its allocation's login gave a
// token, was refused, or did not happen. A token goes to a 0640 file and both
// variables; a refusal fails the task naming the auth method; no login leaves
// the task alone.
func TestConsulHook_Prestart(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name    string
		login   cstructs.ConsulLogin
		wantErr string
		wantEnv map[string]string
	}{
		{
			name:    "token",
			login:   cstructs.ConsulLogin{Token: "secret"},
			wantEnv: map[string]string{"CONSUL_TOKEN": "secret", "CONSUL_HTTP_TOKEN": "secret"},
		},
		{
			name:    "refused",
			login:   cstructs.ConsulLogin{Err: errors.New(`auth method "tasks": Unexpected response code: 403 (Permission denied)`)},
			wantErr: `Consul: login refused: auth method "tasks"`,
		},
		{name: "no login"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resources := cstructs.NewAllocHookResources()
			resources.SetConsulLogin(structs.TaskIdentityOwner("web"), tc.login)
			secrets := t.TempDir()
			h := newConsulHook(&structs.Task{Name: "web"}, resources)

			resp := &interfaces.TaskPrestartResponse{}
			err := h.Prestart(context.Background(), &interfaces.TaskPrestartRequest{TaskDir: &allocdir.TaskDir{SecretsDir: secrets}}, resp)
			path := filepath.Join(secrets, consulTokenFile)
			if tc.wantErr != "" {
				must.ErrorContains(t, err, tc.wantErr)
			} else {
				must.NoError(t, err)
			}
			must.Eq(t, tc.wantEnv, resp.Env)
			if tc.wantEnv == nil {
				_, err := os.Stat(path)
				must.True(t, os.IsNotExist(err))
				return
			}
			info, err := os.Stat(path)
			must.NoError(t, err)
			must.Eq(t, os.FileMode(0o640), info.Mode().Perm())
			contents, err := os.ReadFile(path)
			must.NoError(t, err)
			must.Eq(t, "secret", string(contents))
		})
	}
}
