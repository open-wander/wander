// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package nomad

import (
	"sync"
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

// A claim records the allocation as a user of the volume, so the allocation has
// to belong to the namespace the volume is claimed in.
func TestCSIVolumeEndpoint_ClaimAllocNamespace(t *testing.T) {
	ci.Parallel(t)

	srv, root, shutdown := TestACLServer(t, func(c *Config) {
		c.NumSchedulers = 0
	})
	defer shutdown()
	testutil.WaitForLeader(t, srv.RPC)
	codec := rpcClient(t, srv)
	store := srv.fsm.State()

	dev, prod := mock.Namespace(), mock.Namespace()
	dev.Name, prod.Name = "dev", "prod"
	must.NoError(t, store.UpsertNamespaces(1000, []*structs.Namespace{dev, prod}))

	node := mock.Node()
	node.CSINodePlugins = map[string]*structs.CSIInfo{
		"minnie": {PluginID: "minnie", Healthy: true, NodeInfo: &structs.CSINodeInfo{}},
	}
	must.NoError(t, store.UpsertNode(structs.MsgTypeTestSetup, 1001, node))

	newAlloc := func(index uint64, ns string) *structs.Allocation {
		alloc := mock.BatchAlloc()
		alloc.Namespace, alloc.Job.Namespace = ns, ns
		alloc.NodeID = node.ID
		must.NoError(t, store.UpsertJobSummary(index, mock.JobSummary(alloc.JobID)))
		must.NoError(t, store.UpsertAllocs(structs.MsgTypeTestSetup, index+1, []*structs.Allocation{alloc}))
		return alloc
	}
	devAlloc := newAlloc(1002, "dev")
	prodAlloc := newAlloc(1004, "prod")

	token := mock.CreatePolicyAndToken(t, store, 1006, "dev-mount",
		mock.NamespacePolicy("dev", "", []string{acl.NamespaceCapabilityCSIMountVolume})+
			mock.PluginPolicy("read"))

	index := uint64(1100)

	cases := []struct {
		name    string
		token   string
		allocID string
		nodeID  string
		state   structs.CSIVolumeClaimState
		wantErr string
		claimed bool
	}{
		{name: "matching namespace", token: token.SecretID, allocID: devAlloc.ID, claimed: true},
		{name: "matching namespace with node ID", token: token.SecretID, allocID: devAlloc.ID, nodeID: node.ID, claimed: true},
		{name: "other namespace", token: token.SecretID, allocID: prodAlloc.ID, wantErr: structs.ErrPermissionDenied.Error()},
		{name: "other namespace with node ID", token: token.SecretID, allocID: prodAlloc.ID, nodeID: node.ID, wantErr: structs.ErrPermissionDenied.Error()},
		{name: "other namespace with management token", token: root.SecretID, allocID: prodAlloc.ID, wantErr: structs.ErrPermissionDenied.Error()},
		{name: "missing allocation with node ID", token: token.SecretID, allocID: uuid.Generate(), nodeID: node.ID, wantErr: structs.ErrUnknownAllocationPrefix},
		{name: "release of missing allocation", token: token.SecretID, allocID: uuid.Generate(), nodeID: node.ID, state: structs.CSIVolumeClaimStateReadyToFree},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			index++
			vol := &structs.CSIVolume{
				ID:        uuid.Generate(),
				Namespace: "dev",
				PluginID:  "minnie",
				RequestedCapabilities: []*structs.CSIVolumeCapability{{
					AccessMode:     structs.CSIVolumeAccessModeMultiNodeSingleWriter,
					AttachmentMode: structs.CSIVolumeAttachmentModeFilesystem,
				}},
			}
			must.NoError(t, store.UpsertCSIVolume(index, []*structs.CSIVolume{vol}))

			req := &structs.CSIVolumeClaimRequest{
				VolumeID:       vol.ID,
				AllocationID:   tc.allocID,
				NodeID:         tc.nodeID,
				Claim:          structs.CSIVolumeClaimWrite,
				State:          tc.state,
				AccessMode:     structs.CSIVolumeAccessModeMultiNodeSingleWriter,
				AttachmentMode: structs.CSIVolumeAttachmentModeFilesystem,
				WriteRequest:   structs.WriteRequest{Region: "global", Namespace: "dev", AuthToken: tc.token},
			}
			err := msgpackrpc.CallWithCodec(codec, "CSIVolume.Claim", req, &structs.CSIVolumeClaimResponse{})
			if tc.wantErr != "" {
				must.ErrorContains(t, err, tc.wantErr)
			} else {
				must.NoError(t, err)
			}

			got, err := store.CSIVolumeByID(nil, "dev", vol.ID)
			must.NoError(t, err)
			if tc.claimed {
				must.MapContainsKey(t, got.WriteClaims, tc.allocID)
			} else {
				must.MapNotContainsKey(t, got.WriteClaims, tc.allocID)
			}
		})
	}
}

// snapshotClientCSI records the snapshot requests that reach the controller.
type snapshotClientCSI struct {
	*MockClientCSI
	lock     sync.Mutex
	requests []cstructs.ClientCSIControllerCreateSnapshotRequest
}

