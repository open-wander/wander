// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package scheduler

import (
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/hashicorp/go-memdb"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/helper/uuid"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/state"
	"github.com/open-wander/wander/nomad/structs"
	psstructs "github.com/open-wander/wander/plugins/shared/structs"
	"github.com/shoenig/test/must"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStaticIterator_Reset(t *testing.T) {
	ci.Parallel(t)

	_, ctx := testContext(t)
	var nodes []*structs.Node
	for i := 0; i < 3; i++ {
		nodes = append(nodes, mock.Node())
	}
	static := NewStaticIterator(ctx, nodes)

	for i := 0; i < 6; i++ {
		static.Reset()
		for j := 0; j < i; j++ {
			static.Next()
		}
		static.Reset()

		out := collectFeasible(static)
		if len(out) != len(nodes) {
			t.Fatalf("out: %#v missing nodes %d %#v", out, i, static)
		}

		ids := make(map[string]struct{})
		for _, o := range out {
			if _, ok := ids[o.ID]; ok {
				t.Fatalf("duplicate")
			}
			ids[o.ID] = struct{}{}
		}
	}
}

func TestStaticIterator_SetNodes(t *testing.T) {
	ci.Parallel(t)

	_, ctx := testContext(t)
	var nodes []*structs.Node
	for i := 0; i < 3; i++ {
		nodes = append(nodes, mock.Node())
	}
	static := NewStaticIterator(ctx, nodes)

	newNodes := []*structs.Node{mock.Node()}
	static.SetNodes(newNodes)

	out := collectFeasible(static)
	if !reflect.DeepEqual(out, newNodes) {
		t.Fatalf("bad: %#v", out)
	}
}

func TestRandomIterator(t *testing.T) {
	ci.Parallel(t)

	_, ctx := testContext(t)
	var nodes []*structs.Node
	for i := 0; i < 10; i++ {
		nodes = append(nodes, mock.Node())
	}

	nc := make([]*structs.Node, len(nodes))
	copy(nc, nodes)
	rand := NewRandomIterator(ctx, nc)

	out := collectFeasible(rand)
	if len(out) != len(nodes) {
		t.Fatalf("missing nodes")
	}
	if reflect.DeepEqual(out, nodes) {
		t.Fatalf("same order")
	}
}

func TestHostVolumeChecker(t *testing.T) {
	ci.Parallel(t)

	_, ctx := testContext(t)
	nodes := []*structs.Node{
		mock.Node(),
		mock.Node(),
		mock.Node(),
		mock.Node(),
		mock.Node(),
		mock.Node(),
	}
	nodes[1].HostVolumes = map[string]*structs.ClientHostVolumeConfig{"foo": {Name: "foo"}}
	nodes[2].HostVolumes = map[string]*structs.ClientHostVolumeConfig{
		"foo":              {},
		"bar":              {},
		"unique-volume[0]": {},
	}
	nodes[3].HostVolumes = map[string]*structs.ClientHostVolumeConfig{
		"foo": {},
		"bar": {},
	}
	nodes[4].HostVolumes = map[string]*structs.ClientHostVolumeConfig{
		"foo": {},
		"baz": {},
	}

	noVolumes := map[string]*structs.VolumeRequest{}

	volumes := map[string]*structs.VolumeRequest{
		"foo": {
			Type:   "host",
			Source: "foo",
		},
		"bar": {
			Type:   "host",
			Source: "bar",
		},
		"baz": {
			Type:   "nothost",
			Source: "baz",
		},
		"unique": {
			Type:     "host",
			Source:   "unique-volume[0]",
			PerAlloc: true,
		},
	}

	checker := NewHostVolumeChecker(ctx)
	cases := []struct {
		Node             *structs.Node
		RequestedVolumes map[string]*structs.VolumeRequest
		Result           bool
	}{
		{ // Nil Volumes, some requested
			Node:             nodes[0],
			RequestedVolumes: volumes,
			Result:           false,
		},
		{ // Mismatched set of volumes
			Node:             nodes[1],
			RequestedVolumes: volumes,
			Result:           false,
		},
		{ // Happy Path
			Node:             nodes[2],
			RequestedVolumes: volumes,
			Result:           true,
		},
		{ // No Volumes requested or available
			Node:             nodes[3],
			RequestedVolumes: noVolumes,
			Result:           true,
		},
		{ // No Volumes requested, some available
			Node:             nodes[4],
			RequestedVolumes: noVolumes,
			Result:           true,
		},
	}

	alloc := mock.Alloc()
	alloc.NodeID = nodes[2].ID

	for i, c := range cases {
		checker.SetVolumes(alloc.Name, c.RequestedVolumes)
		if act := checker.Feasible(c.Node); act != c.Result {
			t.Fatalf("case(%d) failed: got %v; want %v", i, act, c.Result)
		}
	}
}

func TestHostVolumeChecker_ReadOnly(t *testing.T) {
	ci.Parallel(t)

	_, ctx := testContext(t)
	nodes := []*structs.Node{
		mock.Node(),
		mock.Node(),
	}

	nodes[0].HostVolumes = map[string]*structs.ClientHostVolumeConfig{
		"foo": {
			ReadOnly: true,
		},
	}
	nodes[1].HostVolumes = map[string]*structs.ClientHostVolumeConfig{
		"foo": {
			ReadOnly: false,
		},
	}

	readwriteRequest := map[string]*structs.VolumeRequest{
		"foo": {
			Type:   "host",
			Source: "foo",
		},
	}

	readonlyRequest := map[string]*structs.VolumeRequest{
		"foo": {
			Type:     "host",
			Source:   "foo",
			ReadOnly: true,
		},
	}

	checker := NewHostVolumeChecker(ctx)
	cases := []struct {
		Node             *structs.Node
		RequestedVolumes map[string]*structs.VolumeRequest
		Result           bool
	}{
		{ // ReadWrite Request, ReadOnly Host
			Node:             nodes[0],
			RequestedVolumes: readwriteRequest,
			Result:           false,
		},
		{ // ReadOnly Request, ReadOnly Host
			Node:             nodes[0],
			RequestedVolumes: readonlyRequest,
			Result:           true,
		},
		{ // ReadOnly Request, ReadWrite Host
			Node:             nodes[1],
			RequestedVolumes: readonlyRequest,
			Result:           true,
		},
		{ // ReadWrite Request, ReadWrite Host
			Node:             nodes[1],
			RequestedVolumes: readwriteRequest,
			Result:           true,
		},
	}

	alloc := mock.Alloc()
	alloc.NodeID = nodes[1].ID

	for i, c := range cases {
		checker.SetVolumes(alloc.Name, c.RequestedVolumes)
		if act := checker.Feasible(c.Node); act != c.Result {
			t.Fatalf("case(%d) failed: got %v; want %v", i, act, c.Result)
		}
	}
}

func TestCSIVolumeChecker(t *testing.T) {
	ci.Parallel(t)
	state, ctx := testContext(t)
	nodes := []*structs.Node{
		mock.Node(),
		mock.Node(),
		mock.Node(),
		mock.Node(),
		mock.Node(),
		mock.Node(),
		mock.Node(),
	}

	// Register running plugins on some nodes
	nodes[0].CSIControllerPlugins = map[string]*structs.CSIInfo{
		"foo": {
			PluginID:       "foo",
			Healthy:        true,
			ControllerInfo: &structs.CSIControllerInfo{},
		},
	}
	nodes[0].CSINodePlugins = map[string]*structs.CSIInfo{
		"foo": {
			PluginID: "foo",
			Healthy:  true,
			NodeInfo: &structs.CSINodeInfo{
				MaxVolumes: 1,
				AccessibleTopology: &structs.CSITopology{
					Segments: map[string]string{"rack": "R1"},
				},
			},
		},
	}
	nodes[1].CSINodePlugins = map[string]*structs.CSIInfo{
		"foo": {
			PluginID: "foo",
			Healthy:  false,
			NodeInfo: &structs.CSINodeInfo{
				MaxVolumes: 1,
				AccessibleTopology: &structs.CSITopology{
					Segments: map[string]string{"rack": "R1"},
				},
			},
		},
	}
	nodes[2].CSINodePlugins = map[string]*structs.CSIInfo{
		"bar": {
			PluginID: "bar",
			Healthy:  true,
			NodeInfo: &structs.CSINodeInfo{
				MaxVolumes: 1,
				AccessibleTopology: &structs.CSITopology{
					Segments: map[string]string{"rack": "R1"},
				},
			},
		},
	}
	nodes[4].CSINodePlugins = map[string]*structs.CSIInfo{
		"foo": {
			PluginID: "foo",
			Healthy:  true,
			NodeInfo: &structs.CSINodeInfo{
				MaxVolumes: 1,
				AccessibleTopology: &structs.CSITopology{
					Segments: map[string]string{"rack": "R1"},
				},
			},
		},
	}
	nodes[5].CSINodePlugins = map[string]*structs.CSIInfo{
		"foo": {
			PluginID: "foo",
			Healthy:  true,
			NodeInfo: &structs.CSINodeInfo{
				MaxVolumes: 1,
				AccessibleTopology: &structs.CSITopology{
					Segments: map[string]string{"rack": "R4"},
				},
			},
		},
	}
	nodes[6].CSINodePlugins = map[string]*structs.CSIInfo{
		"foo": {
			PluginID: "foo",
			Healthy:  true,
			NodeInfo: &structs.CSINodeInfo{
				MaxVolumes: 1,
			},
		},
	}

	// Create the plugins in the state store
	index := uint64(999)
	for _, node := range nodes {
		err := state.UpsertNode(structs.MsgTypeTestSetup, index, node)
		require.NoError(t, err)
		index++
	}

	// Create the volume in the state store
	vid := "volume-id"
	vol := structs.NewCSIVolume(vid, index)
	vol.PluginID = "foo"
	vol.Namespace = structs.DefaultNamespace
	vol.AccessMode = structs.CSIVolumeAccessModeMultiNodeMultiWriter
	vol.AttachmentMode = structs.CSIVolumeAttachmentModeFilesystem
	vol.Topologies = []*structs.CSITopology{
		{Segments: map[string]string{"rack": "R1"}},
		{Segments: map[string]string{"rack": "R2"}},
	}
	err := state.UpsertCSIVolume(index, []*structs.CSIVolume{vol})
	require.NoError(t, err)
	index++

	// Create some other volumes in use on nodes[3] to trip MaxVolumes
	vid2 := uuid.Generate()
	vol2 := structs.NewCSIVolume(vid2, index)
	vol2.PluginID = "foo"
	vol2.Namespace = structs.DefaultNamespace
	vol2.AccessMode = structs.CSIVolumeAccessModeMultiNodeSingleWriter
	vol2.AttachmentMode = structs.CSIVolumeAttachmentModeFilesystem
	err = state.UpsertCSIVolume(index, []*structs.CSIVolume{vol2})
	require.NoError(t, err)
	index++

	vid3 := "volume-id[0]"
	vol3 := vol.Copy()
	vol3.ID = vid3
	err = state.UpsertCSIVolume(index, []*structs.CSIVolume{vol3})
	require.NoError(t, err)
	index++

	alloc := mock.Alloc()
	alloc.NodeID = nodes[4].ID
	alloc.Job.TaskGroups[0].Volumes = map[string]*structs.VolumeRequest{
		vid2: {
			Name:   vid2,
			Type:   "csi",
			Source: vid2,
		},
	}
	err = state.UpsertJob(structs.MsgTypeTestSetup, index, nil, alloc.Job)
	require.NoError(t, err)
	index++
	summary := mock.JobSummary(alloc.JobID)
	require.NoError(t, state.UpsertJobSummary(index, summary))
	index++
	err = state.UpsertAllocs(structs.MsgTypeTestSetup, index, []*structs.Allocation{alloc})
	require.NoError(t, err)
	index++

	// Create volume requests
	noVolumes := map[string]*structs.VolumeRequest{}

	volumes := map[string]*structs.VolumeRequest{
		"shared": {
			Type:   "csi",
			Name:   "baz",
			Source: "volume-id",
		},
		"unique": {
			Type:     "csi",
			Name:     "baz",
			Source:   "volume-id[0]",
			PerAlloc: true,
		},
		"nonsense": {
			Type:   "host",
			Name:   "nonsense",
			Source: "my-host-volume",
		},
	}

	checker := NewCSIVolumeChecker(ctx)
	checker.SetNamespace(structs.DefaultNamespace)

	cases := []struct {
		Name             string
		Node             *structs.Node
		RequestedVolumes map[string]*structs.VolumeRequest
		Result           bool
	}{
		{
			Name:             "ok",
			Node:             nodes[0],
			RequestedVolumes: volumes,
			Result:           true,
		},
		{
			Name:             "unhealthy node",
			Node:             nodes[1],
			RequestedVolumes: volumes,
			Result:           false,
		},
		{
			Name:             "wrong id",
			Node:             nodes[2],
			RequestedVolumes: volumes,
			Result:           false,
		},
		{
			Name:             "no volumes requested or available",
			Node:             nodes[3],
			RequestedVolumes: noVolumes,
			Result:           true,
		},
		{
			Name:             "no volumes requested, some available",
			Node:             nodes[0],
			RequestedVolumes: noVolumes,
			Result:           true,
		},
		{
			Name:             "volumes requested, none available",
			Node:             nodes[3],
			RequestedVolumes: volumes,
			Result:           false,
		},
		{
			Name:             "volumes requested, max volumes exceeded",
			Node:             nodes[4],
			RequestedVolumes: volumes,
			Result:           false,
		},
		{
			Name:             "no matching topology",
			Node:             nodes[5],
			RequestedVolumes: volumes,
			Result:           false,
		},
		{
			Name:             "nil topology",
			Node:             nodes[6],
			RequestedVolumes: volumes,
			Result:           false,
		},
	}

	for _, c := range cases {
		checker.SetVolumes(alloc.Name, c.RequestedVolumes)
		assert.Equal(t, c.Result, checker.Feasible(c.Node), c.Name)
	}

	// add a missing volume
	volumes["missing"] = &structs.VolumeRequest{
		Type:   "csi",
		Name:   "bar",
		Source: "does-not-exist",
	}

	checker = NewCSIVolumeChecker(ctx)
	checker.SetNamespace(structs.DefaultNamespace)

	for _, node := range nodes {
		checker.SetVolumes(alloc.Name, volumes)
		act := checker.Feasible(node)
		require.False(t, act, "request with missing volume should never be feasible")
	}

}

func TestNetworkChecker(t *testing.T) {
	ci.Parallel(t)

	_, ctx := testContext(t)

	node := func(mode string) *structs.Node {
		n := mock.Node()
		n.NodeResources.Networks = append(n.NodeResources.Networks, &structs.NetworkResource{Mode: mode})
		if mode == "bridge" {
			n.NodeResources.NodeNetworks = []*structs.NodeNetworkResource{
				{
					Addresses: []structs.NodeNetworkAddress{
						{
							Alias: "public",
						}, {
							Alias: "private",
						},
					},
				},
			}
		}
		n.Attributes["nomad.version"] = "0.12.0" // mock version is 0.5.0
		n.Meta["public_network"] = "public"
		n.Meta["private_network"] = "private"
		n.Meta["wrong_network"] = "empty"
		return n
	}

	nodes := []*structs.Node{
		node("bridge"),
		node("bridge"),
		node("cni/mynet"),
	}

	checker := NewNetworkChecker(ctx)
	cases := []struct {
		network *structs.NetworkResource
		results []bool
	}{
		{
			network: &structs.NetworkResource{Mode: "host"},
			results: []bool{true, true, true},
		},
		{
			network: &structs.NetworkResource{Mode: "bridge"},
			results: []bool{true, true, false},
		},
		{
			network: &structs.NetworkResource{
				Mode:          "bridge",
				ReservedPorts: []structs.Port{},
				DynamicPorts: []structs.Port{
					{
						Label:       "http",
						Value:       8080,
						To:          8080,
						HostNetwork: "${meta.public_network}",
					},
					{
						Label:       "metrics",
						Value:       9090,
						To:          9090,
						HostNetwork: "${meta.private_network}",
					},
				},
			},
			results: []bool{true, true, false},
		},
		{
			network: &structs.NetworkResource{
				Mode:          "bridge",
				ReservedPorts: []structs.Port{},
				DynamicPorts: []structs.Port{
					{
						Label:       "metrics",
						Value:       9090,
						To:          9090,
						HostNetwork: "${meta.wrong_network}",
					},
				},
			},
			results: []bool{false, false, false},
		},
		{
			network: &structs.NetworkResource{
				Mode:          "bridge",
				ReservedPorts: []structs.Port{},
				DynamicPorts: []structs.Port{
					{
						Label:       "metrics",
						Value:       9090,
						To:          9090,
						HostNetwork: "${meta.nonetwork}",
					},
				},
			},
			results: []bool{false, false, false},
		},
		{
			network: &structs.NetworkResource{
				Mode:          "bridge",
				ReservedPorts: []structs.Port{},
				DynamicPorts: []structs.Port{
					{
						Label:       "metrics",
						Value:       9090,
						To:          9090,
						HostNetwork: "public",
					},
				},
			},
			results: []bool{true, true, false},
		},
		{
			network: &structs.NetworkResource{
				Mode:          "bridge",
				ReservedPorts: []structs.Port{},
				DynamicPorts: []structs.Port{
					{
						Label:       "metrics",
						Value:       9090,
						To:          9090,
						HostNetwork: "${meta.private_network}-nonexisting",
					},
				},
			},
			results: []bool{false, false, false},
		},
		{
			network: &structs.NetworkResource{Mode: "cni/mynet"},
			results: []bool{false, false, true},
		},
		{
			network: &structs.NetworkResource{Mode: "cni/nonexistent"},
			results: []bool{false, false, false},
		},
	}

	for _, c := range cases {
		checker.SetNetwork(c.network)
		for i, node := range nodes {
			require.Equal(t, c.results[i], checker.Feasible(node), "mode=%q, idx=%d", c.network.Mode, i)
		}
	}
}

func TestNetworkChecker_bridge_upgrade_path(t *testing.T) {
	ci.Parallel(t)

	_, ctx := testContext(t)

	t.Run("older client", func(t *testing.T) {
		// Create a client that is still on v0.11, which does not have the bridge
		// network finger-printer (and thus no bridge network resource)
		oldClient := mock.Node()
		oldClient.Attributes["nomad.version"] = "0.11.0"

		checker := NewNetworkChecker(ctx)
		checker.SetNetwork(&structs.NetworkResource{Mode: "bridge"})

		ok := checker.Feasible(oldClient)
		require.True(t, ok)
	})

	t.Run("updated client", func(t *testing.T) {
		// Create a client that is updated to 0.12, but did not detect a bridge
		// network resource.
		oldClient := mock.Node()
		oldClient.Attributes["nomad.version"] = "0.12.0"

		checker := NewNetworkChecker(ctx)
		checker.SetNetwork(&structs.NetworkResource{Mode: "bridge"})

		ok := checker.Feasible(oldClient)
		require.False(t, ok)
	})
}

func TestDriverChecker_DriverInfo(t *testing.T) {
	ci.Parallel(t)

	_, ctx := testContext(t)
	nodes := []*structs.Node{
		mock.Node(),
		mock.Node(),
		mock.Node(),
	}
	nodes[0].Drivers["foo"] = &structs.DriverInfo{
		Detected: true,
		Healthy:  true,
	}
	nodes[1].Drivers["foo"] = &structs.DriverInfo{
		Detected: true,
		Healthy:  false,
	}
	nodes[2].Drivers["foo"] = &structs.DriverInfo{
		Detected: false,
		Healthy:  false,
	}

	drivers := map[string]struct{}{
		"exec": {},
		"foo":  {},
	}
	checker := NewDriverChecker(ctx, drivers)
	cases := []struct {
		Node   *structs.Node
		Result bool
	}{
		{
			Node:   nodes[0],
			Result: true,
		},
		{
			Node:   nodes[1],
			Result: false,
		},
		{
			Node:   nodes[2],
			Result: false,
		},
	}

	for i, c := range cases {
		if act := checker.Feasible(c.Node); act != c.Result {
			t.Fatalf("case(%d) failed: got %v; want %v", i, act, c.Result)
		}
	}
}
func TestDriverChecker_Compatibility(t *testing.T) {
	ci.Parallel(t)

	_, ctx := testContext(t)
	nodes := []*structs.Node{
		mock.Node(),
		mock.Node(),
		mock.Node(),
		mock.Node(),
	}
	for _, n := range nodes {
		// force compatibility mode
		n.Drivers = nil
	}
	nodes[0].Attributes["driver.foo"] = "1"
	nodes[1].Attributes["driver.foo"] = "0"
	nodes[2].Attributes["driver.foo"] = "true"
	nodes[3].Attributes["driver.foo"] = "False"

	drivers := map[string]struct{}{
		"exec": {},
		"foo":  {},
	}
	checker := NewDriverChecker(ctx, drivers)
	cases := []struct {
		Node   *structs.Node
		Result bool
	}{
		{
			Node:   nodes[0],
			Result: true,
		},
		{
			Node:   nodes[1],
			Result: false,
		},
		{
			Node:   nodes[2],
			Result: true,
		},
		{
			Node:   nodes[3],
			Result: false,
		},
	}

	for i, c := range cases {
		if act := checker.Feasible(c.Node); act != c.Result {
			t.Fatalf("case(%d) failed: got %v; want %v", i, act, c.Result)
		}
	}
}

func Test_HealthChecks(t *testing.T) {
	ci.Parallel(t)

	require := require.New(t)
	_, ctx := testContext(t)

	nodes := []*structs.Node{
		mock.Node(),
		mock.Node(),
		mock.Node(),
	}
	for _, e := range nodes {
		e.Drivers = make(map[string]*structs.DriverInfo)
	}
	nodes[0].Attributes["driver.foo"] = "1"
	nodes[0].Drivers["foo"] = &structs.DriverInfo{
		Detected:          true,
		Healthy:           true,
		HealthDescription: "running",
		UpdateTime:        time.Now(),
	}
	nodes[1].Attributes["driver.bar"] = "1"
	nodes[1].Drivers["bar"] = &structs.DriverInfo{
		Detected:          true,
		Healthy:           false,
		HealthDescription: "not running",
		UpdateTime:        time.Now(),
	}
	nodes[2].Attributes["driver.baz"] = "0"
	nodes[2].Drivers["baz"] = &structs.DriverInfo{
		Detected:          false,
		Healthy:           false,
		HealthDescription: "not running",
		UpdateTime:        time.Now(),
	}

	testDrivers := []string{"foo", "bar", "baz"}
	cases := []struct {
		Node   *structs.Node
		Result bool
	}{
		{
			Node:   nodes[0],
			Result: true,
		},
		{
			Node:   nodes[1],
			Result: false,
		},
		{
			Node:   nodes[2],
			Result: false,
		},
	}

	for i, c := range cases {
		drivers := map[string]struct{}{
			testDrivers[i]: {},
		}
		checker := NewDriverChecker(ctx, drivers)
		act := checker.Feasible(c.Node)
		require.Equal(act, c.Result)
	}
}

func TestConstraintChecker(t *testing.T) {
	ci.Parallel(t)

	_, ctx := testContext(t)
	nodes := []*structs.Node{
		mock.Node(),
		mock.Node(),
		mock.Node(),
		mock.Node(),
	}

	nodes[0].Attributes["kernel.name"] = "freebsd"
	nodes[1].Datacenter = "dc2"
	nodes[2].NodeClass = "large"
	nodes[2].Attributes["foo"] = "bar"
	nodes[3].NodePool = "prod"

	constraints := []*structs.Constraint{
		{
			Operand: "=",
			LTarget: "${node.datacenter}",
			RTarget: "dc1",
		},
		{
			Operand: "is",
			LTarget: "${attr.kernel.name}",
			RTarget: "linux",
		},
		{
			Operand: "!=",
			LTarget: "${node.class}",
			RTarget: "linux-medium-pci",
		},
		{
			Operand: "!=",
			LTarget: "${node.pool}",
			RTarget: "prod",
		},
		{
			Operand: "is_set",
			LTarget: "${attr.foo}",
		},
	}
	checker := NewConstraintChecker(ctx, constraints)
	cases := []struct {
		Node   *structs.Node
		Result bool
	}{
		{
			Node:   nodes[0],
			Result: false,
		},
		{
			Node:   nodes[1],
			Result: false,
		},
		{
			Node:   nodes[2],
			Result: true,
		},
		{
			Node:   nodes[3],
			Result: false,
		},
	}

	for i, c := range cases {
		if act := checker.Feasible(c.Node); act != c.Result {
			t.Fatalf("case(%d) failed: got %v; want %v", i, act, c.Result)
		}
	}
}

func TestResolveConstraintTarget(t *testing.T) {
	ci.Parallel(t)

	type tcase struct {
		target string
		node   *structs.Node
		val    interface{}
		result bool
	}
	node := mock.Node()
	cases := []tcase{
		{
			target: "${node.unique.id}",
			node:   node,
			val:    node.ID,
			result: true,
		},
		{
			target: "${node.datacenter}",
			node:   node,
			val:    node.Datacenter,
			result: true,
		},
		{
			target: "${node.unique.name}",
			node:   node,
			val:    node.Name,
			result: true,
		},
		{
			target: "${node.class}",
			node:   node,
			val:    node.NodeClass,
			result: true,
		},
		{
			target: "${node.foo}",
			node:   node,
			result: false,
		},
		{
			target: "${attr.kernel.name}",
			node:   node,
			val:    node.Attributes["kernel.name"],
			result: true,
		},
		{
			target: "${attr.rand}",
			node:   node,
			val:    "",
			result: false,
		},
		{
			target: "${meta.pci-dss}",
			node:   node,
			val:    node.Meta["pci-dss"],
			result: true,
		},
		{
			target: "${meta.rand}",
			node:   node,
			val:    "",
			result: false,
		},
	}

	for _, tc := range cases {
		res, ok := resolveTarget(tc.target, tc.node)
		if ok != tc.result {
			t.Fatalf("TC: %#v, Result: %v %v", tc, res, ok)
		}
		if ok && !reflect.DeepEqual(res, tc.val) {
			t.Fatalf("TC: %#v, Result: %v %v", tc, res, ok)
		}
	}
}

func TestCheckConstraint(t *testing.T) {
	ci.Parallel(t)

	type tcase struct {
		op         string
		lVal, rVal interface{}
		result     bool
	}
	cases := []tcase{
		{
			op:   "=",
			lVal: "foo", rVal: "foo",
			result: true,
		},
		{
			op:   "is",
			lVal: "foo", rVal: "foo",
			result: true,
		},
		{
			op:   "==",
			lVal: "foo", rVal: "foo",
			result: true,
		},
		{
			op:   "==",
			lVal: "foo", rVal: nil,
			result: false,
		},
		{
			op:   "==",
			lVal: nil, rVal: "foo",
			result: false,
		},
		{
			op:   "==",
			lVal: nil, rVal: nil,
			result: false,
		},
		{
			op:   "!=",
			lVal: "foo", rVal: "foo",
			result: false,
		},
		{
			op:   "!=",
			lVal: "foo", rVal: "bar",
			result: true,
		},
		{
			op:   "!=",
			lVal: nil, rVal: "foo",
			result: true,
		},
		{
			op:   "!=",
			lVal: "foo", rVal: nil,
			result: true,
		},
		{
			op:   "!=",
			lVal: nil, rVal: nil,
			result: false,
		},
		{
			op:   "not",
			lVal: "foo", rVal: "bar",
			result: true,
		},
		{
			op:   structs.ConstraintVersion,
			lVal: "1.2.3", rVal: "~> 1.0",
			result: true,
		},
		{
			op:   structs.ConstraintVersion,
			lVal: nil, rVal: "~> 1.0",
			result: false,
		},
		{
			op:   structs.ConstraintRegex,
			lVal: "foobarbaz", rVal: "[\\w]+",
			result: true,
		},
		{
			op:   structs.ConstraintRegex,
			lVal: nil, rVal: "[\\w]+",
			result: false,
		},
		{
			op:   "<",
			lVal: "foo", rVal: "bar",
			result: false,
		},
		{
			op:   "<",
			lVal: nil, rVal: "bar",
			result: false,
		},
		{
			op:   structs.ConstraintSetContains,
			lVal: "foo,bar,baz", rVal: "foo,  bar  ",
			result: true,
		},
		{
			op:   structs.ConstraintSetContains,
			lVal: "foo,bar,baz", rVal: "foo,bam",
			result: false,
		},
		{
			op:     structs.ConstraintAttributeIsSet,
			lVal:   "foo",
			result: true,
		},
		{
			op:     structs.ConstraintAttributeIsSet,
			lVal:   nil,
			result: false,
		},
		{
			op:     structs.ConstraintAttributeIsNotSet,
			lVal:   nil,
			result: true,
		},
		{
			op:     structs.ConstraintAttributeIsNotSet,
			lVal:   "foo",
			result: false,
		},
	}

	for _, tc := range cases {
		_, ctx := testContext(t)
		if res := checkConstraint(ctx, tc.op, tc.lVal, tc.rVal, tc.lVal != nil, tc.rVal != nil); res != tc.result {
			t.Fatalf("TC: %#v, Result: %v", tc, res)
		}
	}
}

func TestCheckOrder(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		op         string
		lVal, rVal any
		exp        bool
	}{
		{
			op:   "<",
			lVal: "bar", rVal: "foo",
			exp: true,
		},
		{
			op:   "<=",
			lVal: "foo", rVal: "foo",
			exp: true,
		},
		{
			op:   ">",
			lVal: "bar", rVal: "foo",
			exp: false,
		},
		{
			op:   ">=",
			lVal: "bar", rVal: "bar",
			exp: true,
		},
		{
			op:   ">",
			lVal: "1", rVal: "foo",
			exp: false,
		},
		{
			op:   "<",
			lVal: "10", rVal: "1",
			exp: false,
		},
		{
			op:   "<",
			lVal: "1", rVal: "10",
			exp: true,
		},
		{
			op:   "<",
			lVal: "10.5", rVal: "1.5",
			exp: false,
		},
		{
			op:   "<",
			lVal: "1.5", rVal: "10.5",
			exp: true,
		},
	}
	for _, tc := range cases {
		name := fmt.Sprintf("%v %s %v", tc.lVal, tc.op, tc.rVal)
		t.Run(name, func(t *testing.T) {
			must.Eq(t, tc.exp, checkOrder(tc.op, tc.lVal, tc.rVal))
		})
	}
}

