// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package scheduler

import (
	"strings"
	"sync"
	"testing"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/shoenig/test/must"
)

// A static host volume declares no capabilities, so the attachment mode, the
// access mode and sticky of a request do not change where it is placed: only
// the name and the read-only rule do. A volume the node lacks is filtered with
// a reason that names neither the source nor the path.
func TestHostVolumeChecker_StaticIgnoresModes(t *testing.T) {
	ci.Parallel(t)

	const hostPath = "/synthetic/static-path-marker"
	writable := &structs.ClientHostVolumeConfig{Name: "data-a", Path: hostPath}
	readOnly := &structs.ClientHostVolumeConfig{Name: "data-a", Path: hostPath, ReadOnly: true}

	cases := []struct {
		name   string
		volume *structs.ClientHostVolumeConfig
		// key is the name the node offers the volume under; empty means data-a.
		key  string
		req  *structs.VolumeRequest
		want bool
	}{
		{name: "no modes", volume: writable, req: &structs.VolumeRequest{}, want: true},
		{name: "block-device", volume: writable, req: &structs.VolumeRequest{AttachmentMode: structs.CSIVolumeAttachmentModeBlockDevice}, want: true},
		{name: "multi-node-multi-writer", volume: writable, req: &structs.VolumeRequest{AccessMode: structs.CSIVolumeAccessModeMultiNodeMultiWriter}, want: true},
		{name: "single-node-reader-only on a writable volume", volume: writable, req: &structs.VolumeRequest{AccessMode: structs.CSIVolumeAccessModeSingleNodeReader, ReadOnly: true}, want: true},
		{name: "sticky", volume: writable, req: &structs.VolumeRequest{Sticky: true}, want: true},
		{name: "node without the volume", volume: nil, req: &structs.VolumeRequest{}, want: false},
		{name: "node offers another volume", volume: writable, key: "data-b", req: &structs.VolumeRequest{}, want: false},
		{name: "read-write on a read-only volume", volume: readOnly, req: &structs.VolumeRequest{}, want: false},
		{name: "read-write on a read-only volume with modes", volume: readOnly, req: &structs.VolumeRequest{AccessMode: structs.CSIVolumeAccessModeSingleNodeWriter, AttachmentMode: structs.CSIVolumeAttachmentModeFilesystem}, want: false},
		{name: "read-only on a read-only volume", volume: readOnly, req: &structs.VolumeRequest{ReadOnly: true, AccessMode: structs.CSIVolumeAccessModeMultiNodeReader}, want: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, ctx := testContext(t)
			node := mock.Node()
			if tc.volume != nil {
				key := tc.key
				if key == "" {
					key = "data-a"
				}
				node.HostVolumes = map[string]*structs.ClientHostVolumeConfig{key: tc.volume}
			}

			req := *tc.req
			req.Type, req.Source = structs.VolumeTypeHost, "data-a"

			checker := NewHostVolumeChecker(ctx)
			checker.SetVolumes("example.group[0]", map[string]*structs.VolumeRequest{"data": &req})
			must.Eq(t, tc.want, checker.Feasible(node))

			filtered := ctx.Metrics().ConstraintFiltered
			if tc.want {
				must.MapEmpty(t, filtered)
				return
			}
			must.Eq(t, map[string]int{FilterConstraintHostVolumes: 1}, filtered)
			for reason := range filtered {
				must.False(t, strings.Contains(reason, "data-a") || strings.Contains(reason, hostPath))
			}
		})
	}
}

// A per_alloc request looks for the volume named by its source and the index
// of the allocation, never the bare source.
func TestHostVolumeChecker_StaticPerAllocName(t *testing.T) {
	ci.Parallel(t)

	_, ctx := testContext(t)
	bare := mock.Node()
	bare.HostVolumes = map[string]*structs.ClientHostVolumeConfig{"data-a": {Name: "data-a"}}
	indexed := mock.Node()
	indexed.HostVolumes = map[string]*structs.ClientHostVolumeConfig{"data-a[1]": {Name: "data-a[1]"}}

	perAlloc := map[string]*structs.VolumeRequest{"data": {Type: structs.VolumeTypeHost, Source: "data-a", PerAlloc: true}}
	plain := map[string]*structs.VolumeRequest{"data": {Type: structs.VolumeTypeHost, Source: "data-a"}}
	checker := NewHostVolumeChecker(ctx)

	checker.SetVolumes("example.group[1]", perAlloc)
	must.False(t, checker.Feasible(bare))
	must.True(t, checker.Feasible(indexed))

	checker.SetVolumes("example.group[0]", perAlloc)
	must.False(t, checker.Feasible(indexed))

	checker.SetVolumes("example.group[1]", plain)
	must.True(t, checker.Feasible(bare))
	must.False(t, checker.Feasible(indexed))
}

