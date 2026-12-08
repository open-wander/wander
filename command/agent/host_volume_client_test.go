// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"errors"
	"fmt"
	"testing"

	"github.com/open-wander/wander/acl"
	"github.com/open-wander/wander/api"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/testutil"
	"github.com/shoenig/test/must"
)

// tokenClient returns an API client for the agent that sends the given secret.
func tokenClient(t *testing.T, s *TestAgent, secret string) *api.Client {
	t.Helper()
	conf := api.DefaultConfig()
	conf.Address = s.HTTPAddr()
	conf.SecretID = secret
	c, err := api.NewClient(conf)
	must.NoError(t, err)
	return c
}

// requireStatus checks that err is the error the typed client returns for an
// HTTP refusal and that it carries the given status code.
func requireStatus(t *testing.T, err error, code int, msg string) {
	t.Helper()
	must.Error(t, err, must.Sprint(msg))
	var ue api.UnexpectedResponseError
	must.True(t, errors.As(err, &ue), must.Sprint(msg+": "+err.Error()))
	must.Eq(t, code, ue.StatusCode(), must.Sprint(msg))
}

// TestHostVolumeAPI_ACL drives the typed client against an agent with ACLs
// enabled. The server decides every call: a token without the capability gets
// a 403 from the client method, not a client-side refusal.
func TestHostVolumeAPI_ACL(t *testing.T) {
	ci.Parallel(t)
	httpACLTest(t, nil, func(s *TestAgent) {
		nodeID := s.client.NodeID()
		testutil.WaitForResult(func() (bool, error) {
			node, err := s.Agent.Server().State().NodeByID(nil, nodeID)
			if err != nil || node == nil {
				return false, fmt.Errorf("node not stored: %v", err)
			}
			return node.Status == structs.NodeStatusReady, fmt.Errorf("node status %q", node.Status)
		}, func(err error) { must.NoError(t, err) })

		store := s.Agent.Server().State()
		mk := func(idx uint64, name, ns string, caps ...string) *api.HostVolumes {
			tok := mock.CreatePolicyAndToken(t, store, idx, name, mock.NamespacePolicy(ns, "", caps))
			return tokenClient(t, s, tok.SecretID).HostVolumes()
		}
		reader := mk(1000, "dhv-reader", "default", acl.NamespaceCapabilityHostVolumeRead)
		register := mk(1002, "dhv-register", "default", acl.NamespaceCapabilityHostVolumeRegister)
		deleter := mk(1004, "dhv-delete", "default", acl.NamespaceCapabilityHostVolumeDelete)
		createOnly := mk(1008, "dhv-create", "default", acl.NamespaceCapabilityHostVolumeCreate)
		elsewhere := mk(1006, "dhv-elsewhere", "ns-b", acl.NamespaceCapabilityHostVolumeRead)
		anonymous := tokenClient(t, s, "").HostVolumes()
		root := tokenClient(t, s, s.RootToken.SecretID).HostVolumes()

		dir := t.TempDir()
		reg, _, err := root.Register(&api.HostVolumeRegisterRequest{Volume: &api.HostVolume{
			Name: "data-a", NodeID: nodeID, HostPath: dir,
			RequestedCapabilities: []*api.HostVolumeCapability{{
				AttachmentMode: api.HostVolumeAttachmentModeFilesystem,
				AccessMode:     api.HostVolumeAccessModeSingleNodeWriter,
			}},
		}}, nil)
		must.NoError(t, err)
		id := reg.Volume.ID

		// Reads: only a token with read in the namespace of the request.
		for name, hv := range map[string]*api.HostVolumes{"reader": reader, "root": root} {
			stubs, _, err := hv.List(nil, nil)
			must.NoError(t, err, must.Sprint(name))
			must.Len(t, 1, stubs, must.Sprint(name))
			got, _, err := hv.Info(id, nil)
			must.NoError(t, err, must.Sprint(name))
			must.Eq(t, id, got.ID)
			_, _, err = hv.ListClaims(nil, nil)
			must.NoError(t, err, must.Sprint(name))
		}
		for name, hv := range map[string]*api.HostVolumes{"anonymous": anonymous, "other namespace": elsewhere, "delete only": deleter} {
			_, _, err := hv.List(nil, nil)
			requireStatus(t, err, 403, name+" list")
			_, _, err = hv.Info(id, nil)
			requireStatus(t, err, 403, name+" info")
			_, _, err = hv.ListClaims(nil, nil)
			requireStatus(t, err, 403, name+" claims")
		}

		// Writes: each needs its own capability, and a refusal changes nothing.
		got, _, err := root.Info(id, nil)
		must.NoError(t, err)
		upd := &api.HostVolumeRegisterRequest{Volume: got}
		for name, hv := range map[string]*api.HostVolumes{"anonymous": anonymous, "reader": reader, "delete only": deleter, "create only": createOnly} {
			_, _, err := hv.Register(upd, nil)
			requireStatus(t, err, 403, name+" register")
			if name != "create only" {
				_, _, err = hv.Create(&api.HostVolumeCreateRequest{Volume: got}, nil)
				requireStatus(t, err, 403, name+" create")
			}
			if name == "delete only" {
				continue
			}
			_, err = hv.Deregister(id, false, nil)
			requireStatus(t, err, 403, name+" deregister")
		}
		// The create capability reaches the create rules of the server, so the
		// refusal is something other than a 403.
		_, _, err = createOnly.Create(&api.HostVolumeCreateRequest{Volume: got}, nil)
		must.Error(t, err)
		if ue, ok := errors.AsType[api.UnexpectedResponseError](err); ok {
			must.NotEq(t, 403, ue.StatusCode())
		}
		// Delete needs host-volume-delete: every other token is refused and the
		// volume stays.
		for name, hv := range map[string]*api.HostVolumes{"anonymous": anonymous, "reader": reader, "register only": register, "create only": createOnly} {
			_, err := hv.Delete(id, false, nil)
			requireStatus(t, err, 403, name+" delete")
		}
		for name, hv := range map[string]*api.HostVolumes{"anonymous": anonymous, "reader": reader} {
			_, err := hv.DeleteClaim("claim-1", nil)
			requireStatus(t, err, 403, name+" claim delete")
		}
		stubs, _, err := root.List(nil, nil)
		must.NoError(t, err)
		must.Len(t, 1, stubs)

		// With the capability the call reaches the server's own rules.
		_, err = root.DeleteClaim("claim-1", nil)
		requireStatus(t, err, 404, "root claim delete of an unknown claim")
		_, wm, err := register.Register(upd, nil)
		must.NoError(t, err)
		must.Positive(t, wm.LastIndex)
		// The delete token passes the check and meets the rules of the server
		// for a volume that does not exist.
		_, err = deleter.Delete("no-such-volume", false, nil)
		requireStatus(t, err, 404, "delete token delete of an unknown volume")
		_, err = deleter.Deregister(id, false, nil)
		must.NoError(t, err)
	})
}

