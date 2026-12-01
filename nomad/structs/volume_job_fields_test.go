// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"strings"
	"sync"
	"testing"

	"github.com/open-wander/wander/ci"
	"github.com/shoenig/test/must"
)

// The type must be host or csi, whatever else the request holds, and there is
// no default: an empty type is as unrecognised as a made-up one.
func TestVolumeRequest_Validate_TypeAndSource(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name string
		req  *VolumeRequest
		// want is the whole error text; empty means valid.
		want string
	}{
		{name: "host", req: &VolumeRequest{Type: VolumeTypeHost, Source: "data-a"}},
		{
			name: "csi",
			req: &VolumeRequest{
				Type: VolumeTypeCSI, Source: "data-a",
				AccessMode: CSIVolumeAccessModeMultiNodeMultiWriter, AttachmentMode: CSIVolumeAttachmentModeFilesystem,
			},
		},
		{name: "empty type", req: &VolumeRequest{Source: "data-a"}, want: "volume has unrecognized type "},
		{name: "unknown type", req: &VolumeRequest{Type: "synthetic", Source: "data-a"}, want: "volume has unrecognized type synthetic"},
		{name: "type is case sensitive", req: &VolumeRequest{Type: "Host", Source: "data-a"}, want: "volume has unrecognized type Host"},
		{
			name: "unknown type stops before the source is checked",
			req:  &VolumeRequest{Type: "synthetic"},
			want: "volume has unrecognized type synthetic",
		},
		{
			name: "host with empty source",
			req:  &VolumeRequest{Type: VolumeTypeHost},
			want: "1 error occurred:\n\t* volume has an empty source\n\n",
		},
		{
			name: "source of spaces is not empty",
			req:  &VolumeRequest{Type: VolumeTypeHost, Source: " "},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.req.Validate(JobTypeService, 1, 0)
			if tc.want == "" {
				must.NoError(t, err)
				return
			}
			must.EqError(t, err, tc.want)
		})
	}
}

// per_alloc is refused for system and sysbatch jobs and while canaries are in
// use, and both reasons are reported together. The other job types are fine.
func TestVolumeRequest_Validate_PerAllocLimits(t *testing.T) {
	ci.Parallel(t)

	const (
		notSystem = "volume cannot be per_alloc for system or sysbatch jobs"
		canaries  = "volume cannot be per_alloc when canaries are in use"
	)

	cases := []struct {
		name     string
		jobType  string
		canaries int
		perAlloc bool
		want     []string
	}{
		{name: "service", jobType: JobTypeService, perAlloc: true},
		{name: "batch", jobType: JobTypeBatch, perAlloc: true},
		{name: "system", jobType: JobTypeSystem, perAlloc: true, want: []string{notSystem}},
		{name: "sysbatch", jobType: JobTypeSysBatch, perAlloc: true, want: []string{notSystem}},
		{name: "canaries", jobType: JobTypeService, canaries: 1, perAlloc: true, want: []string{canaries}},
		{name: "system with canaries", jobType: JobTypeSystem, canaries: 2, perAlloc: true, want: []string{notSystem, canaries}},
		{name: "system without per_alloc", jobType: JobTypeSystem},
		{name: "canaries without per_alloc", jobType: JobTypeService, canaries: 3},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := &VolumeRequest{Type: VolumeTypeHost, Source: "data-a", PerAlloc: tc.perAlloc}
			err := req.Validate(tc.jobType, 1, tc.canaries)
			if len(tc.want) == 0 {
				must.NoError(t, err)
				return
			}
			must.Error(t, err)
			for _, msg := range tc.want {
				must.StrContains(t, err.Error(), msg)
			}
			if len(tc.want) == 1 {
				other := notSystem
				if tc.want[0] == notSystem {
					other = canaries
				}
				must.StrNotContains(t, err.Error(), other)
			}
		})
	}
}

// A per_alloc request names the volume of one allocation by adding the index
// suffix to its source; any other request names the source as it is.
func TestVolumeRequest_VolumeID_PerAllocSuffix(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name     string
		perAlloc bool
		group    string
		want     string
	}{
		{name: "not per_alloc", group: "example.cache[0]", want: "data-a"},
		{name: "index zero", perAlloc: true, group: "example.cache[0]", want: "data-a[0]"},
		{name: "index twelve", perAlloc: true, group: "example.cache[12]", want: "data-a[12]"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := &VolumeRequest{Type: VolumeTypeHost, Source: "data-a", PerAlloc: tc.perAlloc}
			must.Eq(t, tc.want, req.VolumeID(tc.group))
			// The request itself is left as it was.
			must.Eq(t, "data-a", req.Source)
		})
	}
}

