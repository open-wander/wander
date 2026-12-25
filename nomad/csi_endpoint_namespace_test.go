// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package nomad

import (
	"sync/atomic"
	"testing"

	msgpackrpc "github.com/hashicorp/net-rpc-msgpackrpc"
	"github.com/open-wander/wander/acl"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/client"
	cconfig "github.com/open-wander/wander/client/config"
	cstructs "github.com/open-wander/wander/client/structs"
	"github.com/open-wander/wander/helper/uuid"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/testutil"
	"github.com/shoenig/test/must"
)

// countingClientCSI records how often the server reached the controller plugin.
type countingClientCSI struct {
	*MockClientCSI
	calls atomic.Int64
}

func (c *countingClientCSI) ControllerValidateVolume(req *cstructs.ClientCSIControllerValidateVolumeRequest, resp *cstructs.ClientCSIControllerValidateVolumeResponse) error {
	c.calls.Add(1)
	return c.MockClientCSI.ControllerValidateVolume(req, resp)
}

func (c *countingClientCSI) ControllerCreateVolume(req *cstructs.ClientCSIControllerCreateVolumeRequest, resp *cstructs.ClientCSIControllerCreateVolumeResponse) error {
	c.calls.Add(1)
	return c.MockClientCSI.ControllerCreateVolume(req, resp)
}