// TestAgent_ClientReload_KeepsHostVolumeDirs checks that a reload never moves
// the directories of a running client: they are read at start-up, so a changed
// value takes effect only after a restart.
func TestAgent_ClientReload_KeepsHostVolumeDirs(t *testing.T) {
	ci.Parallel(t)
	httpTest(t, nil, func(s *TestAgent) {
		cl := s.Agent.Client()
		before := cl.GetConfig()
		pluginDir, volumesDir := before.HostVolumePluginDir, before.HostVolumesDir
		must.NotEq(t, "", pluginDir)
		must.NotEq(t, "", volumesDir)

		changed := before.Copy()
		changed.HostVolumePluginDir = t.TempDir()
		changed.HostVolumesDir = t.TempDir()
		must.NoError(t, cl.Reload(changed))

		after := cl.GetConfig()
		must.Eq(t, pluginDir, after.HostVolumePluginDir)
		must.Eq(t, volumesDir, after.HostVolumesDir)
	})
}

// TestAgent_ClientConfig_StaticVolumeNames checks that converting a client
// configuration with a static host volume returns no error and keeps the volume
// under its configured name, with derived or explicit directories for dynamic
// volumes and with a name equal to a directory name. A name shared with a
// dynamic volume is settled at run time on the client, not here.
func TestAgent_ClientConfig_StaticVolumeNames(t *testing.T) {
	ci.Parallel(t)

	dataDir := t.TempDir()
	cases := []struct {
		name             string
		pluginDir, vols  string
		staticNameInConf string
	}{
		{"derived directories", "", "", "data"},
		{"explicit directories", dataDir + "/p", dataDir + "/v", "data"},
		{"static name like the directory name", "", "", "host_volumes"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			conf := DefaultConfig()
			conf.DataDir = dataDir
			conf.Client.Enabled = true
			conf.Client.HostVolumePluginDir = tc.pluginDir
			conf.Client.HostVolumesDir = tc.vols
			conf.Client.HostVolumes = []*structs.ClientHostVolumeConfig{{Name: tc.staticNameInConf, Path: dataDir}}
			must.NoError(t, conf.Client.validateHostVolumeDirs())
			c, err := convertClientConfig(conf)
			must.NoError(t, err)
			must.MapContainsKey(t, c.HostVolumes, tc.staticNameInConf)
			must.NotEq(t, "", c.HostVolumesDir)
		})
	}
}