// Validation reads the request and nothing else, so concurrent calls on one
// request all give the same verdict.
func TestVolumeRequest_Validate_Concurrent(t *testing.T) {
	ci.Parallel(t)

	req := &VolumeRequest{
		Type: VolumeTypeHost, Source: "data-a", PerAlloc: true, Sticky: true,
		AccessMode: CSIVolumeAccessModeSingleNodeReader,
	}
	want := req.Validate(JobTypeSystem, 1, 1).Error()
	must.StrContains(t, want, "volume cannot be per_alloc and sticky at the same time")

	var wg sync.WaitGroup
	results := make([]string, 16)
	for i := range results {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i] = req.Validate(JobTypeSystem, 1, 1).Error()
		}(i)
	}
	wg.Wait()
	for _, got := range results {
		must.Eq(t, want, got)
	}
}

// A volume_mount must name a volume of its group and carry a known
// propagation mode; the empty mode is the default.
func TestTask_Validate_VolumeMounts(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name  string
		mount *VolumeMount
		want  string // empty means no volume mount error
	}{
		{name: "default mode", mount: &VolumeMount{Volume: "data", Destination: "/data"}},
		{name: "private", mount: &VolumeMount{Volume: "data", PropagationMode: VolumeMountPropagationPrivate}},
		{name: "host-to-task", mount: &VolumeMount{Volume: "data", PropagationMode: VolumeMountPropagationHostToTask}},
		{name: "bidirectional", mount: &VolumeMount{Volume: "data", PropagationMode: VolumeMountPropagationBidirectional}},
		{name: "read-only mount", mount: &VolumeMount{Volume: "data", ReadOnly: true}},
		{
			name:  "unknown mode",
			mount: &VolumeMount{Volume: "data", PropagationMode: "shared"},
			want:  `Volume Mount (0) has an invalid propagation mode: "shared"`,
		},
		{
			name:  "mode is case sensitive",
			mount: &VolumeMount{Volume: "data", PropagationMode: "Private"},
			want:  `Volume Mount (0) has an invalid propagation mode: "Private"`,
		},
		{name: "empty volume", mount: &VolumeMount{}, want: "Volume Mount (0) references an empty volume"},
		{name: "undefined volume", mount: &VolumeMount{Volume: "other"}, want: "Volume Mount (0) references undefined volume other"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tg := &TaskGroup{
				Name:    "cache",
				Volumes: map[string]*VolumeRequest{"data": {Type: VolumeTypeHost, Source: "data-a"}},
			}
			task := &Task{Name: "app", Resources: &Resources{}, VolumeMounts: []*VolumeMount{tc.mount}}
			err := task.Validate(JobTypeService, tg)

			text := ""
			if err != nil {
				text = err.Error()
			}
			if tc.want == "" {
				must.False(t, strings.Contains(text, "Volume Mount"), must.Sprintf("unexpected error: %s", text))
				return
			}
			must.StrContains(t, text, tc.want)
		})
	}
}

func TestMountPropagationModeIsValid(t *testing.T) {
	ci.Parallel(t)

	for mode, want := range map[string]bool{
		"": true, "private": true, "host-to-task": true, "bidirectional": true,
		"shared": false, "Private": false, " private": false, "rshared": false,
	} {
		must.Eq(t, want, MountPropagationModeIsValid(mode), must.Sprintf("mode %q", mode))
	}
}

// An attachment mode other than empty and file-system is refused for a host
// request, whatever the string, with the text that names it.
func TestVolumeRequest_Validate_AttachmentModeStrings(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		mode CSIVolumeAttachmentMode
		want string // empty means valid
	}{
		{mode: ""},
		{mode: CSIVolumeAttachmentModeFilesystem},
		{mode: CSIVolumeAttachmentModeBlockDevice, want: "host volumes cannot have attachment mode block-device"},
		{mode: "synthetic-mode", want: "host volumes cannot have attachment mode synthetic-mode"},
		{mode: "File-System", want: "host volumes cannot have attachment mode File-System"},
	}
	for _, tc := range cases {
		t.Run(string(tc.mode), func(t *testing.T) {
			req := &VolumeRequest{Type: VolumeTypeHost, Source: "data-a", AttachmentMode: tc.mode}
			err := req.Validate(JobTypeService, 1, 0)
			if tc.want == "" {
				must.NoError(t, err)
				return
			}
			must.EqError(t, err, "1 error occurred:\n\t* "+tc.want+"\n\n")
		})
	}
}
