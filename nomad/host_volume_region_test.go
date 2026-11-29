// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package nomad

import (
	"testing"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/testutil"
	"github.com/shoenig/test/must"
)

// A call that names another region is run by a server of that region, and a
// call that names a region with no server is refused with a plain error.
func TestHostVolume_ForwardedToRegion(t *testing.T) {
	ci.Parallel(t)
	s1, cleanup1 := TestServer(t, func(c *Config) { c.Region = "region-a" })
	defer cleanup1()
	s2, cleanup2 := TestServer(t, func(c *Config) { c.Region = "region-b" })
	defer cleanup2()
	TestJoin(t, s1, s2)
	testutil.WaitForLeader(t, s1.RPC)
	testutil.WaitForLeader(t, s2.RPC)

	// The volume exists in region-b only. It has no node, so a delete of it
	// needs no client.
	vol := testHostVolume("default", "vol-b", "", "default")
	vol.Origin = structs.DynamicHostVolumeOriginPluginCreated
	vol.State = structs.DynamicHostVolumeStateFailed
	must.NoError(t, s2.State().UpsertDynamicHostVolumes(1, []*structs.DynamicHostVolume{vol}))

	// The first call also waits for region-a to learn a path to region-b.
	var list structs.HostVolumeListResponse
	testutil.WaitForResult(func() (bool, error) {
		list = structs.HostVolumeListResponse{}
		err := s1.RPC("HostVolume.List", &structs.HostVolumeListRequest{
			QueryOptions: structs.QueryOptions{Region: "region-b", Namespace: structs.DefaultNamespace}}, &list)
		return err == nil, err
	}, func(err error) { must.NoError(t, err) })
	must.Eq(t, []string{"default/vol-b"}, hostVolumeIDs(list.Volumes))

	var local structs.HostVolumeListResponse
	must.NoError(t, s1.RPC("HostVolume.List", &structs.HostVolumeListRequest{
		QueryOptions: structs.QueryOptions{Region: "region-a", Namespace: structs.DefaultNamespace}}, &local))
	must.Len(t, 0, local.Volumes)

	var got structs.HostVolumeGetResponse
	must.NoError(t, s1.RPC("HostVolume.Get", &structs.HostVolumeGetRequest{ID: "vol-b",
		QueryOptions: structs.QueryOptions{Region: "region-b", Namespace: structs.DefaultNamespace}}, &got))
	must.NotNil(t, got.Volume)
	must.Eq(t, "vol-b", got.Volume.ID)

	// A create lands in the region it names and in no other.
	var created structs.HostVolumeCreateResponse
	must.NoError(t, s1.RPC("HostVolume.Create", &structs.HostVolumeCreateRequest{
		Volume: &structs.DynamicHostVolume{Name: "data-a", PluginID: "mkdir", NodePool: "pool-none",
			RequestedCapabilities: []*structs.DynamicHostVolumeCapability{{
				AttachmentMode: structs.DynamicHostVolumeAttachmentModeFilesystem,
				AccessMode:     structs.DynamicHostVolumeAccessModeSingleNodeWriter}}},
		WriteRequest: structs.WriteRequest{Region: "region-b", Namespace: structs.DefaultNamespace}}, &created))
	must.NotNil(t, created.Volume)
	remote, err := s2.State().DynamicHostVolumeByID(nil, "default", created.Volume.ID)
	must.NoError(t, err)
	must.NotNil(t, remote)
	here, err := s1.State().DynamicHostVolumeByID(nil, "default", created.Volume.ID)
	must.NoError(t, err)
	must.Nil(t, here)

	// A delete removes the volume of the region it names.
	var deleted structs.HostVolumeDeleteResponse
	must.NoError(t, s1.RPC("HostVolume.Delete", &structs.HostVolumeDeleteRequest{VolumeID: "vol-b",
		WriteRequest: structs.WriteRequest{Region: "region-b", Namespace: structs.DefaultNamespace}}, &deleted))
	gone, err := s2.State().DynamicHostVolumeByID(nil, "default", "vol-b")
	must.NoError(t, err)
	must.Nil(t, gone)

	// A region with no server is refused, and the error carries no code.
	err = s1.RPC("HostVolume.List", &structs.HostVolumeListRequest{
		QueryOptions: structs.QueryOptions{Region: "region-none", Namespace: structs.DefaultNamespace}}, &local)
	must.ErrorContains(t, err, "No path to region")
	_, _, coded := structs.CodeFromRPCCodedErr(err)
	must.False(t, coded)
}