func TestCheckVersionConstraint(t *testing.T) {
	ci.Parallel(t)

	type tcase struct {
		lVal, rVal interface{}
		result     bool
	}
	cases := []tcase{
		{
			lVal: "1.2.3", rVal: "~> 1.0",
			result: true,
		},
		{
			lVal: "1.2.3", rVal: ">= 1.0, < 1.4",
			result: true,
		},
		{
			lVal: "2.0.1", rVal: "~> 1.0",
			result: false,
		},
		{
			lVal: "1.4", rVal: ">= 1.0, < 1.4",
			result: false,
		},
		{
			lVal: 1, rVal: "~> 1.0",
			result: true,
		},
		{
			// Prereleases are never > final releases
			lVal: "1.3.0-beta1", rVal: ">= 0.6.1",
			result: false,
		},
		{
			// Prerelease X.Y.Z must match
			lVal: "1.7.0-alpha1", rVal: ">= 1.6.0-beta1",
			result: false,
		},
		{
			// Meta is ignored
			lVal: "1.3.0-beta1+ent", rVal: "= 1.3.0-beta1",
			result: true,
		},
	}
	for _, tc := range cases {
		_, ctx := testContext(t)
		p := newVersionConstraintParser(ctx)
		if res := checkVersionMatch(ctx, p, tc.lVal, tc.rVal); res != tc.result {
			t.Fatalf("TC: %#v, Result: %v", tc, res)
		}
	}
}

