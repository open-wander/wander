// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package taskrunner

import (
	"context"
	"testing"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/plugins/drivers"
	"github.com/stretchr/testify/require"
)

// The client mounts a host volume by its name, its read-only flags and the
// propagation mode of the mount. The attachment mode, the access mode and
// sticky of the request do not change the mount.
func TestVolumeHook_prepareHostVolumes_IgnoresRequestModes(t *testing.T) {
	ci.Parallel(t)

	live := map[string]*structs.ClientHostVolumeConfig{
		"data-a": {Name: "data-a", Path: "/synthetic/data-a"},
	}
	want := []*drivers.MountConfig{{HostPath: "/synthetic/data-a", TaskPath: "/data", PropagationMode: "private"}}

	cases := []struct {
		name string
		edit func(*structs.VolumeRequest)
	}{
		{"no modes", func(*structs.VolumeRequest) {}},
		{"block-device", func(r *structs.VolumeRequest) { r.AttachmentMode = structs.CSIVolumeAttachmentModeBlockDevice }},
		{"file-system", func(r *structs.VolumeRequest) { r.AttachmentMode = structs.CSIVolumeAttachmentModeFilesystem }},
		{"multi-node-multi-writer", func(r *structs.VolumeRequest) { r.AccessMode = structs.CSIVolumeAccessModeMultiNodeMultiWriter }},
		{"single-node-multi-writer", func(r *structs.VolumeRequest) {
			r.AccessMode = structs.CSIVolumeAccessMode(structs.DynamicHostVolumeAccessModeSingleNodeMultiWriter)
		}},
		{"sticky", func(r *structs.VolumeRequest) { r.Sticky = true }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			hook, req := hostVolumeHookEnv(t, live, nil, nil)
			requests := hostVolumeRequests(false)
			tc.edit(requests["data"])

			mounts, err := hook.prepareHostVolumes(context.Background(), req, requests)
			require.NoError(t, err)
			require.Equal(t, want, mounts)
		})
	}
}

// A per_alloc request is mounted from the volume named by the source and the
// index of the allocation; a client that lacks that volume reports the
// suffixed name only, even when it offers the bare source.
func TestVolumeHook_prepareHostVolumes_PerAllocIndex(t *testing.T) {
	ci.Parallel(t)

	live := map[string]*structs.ClientHostVolumeConfig{
		"data-a":     {Name: "data-a", Path: "/synthetic/bare"},
		"data-a[0]":  {Name: "data-a[0]", Path: "/synthetic/zero"},
		"data-a[12]": {Name: "data-a[12]", Path: "/synthetic/twelve"},
	}

	cases := []struct {
		allocName string
		path      string
		missing   string
	}{
		{allocName: "job-a.group-a[0]", path: "/synthetic/zero"},
		{allocName: "job-a.group-a[12]", path: "/synthetic/twelve"},
		{allocName: "job-a.group-a[1]", missing: "missing data-a[1]"},
	}
	for _, tc := range cases {
		t.Run(tc.allocName, func(t *testing.T) {
			hook, req := hostVolumeHookEnv(t, live, nil, nil)
			req.Alloc.Name = tc.allocName
			hook.alloc = req.Alloc
			requests := hostVolumeRequests(false)
			requests["data"].PerAlloc = true

			mounts, err := hook.prepareHostVolumes(context.Background(), req, requests)
			if tc.missing != "" {
				require.ErrorContains(t, err, tc.missing)
				require.NotContains(t, err.Error(), "/synthetic")
				return
			}
			require.NoError(t, err)
			require.Len(t, mounts, 1)
			require.Equal(t, tc.path, mounts[0].HostPath)
		})
	}
}