func (c *snapshotClientCSI) ControllerCreateSnapshot(req *cstructs.ClientCSIControllerCreateSnapshotRequest, resp *cstructs.ClientCSIControllerCreateSnapshotResponse) error {
	c.lock.Lock()
	c.requests = append(c.requests, *req)
	c.lock.Unlock()
	return c.MockClientCSI.ControllerCreateSnapshot(req, resp)
}

func (c *snapshotClientCSI) take() []cstructs.ClientCSIControllerCreateSnapshotRequest {
	c.lock.Lock()
	defer c.lock.Unlock()
	requests := c.requests
	c.requests = nil
	return requests
}

// The volume's stored secrets only go to the driver that provides the volume.
func TestCSIVolumeEndpoint_CreateSnapshot_PluginDriver(t *testing.T) {
	ci.Parallel(t)

	srv, shutdown := TestServer(t, func(c *Config) {
		c.NumSchedulers = 0
	})
	defer shutdown()
	testutil.WaitForLeader(t, srv.RPC)

	fake := &snapshotClientCSI{MockClientCSI: newMockClientCSI()}
	c, cleanup := client.TestClientWithRPCs(t,
		func(c *cconfig.Config) {
			c.Servers = []string{srv.config.RPCAddr.String()}
		},
		map[string]any{"CSI": fake},
	)
	defer cleanup()

	var nodeResp structs.NodeUpdateResponse
	must.NoError(t, c.RPC("Node.Register",
		&structs.NodeRegisterRequest{Node: c.Node(), WriteRequest: structs.WriteRequest{Region: "global"}},
		&nodeResp))
	testutil.WaitForResult(func() (bool, error) {
		return len(srv.connectedNodes()) == 1, nil
	}, func(error) {
		t.Fatal("should have a client")
	})

	controller := func(id, provider string) *structs.CSIInfo {
		return &structs.CSIInfo{
			PluginID: id,
			Provider: provider,
			Healthy:  true,
			ControllerInfo: &structs.CSIControllerInfo{
				SupportsCreateDeleteSnapshot: true,
			},
			RequiresControllerPlugin: true,
		}
	}
	node := c.UpdateConfig(func(c *cconfig.Config) {
		c.Node.CSIControllerPlugins = map[string]*structs.CSIInfo{
			"minnie":       controller("minnie", "driver.example"),
			"minnie-again": controller("minnie-again", "driver.example"),
			"mickey":       controller("mickey", "other.example"),
			"nameless":     controller("nameless", ""),
		}
	}).Node
	store := srv.fsm.State()
	must.NoError(t, store.UpsertNode(structs.MsgTypeTestSetup, 1000, node))
	must.NoError(t, store.UpsertCSIVolume(1001, []*structs.CSIVolume{{
		ID:         "test-volume0",
		Namespace:  structs.DefaultNamespace,
		PluginID:   "minnie",
		ExternalID: "vol-12345",
		Secrets:    structs.CSISecrets{"stored": "secretvalue"},
	}, {
		// its plugin has been retired; the volume still records its driver
		ID:         "test-volume1",
		Namespace:  structs.DefaultNamespace,
		PluginID:   "retired",
		Provider:   "driver.example",
		ExternalID: "vol-67890",
		Secrets:    structs.CSISecrets{"stored": "secretvalue"},
	}}))

	codec := rpcClient(t, srv)

	cases := []struct {
		name     string
		volume   string
		pluginID string
		sentTo   string
		wantErr  string
	}{
		{name: "no plugin ID", sentTo: "minnie"},
		{name: "the volume's plugin", pluginID: "minnie", sentTo: "minnie"},
		{name: "same driver under another ID", pluginID: "minnie-again", sentTo: "minnie-again"},
		{name: "another driver", pluginID: "mickey", wantErr: "is not the volume's driver"},
		{name: "plugin without a driver name", pluginID: "nameless", wantErr: "is not the volume's driver"},
		{name: "unknown plugin", pluginID: "nobody", wantErr: "no such plugin"},
		{name: "retired plugin, same driver", volume: "test-volume1", pluginID: "minnie", sentTo: "minnie"},
		{name: "retired plugin, another driver", volume: "test-volume1", pluginID: "mickey", wantErr: "is not the volume's driver"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fake.take()
			if tc.volume == "" {
				tc.volume = "test-volume0"
			}
			req := &structs.CSISnapshotCreateRequest{
				Snapshots: []*structs.CSISnapshot{{
					Name:           "snap",
					SourceVolumeID: tc.volume,
					PluginID:       tc.pluginID,
				}},
				WriteRequest: structs.WriteRequest{Region: "global", Namespace: structs.DefaultNamespace},
			}
			err := msgpackrpc.CallWithCodec(codec, "CSIVolume.CreateSnapshot", req, &structs.CSISnapshotCreateResponse{})
			sent := fake.take()
			if tc.wantErr != "" {
				must.ErrorContains(t, err, tc.wantErr)
				must.SliceEmpty(t, sent)
				return
			}
			must.NoError(t, err)
			must.Len(t, 1, sent)
			must.Eq(t, tc.sentTo, sent[0].PluginID)
			must.Eq(t, "secretvalue", sent[0].Secrets["stored"])
		})
	}
}