func TestCheckSemverConstraint(t *testing.T) {
	ci.Parallel(t)

	type tcase struct {
		name       string
		lVal, rVal interface{}
		result     bool
	}
	cases := []tcase{
		{
			name: "Pessimistic operator always fails 1",
			lVal: "1.2.3", rVal: "~> 1.0",
			result: false,
		},
		{
			name: "1.2.3 does satisfy >= 1.0, < 1.4",
			lVal: "1.2.3", rVal: ">= 1.0, < 1.4",
			result: true,
		},
		{
			name: "Pessimistic operator always fails 2",
			lVal: "2.0.1", rVal: "~> 1.0",
			result: false,
		},
		{
			name: "1.4 does not satisfy >= 1.0, < 1.4",
			lVal: "1.4", rVal: ">= 1.0, < 1.4",
			result: false,
		},
		{
			name: "Pessimistic operator always fails 3",
			lVal: 1, rVal: "~> 1.0",
			result: false,
		},
		{
			name: "Prereleases are handled according to semver 1",
			lVal: "1.3.0-beta1", rVal: ">= 0.6.1",
			result: true,
		},
		{
			name: "Prereleases are handled according to semver 2",
			lVal: "1.7.0-alpha1", rVal: ">= 1.6.0-beta1",
			result: true,
		},
		{
			name: "Meta is ignored according to semver",
			lVal: "1.3.0-beta1+ent", rVal: "= 1.3.0-beta1",
			result: true,
		},
	}

	for _, tc := range cases {
		tc := tc
		t.Run(tc.name, func(t *testing.T) {
			_, ctx := testContext(t)
			p := newSemverConstraintParser(ctx)
			actual := checkVersionMatch(ctx, p, tc.lVal, tc.rVal)
			require.Equal(t, tc.result, actual)
		})
	}
}

func TestCheckRegexpConstraint(t *testing.T) {
	ci.Parallel(t)

	type tcase struct {
		lVal, rVal interface{}
		result     bool
	}
	cases := []tcase{
		{
			lVal: "foobar", rVal: "bar",
			result: true,
		},
		{
			lVal: "foobar", rVal: "^foo",
			result: true,
		},
		{
			lVal: "foobar", rVal: "^bar",
			result: false,
		},
		{
			lVal: "zipzap", rVal: "foo",
			result: false,
		},
		{
			lVal: 1, rVal: "foo",
			result: false,
		},
	}
	for _, tc := range cases {
		_, ctx := testContext(t)
		if res := checkRegexpMatch(ctx, tc.lVal, tc.rVal); res != tc.result {
			t.Fatalf("TC: %#v, Result: %v", tc, res)
		}
	}
}

// This test puts allocations on the node to test if it detects infeasibility of
// nodes correctly and picks the only feasible one
func TestDistinctHostsIterator_JobDistinctHosts(t *testing.T) {
	ci.Parallel(t)

	_, ctx := testContext(t)
	nodes := []*structs.Node{
		mock.Node(),
		mock.Node(),
		mock.Node(),
	}
	static := NewStaticIterator(ctx, nodes)

	// Create a job with a distinct_hosts constraint and two task groups.
	tg1 := &structs.TaskGroup{Name: "bar"}
	tg2 := &structs.TaskGroup{Name: "baz"}

	job := &structs.Job{
		ID:          "foo",
		Namespace:   structs.DefaultNamespace,
		Constraints: []*structs.Constraint{{Operand: structs.ConstraintDistinctHosts}},
		TaskGroups:  []*structs.TaskGroup{tg1, tg2},
	}

	// Add allocs placing tg1 on node1 and tg2 on node2. This should make the
	// job unsatisfiable on all nodes but node3
	plan := ctx.Plan()
	plan.NodeAllocation[nodes[0].ID] = []*structs.Allocation{
		{
			Namespace: structs.DefaultNamespace,
			TaskGroup: tg1.Name,
			JobID:     job.ID,
			Job:       job,
			ID:        uuid.Generate(),
		},

		// Should be ignored as it is a different job.
		{
			Namespace: structs.DefaultNamespace,
			TaskGroup: tg2.Name,
			JobID:     "ignore 2",
			Job:       job,
			ID:        uuid.Generate(),
		},
	}
	plan.NodeAllocation[nodes[1].ID] = []*structs.Allocation{
		{
			Namespace: structs.DefaultNamespace,
			TaskGroup: tg2.Name,
			JobID:     job.ID,
			Job:       job,
			ID:        uuid.Generate(),
		},

		// Should be ignored as it is a different job.
		{
			Namespace: structs.DefaultNamespace,
			TaskGroup: tg1.Name,
			JobID:     "ignore 2",
			Job:       job,
			ID:        uuid.Generate(),
		},
	}

	proposed := NewDistinctHostsIterator(ctx, static)
	proposed.SetTaskGroup(tg1)
	proposed.SetJob(job)

	out := collectFeasible(proposed)
	if len(out) != 1 {
		t.Fatalf("Bad: %#v", out)
	}

	if out[0].ID != nodes[2].ID {
		t.Fatalf("wrong node picked")
	}
}

func TestDistinctHostsIterator_JobDistinctHosts_Table(t *testing.T) {
	ci.Parallel(t)

	// Create a job with a distinct_hosts constraint and a task group.
	tg1 := &structs.TaskGroup{Name: "bar"}
	job := &structs.Job{
		ID:        "foo",
		Namespace: structs.DefaultNamespace,
		Constraints: []*structs.Constraint{{
			Operand: structs.ConstraintDistinctHosts,
		}},
		TaskGroups: []*structs.TaskGroup{tg1},
	}
	makeJobAllocs := func(js []*structs.Job) []*structs.Allocation {
		na := make([]*structs.Allocation, len(js))
		for i, j := range js {
			allocID := uuid.Generate()
			ns := structs.DefaultNamespace
			if j.Namespace != "" {
				ns = j.Namespace
			}
			na[i] = &structs.Allocation{
				Namespace: ns,
				TaskGroup: j.TaskGroups[0].Name,
				JobID:     j.ID,
				Job:       j,
				ID:        allocID,
			}
		}
		return na
	}

	n1 := mock.Node()
	n2 := mock.Node()
	n3 := mock.Node()

	testCases := []struct {
		name        string
		RTarget     string
		expectLen   int
		expectNodes []*structs.Node
	}{
		{
			name:        "unset",
			RTarget:     "",
			expectLen:   1,
			expectNodes: []*structs.Node{n3},
		},
		{
			name:        "true",
			RTarget:     "true",
			expectLen:   1,
			expectNodes: []*structs.Node{n3},
		},
		{
			name:        "false",
			RTarget:     "false",
			expectLen:   3,
			expectNodes: []*structs.Node{n1, n2, n3},
		},
		{
			name:        "unparsable",
			RTarget:     "not_a_bool",
			expectLen:   1,
			expectNodes: []*structs.Node{n3},
		},
	}
	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			tc := tc
			ci.Parallel(t)

			_, ctx := testContext(t)
			static := NewStaticIterator(ctx, []*structs.Node{n1, n2, n3})

			j := job.Copy()
			j.Constraints[0].RTarget = tc.RTarget

			// This job has all the same identifiers as the first; however, it is
			// placed in a different namespace to ensure that it doesn't interact
			// with the feasibility of this placement.
			oj := j.Copy()
			oj.Namespace = "different"

			plan := ctx.Plan()
			// Add allocations so that some of the nodes will be ineligible
			// to receive the job when the distinct_hosts constraint
			// is active. This will require the job be placed on n3.
			//
			// Another job (oj) is placed on all of the nodes to ensure that
			// there are no unexpected interactions between namespaces.

			plan.NodeAllocation[n1.ID] = makeJobAllocs([]*structs.Job{j, oj})
			plan.NodeAllocation[n2.ID] = makeJobAllocs([]*structs.Job{j, oj})
			plan.NodeAllocation[n3.ID] = makeJobAllocs([]*structs.Job{oj})

			proposed := NewDistinctHostsIterator(ctx, static)
			proposed.SetTaskGroup(tg1)
			proposed.SetJob(j)

			out := collectFeasible(proposed)
			must.Len(t, tc.expectLen, out, must.Sprintf("Bad: %v", out))
			must.SliceContainsAll(t, tc.expectNodes, out)
		})
	}
}

func TestDistinctHostsIterator_JobDistinctHosts_InfeasibleCount(t *testing.T) {
	ci.Parallel(t)

	_, ctx := testContext(t)
	nodes := []*structs.Node{
		mock.Node(),
		mock.Node(),
	}
	static := NewStaticIterator(ctx, nodes)

	// Create a job with a distinct_hosts constraint and three task groups.
	tg1 := &structs.TaskGroup{Name: "bar"}
	tg2 := &structs.TaskGroup{Name: "baz"}
	tg3 := &structs.TaskGroup{Name: "bam"}

	job := &structs.Job{
		ID:          "foo",
		Namespace:   structs.DefaultNamespace,
		Constraints: []*structs.Constraint{{Operand: structs.ConstraintDistinctHosts}},
		TaskGroups:  []*structs.TaskGroup{tg1, tg2, tg3},
	}

	// Add allocs placing tg1 on node1 and tg2 on node2. This should make the
	// job unsatisfiable for tg3
	plan := ctx.Plan()
	plan.NodeAllocation[nodes[0].ID] = []*structs.Allocation{
		{
			Namespace: structs.DefaultNamespace,
			TaskGroup: tg1.Name,
			JobID:     job.ID,
			ID:        uuid.Generate(),
		},
	}
	plan.NodeAllocation[nodes[1].ID] = []*structs.Allocation{
		{
			Namespace: structs.DefaultNamespace,
			TaskGroup: tg2.Name,
			JobID:     job.ID,
			ID:        uuid.Generate(),
		},
	}

	proposed := NewDistinctHostsIterator(ctx, static)
	proposed.SetTaskGroup(tg3)
	proposed.SetJob(job)

	// It should not be able to place 3 tasks with only two nodes.
	out := collectFeasible(proposed)
	if len(out) != 0 {
		t.Fatalf("Bad: %#v", out)
	}
}

func TestDistinctHostsIterator_TaskGroupDistinctHosts(t *testing.T) {
	ci.Parallel(t)

	_, ctx := testContext(t)
	nodes := []*structs.Node{
		mock.Node(),
		mock.Node(),
	}
	static := NewStaticIterator(ctx, nodes)

	// Create a task group with a distinct_hosts constraint.
	tg1 := &structs.TaskGroup{
		Name: "example",
		Constraints: []*structs.Constraint{
			{Operand: structs.ConstraintDistinctHosts},
		},
	}
	tg2 := &structs.TaskGroup{Name: "baz"}

	// Add a planned alloc to node1.
	plan := ctx.Plan()
	plan.NodeAllocation[nodes[0].ID] = []*structs.Allocation{
		{
			Namespace: structs.DefaultNamespace,
			TaskGroup: tg1.Name,
			JobID:     "foo",
		},
	}

	// Add a planned alloc to node2 with the same task group name but a
	// different job.
	plan.NodeAllocation[nodes[1].ID] = []*structs.Allocation{
		{
			Namespace: structs.DefaultNamespace,
			TaskGroup: tg1.Name,
			JobID:     "bar",
		},
	}

	proposed := NewDistinctHostsIterator(ctx, static)
	proposed.SetTaskGroup(tg1)
	proposed.SetJob(&structs.Job{
		ID:        "foo",
		Namespace: structs.DefaultNamespace,
	})

	out := collectFeasible(proposed)
	if len(out) != 1 {
		t.Fatalf("Bad: %#v", out)
	}

	// Expect it to skip the first node as there is a previous alloc on it for
	// the same task group.
	if out[0] != nodes[1] {
		t.Fatalf("Bad: %v", out)
	}

	// Since the other task group doesn't have the constraint, both nodes should
	// be feasible.
	proposed.Reset()
	proposed.SetTaskGroup(tg2)
	out = collectFeasible(proposed)
	if len(out) != 2 {
		t.Fatalf("Bad: %#v", out)
	}
}

// This test puts creates allocations across task groups that use a property
// value to detect if the constraint at the job level properly considers all
// task groups.
func TestDistinctPropertyIterator_JobDistinctProperty(t *testing.T) {
	ci.Parallel(t)

	state, ctx := testContext(t)
	nodes := []*structs.Node{
		mock.Node(),
		mock.Node(),
		mock.Node(),
		mock.Node(),
		mock.Node(),
	}

	for i, n := range nodes {
		n.Meta["rack"] = fmt.Sprintf("%d", i)

		// Add to state store
		if err := state.UpsertNode(structs.MsgTypeTestSetup, uint64(100+i), n); err != nil {
			t.Fatalf("failed to upsert node: %v", err)
		}
	}

	static := NewStaticIterator(ctx, nodes)

	// Create a job with a distinct_property constraint and a task groups.
	tg1 := &structs.TaskGroup{Name: "bar"}
	tg2 := &structs.TaskGroup{Name: "baz"}

	job := &structs.Job{
		ID:        "foo",
		Namespace: structs.DefaultNamespace,
		Constraints: []*structs.Constraint{
			{
				Operand: structs.ConstraintDistinctProperty,
				LTarget: "${meta.rack}",
			},
		},
		TaskGroups: []*structs.TaskGroup{tg1, tg2},
	}

	// Add allocs placing tg1 on node1 and 2 and tg2 on node3 and 4. This should make the
	// job unsatisfiable on all nodes but node5. Also mix the allocations
	// existing in the plan and the state store.
	plan := ctx.Plan()
	alloc1ID := uuid.Generate()
	plan.NodeAllocation[nodes[0].ID] = []*structs.Allocation{
		{
			Namespace: structs.DefaultNamespace,
			TaskGroup: tg1.Name,
			JobID:     job.ID,
			Job:       job,
			ID:        alloc1ID,
			NodeID:    nodes[0].ID,
		},

		// Should be ignored as it is a different job.
		{
			Namespace: structs.DefaultNamespace,
			TaskGroup: tg2.Name,
			JobID:     "ignore 2",
			Job:       job,
			ID:        uuid.Generate(),
			NodeID:    nodes[0].ID,
		},
	}
	plan.NodeAllocation[nodes[2].ID] = []*structs.Allocation{
		{
			Namespace: structs.DefaultNamespace,
			TaskGroup: tg2.Name,
			JobID:     job.ID,
			Job:       job,
			ID:        uuid.Generate(),
			NodeID:    nodes[2].ID,
		},

		// Should be ignored as it is a different job.
		{
			Namespace: structs.DefaultNamespace,
			TaskGroup: tg1.Name,
			JobID:     "ignore 2",
			Job:       job,
			ID:        uuid.Generate(),
			NodeID:    nodes[2].ID,
		},
	}

	// Put an allocation on Node 5 but make it stopped in the plan
	stoppingAllocID := uuid.Generate()
	plan.NodeUpdate[nodes[4].ID] = []*structs.Allocation{
		{
			Namespace: structs.DefaultNamespace,
			TaskGroup: tg2.Name,
			JobID:     job.ID,
			Job:       job,
			ID:        stoppingAllocID,
			NodeID:    nodes[4].ID,
		},
	}

	upserting := []*structs.Allocation{
		// Have one of the allocations exist in both the plan and the state
		// store. This resembles an allocation update
		{
			Namespace: structs.DefaultNamespace,
			TaskGroup: tg1.Name,
			JobID:     job.ID,
			Job:       job,
			ID:        alloc1ID,
			EvalID:    uuid.Generate(),
			NodeID:    nodes[0].ID,
		},

		{
			Namespace: structs.DefaultNamespace,
			TaskGroup: tg1.Name,
			JobID:     job.ID,
			Job:       job,
			ID:        uuid.Generate(),
			EvalID:    uuid.Generate(),
			NodeID:    nodes[1].ID,
		},

		// Should be ignored as it is a different job.
		{
			Namespace: structs.DefaultNamespace,
			TaskGroup: tg2.Name,
			JobID:     "ignore 2",
			Job:       job,
			ID:        uuid.Generate(),
			EvalID:    uuid.Generate(),
			NodeID:    nodes[1].ID,
		},
		{
			Namespace: structs.DefaultNamespace,
			TaskGroup: tg2.Name,
			JobID:     job.ID,
			Job:       job,
			ID:        uuid.Generate(),
			EvalID:    uuid.Generate(),
			NodeID:    nodes[3].ID,
		},

		// Should be ignored as it is a different job.
		{
			Namespace: structs.DefaultNamespace,
			TaskGroup: tg1.Name,
			JobID:     "ignore 2",
			Job:       job,
			ID:        uuid.Generate(),
			EvalID:    uuid.Generate(),
			NodeID:    nodes[3].ID,
		},
		{
			Namespace: structs.DefaultNamespace,
			TaskGroup: tg2.Name,
			JobID:     job.ID,
			Job:       job,
			ID:        stoppingAllocID,
			EvalID:    uuid.Generate(),
			NodeID:    nodes[4].ID,
		},
	}
	if err := state.UpsertAllocs(structs.MsgTypeTestSetup, 1000, upserting); err != nil {
		t.Fatalf("failed to UpsertAllocs: %v", err)
	}

	proposed := NewDistinctPropertyIterator(ctx, static)
	proposed.SetJob(job)
	proposed.SetTaskGroup(tg2)
	proposed.Reset()

	out := collectFeasible(proposed)
	if len(out) != 1 {
		t.Fatalf("Bad: %#v", out)
	}
	if out[0].ID != nodes[4].ID {
		t.Fatalf("wrong node picked")
	}
}