// The verdict of the checker depends only on its inputs, so concurrent checks
// of one node by separate checkers agree.
func TestHostVolumeChecker_StaticConcurrent(t *testing.T) {
	ci.Parallel(t)

	node := mock.Node()
	node.HostVolumes = map[string]*structs.ClientHostVolumeConfig{"data-a": {Name: "data-a", ReadOnly: true}}
	requests := map[string]*structs.VolumeRequest{
		"data": {Type: structs.VolumeTypeHost, Source: "data-a", ReadOnly: true},
	}

	results := make([]bool, 16)
	var wg sync.WaitGroup
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			_, ctx := testContext(t)
			checker := NewHostVolumeChecker(ctx)
			checker.SetVolumes("example.group[0]", requests)
			results[i] = checker.Feasible(node)
		}(i)
	}
	wg.Wait()
	for _, got := range results {
		must.True(t, got)
	}
}

// Every field of a volume request and of a volume_mount makes an in-place
// update impossible when it changes: the running allocations are replaced.
func TestTasksUpdated_VolumeFields(t *testing.T) {
	ci.Parallel(t)

	base := func() *structs.Job {
		job := mock.Job()
		job.TaskGroups[0].Volumes = map[string]*structs.VolumeRequest{
			"data": {
				Name: "data", Type: structs.VolumeTypeHost, Source: "data-a",
				AccessMode: structs.CSIVolumeAccessModeSingleNodeWriter, AttachmentMode: structs.CSIVolumeAttachmentModeFilesystem,
			},
		}
		job.TaskGroups[0].Tasks[0].VolumeMounts = []*structs.VolumeMount{
			{Volume: "data", Destination: "/data", PropagationMode: structs.VolumeMountPropagationPrivate},
		}
		return job
	}
	name := base().TaskGroups[0].Name

	must.False(t, tasksUpdated(base(), base(), name).modified)

	cases := []struct {
		field  string
		change func(*structs.Job)
	}{
		{"type", func(j *structs.Job) { j.TaskGroups[0].Volumes["data"].Type = structs.VolumeTypeCSI }},
		{"source", func(j *structs.Job) { j.TaskGroups[0].Volumes["data"].Source = "data-b" }},
		{"read_only", func(j *structs.Job) { j.TaskGroups[0].Volumes["data"].ReadOnly = true }},
		{"sticky", func(j *structs.Job) { j.TaskGroups[0].Volumes["data"].Sticky = true }},
		{"per_alloc", func(j *structs.Job) { j.TaskGroups[0].Volumes["data"].PerAlloc = true }},
		{"access_mode", func(j *structs.Job) {
			j.TaskGroups[0].Volumes["data"].AccessMode = structs.CSIVolumeAccessMode(structs.DynamicHostVolumeAccessModeSingleNodeMultiWriter)
		}},
		{"attachment_mode", func(j *structs.Job) {
			j.TaskGroups[0].Volumes["data"].AttachmentMode = structs.CSIVolumeAttachmentModeBlockDevice
		}},
		{"volume_mount volume", func(j *structs.Job) { j.TaskGroups[0].Tasks[0].VolumeMounts[0].Volume = "other" }},
		{"volume_mount destination", func(j *structs.Job) { j.TaskGroups[0].Tasks[0].VolumeMounts[0].Destination = "/other" }},
		{"volume_mount read_only", func(j *structs.Job) { j.TaskGroups[0].Tasks[0].VolumeMounts[0].ReadOnly = true }},
		{"volume_mount propagation_mode", func(j *structs.Job) {
			j.TaskGroups[0].Tasks[0].VolumeMounts[0].PropagationMode = structs.VolumeMountPropagationHostToTask
		}},
		{"volume removed", func(j *structs.Job) { j.TaskGroups[0].Volumes = nil }},
	}
	for _, tc := range cases {
		t.Run(tc.field, func(t *testing.T) {
			changed := base()
			tc.change(changed)
			must.True(t, tasksUpdated(base(), changed, name).modified)
		})
	}
}