// Writing a volume needs rights on the namespace the volume is stored in, not
// only on the namespace named by the request.
func TestCSIVolumeEndpoint_WriteVolumeNamespaceACL(t *testing.T) {
	ci.Parallel(t)

	srv, root, shutdown := TestACLServer(t, func(c *Config) {
		c.NumSchedulers = 0
	})
	defer shutdown()
	testutil.WaitForLeader(t, srv.RPC)

	fake := &countingClientCSI{MockClientCSI: newMockClientCSI()}
	fake.NextCreateResponse = &cstructs.ClientCSIControllerCreateVolumeResponse{
		ExternalVolumeID: "vol-created",
	}
	c, cleanup := client.TestClientWithRPCs(t,
		func(c *cconfig.Config) {
			c.Servers = []string{srv.config.RPCAddr.String()}
		},
		map[string]any{"CSI": fake},
	)
	defer cleanup()

	node := c.UpdateConfig(func(c *cconfig.Config) {
		c.Node.Attributes["nomad.version"] = "0.11.0"
	}).Node
	var nodeResp structs.NodeUpdateResponse
	must.NoError(t, c.RPC("Node.Register",
		&structs.NodeRegisterRequest{Node: node, WriteRequest: structs.WriteRequest{Region: "global"}},
		&nodeResp))
	testutil.WaitForResult(func() (bool, error) {
		return len(srv.connectedNodes()) == 1, nil
	}, func(error) {
		t.Fatal("should have a client")
	})

	node = c.UpdateConfig(func(c *cconfig.Config) {
		c.Node.CSIControllerPlugins = map[string]*structs.CSIInfo{
			"minnie": {
				PluginID: "minnie",
				Healthy:  true,
				ControllerInfo: &structs.CSIControllerInfo{
					SupportsCreateDelete: true,
				},
				RequiresControllerPlugin: true,
			},
		}
		c.Node.CSINodePlugins = map[string]*structs.CSIInfo{
			"minnie": {PluginID: "minnie", Healthy: true, NodeInfo: &structs.CSINodeInfo{}},
		}
	}).Node

	store := srv.fsm.State()
	must.NoError(t, store.UpsertNode(structs.MsgTypeTestSetup, 1000, node))

	dev, prod := mock.Namespace(), mock.Namespace()
	dev.Name, prod.Name = "dev", "prod"
	must.NoError(t, store.UpsertNamespaces(1001, []*structs.Namespace{dev, prod}))

	writeCap := []string{acl.NamespaceCapabilityCSIWriteVolume}
	devToken := mock.CreatePolicyAndToken(t, store, 1002, "dev-only",
		mock.NamespacePolicy("dev", "", writeCap)+mock.PluginPolicy("read"))
	bothToken := mock.CreatePolicyAndToken(t, store, 1004, "dev-and-prod",
		mock.NamespacePolicy("dev", "", writeCap)+
			mock.NamespacePolicy("prod", "", writeCap)+
			mock.PluginPolicy("read"))

	codec := rpcClient(t, srv)
	index := uint64(1100)

	newVolume := func(id, ns string) *structs.CSIVolume {
		return &structs.CSIVolume{
			ID:        id,
			Name:      "vol",
			Namespace: ns,
			PluginID:  "minnie",
			Secrets:   structs.CSISecrets{"key": "from-request"},
			RequestedCapabilities: []*structs.CSIVolumeCapability{{
				AccessMode:     structs.CSIVolumeAccessModeMultiNodeReader,
				AttachmentMode: structs.CSIVolumeAttachmentModeFilesystem,
			}},
		}
	}

	endpoints := []struct {
		method string
		call   func(token string, vols []*structs.CSIVolume) error
	}{
		{
			method: "CSIVolume.Register",
			call: func(token string, vols []*structs.CSIVolume) error {
				req := &structs.CSIVolumeRegisterRequest{
					Volumes:      vols,
					WriteRequest: structs.WriteRequest{Region: "global", Namespace: "dev", AuthToken: token},
				}
				return msgpackrpc.CallWithCodec(codec, "CSIVolume.Register", req, &structs.CSIVolumeRegisterResponse{})
			},
		},
		{
			method: "CSIVolume.Create",
			call: func(token string, vols []*structs.CSIVolume) error {
				req := &structs.CSIVolumeCreateRequest{
					Volumes:      vols,
					WriteRequest: structs.WriteRequest{Region: "global", Namespace: "dev", AuthToken: token},
				}
				return msgpackrpc.CallWithCodec(codec, "CSIVolume.Create", req, &structs.CSIVolumeCreateResponse{})
			},
		},
	}

	cases := []struct {
		name  string
		token string
		// namespaces in the request body, one volume each
		volumeNS []string
		// whether the volumes are already in state before the request
		existing bool
		denied   bool
	}{
		{name: "no rights on new volume namespace", token: devToken.SecretID, volumeNS: []string{"prod"}, denied: true},
		{name: "no rights on existing volume namespace", token: devToken.SecretID, volumeNS: []string{"prod"}, existing: true, denied: true},
		{name: "one forbidden volume refuses the whole list", token: devToken.SecretID, volumeNS: []string{"dev", "prod"}, denied: true},
		{name: "forbidden volume first in the list", token: devToken.SecretID, volumeNS: []string{"prod", "dev"}, denied: true},
		{name: "empty volume namespace takes the request namespace", token: devToken.SecretID, volumeNS: []string{""}},
		{name: "rights on both namespaces", token: bothToken.SecretID, volumeNS: []string{"prod"}},
		{name: "rights on both namespaces and existing volume", token: bothToken.SecretID, volumeNS: []string{"prod"}, existing: true},
		{name: "management token", token: root.SecretID, volumeNS: []string{"prod"}},
	}

	for _, endpoint := range endpoints {
		for _, tc := range cases {
			t.Run(endpoint.method+"/"+tc.name, func(t *testing.T) {
				var vols []*structs.CSIVolume
				var want []string // namespace each volume should be stored in
				before := map[string]uint64{}

				for _, ns := range tc.volumeNS {
					id := uuid.Generate()
					vols = append(vols, newVolume(id, ns))
					if ns == "" {
						ns = "dev"
					}
					want = append(want, ns)

					if tc.existing {
						index++
						stored := newVolume(id, ns)
						stored.ExternalID = "vol-existing"
						stored.Secrets = structs.CSISecrets{"key": "from-state"}
						must.NoError(t, store.UpsertCSIVolume(index, []*structs.CSIVolume{stored}))
						before[id] = index
					}
				}

				calls := fake.calls.Load()
				err := endpoint.call(tc.token, vols)

				if tc.denied {
					must.EqError(t, err, structs.ErrPermissionDenied.Error())
					must.Eq(t, calls, fake.calls.Load(), must.Sprint("controller plugin was called"))
				} else {
					must.NoError(t, err)
				}

				for i, vol := range vols {
					got, err := store.CSIVolumeByID(nil, want[i], vol.ID)
					must.NoError(t, err)

					switch {
					case !tc.denied:
						must.NotNil(t, got)
						must.Eq(t, "from-request", got.Secrets["key"])
					case tc.existing:
						must.NotNil(t, got)
						must.Eq(t, before[vol.ID], got.ModifyIndex)
						must.Eq(t, "from-state", got.Secrets["key"])
					default:
						must.Nil(t, got)
					}
				}
			})
		}
	}
}