// This test creates allocations across task groups that use a property value to
// detect if the constraint at the job level properly considers all task groups
// when the constraint allows a count greater than one
func TestDistinctPropertyIterator_JobDistinctProperty_Count(t *testing.T) {
	ci.Parallel(t)

	state, ctx := testContext(t)
	nodes := []*structs.Node{
		mock.Node(),
		mock.Node(),
		mock.Node(),
	}

	for i, n := range nodes {
		n.Meta["rack"] = fmt.Sprintf("%d", i)

		// Add to state store
		if err := state.UpsertNode(structs.MsgTypeTestSetup, uint64(100+i), n); err != nil {
			t.Fatalf("failed to upsert node: %v", err)
		}
	}

	static := NewStaticIterator(ctx, nodes)

	// Create a job with a distinct_property constraint and a task groups.
	tg1 := &structs.TaskGroup{Name: "bar"}
	tg2 := &structs.TaskGroup{Name: "baz"}

	job := &structs.Job{
		ID:        "foo",
		Namespace: structs.DefaultNamespace,
		Constraints: []*structs.Constraint{
			{
				Operand: structs.ConstraintDistinctProperty,
				LTarget: "${meta.rack}",
				RTarget: "2",
			},
		},
		TaskGroups: []*structs.TaskGroup{tg1, tg2},
	}

	// Add allocs placing two allocations on both node 1 and 2 and only one on
	// node 3. This should make the job unsatisfiable on all nodes but node5.
	// Also mix the allocations existing in the plan and the state store.
	plan := ctx.Plan()
	alloc1ID := uuid.Generate()
	plan.NodeAllocation[nodes[0].ID] = []*structs.Allocation{
		{
			Namespace: structs.DefaultNamespace,
			TaskGroup: tg1.Name,
			JobID:     job.ID,
			Job:       job,
			ID:        alloc1ID,
			NodeID:    nodes[0].ID,
		},

		{
			Namespace: structs.DefaultNamespace,
			TaskGroup: tg2.Name,
			JobID:     job.ID,
			Job:       job,
			ID:        alloc1ID,
			NodeID:    nodes[0].ID,
		},

		// Should be ignored as it is a different job.
		{
			Namespace: structs.DefaultNamespace,
			TaskGroup: tg2.Name,
			JobID:     "ignore 2",
			Job:       job,
			ID:        uuid.Generate(),
			NodeID:    nodes[0].ID,
		},
	}
	plan.NodeAllocation[nodes[1].ID] = []*structs.Allocation{
		{
			Namespace: structs.DefaultNamespace,
			TaskGroup: tg1.Name,
			JobID:     job.ID,
			Job:       job,
			ID:        uuid.Generate(),
			NodeID:    nodes[1].ID,
		},

		{
			Namespace: structs.DefaultNamespace,
			TaskGroup: tg2.Name,
			JobID:     job.ID,
			Job:       job,
			ID:        uuid.Generate(),
			NodeID:    nodes[1].ID,
		},

		// Should be ignored as it is a different job.
		{
			Namespace: structs.DefaultNamespace,
			TaskGroup: tg1.Name,
			JobID:     "ignore 2",
			Job:       job,
			ID:        uuid.Generate(),
			NodeID:    nodes[1].ID,
		},
	}
	plan.NodeAllocation[nodes[2].ID] = []*structs.Allocation{
		{
			Namespace: structs.DefaultNamespace,
			TaskGroup: tg1.Name,
			JobID:     job.ID,
			Job:       job,
			ID:        uuid.Generate(),
			NodeID:    nodes[2].ID,
		},

		// Should be ignored as it is a different job.
		{
			Namespace: structs.DefaultNamespace,
			TaskGroup: tg1.Name,
			JobID:     "ignore 2",
			Job:       job,
			ID:        uuid.Generate(),
			NodeID:    nodes[2].ID,
		},
	}

	// Put an allocation on Node 3 but make it stopped in the plan
	stoppingAllocID := uuid.Generate()
	plan.NodeUpdate[nodes[2].ID] = []*structs.Allocation{
		{
			Namespace: structs.DefaultNamespace,
			TaskGroup: tg2.Name,
			JobID:     job.ID,
			Job:       job,
			ID:        stoppingAllocID,
			NodeID:    nodes[2].ID,
		},
	}

	upserting := []*structs.Allocation{
		// Have one of the allocations exist in both the plan and the state
		// store. This resembles an allocation update
		{
			Namespace: structs.DefaultNamespace,
			TaskGroup: tg1.Name,
			JobID:     job.ID,
			Job:       job,
			ID:        alloc1ID,
			EvalID:    uuid.Generate(),
			NodeID:    nodes[0].ID,
		},

		{
			Namespace: structs.DefaultNamespace,
			TaskGroup: tg1.Name,
			JobID:     job.ID,
			Job:       job,
			ID:        uuid.Generate(),
			EvalID:    uuid.Generate(),
			NodeID:    nodes[1].ID,
		},

		{
			Namespace: structs.DefaultNamespace,
			TaskGroup: tg2.Name,
			JobID:     job.ID,
			Job:       job,
			ID:        uuid.Generate(),
			EvalID:    uuid.Generate(),
			NodeID:    nodes[0].ID,
		},

		// Should be ignored as it is a different job.
		{
			Namespace: structs.DefaultNamespace,
			TaskGroup: tg1.Name,
			JobID:     "ignore 2",
			Job:       job,
			ID:        uuid.Generate(),
			EvalID:    uuid.Generate(),
			NodeID:    nodes[1].ID,
		},
		{
			Namespace: structs.DefaultNamespace,
			TaskGroup: tg2.Name,
			JobID:     "ignore 2",
			Job:       job,
			ID:        uuid.Generate(),
			EvalID:    uuid.Generate(),
			NodeID:    nodes[1].ID,
		},
	}
	if err := state.UpsertAllocs(structs.MsgTypeTestSetup, 1000, upserting); err != nil {
		t.Fatalf("failed to UpsertAllocs: %v", err)
	}

	proposed := NewDistinctPropertyIterator(ctx, static)
	proposed.SetJob(job)
	proposed.SetTaskGroup(tg2)
	proposed.Reset()

	out := collectFeasible(proposed)
	if len(out) != 1 {
		t.Fatalf("Bad: %#v", out)
	}
	if out[0].ID != nodes[2].ID {
		t.Fatalf("wrong node picked")
	}
}

// This test checks that if a node has an allocation on it that gets stopped,
// there is a plan to re-use that for a new allocation, that the next select
// won't select that node.
func TestDistinctPropertyIterator_JobDistinctProperty_RemoveAndReplace(t *testing.T) {
	ci.Parallel(t)

	state, ctx := testContext(t)
	nodes := []*structs.Node{
		mock.Node(),
	}

	nodes[0].Meta["rack"] = "1"

	// Add to state store
	if err := state.UpsertNode(structs.MsgTypeTestSetup, uint64(100), nodes[0]); err != nil {
		t.Fatalf("failed to upsert node: %v", err)
	}

	static := NewStaticIterator(ctx, nodes)

	// Create a job with a distinct_property constraint and a task groups.
	tg1 := &structs.TaskGroup{Name: "bar"}
	job := &structs.Job{
		Namespace: structs.DefaultNamespace,
		ID:        "foo",
		Constraints: []*structs.Constraint{
			{
				Operand: structs.ConstraintDistinctProperty,
				LTarget: "${meta.rack}",
			},
		},
		TaskGroups: []*structs.TaskGroup{tg1},
	}

	plan := ctx.Plan()
	plan.NodeAllocation[nodes[0].ID] = []*structs.Allocation{
		{
			Namespace: structs.DefaultNamespace,
			TaskGroup: tg1.Name,
			JobID:     job.ID,
			Job:       job,
			ID:        uuid.Generate(),
			NodeID:    nodes[0].ID,
		},
	}

	stoppingAllocID := uuid.Generate()
	plan.NodeUpdate[nodes[0].ID] = []*structs.Allocation{
		{
			Namespace: structs.DefaultNamespace,
			TaskGroup: tg1.Name,
			JobID:     job.ID,
			Job:       job,
			ID:        stoppingAllocID,
			NodeID:    nodes[0].ID,
		},
	}

	upserting := []*structs.Allocation{
		{
			Namespace: structs.DefaultNamespace,
			TaskGroup: tg1.Name,
			JobID:     job.ID,
			Job:       job,
			ID:        stoppingAllocID,
			EvalID:    uuid.Generate(),
			NodeID:    nodes[0].ID,
		},
	}
	if err := state.UpsertAllocs(structs.MsgTypeTestSetup, 1000, upserting); err != nil {
		t.Fatalf("failed to UpsertAllocs: %v", err)
	}

	proposed := NewDistinctPropertyIterator(ctx, static)
	proposed.SetJob(job)
	proposed.SetTaskGroup(tg1)
	proposed.Reset()

	out := collectFeasible(proposed)
	if len(out) != 0 {
		t.Fatalf("Bad: %#v", out)
	}
}

// This test creates previous allocations selecting certain property values to
// test if it detects infeasibility of property values correctly and picks the
// only feasible one
func TestDistinctPropertyIterator_JobDistinctProperty_Infeasible(t *testing.T) {
	ci.Parallel(t)

	state, ctx := testContext(t)
	nodes := []*structs.Node{
		mock.Node(),
		mock.Node(),
	}

	for i, n := range nodes {
		n.Meta["rack"] = fmt.Sprintf("%d", i)

		// Add to state store
		if err := state.UpsertNode(structs.MsgTypeTestSetup, uint64(100+i), n); err != nil {
			t.Fatalf("failed to upsert node: %v", err)
		}
	}

	static := NewStaticIterator(ctx, nodes)

	// Create a job with a distinct_property constraint and a task groups.
	tg1 := &structs.TaskGroup{Name: "bar"}
	tg2 := &structs.TaskGroup{Name: "baz"}
	tg3 := &structs.TaskGroup{Name: "bam"}

	job := &structs.Job{
		Namespace: structs.DefaultNamespace,
		ID:        "foo",
		Constraints: []*structs.Constraint{
			{
				Operand: structs.ConstraintDistinctProperty,
				LTarget: "${meta.rack}",
			},
		},
		TaskGroups: []*structs.TaskGroup{tg1, tg2, tg3},
	}

	// Add allocs placing tg1 on node1 and tg2 on node2. This should make the
	// job unsatisfiable for tg3.
	plan := ctx.Plan()
	plan.NodeAllocation[nodes[0].ID] = []*structs.Allocation{
		{
			Namespace: structs.DefaultNamespace,
			TaskGroup: tg1.Name,
			JobID:     job.ID,
			Job:       job,
			ID:        uuid.Generate(),
			NodeID:    nodes[0].ID,
		},
	}
	upserting := []*structs.Allocation{
		{
			Namespace: structs.DefaultNamespace,
			TaskGroup: tg2.Name,
			JobID:     job.ID,
			Job:       job,
			ID:        uuid.Generate(),
			EvalID:    uuid.Generate(),
			NodeID:    nodes[1].ID,
		},
	}
	if err := state.UpsertAllocs(structs.MsgTypeTestSetup, 1000, upserting); err != nil {
		t.Fatalf("failed to UpsertAllocs: %v", err)
	}

	proposed := NewDistinctPropertyIterator(ctx, static)
	proposed.SetJob(job)
	proposed.SetTaskGroup(tg3)
	proposed.Reset()

	out := collectFeasible(proposed)
	if len(out) != 0 {
		t.Fatalf("Bad: %#v", out)
	}
}

// This test creates previous allocations selecting certain property values to
// test if it detects infeasibility of property values correctly and picks the
// only feasible one
func TestDistinctPropertyIterator_JobDistinctProperty_Infeasible_Count(t *testing.T) {
	ci.Parallel(t)

	state, ctx := testContext(t)
	nodes := []*structs.Node{
		mock.Node(),
		mock.Node(),
	}

	for i, n := range nodes {
		n.Meta["rack"] = fmt.Sprintf("%d", i)

		// Add to state store
		if err := state.UpsertNode(structs.MsgTypeTestSetup, uint64(100+i), n); err != nil {
			t.Fatalf("failed to upsert node: %v", err)
		}
	}

	static := NewStaticIterator(ctx, nodes)

	// Create a job with a distinct_property constraint and a task groups.
	tg1 := &structs.TaskGroup{Name: "bar"}
	tg2 := &structs.TaskGroup{Name: "baz"}
	tg3 := &structs.TaskGroup{Name: "bam"}

	job := &structs.Job{
		Namespace: structs.DefaultNamespace,
		ID:        "foo",
		Constraints: []*structs.Constraint{
			{
				Operand: structs.ConstraintDistinctProperty,
				LTarget: "${meta.rack}",
				RTarget: "2",
			},
		},
		TaskGroups: []*structs.TaskGroup{tg1, tg2, tg3},
	}

	// Add allocs placing two tg1's on node1 and two tg2's on node2. This should
	// make the job unsatisfiable for tg3.
	plan := ctx.Plan()
	plan.NodeAllocation[nodes[0].ID] = []*structs.Allocation{
		{
			Namespace: structs.DefaultNamespace,
			TaskGroup: tg1.Name,
			JobID:     job.ID,
			Job:       job,
			ID:        uuid.Generate(),
			NodeID:    nodes[0].ID,
		},
		{
			Namespace: structs.DefaultNamespace,
			TaskGroup: tg2.Name,
			JobID:     job.ID,
			Job:       job,
			ID:        uuid.Generate(),
			NodeID:    nodes[0].ID,
		},
	}
	upserting := []*structs.Allocation{
		{
			Namespace: structs.DefaultNamespace,
			TaskGroup: tg1.Name,
			JobID:     job.ID,
			Job:       job,
			ID:        uuid.Generate(),
			EvalID:    uuid.Generate(),
			NodeID:    nodes[1].ID,
		},
		{
			Namespace: structs.DefaultNamespace,
			TaskGroup: tg2.Name,
			JobID:     job.ID,
			Job:       job,
			ID:        uuid.Generate(),
			EvalID:    uuid.Generate(),
			NodeID:    nodes[1].ID,
		},
	}
	if err := state.UpsertAllocs(structs.MsgTypeTestSetup, 1000, upserting); err != nil {
		t.Fatalf("failed to UpsertAllocs: %v", err)
	}

	proposed := NewDistinctPropertyIterator(ctx, static)
	proposed.SetJob(job)
	proposed.SetTaskGroup(tg3)
	proposed.Reset()

	out := collectFeasible(proposed)
	if len(out) != 0 {
		t.Fatalf("Bad: %#v", out)
	}
}

