// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"testing"

	"github.com/open-wander/wander/api"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/helper/pointer"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/shoenig/test/must"
)

// The job the HTTP layer hands to the server keeps every volume field of the
// request, and a volume_mount that leaves out its mode and read_only gets the
// private mode and false once the job is canonicalised. A volume whose type is
// empty or neither host nor csi is dropped at this conversion, so job
// validation never sees it and a volume_mount naming it fails as undefined.
func TestJobs_ApiJobToStructsJob_VolumeFields(t *testing.T) {
	ci.Parallel(t)

	apiJob := &api.Job{
		ID:   pointer.Of("fields-job"),
		Name: pointer.Of("fields-job"),
		TaskGroups: []*api.TaskGroup{{
			Name: pointer.Of("cache"),
			Volumes: map[string]*api.VolumeRequest{
				"full": {
					Name: "full", Type: "host", Source: "data-a", ReadOnly: true, Sticky: true,
					AccessMode: "single-node-reader-only", AttachmentMode: "file-system",
				},
				"spread": {Name: "spread", Type: "host", Source: "data-b", PerAlloc: true},
				"bare":   {Name: "bare"},
				"odd":    {Name: "odd", Type: "synthetic", Source: "data-c"},
			},
			Tasks: []*api.Task{{
				Name:   "app",
				Driver: "raw_exec",
				VolumeMounts: []*api.VolumeMount{
					{
						Volume: pointer.Of("full"), Destination: pointer.Of("/data"),
						ReadOnly: pointer.Of(true), PropagationMode: pointer.Of("bidirectional"),
					},
					{Volume: pointer.Of("spread"), Destination: pointer.Of("/spread")},
				},
			}},
		}},
	}
	apiJob.Canonicalize()

	got := ApiJobToStructJob(apiJob)
	vols := got.TaskGroups[0].Volumes
	must.MapLen(t, 2, vols)
	must.MapNotContainsKey(t, vols, "bare")
	must.MapNotContainsKey(t, vols, "odd")

	full := vols["full"]
	must.Eq(t, structs.VolumeTypeHost, full.Type)
	must.Eq(t, "data-a", full.Source)
	must.True(t, full.ReadOnly)
	must.True(t, full.Sticky)
	must.False(t, full.PerAlloc)
	must.Eq(t, structs.CSIVolumeAccessModeSingleNodeReader, full.AccessMode)
	must.Eq(t, structs.CSIVolumeAttachmentModeFilesystem, full.AttachmentMode)

	must.True(t, vols["spread"].PerAlloc)
	must.False(t, vols["spread"].Sticky)
	must.Eq(t, structs.CSIVolumeAccessModeUnknown, vols["spread"].AccessMode)
	must.Eq(t, structs.CSIVolumeAttachmentModeUnknown, vols["spread"].AttachmentMode)

	mounts := got.TaskGroups[0].Tasks[0].VolumeMounts
	must.Len(t, 2, mounts)
	must.Eq(t, structs.VolumeMount{
		Volume: "full", Destination: "/data", ReadOnly: true,
		PropagationMode: structs.VolumeMountPropagationBidirectional,
	}, *mounts[0])
	must.Eq(t, structs.VolumeMount{
		Volume: "spread", Destination: "/spread", ReadOnly: false,
		PropagationMode: structs.VolumeMountPropagationPrivate,
	}, *mounts[1])
}