// This test creates previous allocations selecting certain property values to
// test if it detects infeasibility of property values correctly and picks the
// only feasible one when the constraint is at the task group.
func TestDistinctPropertyIterator_TaskGroupDistinctProperty(t *testing.T) {
	ci.Parallel(t)

	state, ctx := testContext(t)
	nodes := []*structs.Node{
		mock.Node(),
		mock.Node(),
		mock.Node(),
	}

	for i, n := range nodes {
		n.Meta["rack"] = fmt.Sprintf("%d", i)

		// Add to state store
		if err := state.UpsertNode(structs.MsgTypeTestSetup, uint64(100+i), n); err != nil {
			t.Fatalf("failed to upsert node: %v", err)
		}
	}

	static := NewStaticIterator(ctx, nodes)

	// Create a job with a task group with the distinct_property constraint
	tg1 := &structs.TaskGroup{
		Name: "example",
		Constraints: []*structs.Constraint{
			{
				Operand: structs.ConstraintDistinctProperty,
				LTarget: "${meta.rack}",
			},
		},
	}
	tg2 := &structs.TaskGroup{Name: "baz"}

	job := &structs.Job{
		Namespace:  structs.DefaultNamespace,
		ID:         "foo",
		TaskGroups: []*structs.TaskGroup{tg1, tg2},
	}

	// Add allocs placing tg1 on node1 and 2. This should make the
	// job unsatisfiable on all nodes but node3. Also mix the allocations
	// existing in the plan and the state store.
	plan := ctx.Plan()
	plan.NodeAllocation[nodes[0].ID] = []*structs.Allocation{
		{
			Namespace: structs.DefaultNamespace,
			TaskGroup: tg1.Name,
			JobID:     job.ID,
			Job:       job,
			ID:        uuid.Generate(),
			NodeID:    nodes[0].ID,
		},
	}

	// Put an allocation on Node 3 but make it stopped in the plan
	stoppingAllocID := uuid.Generate()
	plan.NodeUpdate[nodes[2].ID] = []*structs.Allocation{
		{
			Namespace: structs.DefaultNamespace,
			TaskGroup: tg1.Name,
			JobID:     job.ID,
			Job:       job,
			ID:        stoppingAllocID,
			NodeID:    nodes[2].ID,
		},
	}

	upserting := []*structs.Allocation{
		{
			Namespace: structs.DefaultNamespace,
			TaskGroup: tg1.Name,
			JobID:     job.ID,
			Job:       job,
			ID:        uuid.Generate(),
			EvalID:    uuid.Generate(),
			NodeID:    nodes[1].ID,
		},

		// Should be ignored as it is a different job.
		{
			Namespace: structs.DefaultNamespace,
			TaskGroup: tg1.Name,
			JobID:     "ignore 2",
			Job:       job,
			ID:        uuid.Generate(),
			EvalID:    uuid.Generate(),
			NodeID:    nodes[2].ID,
		},

		{
			Namespace: structs.DefaultNamespace,
			TaskGroup: tg1.Name,
			JobID:     job.ID,
			Job:       job,
			ID:        stoppingAllocID,
			EvalID:    uuid.Generate(),
			NodeID:    nodes[2].ID,
		},
	}
	if err := state.UpsertAllocs(structs.MsgTypeTestSetup, 1000, upserting); err != nil {
		t.Fatalf("failed to UpsertAllocs: %v", err)
	}

	proposed := NewDistinctPropertyIterator(ctx, static)
	proposed.SetJob(job)
	proposed.SetTaskGroup(tg1)
	proposed.Reset()

	out := collectFeasible(proposed)
	if len(out) != 1 {
		t.Fatalf("Bad: %#v", out)
	}
	if out[0].ID != nodes[2].ID {
		t.Fatalf("wrong node picked")
	}

	// Since the other task group doesn't have the constraint, both nodes should
	// be feasible.
	proposed.SetTaskGroup(tg2)
	proposed.Reset()

	out = collectFeasible(proposed)
	if len(out) != 3 {
		t.Fatalf("Bad: %#v", out)
	}
}

func collectFeasible(iter FeasibleIterator) (out []*structs.Node) {
	for {
		next := iter.Next()
		if next == nil {
			break
		}
		out = append(out, next)
	}
	return
}

// mockFeasibilityChecker is a FeasibilityChecker that returns predetermined
// feasibility values.
type mockFeasibilityChecker struct {
	retVals []bool
	i       int
}

func newMockFeasibilityChecker(values ...bool) *mockFeasibilityChecker {
	return &mockFeasibilityChecker{retVals: values}
}

func (c *mockFeasibilityChecker) Feasible(*structs.Node) bool {
	if c.i >= len(c.retVals) {
		c.i++
		return false
	}

	f := c.retVals[c.i]
	c.i++
	return f
}

// calls returns how many times the checker was called.
func (c *mockFeasibilityChecker) calls() int { return c.i }

func TestFeasibilityWrapper_JobIneligible(t *testing.T) {
	ci.Parallel(t)

	_, ctx := testContext(t)
	nodes := []*structs.Node{mock.Node()}
	static := NewStaticIterator(ctx, nodes)
	mocked := newMockFeasibilityChecker(false)
	wrapper := NewFeasibilityWrapper(ctx, static, []FeasibilityChecker{mocked}, nil, nil)

	// Set the job to ineligible
	ctx.Eligibility().SetJobEligibility(false, nodes[0].ComputedClass)

	// Run the wrapper.
	out := collectFeasible(wrapper)

	if out != nil || mocked.calls() != 0 {
		t.Fatalf("bad: %#v %d", out, mocked.calls())
	}
}

func TestFeasibilityWrapper_JobEscapes(t *testing.T) {
	ci.Parallel(t)

	_, ctx := testContext(t)
	nodes := []*structs.Node{mock.Node()}
	static := NewStaticIterator(ctx, nodes)
	mocked := newMockFeasibilityChecker(false)
	wrapper := NewFeasibilityWrapper(ctx, static, []FeasibilityChecker{mocked}, nil, nil)

	// Set the job to escaped
	cc := nodes[0].ComputedClass
	ctx.Eligibility().job[cc] = EvalComputedClassEscaped

	// Run the wrapper.
	out := collectFeasible(wrapper)

	if out != nil || mocked.calls() != 1 {
		t.Fatalf("bad: %#v", out)
	}

	// Ensure that the job status didn't change from escaped even though the
	// option failed.
	if status := ctx.Eligibility().JobStatus(cc); status != EvalComputedClassEscaped {
		t.Fatalf("job status is %v; want %v", status, EvalComputedClassEscaped)
	}
}

func TestFeasibilityWrapper_JobAndTg_Eligible(t *testing.T) {
	ci.Parallel(t)

	_, ctx := testContext(t)
	nodes := []*structs.Node{mock.Node()}
	static := NewStaticIterator(ctx, nodes)
	jobMock := newMockFeasibilityChecker(true)
	tgMock := newMockFeasibilityChecker(false)
	wrapper := NewFeasibilityWrapper(ctx, static, []FeasibilityChecker{jobMock}, []FeasibilityChecker{tgMock}, nil)

	// Set the job to escaped
	cc := nodes[0].ComputedClass
	ctx.Eligibility().job[cc] = EvalComputedClassEligible
	ctx.Eligibility().SetTaskGroupEligibility(true, "foo", cc)
	wrapper.SetTaskGroup("foo")

	// Run the wrapper.
	out := collectFeasible(wrapper)

	if out == nil || tgMock.calls() != 0 {
		t.Fatalf("bad: %#v %v", out, tgMock.calls())
	}
}

func TestFeasibilityWrapper_JobEligible_TgIneligible(t *testing.T) {
	ci.Parallel(t)

	_, ctx := testContext(t)
	nodes := []*structs.Node{mock.Node()}
	static := NewStaticIterator(ctx, nodes)
	jobMock := newMockFeasibilityChecker(true)
	tgMock := newMockFeasibilityChecker(false)
	wrapper := NewFeasibilityWrapper(ctx, static, []FeasibilityChecker{jobMock}, []FeasibilityChecker{tgMock}, nil)

	// Set the job to escaped
	cc := nodes[0].ComputedClass
	ctx.Eligibility().job[cc] = EvalComputedClassEligible
	ctx.Eligibility().SetTaskGroupEligibility(false, "foo", cc)
	wrapper.SetTaskGroup("foo")

	// Run the wrapper.
	out := collectFeasible(wrapper)

	if out != nil || tgMock.calls() != 0 {
		t.Fatalf("bad: %#v %v", out, tgMock.calls())
	}
}

func TestFeasibilityWrapper_JobEligible_TgEscaped(t *testing.T) {
	ci.Parallel(t)

	_, ctx := testContext(t)
	nodes := []*structs.Node{mock.Node()}
	static := NewStaticIterator(ctx, nodes)
	jobMock := newMockFeasibilityChecker(true)
	tgMock := newMockFeasibilityChecker(true)
	wrapper := NewFeasibilityWrapper(ctx, static, []FeasibilityChecker{jobMock}, []FeasibilityChecker{tgMock}, nil)

	// Set the job to escaped
	cc := nodes[0].ComputedClass
	ctx.Eligibility().job[cc] = EvalComputedClassEligible
	ctx.Eligibility().taskGroups["foo"] =
		map[string]ComputedClassFeasibility{cc: EvalComputedClassEscaped}
	wrapper.SetTaskGroup("foo")

	// Run the wrapper.
	out := collectFeasible(wrapper)

	if out == nil || tgMock.calls() != 1 {
		t.Fatalf("bad: %#v %v", out, tgMock.calls())
	}

	if e, ok := ctx.Eligibility().taskGroups["foo"][cc]; !ok || e != EvalComputedClassEscaped {
		t.Fatalf("bad: %v %v", e, ok)
	}
}

func TestSetContainsAny(t *testing.T) {
	ci.Parallel(t)

	require.True(t, checkSetContainsAny("a", "a"))
	require.True(t, checkSetContainsAny("a,b", "a"))
	require.True(t, checkSetContainsAny("  a,b  ", "a "))
	require.True(t, checkSetContainsAny("a", "a"))
	require.False(t, checkSetContainsAny("b", "a"))
}

func TestDeviceChecker(t *testing.T) {
	ci.Parallel(t)

	getTg := func(devices ...*structs.RequestedDevice) *structs.TaskGroup {
		return &structs.TaskGroup{
			Name: "example",
			Tasks: []*structs.Task{
				{
					Resources: &structs.Resources{
						Devices: devices,
					},
				},
			},
		}
	}

	// Just type
	gpuTypeReq := &structs.RequestedDevice{
		Name:  "gpu",
		Count: 1,
	}
	fpgaTypeReq := &structs.RequestedDevice{
		Name:  "fpga",
		Count: 1,
	}

	// vendor/type
	gpuVendorTypeReq := &structs.RequestedDevice{
		Name:  "nvidia/gpu",
		Count: 1,
	}
	fpgaVendorTypeReq := &structs.RequestedDevice{
		Name:  "nvidia/fpga",
		Count: 1,
	}

	// vendor/type/model
	gpuFullReq := &structs.RequestedDevice{
		Name:  "nvidia/gpu/1080ti",
		Count: 1,
	}
	fpgaFullReq := &structs.RequestedDevice{
		Name:  "nvidia/fpga/F100",
		Count: 1,
	}

	// Just type but high count
	gpuTypeHighCountReq := &structs.RequestedDevice{
		Name:  "gpu",
		Count: 3,
	}

	getNode := func(devices ...*structs.NodeDeviceResource) *structs.Node {
		n := mock.Node()
		n.NodeResources.Devices = devices
		return n
	}

	nvidia := &structs.NodeDeviceResource{
		Vendor: "nvidia",
		Type:   "gpu",
		Name:   "1080ti",
		Attributes: map[string]*psstructs.Attribute{
			"memory":        psstructs.NewIntAttribute(4, psstructs.UnitGiB),
			"pci_bandwidth": psstructs.NewIntAttribute(995, psstructs.UnitMiBPerS),
			"cores_clock":   psstructs.NewIntAttribute(800, psstructs.UnitMHz),
		},
		Instances: []*structs.NodeDevice{
			{
				ID:      uuid.Generate(),
				Healthy: true,
			},
			{
				ID:      uuid.Generate(),
				Healthy: true,
			},
		},
	}

	nvidiaUnhealthy := &structs.NodeDeviceResource{
		Vendor: "nvidia",
		Type:   "gpu",
		Name:   "1080ti",
		Instances: []*structs.NodeDevice{
			{
				ID:      uuid.Generate(),
				Healthy: false,
			},
			{
				ID:      uuid.Generate(),
				Healthy: false,
			},
		},
	}

	cases := []struct {
		Name             string
		Result           bool
		NodeDevices      []*structs.NodeDeviceResource
		RequestedDevices []*structs.RequestedDevice
	}{
		{
			Name:             "no devices on node",
			Result:           false,
			NodeDevices:      nil,
			RequestedDevices: []*structs.RequestedDevice{gpuTypeReq},
		},
		{
			Name:             "no requested devices on empty node",
			Result:           true,
			NodeDevices:      nil,
			RequestedDevices: nil,
		},
		{
			Name:             "gpu devices by type",
			Result:           true,
			NodeDevices:      []*structs.NodeDeviceResource{nvidia},
			RequestedDevices: []*structs.RequestedDevice{gpuTypeReq},
		},
		{
			Name:             "wrong devices by type",
			Result:           false,
			NodeDevices:      []*structs.NodeDeviceResource{nvidia},
			RequestedDevices: []*structs.RequestedDevice{fpgaTypeReq},
		},
		{
			Name:             "devices by type unhealthy node",
			Result:           false,
			NodeDevices:      []*structs.NodeDeviceResource{nvidiaUnhealthy},
			RequestedDevices: []*structs.RequestedDevice{gpuTypeReq},
		},
		{
			Name:             "gpu devices by vendor/type",
			Result:           true,
			NodeDevices:      []*structs.NodeDeviceResource{nvidia},
			RequestedDevices: []*structs.RequestedDevice{gpuVendorTypeReq},
		},
		{
			Name:             "wrong devices by vendor/type",
			Result:           false,
			NodeDevices:      []*structs.NodeDeviceResource{nvidia},
			RequestedDevices: []*structs.RequestedDevice{fpgaVendorTypeReq},
		},
		{
			Name:             "gpu devices by vendor/type/model",
			Result:           true,
			NodeDevices:      []*structs.NodeDeviceResource{nvidia},
			RequestedDevices: []*structs.RequestedDevice{gpuFullReq},
		},
		{
			Name:             "wrong devices by vendor/type/model",
			Result:           false,
			NodeDevices:      []*structs.NodeDeviceResource{nvidia},
			RequestedDevices: []*structs.RequestedDevice{fpgaFullReq},
		},
		{
			Name:             "too many requested",
			Result:           false,
			NodeDevices:      []*structs.NodeDeviceResource{nvidia},
			RequestedDevices: []*structs.RequestedDevice{gpuTypeHighCountReq},
		},
		{
			Name:        "meets constraints requirement",
			Result:      true,
			NodeDevices: []*structs.NodeDeviceResource{nvidia},
			RequestedDevices: []*structs.RequestedDevice{
				{
					Name:  "nvidia/gpu",
					Count: 1,
					Constraints: []*structs.Constraint{
						{
							Operand: "=",
							LTarget: "${device.model}",
							RTarget: "1080ti",
						},
						{
							Operand: ">",
							LTarget: "${device.attr.memory}",
							RTarget: "1320.5 MB",
						},
						{
							Operand: "<=",
							LTarget: "${device.attr.pci_bandwidth}",
							RTarget: ".98   GiB/s",
						},
						{
							Operand: "=",
							LTarget: "${device.attr.cores_clock}",
							RTarget: "800MHz",
						},
						{
							Operand: "set_contains",
							LTarget: "${device.ids}",
							RTarget: nvidia.Instances[0].ID,
						},
					},
				},
			},
		},
		{
			Name:        "meets constraints requirement multiple count",
			Result:      true,
			NodeDevices: []*structs.NodeDeviceResource{nvidia},
			RequestedDevices: []*structs.RequestedDevice{
				{
					Name:  "nvidia/gpu",
					Count: 2,
					Constraints: []*structs.Constraint{
						{
							Operand: "=",
							LTarget: "${device.model}",
							RTarget: "1080ti",
						},
						{
							Operand: ">",
							LTarget: "${device.attr.memory}",
							RTarget: "1320.5 MB",
						},
						{
							Operand: "<=",
							LTarget: "${device.attr.pci_bandwidth}",
							RTarget: ".98   GiB/s",
						},
						{
							Operand: "=",
							LTarget: "${device.attr.cores_clock}",
							RTarget: "800MHz",
						},
						{
							Operand: "set_contains",
							LTarget: "${device.ids}",
							RTarget: fmt.Sprintf("%s,%s", nvidia.Instances[1].ID, nvidia.Instances[0].ID),
						},
					},
				},
			},
		},
		{
			Name:        "meets constraints requirement over count",
			Result:      false,
			NodeDevices: []*structs.NodeDeviceResource{nvidia},
			RequestedDevices: []*structs.RequestedDevice{
				{
					Name:  "nvidia/gpu",
					Count: 5,
					Constraints: []*structs.Constraint{
						{
							Operand: "=",
							LTarget: "${device.model}",
							RTarget: "1080ti",
						},
						{
							Operand: ">",
							LTarget: "${device.attr.memory}",
							RTarget: "1320.5 MB",
						},
						{
							Operand: "<=",
							LTarget: "${device.attr.pci_bandwidth}",
							RTarget: ".98   GiB/s",
						},
						{
							Operand: "=",
							LTarget: "${device.attr.cores_clock}",
							RTarget: "800MHz",
						},
					},
				},
			},
		},
		{
			Name:        "does not meet first constraint",
			Result:      false,
			NodeDevices: []*structs.NodeDeviceResource{nvidia},
			RequestedDevices: []*structs.RequestedDevice{
				{
					Name:  "nvidia/gpu",
					Count: 1,
					Constraints: []*structs.Constraint{
						{
							Operand: "=",
							LTarget: "${device.model}",
							RTarget: "2080ti",
						},
						{
							Operand: ">",
							LTarget: "${device.attr.memory}",
							RTarget: "1320.5 MB",
						},
						{
							Operand: "<=",
							LTarget: "${device.attr.pci_bandwidth}",
							RTarget: ".98   GiB/s",
						},
						{
							Operand: "=",
							LTarget: "${device.attr.cores_clock}",
							RTarget: "800MHz",
						},
					},
				},
			},
		},
		{
			Name:        "does not meet second constraint",
			Result:      false,
			NodeDevices: []*structs.NodeDeviceResource{nvidia},
			RequestedDevices: []*structs.RequestedDevice{
				{
					Name:  "nvidia/gpu",
					Count: 1,
					Constraints: []*structs.Constraint{
						{
							Operand: "=",
							LTarget: "${device.model}",
							RTarget: "1080ti",
						},
						{
							Operand: "<",
							LTarget: "${device.attr.memory}",
							RTarget: "1320.5 MB",
						},
						{
							Operand: "<=",
							LTarget: "${device.attr.pci_bandwidth}",
							RTarget: ".98   GiB/s",
						},
						{
							Operand: "=",
							LTarget: "${device.attr.cores_clock}",
							RTarget: "800MHz",
						},
					},
				},
			},
		},
		{
			Name:        "does not meet ID constraint",
			Result:      false,
			NodeDevices: []*structs.NodeDeviceResource{nvidia},
			RequestedDevices: []*structs.RequestedDevice{
				{
					Name:  "nvidia/gpu",
					Count: 1,
					Constraints: []*structs.Constraint{
						{
							Operand: "set_contains",
							LTarget: "${device.ids}",
							RTarget: "not_valid",
						},
					},
				},
			},
		},
	}

	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			_, ctx := testContext(t)
			checker := NewDeviceChecker(ctx)
			checker.SetTaskGroup(getTg(c.RequestedDevices...))
			if act := checker.Feasible(getNode(c.NodeDevices...)); act != c.Result {
				t.Fatalf("got %v; want %v", act, c.Result)
			}
		})
	}
}

func TestCheckAttributeConstraint(t *testing.T) {
	ci.Parallel(t)

	type tcase struct {
		op         string
		lVal, rVal *psstructs.Attribute
		result     bool
	}
	cases := []tcase{
		{
			op:     "=",
			lVal:   psstructs.NewStringAttribute("foo"),
			rVal:   psstructs.NewStringAttribute("foo"),
			result: true,
		},
		{
			op:     "=",
			lVal:   nil,
			rVal:   nil,
			result: false,
		},
		{
			op:     "is",
			lVal:   psstructs.NewStringAttribute("foo"),
			rVal:   psstructs.NewStringAttribute("foo"),
			result: true,
		},
		{
			op:     "==",
			lVal:   psstructs.NewStringAttribute("foo"),
			rVal:   psstructs.NewStringAttribute("foo"),
			result: true,
		},
		{
			op:     "!=",
			lVal:   psstructs.NewStringAttribute("foo"),
			rVal:   psstructs.NewStringAttribute("foo"),
			result: false,
		},
		{
			op:     "!=",
			lVal:   nil,
			rVal:   psstructs.NewStringAttribute("foo"),
			result: true,
		},
		{
			op:     "!=",
			lVal:   psstructs.NewStringAttribute("foo"),
			rVal:   nil,
			result: true,
		},
		{
			op:     "!=",
			lVal:   psstructs.NewStringAttribute("foo"),
			rVal:   psstructs.NewStringAttribute("bar"),
			result: true,
		},
		{
			op:     "not",
			lVal:   psstructs.NewStringAttribute("foo"),
			rVal:   psstructs.NewStringAttribute("bar"),
			result: true,
		},
		{
			op:     structs.ConstraintVersion,
			lVal:   psstructs.NewStringAttribute("1.2.3"),
			rVal:   psstructs.NewStringAttribute("~> 1.0"),
			result: true,
		},
		{
			op:     structs.ConstraintRegex,
			lVal:   psstructs.NewStringAttribute("foobarbaz"),
			rVal:   psstructs.NewStringAttribute("[\\w]+"),
			result: true,
		},
		{
			op:     "<",
			lVal:   psstructs.NewStringAttribute("foo"),
			rVal:   psstructs.NewStringAttribute("bar"),
			result: false,
		},
		{
			op:     structs.ConstraintSetContains,
			lVal:   psstructs.NewStringAttribute("foo,bar,baz"),
			rVal:   psstructs.NewStringAttribute("foo,  bar  "),
			result: true,
		},
		{
			op:     structs.ConstraintSetContainsAll,
			lVal:   psstructs.NewStringAttribute("foo,bar,baz"),
			rVal:   psstructs.NewStringAttribute("foo,  bar  "),
			result: true,
		},
		{
			op:     structs.ConstraintSetContains,
			lVal:   psstructs.NewStringAttribute("foo,bar,baz"),
			rVal:   psstructs.NewStringAttribute("foo,bam"),
			result: false,
		},
		{
			op:     structs.ConstraintSetContainsAny,
			lVal:   psstructs.NewStringAttribute("foo,bar,baz"),
			rVal:   psstructs.NewStringAttribute("foo,bam"),
			result: true,
		},
		{
			op:     structs.ConstraintAttributeIsSet,
			lVal:   psstructs.NewStringAttribute("foo,bar,baz"),
			result: true,
		},
		{
			op:     structs.ConstraintAttributeIsSet,
			lVal:   nil,
			result: false,
		},
		{
			op:     structs.ConstraintAttributeIsNotSet,
			lVal:   psstructs.NewStringAttribute("foo,bar,baz"),
			result: false,
		},
		{
			op:     structs.ConstraintAttributeIsNotSet,
			lVal:   nil,
			result: true,
		},
	}

	for _, tc := range cases {
		_, ctx := testContext(t)
		if res := checkAttributeConstraint(ctx, tc.op, tc.lVal, tc.rVal, tc.lVal != nil, tc.rVal != nil); res != tc.result {
			t.Fatalf("TC: %#v, Result: %v", tc, res)
		}
	}
}

func upsertTestNamespaces(t *testing.T, store *state.StateStore, names ...string) {
	t.Helper()
	var namespaces []*structs.Namespace
	for _, name := range names {
		namespaces = append(namespaces, &structs.Namespace{Name: name})
	}
	must.NoError(t, store.UpsertNamespaces(900, namespaces))
}

func dynamicHostVolumeNode(volumeID, name, path string) *structs.Node {
	node := mock.Node()
	node.HostVolumes = map[string]*structs.ClientHostVolumeConfig{
		name: {Name: name, Path: path, ID: volumeID},
	}
	return node
}

func dynamicHostVolumeRecord(node *structs.Node, id, namespace, name string) *structs.DynamicHostVolume {
	return &structs.DynamicHostVolume{
		ID:        id,
		Name:      name,
		Namespace: namespace,
		Type:      structs.VolumeTypeHost,
		NodeID:    node.ID,
		PluginID:  "mkdir",
		State:     structs.DynamicHostVolumeStateReady,
		RequestedCapabilities: []*structs.DynamicHostVolumeCapability{{
			AttachmentMode: structs.DynamicHostVolumeAttachmentModeFilesystem,
			AccessMode:     structs.DynamicHostVolumeAccessModeSingleNodeWriter,
		}},
	}
}

func TestHostVolumeChecker_Dynamic(t *testing.T) {
	ci.Parallel(t)

	const hostPath = "/synthetic/host-path-marker"

	capability := func(attachment structs.DynamicHostVolumeAttachmentMode, access structs.DynamicHostVolumeAccessMode) []*structs.DynamicHostVolumeCapability {
		return []*structs.DynamicHostVolumeCapability{{AttachmentMode: attachment, AccessMode: access}}
	}
	fs := structs.DynamicHostVolumeAttachmentModeFilesystem
	writer := structs.DynamicHostVolumeAccessModeSingleNodeWriter
	reader := structs.DynamicHostVolumeAccessModeSingleNodeReader
	singleWriter := structs.DynamicHostVolumeAccessModeSingleNodeSingleWriter
	multiWriter := structs.DynamicHostVolumeAccessModeSingleNodeMultiWriter

	cases := []struct {
		name      string
		namespace string // checker namespace
		request   *structs.VolumeRequest
		mutate    func(node *structs.Node, vol *structs.DynamicHostVolume)
		feasible  bool
		reason    string
	}{
		{
			name:      "ready volume with default modes",
			namespace: "ns-a",
			request:   &structs.VolumeRequest{Type: "host", Source: "data-a"},
			feasible:  true,
		},
		{
			// Job placement never reads plugin health: a ready volume stays
			// usable whether or not the node advertises its plugin.
			name:      "plugin advertised",
			namespace: "ns-a",
			request:   &structs.VolumeRequest{Type: "host", Source: "data-a"},
			mutate: func(node *structs.Node, vol *structs.DynamicHostVolume) {
				node.Attributes["plugins.host_volume.version.mkdir"] = "0.1.2"
			},
			feasible: true,
		},
		{
			name:      "plugin no longer advertised",
			namespace: "ns-a",
			request:   &structs.VolumeRequest{Type: "host", Source: "data-a"},
			mutate: func(node *structs.Node, vol *structs.DynamicHostVolume) {
				delete(node.Attributes, "plugins.host_volume.version.mkdir")
			},
			feasible: true,
		},
		{
			name:      "name not advertised",
			namespace: "ns-a",
			request:   &structs.VolumeRequest{Type: "host", Source: "data-a"},
			mutate: func(node *structs.Node, vol *structs.DynamicHostVolume) {
				entry := node.HostVolumes["data-a"]
				delete(node.HostVolumes, "data-a")
				node.HostVolumes["data-b"] = entry
			},
			reason: FilterConstraintHostVolumes,
		},
		{
			name:      "record in another namespace",
			namespace: "ns-a",
			request:   &structs.VolumeRequest{Type: "host", Source: "data-a"},
			mutate: func(node *structs.Node, vol *structs.DynamicHostVolume) {
				vol.Namespace = "ns-b"
			},
			reason: fmt.Sprintf(FilterConstraintDynamicHostVolumeMissingTemplate, "data-a"),
		},
		{
			name:      "record belongs to another node",
			namespace: "ns-a",
			request:   &structs.VolumeRequest{Type: "host", Source: "data-a"},
			mutate: func(node *structs.Node, vol *structs.DynamicHostVolume) {
				vol.NodeID = uuid.Generate()
			},
			reason: fmt.Sprintf(FilterConstraintDynamicHostVolumeMissingTemplate, "data-a"),
		},
		{
			name:      "record has another name",
			namespace: "ns-a",
			request:   &structs.VolumeRequest{Type: "host", Source: "data-a"},
			mutate: func(node *structs.Node, vol *structs.DynamicHostVolume) {
				vol.Name = "data-b"
			},
			reason: fmt.Sprintf(FilterConstraintDynamicHostVolumeMissingTemplate, "data-a"),
		},
		{
			name:      "record pending",
			namespace: "ns-a",
			request:   &structs.VolumeRequest{Type: "host", Source: "data-a"},
			mutate: func(node *structs.Node, vol *structs.DynamicHostVolume) {
				vol.State = structs.DynamicHostVolumeStatePending
			},
			reason: fmt.Sprintf(FilterConstraintDynamicHostVolumeNotReadyTemplate, "data-a"),
		},
		{
			name:      "capability mismatch",
			namespace: "ns-a",
			request:   &structs.VolumeRequest{Type: "host", Source: "data-a"},
			mutate: func(node *structs.Node, vol *structs.DynamicHostVolume) {
				vol.RequestedCapabilities = capability(fs, reader)
			},
			reason: fmt.Sprintf(FilterConstraintDynamicHostVolumeCapabilityTemplate, "data-a"),
		},
		{
			name:      "read-only request matches reader-only capability",
			namespace: "ns-a",
			request:   &structs.VolumeRequest{Type: "host", Source: "data-a", ReadOnly: true},
			mutate: func(node *structs.Node, vol *structs.DynamicHostVolume) {
				vol.RequestedCapabilities = capability(fs, reader)
			},
			feasible: true,
		},
		{
			name:      "read-only request does not match writer capability",
			namespace: "ns-a",
			request:   &structs.VolumeRequest{Type: "host", Source: "data-a", ReadOnly: true},
			reason:    fmt.Sprintf(FilterConstraintDynamicHostVolumeCapabilityTemplate, "data-a"),
		},
		{
			name:      "explicit reader-only matches exactly",
			namespace: "ns-a",
			request: &structs.VolumeRequest{
				Type: "host", Source: "data-a", ReadOnly: true,
				AccessMode: structs.CSIVolumeAccessModeSingleNodeReader,
			},
			mutate: func(node *structs.Node, vol *structs.DynamicHostVolume) {
				vol.RequestedCapabilities = capability(fs, reader)
			},
			feasible: true,
		},
		{
			name:      "explicit writer does not match reader-only capability",
			namespace: "ns-a",
			request: &structs.VolumeRequest{
				Type: "host", Source: "data-a",
				AccessMode: structs.CSIVolumeAccessModeSingleNodeWriter,
			},
			mutate: func(node *structs.Node, vol *structs.DynamicHostVolume) {
				vol.RequestedCapabilities = capability(fs, reader)
			},
			reason: fmt.Sprintf(FilterConstraintDynamicHostVolumeCapabilityTemplate, "data-a"),
		},
		{
			name:      "any matching capability is enough",
			namespace: "ns-a",
			request:   &structs.VolumeRequest{Type: "host", Source: "data-a"},
			mutate: func(node *structs.Node, vol *structs.DynamicHostVolume) {
				vol.RequestedCapabilities = append(capability(fs, reader), capability(fs, writer)...)
			},
			feasible: true,
		},
		{
			name:      "lookup error",
			namespace: "",
			request:   &structs.VolumeRequest{Type: "host", Source: "data-a"},
			reason:    fmt.Sprintf(FilterConstraintDynamicHostVolumeMissingTemplate, "data-a"),
		},
		{
			name:      "static volume ignores explicit access mode",
			namespace: "ns-a",
			request: &structs.VolumeRequest{
				Type: "host", Source: "data-a",
				AccessMode: structs.CSIVolumeAccessModeSingleNodeWriter,
			},
			mutate: func(node *structs.Node, vol *structs.DynamicHostVolume) {
				node.HostVolumes["data-a"].ID = ""
			},
			feasible: true,
		},
		{
			name:      "static volume ignores explicit attachment mode",
			namespace: "ns-a",
			request: &structs.VolumeRequest{
				Type: "host", Source: "data-a",
				AttachmentMode: structs.CSIVolumeAttachmentModeFilesystem,
			},
			mutate: func(node *structs.Node, vol *structs.DynamicHostVolume) {
				node.HostVolumes["data-a"].ID = ""
			},
			feasible: true,
		},
		{
			name:      "read-only static volume refuses read-write request with explicit modes",
			namespace: "ns-a",
			request: &structs.VolumeRequest{
				Type: "host", Source: "data-a",
				AttachmentMode: structs.CSIVolumeAttachmentModeFilesystem,
				AccessMode:     structs.CSIVolumeAccessModeSingleNodeWriter,
			},
			mutate: func(node *structs.Node, vol *structs.DynamicHostVolume) {
				node.HostVolumes["data-a"].ID = ""
				node.HostVolumes["data-a"].ReadOnly = true
			},
			reason: FilterConstraintHostVolumes,
		},
		{
			name:      "read-only request with explicit writer mode on writer capability",
			namespace: "ns-a",
			request: &structs.VolumeRequest{
				Type: "host", Source: "data-a", ReadOnly: true,
				AccessMode: structs.CSIVolumeAccessModeSingleNodeWriter,
			},
			reason: fmt.Sprintf(FilterConstraintDynamicHostVolumeCapabilityTemplate, "data-a"),
		},
		{
			name:      "read-only request with explicit writer mode does not fall through to reader capability",
			namespace: "ns-a",
			request: &structs.VolumeRequest{
				Type: "host", Source: "data-a", ReadOnly: true,
				AccessMode: structs.CSIVolumeAccessModeSingleNodeWriter,
			},
			mutate: func(node *structs.Node, vol *structs.DynamicHostVolume) {
				vol.RequestedCapabilities = append(capability(fs, reader), capability(fs, writer)...)
			},
			reason: fmt.Sprintf(FilterConstraintDynamicHostVolumeCapabilityTemplate, "data-a"),
		},
		{
			name:      "single-writer capability read-write request",
			namespace: "ns-a",
			request: &structs.VolumeRequest{
				Type: "host", Source: "data-a",
				AccessMode: structs.CSIVolumeAccessMode(singleWriter),
			},
			mutate: func(node *structs.Node, vol *structs.DynamicHostVolume) {
				vol.RequestedCapabilities = capability(fs, singleWriter)
			},
			feasible: true,
		},
		{
			name:      "single-writer capability read-only request",
			namespace: "ns-a",
			request: &structs.VolumeRequest{
				Type: "host", Source: "data-a", ReadOnly: true,
				AccessMode: structs.CSIVolumeAccessMode(singleWriter),
			},
			mutate: func(node *structs.Node, vol *structs.DynamicHostVolume) {
				vol.RequestedCapabilities = capability(fs, singleWriter)
			},
			feasible: true,
		},
		{
			name:      "multi-writer capability read-write request",
			namespace: "ns-a",
			request: &structs.VolumeRequest{
				Type: "host", Source: "data-a",
				AccessMode: structs.CSIVolumeAccessMode(multiWriter),
			},
			mutate: func(node *structs.Node, vol *structs.DynamicHostVolume) {
				vol.RequestedCapabilities = capability(fs, multiWriter)
			},
			feasible: true,
		},
		{
			name:      "multi-writer capability read-only request",
			namespace: "ns-a",
			request: &structs.VolumeRequest{
				Type: "host", Source: "data-a", ReadOnly: true,
				AccessMode: structs.CSIVolumeAccessMode(multiWriter),
			},
			mutate: func(node *structs.Node, vol *structs.DynamicHostVolume) {
				vol.RequestedCapabilities = capability(fs, multiWriter)
			},
			feasible: true,
		},
		{
			name:      "single-writer request does not match writer-only capability",
			namespace: "ns-a",
			request: &structs.VolumeRequest{
				Type: "host", Source: "data-a",
				AccessMode: structs.CSIVolumeAccessMode(singleWriter),
			},
			reason: fmt.Sprintf(FilterConstraintDynamicHostVolumeCapabilityTemplate, "data-a"),
		},
		{
			name:      "static volume without modes",
			namespace: "ns-a",
			request:   &structs.VolumeRequest{Type: "host", Source: "data-a"},
			mutate: func(node *structs.Node, vol *structs.DynamicHostVolume) {
				node.HostVolumes["data-a"].ID = ""
			},
			feasible: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store, ctx := testContext(t)
			upsertTestNamespaces(t, store, "ns-a", "ns-b")
			id := uuid.Generate()
			node := dynamicHostVolumeNode(id, "data-a", hostPath)
			vol := dynamicHostVolumeRecord(node, id, "ns-a", "data-a")
			if tc.mutate != nil {
				tc.mutate(node, vol)
			}
			must.NoError(t, store.UpsertDynamicHostVolumes(1000, []*structs.DynamicHostVolume{vol}))

			checker := NewHostVolumeChecker(ctx)
			checker.SetNamespace(tc.namespace)
			checker.SetVolumes("example.group[0]", map[string]*structs.VolumeRequest{"data": tc.request})

			must.Eq(t, tc.feasible, checker.Feasible(node))
			filtered := ctx.Metrics().ConstraintFiltered
			if tc.feasible {
				must.MapLen(t, 0, filtered)
				return
			}
			must.MapLen(t, 1, filtered)
			must.MapContainsKey(t, filtered, tc.reason)
			for reason := range filtered {
				must.StrNotContains(t, reason, hostPath)
				must.StrNotContains(t, reason, id)
				must.StrNotContains(t, reason, "invalid")
			}
		})
	}
}

func TestHostVolumeChecker_DynamicModePairMatching(t *testing.T) {
	ci.Parallel(t)

	blockDevice := structs.DynamicHostVolumeAttachmentMode("block-device")
	fs := structs.DynamicHostVolumeAttachmentModeFilesystem
	writer := structs.DynamicHostVolumeAccessModeSingleNodeWriter
	reader := structs.DynamicHostVolumeAccessModeSingleNodeReader

	cases := []struct {
		name         string
		capabilities []*structs.DynamicHostVolumeCapability
		requests     map[string]*structs.VolumeRequest
		feasible     bool
	}{
		{
			// The access mode matches but the attachment mode does not, so
			// the pair is not matched.
			name: "attachment mode differs only",
			capabilities: []*structs.DynamicHostVolumeCapability{
				{AttachmentMode: blockDevice, AccessMode: writer},
			},
			requests: map[string]*structs.VolumeRequest{
				"data": {Type: "host", Source: "data-a"},
			},
		},
		{
			// The pair is compared as a pair: file-system with reader-only
			// and block-device with writer do not make file-system with
			// writer.
			name: "modes match different capabilities",
			capabilities: []*structs.DynamicHostVolumeCapability{
				{AttachmentMode: fs, AccessMode: reader},
				{AttachmentMode: blockDevice, AccessMode: writer},
			},
			requests: map[string]*structs.VolumeRequest{
				"data": {Type: "host", Source: "data-a"},
			},
		},
		{
			name: "explicit block-device request on a file-system capability",
			capabilities: []*structs.DynamicHostVolumeCapability{
				{AttachmentMode: fs, AccessMode: writer},
			},
			requests: map[string]*structs.VolumeRequest{
				"data": {Type: "host", Source: "data-a", AttachmentMode: structs.CSIVolumeAttachmentModeBlockDevice},
			},
		},
		{
			name: "pair matches one of several capabilities",
			capabilities: []*structs.DynamicHostVolumeCapability{
				{AttachmentMode: blockDevice, AccessMode: writer},
				{AttachmentMode: fs, AccessMode: writer},
			},
			requests: map[string]*structs.VolumeRequest{
				"data": {Type: "host", Source: "data-a"},
			},
			feasible: true,
		},
		{
			// Every request that names the volume must be served.
			name: "one of two requests matches no capability",
			capabilities: []*structs.DynamicHostVolumeCapability{
				{AttachmentMode: fs, AccessMode: writer},
			},
			requests: map[string]*structs.VolumeRequest{
				"rw": {Type: "host", Source: "data-a"},
				"ro": {Type: "host", Source: "data-a", ReadOnly: true},
			},
		},
		{
			name: "both requests match a capability",
			capabilities: []*structs.DynamicHostVolumeCapability{
				{AttachmentMode: fs, AccessMode: writer},
				{AttachmentMode: fs, AccessMode: reader},
			},
			requests: map[string]*structs.VolumeRequest{
				"rw": {Type: "host", Source: "data-a"},
				"ro": {Type: "host", Source: "data-a", ReadOnly: true},
			},
			feasible: true,
		},
		{
			name:         "record lists no capability",
			capabilities: nil,
			requests: map[string]*structs.VolumeRequest{
				"data": {Type: "host", Source: "data-a"},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store, ctx := testContext(t)
			upsertTestNamespaces(t, store, "ns-a")
			id := uuid.Generate()
			node := dynamicHostVolumeNode(id, "data-a", "/synthetic/host-path-marker")
			vol := dynamicHostVolumeRecord(node, id, "ns-a", "data-a")
			vol.RequestedCapabilities = tc.capabilities
			must.NoError(t, store.UpsertDynamicHostVolumes(1000, []*structs.DynamicHostVolume{vol}))

			checker := NewHostVolumeChecker(ctx)
			checker.SetNamespace("ns-a")
			checker.SetVolumes("example.group[0]", tc.requests)

			must.Eq(t, tc.feasible, checker.Feasible(node))
			filtered := ctx.Metrics().ConstraintFiltered
			if tc.feasible {
				must.MapLen(t, 0, filtered)
				return
			}
			must.MapLen(t, 1, filtered)
			must.MapContainsKey(t, filtered,
				fmt.Sprintf(FilterConstraintDynamicHostVolumeCapabilityTemplate, "data-a"))
		})
	}
}

// The verdict is read from the record at each check and kept nowhere, so the
// same checker follows a change of the volume's capabilities in both directions.
func TestHostVolumeChecker_DynamicCapabilityChangeFollowed(t *testing.T) {
	ci.Parallel(t)

	store, ctx := testContext(t)
	upsertTestNamespaces(t, store, "ns-a")
	id := uuid.Generate()
	node := dynamicHostVolumeNode(id, "data-a", "/synthetic/host-path-marker")
	vol := dynamicHostVolumeRecord(node, id, "ns-a", "data-a")
	must.NoError(t, store.UpsertDynamicHostVolumes(1000, []*structs.DynamicHostVolume{vol}))

	checker := NewHostVolumeChecker(ctx)
	checker.SetNamespace("ns-a")
	checker.SetVolumes("example.group[0]", map[string]*structs.VolumeRequest{
		"data": {Type: "host", Source: "data-a"},
	})
	must.True(t, checker.Feasible(node))

	// An update names the modify index it replaces.
	setCapability := func(index uint64, access structs.DynamicHostVolumeAccessMode) {
		current, err := store.DynamicHostVolumeByID(nil, "ns-a", id)
		must.NoError(t, err)
		must.NotNil(t, current)
		changed := current.Copy()
		changed.RequestedCapabilities = []*structs.DynamicHostVolumeCapability{{
			AttachmentMode: structs.DynamicHostVolumeAttachmentModeFilesystem,
			AccessMode:     access,
		}}
		must.NoError(t, store.UpsertDynamicHostVolumes(index, []*structs.DynamicHostVolume{changed}))
	}

	setCapability(1001, structs.DynamicHostVolumeAccessModeSingleNodeReader)
	must.False(t, checker.Feasible(node))
	must.MapContainsKey(t, ctx.Metrics().ConstraintFiltered,
		fmt.Sprintf(FilterConstraintDynamicHostVolumeCapabilityTemplate, "data-a"))

	setCapability(1002, structs.DynamicHostVolumeAccessModeSingleNodeWriter)
	must.True(t, checker.Feasible(node))
}

func TestHostVolumeChecker_DynamicPerAlloc(t *testing.T) {
	ci.Parallel(t)

	store, ctx := testContext(t)
	upsertTestNamespaces(t, store, "ns-a")
	id := uuid.Generate()
	node := dynamicHostVolumeNode(id, "data-a[0]", "/synthetic/data-a-0")
	vol := dynamicHostVolumeRecord(node, id, "ns-a", "data-a[0]")
	must.NoError(t, store.UpsertDynamicHostVolumes(1000, []*structs.DynamicHostVolume{vol}))

	checker := NewHostVolumeChecker(ctx)
	checker.SetNamespace("ns-a")
	requests := map[string]*structs.VolumeRequest{"data": {Type: "host", Source: "data-a", PerAlloc: true}}

	checker.SetVolumes("example.group[0]", requests)
	must.True(t, checker.Feasible(node))

	checker.SetVolumes("example.group[1]", requests)
	must.False(t, checker.Feasible(node))
}

// The host volume checker must stay among the checkers that run for every
// node. The computed node class leaves out Node.HostVolumes, including the
// volume ID, so two nodes of one class can differ in whether they have a ready
// dynamic volume.
func TestHostVolumeChecker_NotClassCached(t *testing.T) {
	ci.Parallel(t)

	store, ctx := testContext(t)
	upsertTestNamespaces(t, store, "ns-a")
	id := uuid.Generate()
	withVolume := dynamicHostVolumeNode(id, "data-a", "/synthetic/data-a")
	withoutVolume := mock.Node()
	must.NoError(t, withVolume.ComputeClass())
	must.NoError(t, withoutVolume.ComputeClass())
	must.Eq(t, withVolume.ComputedClass, withoutVolume.ComputedClass)

	vol := dynamicHostVolumeRecord(withVolume, id, "ns-a", "data-a")
	must.NoError(t, store.UpsertDynamicHostVolumes(1000, []*structs.DynamicHostVolume{vol}))

	job := mock.Job()
	job.Namespace = "ns-a"
	job.TaskGroups[0].Count = 1
	job.TaskGroups[0].Volumes = map[string]*structs.VolumeRequest{"data": {
		Name: "data", Type: structs.VolumeTypeHost, Source: "data-a",
	}}

	// Visit the node without the volume first, so a class verdict cached from
	// it would hide the node that has the volume.
	for name, nodes := range map[string][]*structs.Node{
		"without volume first": {withoutVolume, withVolume},
		"with volume first":    {withVolume, withoutVolume},
	} {
		t.Run(name, func(t *testing.T) {
			for stackName, newStack := range map[string]func() Stack{
				"generic": func() Stack { return NewGenericStack(false, ctx) },
				"system":  func() Stack { return NewSystemStack(false, ctx) },
			} {
				stack := newStack()
				stack.SetNodes(nodes)
				stack.SetJob(job)
				option := stack.Select(job.TaskGroups[0], &SelectOptions{
					AllocName: structs.AllocName(job.Name, job.TaskGroups[0].Name, 0),
				})
				must.NotNil(t, option, must.Sprint(stackName))
				must.Eq(t, withVolume.ID, option.Node.ID, must.Sprint(stackName))
				// The class may be marked eligible, but the volume check
				// must never make it ineligible.
				if eligible, ok := ctx.Eligibility().GetClasses()[withVolume.ComputedClass]; ok {
					must.True(t, eligible, must.Sprint(stackName))
				}
			}
		})
	}
}

func TestStacks_DynamicHostVolumeNamespace(t *testing.T) {
	ci.Parallel(t)

	for stackName, newStack := range map[string]func(Context) Stack{
		"generic": func(ctx Context) Stack { return NewGenericStack(false, ctx) },
		"system":  func(ctx Context) Stack { return NewSystemStack(false, ctx) },
	} {
		t.Run(stackName, func(t *testing.T) {
			for _, tc := range []struct {
				name      string
				namespace string
				placed    bool
			}{
				{"same namespace", "ns-a", true},
				{"other namespace", "default", false},
			} {
				t.Run(tc.name, func(t *testing.T) {
					store, ctx := testContext(t)
					upsertTestNamespaces(t, store, "ns-a")
					id := uuid.Generate()
					node := dynamicHostVolumeNode(id, "data-a", "/synthetic/data-a")
					vol := dynamicHostVolumeRecord(node, id, tc.namespace, "data-a")
					must.NoError(t, store.UpsertDynamicHostVolumes(1000, []*structs.DynamicHostVolume{vol}))

					job := mock.Job()
					job.Namespace = "ns-a"
					job.TaskGroups[0].Count = 1
					job.TaskGroups[0].Volumes = map[string]*structs.VolumeRequest{"data": {
						Name: "data", Type: structs.VolumeTypeHost, Source: "data-a",
					}}

					stack := newStack(ctx)
					stack.SetNodes([]*structs.Node{node})
					stack.SetJob(job)
					option := stack.Select(job.TaskGroups[0], &SelectOptions{
						AllocName: structs.AllocName(job.Name, job.TaskGroups[0].Name, 0),
					})
					if tc.placed {
						must.NotNil(t, option)
					} else {
						must.Nil(t, option)
					}
				})
			}
		})
	}
}

// dynamicWriterAlloc builds a running allocation of a synthetic job whose only
// task group requests the named host volume.
func dynamicWriterAlloc(node *structs.Node, namespace, source string, access structs.DynamicHostVolumeAccessMode, readOnly bool) *structs.Allocation {
	job := mock.Job()
	job.Namespace = namespace
	job.TaskGroups[0].Volumes = map[string]*structs.VolumeRequest{"data": {
		Name: "data", Type: structs.VolumeTypeHost, Source: source, ReadOnly: readOnly,
		AccessMode: structs.CSIVolumeAccessMode(access),
	}}
	alloc := mock.Alloc()
	alloc.Job = job
	alloc.JobID = job.ID
	alloc.Namespace = namespace
	alloc.TaskGroup = job.TaskGroups[0].Name
	alloc.NodeID = node.ID
	alloc.ClientStatus = structs.AllocClientStatusRunning
	alloc.DesiredStatus = structs.AllocDesiredStatusRun
	return alloc
}

func TestHostVolumeChecker_DynamicWriterAccounting(t *testing.T) {
	ci.Parallel(t)

	const hostPath = "/synthetic/host-path-marker"
	ssw := structs.DynamicHostVolumeAccessModeSingleNodeSingleWriter
	fs := structs.DynamicHostVolumeAttachmentModeFilesystem

	cases := []struct {
		name     string
		access   structs.DynamicHostVolumeAccessMode // request and capability
		readOnly bool
		existing func(node *structs.Node) []*structs.Allocation // in state
		planned  func(node *structs.Node) []*structs.Allocation // placed by the plan
		stopped  func(existing []*structs.Allocation) []*structs.Allocation
		// preempted names the stored allocations an earlier placement of the
		// plan preempts. The plan holds only the stubs that
		// Plan.AppendPreemptedAlloc builds.
		preempted func(existing []*structs.Allocation) []*structs.Allocation
		feasible  bool
	}{
		{
			// Wander policy: a holder is never preempted to make room for
			// another user of its volume, so a plan that preempts it for an
			// earlier placement still leaves the volume held.
			name:   "writer next to a writer that the plan preempts",
			access: ssw, existing: func(n *structs.Node) []*structs.Allocation {
				return []*structs.Allocation{dynamicWriterAlloc(n, "ns-a", "data-a", ssw, false)}
			},
			preempted: func(e []*structs.Allocation) []*structs.Allocation { return e },
		},
		{
			name:   "reader next to a writer that the plan preempts",
			access: ssw, readOnly: true, existing: func(n *structs.Node) []*structs.Allocation {
				return []*structs.Allocation{dynamicWriterAlloc(n, "ns-a", "data-a", ssw, false)}
			},
			preempted: func(e []*structs.Allocation) []*structs.Allocation { return e },
		},
		{
			name:   "reader next to a reader that the plan preempts",
			access: ssw, readOnly: true, existing: func(n *structs.Node) []*structs.Allocation {
				return []*structs.Allocation{dynamicWriterAlloc(n, "ns-a", "data-a", ssw, true)}
			},
			preempted: func(e []*structs.Allocation) []*structs.Allocation { return e },
			feasible:  true,
		},
		{
			name:   "writer next to a client-terminal writer that the plan preempts",
			access: ssw, existing: func(n *structs.Node) []*structs.Allocation {
				a := dynamicWriterAlloc(n, "ns-a", "data-a", ssw, false)
				a.ClientStatus = structs.AllocClientStatusFailed
				return []*structs.Allocation{a}
			},
			preempted: func(e []*structs.Allocation) []*structs.Allocation { return e },
			feasible:  true,
		},
		{
			name:   "writer next to a writer",
			access: ssw, existing: func(n *structs.Node) []*structs.Allocation {
				return []*structs.Allocation{dynamicWriterAlloc(n, "ns-a", "data-a", ssw, false)}
			},
		},
		{
			name:   "reader next to a writer",
			access: ssw, readOnly: true, existing: func(n *structs.Node) []*structs.Allocation {
				return []*structs.Allocation{dynamicWriterAlloc(n, "ns-a", "data-a", ssw, false)}
			},
		},
		{
			name:   "writer next to readers",
			access: ssw, existing: func(n *structs.Node) []*structs.Allocation {
				return []*structs.Allocation{dynamicWriterAlloc(n, "ns-a", "data-a", ssw, true), dynamicWriterAlloc(n, "ns-a", "data-a", ssw, true)}
			},
		},
		{
			name:   "reader next to readers",
			access: ssw, readOnly: true, existing: func(n *structs.Node) []*structs.Allocation {
				return []*structs.Allocation{dynamicWriterAlloc(n, "ns-a", "data-a", ssw, true), dynamicWriterAlloc(n, "ns-a", "data-a", ssw, true)}
			},
			feasible: true,
		},
		{
			name: "writer with no users", access: ssw,
			existing: func(n *structs.Node) []*structs.Allocation { return nil },
			feasible: true,
		},
		{
			name:   "writer placed earlier in the same plan",
			access: ssw, planned: func(n *structs.Node) []*structs.Allocation {
				return []*structs.Allocation{dynamicWriterAlloc(n, "ns-a", "data-a", ssw, false)}
			},
		},
		{
			name:   "writer next to a writer that the plan stops",
			access: ssw, existing: func(n *structs.Node) []*structs.Allocation {
				return []*structs.Allocation{dynamicWriterAlloc(n, "ns-a", "data-a", ssw, false)}
			},
			stopped:  func(e []*structs.Allocation) []*structs.Allocation { return e },
			feasible: true,
		},
		{
			name:   "writer next to a client-terminal writer",
			access: ssw, existing: func(n *structs.Node) []*structs.Allocation {
				a := dynamicWriterAlloc(n, "ns-a", "data-a", ssw, false)
				a.ClientStatus = structs.AllocClientStatusFailed
				return []*structs.Allocation{a}
			},
			feasible: true,
		},
		{
			// Wander policy: a holder is released only when the client reports
			// it terminal. Until then it may still have the volume mounted.
			name:   "writer next to a writer that is desired stop but still running",
			access: ssw, existing: func(n *structs.Node) []*structs.Allocation {
				a := dynamicWriterAlloc(n, "ns-a", "data-a", ssw, false)
				a.DesiredStatus = structs.AllocDesiredStatusStop
				return []*structs.Allocation{a}
			},
		},
		{
			name:   "writer next to a client-complete writer",
			access: ssw, existing: func(n *structs.Node) []*structs.Allocation {
				a := dynamicWriterAlloc(n, "ns-a", "data-a", ssw, false)
				a.DesiredStatus = structs.AllocDesiredStatusStop
				a.ClientStatus = structs.AllocClientStatusComplete
				return []*structs.Allocation{a}
			},
			feasible: true,
		},
		{
			name:   "writer next to a client-lost writer",
			access: ssw, existing: func(n *structs.Node) []*structs.Allocation {
				a := dynamicWriterAlloc(n, "ns-a", "data-a", ssw, false)
				a.DesiredStatus = structs.AllocDesiredStatusStop
				a.ClientStatus = structs.AllocClientStatusLost
				return []*structs.Allocation{a}
			},
			feasible: true,
		},
		{
			name:   "writer next to a writer of another namespace",
			access: ssw, existing: func(n *structs.Node) []*structs.Allocation {
				return []*structs.Allocation{dynamicWriterAlloc(n, "ns-b", "data-a", ssw, false)}
			},
			feasible: true,
		},
		{
			name:   "writer next to a writer of another source",
			access: ssw, existing: func(n *structs.Node) []*structs.Allocation {
				return []*structs.Allocation{dynamicWriterAlloc(n, "ns-a", "data-b", ssw, false)}
			},
			feasible: true,
		},
		{
			name:   "single-node-writer never conflicts",
			access: structs.DynamicHostVolumeAccessModeSingleNodeWriter, existing: func(n *structs.Node) []*structs.Allocation {
				return []*structs.Allocation{dynamicWriterAlloc(n, "ns-a", "data-a", structs.DynamicHostVolumeAccessModeSingleNodeWriter, false)}
			},
			feasible: true,
		},
		{
			name:   "single-node-multi-writer never conflicts",
			access: structs.DynamicHostVolumeAccessModeSingleNodeMultiWriter, existing: func(n *structs.Node) []*structs.Allocation {
				return []*structs.Allocation{dynamicWriterAlloc(n, "ns-a", "data-a", structs.DynamicHostVolumeAccessModeSingleNodeMultiWriter, false)}
			},
			feasible: true,
		},
		{
			name:   "single-node-reader-only never conflicts",
			access: structs.DynamicHostVolumeAccessModeSingleNodeReader, readOnly: true, existing: func(n *structs.Node) []*structs.Allocation {
				return []*structs.Allocation{dynamicWriterAlloc(n, "ns-a", "data-a", structs.DynamicHostVolumeAccessModeSingleNodeReader, true)}
			},
			feasible: true,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store, ctx := testContext(t)
			upsertTestNamespaces(t, store, "ns-a", "ns-b")
			id := uuid.Generate()
			node := dynamicHostVolumeNode(id, "data-a", hostPath)
			vol := dynamicHostVolumeRecord(node, id, "ns-a", "data-a")
			vol.RequestedCapabilities = []*structs.DynamicHostVolumeCapability{{AttachmentMode: fs, AccessMode: tc.access}}
			must.NoError(t, store.UpsertDynamicHostVolumes(1000, []*structs.DynamicHostVolume{vol}))
			must.NoError(t, store.UpsertNode(structs.MsgTypeTestSetup, 1001, node))

			var existing []*structs.Allocation
			if tc.existing != nil {
				existing = tc.existing(node)
				for _, a := range existing {
					must.NoError(t, store.UpsertJob(structs.MsgTypeTestSetup, 1002, nil, a.Job))
				}
				must.NoError(t, store.UpsertAllocs(structs.MsgTypeTestSetup, 1003, existing))
			}

			// The job being placed.
			placing := dynamicWriterAlloc(node, "ns-a", "data-a", tc.access, tc.readOnly)
			ctx.Plan().Job = placing.Job
			if tc.stopped != nil {
				for _, a := range tc.stopped(existing) {
					ctx.Plan().AppendStoppedAlloc(a, "stop", "", "")
				}
			}
			if tc.preempted != nil {
				for _, a := range tc.preempted(existing) {
					ctx.Plan().AppendPreemptedAlloc(a, uuid.Generate())
				}
			}
			if tc.planned != nil {
				for _, a := range tc.planned(node) {
					// Allocations of a plan carry no job.
					ctx.Plan().AppendAlloc(a, nil)
				}
			}

			checker := NewHostVolumeChecker(ctx)
			checker.SetNamespace("ns-a")
			checker.SetVolumes("example.group[0]", placing.Job.TaskGroups[0].Volumes)

			must.Eq(t, tc.feasible, checker.Feasible(node))
			filtered := ctx.Metrics().ConstraintFiltered
			if tc.feasible {
				must.MapLen(t, 0, filtered)
				return
			}
			must.MapLen(t, 1, filtered)
			must.MapContainsKey(t, filtered, fmt.Sprintf(FilterConstraintDynamicHostVolumeWriterTemplate, "data-a"))
			for reason := range filtered {
				must.StrNotContains(t, reason, hostPath)
				must.StrNotContains(t, reason, id)
			}
		})
	}
}

// A volume record without the single-writer capability is never checked
// against allocations, so a node with it costs no allocation lookup.
func TestHostVolumeChecker_DynamicWriterAccountingSkippedWithoutCapability(t *testing.T) {
	ci.Parallel(t)

	store, ctx := testContext(t)
	upsertTestNamespaces(t, store, "ns-a")
	id := uuid.Generate()
	node := dynamicHostVolumeNode(id, "data-a", "/synthetic/data-a")
	vol := dynamicHostVolumeRecord(node, id, "ns-a", "data-a")
	must.NoError(t, store.UpsertDynamicHostVolumes(1000, []*structs.DynamicHostVolume{vol}))

	// A counting wrapper shows the allocations are not read.
	counting := &allocsByNodeCountingContext{Context: ctx}
	checker := NewHostVolumeChecker(counting)
	checker.SetNamespace("ns-a")
	checker.SetVolumes("example.group[0]", map[string]*structs.VolumeRequest{"data": {Type: "host", Source: "data-a"}})
	must.True(t, checker.Feasible(node))
	must.Eq(t, 0, counting.calls)
}

// A failed read of the proposed allocations leaves a single-writer volume
// unproven to be free, so the node is filtered with the writer reason.
func TestHostVolumeChecker_DynamicWriterAccountingFailsClosed(t *testing.T) {
	ci.Parallel(t)

	const hostPath = "/synthetic/host-path-marker"
	store, ctx := testContext(t)
	upsertTestNamespaces(t, store, "ns-a")
	id := uuid.Generate()
	node := dynamicHostVolumeNode(id, "data-a", hostPath)
	vol := dynamicHostVolumeRecord(node, id, "ns-a", "data-a")
	vol.RequestedCapabilities = []*structs.DynamicHostVolumeCapability{{
		AttachmentMode: structs.DynamicHostVolumeAttachmentModeFilesystem,
		AccessMode:     structs.DynamicHostVolumeAccessModeSingleNodeSingleWriter,
	}}
	must.NoError(t, store.UpsertDynamicHostVolumes(1000, []*structs.DynamicHostVolume{vol}))

	failing := &allocsByNodeFailingContext{Context: ctx}
	checker := NewHostVolumeChecker(failing)
	checker.SetNamespace("ns-a")
	checker.SetVolumes("example.group[0]", map[string]*structs.VolumeRequest{"data": {
		Type: "host", Source: "data-a",
		AccessMode: structs.CSIVolumeAccessMode(structs.DynamicHostVolumeAccessModeSingleNodeSingleWriter),
	}})
	must.False(t, checker.Feasible(node))
	must.Eq(t, 1, failing.calls)
	filtered := ctx.Metrics().ConstraintFiltered
	must.MapLen(t, 1, filtered)
	must.MapContainsKey(t, filtered, fmt.Sprintf(FilterConstraintDynamicHostVolumeWriterTemplate, "data-a"))
	for reason := range filtered {
		must.StrNotContains(t, reason, hostPath)
		must.StrNotContains(t, reason, "synthetic failure")
	}
}

// allocsByNodeFailingContext makes the allocation lookup of the state fail.
type allocsByNodeFailingContext struct {
	Context
	calls int
}

func (c *allocsByNodeFailingContext) State() State {
	return &failingAllocsState{State: c.Context.State(), calls: &c.calls}
}

type failingAllocsState struct {
	State
	calls *int
}

func (s *failingAllocsState) AllocsByNode(memdb.WatchSet, string) ([]*structs.Allocation, error) {
	*s.calls++
	return nil, errors.New("synthetic failure naming /synthetic/path")
}

// allocsByNodeCountingContext counts the allocation lookups of the state.
type allocsByNodeCountingContext struct {
	Context
	calls int
}

func (c *allocsByNodeCountingContext) State() State {
	return &countingAllocsState{State: c.Context.State(), calls: &c.calls}
}

type countingAllocsState struct {
	State
	calls *int
}

func (s *countingAllocsState) AllocsByNode(ws memdb.WatchSet, nodeID string) ([]*structs.Allocation, error) {
	*s.calls++
	return s.State.AllocsByNode(ws, nodeID)
}
