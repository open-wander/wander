// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"testing"

	"github.com/mitchellh/cli"
	"github.com/open-wander/wander/api"
	"github.com/open-wander/wander/ci"
	"github.com/shoenig/test/must"
)

func runStatus(t *testing.T, f *fakeHostOps, args ...string) (int, *cli.MockUi) {
	t.Helper()
	ui := cli.NewMockUi()
	cmd := &VolumeStatusCommand{Meta: Meta{Ui: ui}}
	return cmd.Run(append([]string{"-address=" + f.URL}, args...)), ui
}

func TestVolumeStatus_Host_ListSection(t *testing.T) {
	ci.Parallel(t)

	f := newFakeHostOps(t)
	f.csi = []*api.CSIVolumeListStub{{ID: "csi-vol-1", Name: "csi-a", Namespace: "default", PluginID: "p"}}
	code, ui := runStatus(t, f)
	must.Eq(t, 0, code)

	out := ui.OutputWriter.String()
	hostAt := strings.Index(out, "Dynamic Host Volumes")
	csiAt := strings.Index(out, "Container Storage Interface")
	must.Positive(t, hostAt+1)
	must.Greater(t, hostAt, csiAt, must.Sprint("host section comes first"))
	var header string
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "ID ") && strings.Contains(line, "Node Pool") {
			header = strings.Join(strings.Fields(line), " ")
		}
	}
	must.Eq(t, "ID Name Namespace Plugin ID Node ID Node Pool State", header)
	// Short IDs unless -verbose.
	must.StrContains(t, out, "aaaa1111  data-a")
	must.StrNotContains(t, out, hostIDPlugin)
	must.StrNotContains(t, out, "data-c", must.Sprint("another namespace is not listed"))
	must.StrContains(t, out, "csi-vol-1")

	// Both listings reach the server, once for each type.
	types := map[string]bool{}
	for _, c := range f.reads("/v1/volumes") {
		types[c.Query.Get("type")] = true
	}
	must.Eq(t, map[string]bool{"host": true, "csi": true}, types)
}

func TestVolumeStatus_Host_ListEmptyAndTypes(t *testing.T) {
	ci.Parallel(t)

	f := newFakeHostOps(t)
	f.vols = nil
	code, ui := runStatus(t, f)
	must.Eq(t, 0, code)
	must.StrContains(t, ui.ErrorWriter.String(), "No dynamic host volumes")
	must.StrContains(t, ui.ErrorWriter.String(), "No CSI volumes")

	f = newFakeHostOps(t)
	code, ui = runStatus(t, f, "-type", "host")
	must.Eq(t, 0, code)
	must.StrContains(t, ui.OutputWriter.String(), "Dynamic Host Volumes")
	must.StrNotContains(t, ui.OutputWriter.String(), "Container Storage Interface")
	for _, c := range f.reads("/v1/volumes") {
		must.Eq(t, "host", c.Query.Get("type"))
	}

	f = newFakeHostOps(t)
	code, ui = runStatus(t, f, "-type", "CSI")
	must.Eq(t, 0, code)
	must.StrNotContains(t, ui.OutputWriter.String(), "Dynamic Host Volumes")
	must.Len(t, 1, f.reads("/v1/volumes"))
	must.Eq(t, "csi", f.reads("/v1/volumes")[0].Query.Get("type"))
}

func TestVolumeStatus_Host_UnknownTypeRefused(t *testing.T) {
	ci.Parallel(t)

	f := newFakeHostOps(t)
	code, ui := runStatus(t, f, "-type", "LEAK-TYPE")
	must.Eq(t, 1, code)
	must.StrContains(t, ui.ErrorWriter.String(), `Volume type must be "csi" or "host"`)
	must.StrNotContains(t, ui.ErrorWriter.String(), "LEAK-TYPE")
	must.SliceEmpty(t, f.calls)
}

func TestVolumeStatus_Host_ListVerboseAndNamespaces(t *testing.T) {
	ci.Parallel(t)

	f := newFakeHostOps(t)
	code, ui := runStatus(t, f, "-type", "host", "-verbose")
	must.Eq(t, 0, code)
	must.StrContains(t, ui.OutputWriter.String(), hostIDPlugin)
	must.StrContains(t, ui.OutputWriter.String(), "node-1111")

	f = newFakeHostOps(t)
	code, ui = runStatus(t, f, "-type", "host", "-namespace", "*")
	must.Eq(t, 0, code)
	must.StrContains(t, ui.OutputWriter.String(), "data-c")
	must.StrContains(t, ui.OutputWriter.String(), "ns-c")
	must.Eq(t, "*", f.reads("/v1/volumes")[0].Query.Get("namespace"))

	f = newFakeHostOps(t)
	code, ui = runStatus(t, f, "-type", "host", "-namespace", "ns-c")
	must.Eq(t, 0, code)
	must.StrContains(t, ui.OutputWriter.String(), "data-c")
	must.StrNotContains(t, ui.OutputWriter.String(), "data-a")
}

// Plugin filtering is not supported for host volumes: the API has no plugin
// filter and the command adds no flag.
func TestVolumeStatus_Host_NoPluginFlag(t *testing.T) {
	ci.Parallel(t)

	f := newFakeHostOps(t)
	code, ui := runStatus(t, f, "-type", "host", "-plugin", "mkdir")
	must.Eq(t, 1, code)
	must.StrContains(t, ui.ErrorWriter.String(), "Error parsing arguments")
	must.SliceEmpty(t, f.calls)
}

// -node and -node-pool filter the host volume list on the server. Either one
// alone lists host volumes only.
func TestVolumeStatus_Host_NodeFilters(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name     string
		args     []string
		query    map[string]string
		shown    []string
		notShown []string
	}{
		{"node", []string{"-node", "node-1111"}, map[string]string{"node_id": "node-1111"},
			[]string{"data-a"}, []string{"data-b"}},
		{"node pool", []string{"-node-pool", "pool-b"}, map[string]string{"node_pool": "pool-b"},
			[]string{"data-b"}, []string{"data-a"}},
		{"both", []string{"-type", "host", "-node", "node-1111", "-node-pool", "pool-b"},
			map[string]string{"node_id": "node-1111", "node_pool": "pool-b"}, nil, []string{"data-a", "data-b"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newFakeHostOps(t)
			f.csi = []*api.CSIVolumeListStub{{ID: "csi-vol-1", Name: "csi-a", Namespace: "default", PluginID: "p"}}
			code, ui := runStatus(t, f, tc.args...)
			must.Eq(t, 0, code, must.Sprintf("stderr: %s", ui.ErrorWriter.String()))
			out := ui.OutputWriter.String()
			for _, s := range tc.shown {
				must.StrContains(t, out, s)
			}
			for _, s := range tc.notShown {
				must.StrNotContains(t, out, s)
			}
			must.StrNotContains(t, out, "csi-vol-1", must.Sprint("a filter lists host volumes only"))
			reads := f.reads("/v1/volumes")
			must.Len(t, 1, reads)
			must.Eq(t, "host", reads[0].Query.Get("type"))
			for k, v := range tc.query {
				must.Eq(t, v, reads[0].Query.Get(k))
			}
		})
	}
}

// The filters apply to the host volume list only.
func TestVolumeStatus_Host_NodeFiltersRefused(t *testing.T) {
	ci.Parallel(t)

	for name, args := range map[string][]string{
		"with csi":   {"-type", "csi", "-node", "node-1111"},
		"with an id": {"-node-pool", "pool-a", hostIDPlugin},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFakeHostOps(t)
			code, ui := runStatus(t, f, args...)
			must.Eq(t, 1, code)
			must.StrContains(t, ui.ErrorWriter.String(), "-node and -node-pool filter the host volume list")
			must.SliceEmpty(t, f.calls)
		})
	}
}

func TestVolumeStatus_Host_JSONAndTemplate(t *testing.T) {
	ci.Parallel(t)

	f := newFakeHostOps(t)
	code, ui := runStatus(t, f, "-type", "host", "-json")
	must.Eq(t, 0, code)
	var stubs []*api.HostVolumeStub
	must.NoError(t, json.Unmarshal(ui.OutputWriter.Bytes(), &stubs))
	must.Len(t, 2, stubs)

	code, ui = runStatus(t, f, "-type", "host", "-t", "{{len .}}")
	must.Eq(t, 0, code)
	must.Eq(t, "2\n", ui.OutputWriter.String())

	code, ui = runStatus(t, f, "-json", hostIDPlugin)
	must.Eq(t, 0, code)
	var vol api.HostVolume
	must.NoError(t, json.Unmarshal(ui.OutputWriter.Bytes(), &vol))
	must.Eq(t, hostIDPlugin, vol.ID)
}

// With -json or -t and no -type the listing stays the one document the CSI
// command always printed.
func TestVolumeStatus_Host_JSONListWithoutTypeIsCSIOnly(t *testing.T) {
	ci.Parallel(t)

	f := newFakeHostOps(t)
	f.csi = []*api.CSIVolumeListStub{{ID: "csi-vol-1", Namespace: "default"}}
	code, ui := runStatus(t, f, "-json")
	must.Eq(t, 0, code)
	var stubs []*api.CSIVolumeListStub
	must.NoError(t, json.Unmarshal(ui.OutputWriter.Bytes(), &stubs))
	must.Len(t, 1, stubs)
	for _, c := range f.reads("/v1/volumes") {
		must.Eq(t, "csi", c.Query.Get("type"))
	}
}

func TestVolumeStatus_Host_DetailByIDAndPrefix(t *testing.T) {
	ci.Parallel(t)

	for name, arg := range map[string]string{"full id": hostIDPlugin, "prefix": "aaaa1"} {
		t.Run(name, func(t *testing.T) {
			f := newFakeHostOps(t)
			code, ui := runStatus(t, f, arg)
			must.Eq(t, 0, code, must.Sprintf("stderr: %s", ui.ErrorWriter.String()))
			out := ui.OutputWriter.String()
			for _, want := range []string{
				"ID", hostIDPlugin, "data-a", "Plugin ID", "mkdir", "node-1111", "pool-a", "1.0 GiB", "ready",
				"Allocations", "alloc-11", "single-node-writer",
			} {
				must.StrContains(t, out, want)
			}
			must.StrNotContains(t, out, "Dynamic Host Volumes", must.Sprint("detail has no list banner"))

			// The volume is read in its own namespace.
			info := f.reads("/v1/volume/host/" + hostIDPlugin)
			must.Len(t, 1, info)
			must.Eq(t, "default", info[0].Query.Get("namespace"))
			// No CSI detail is read for a host match.
			must.SliceEmpty(t, f.mutations())
		})
	}
}

func TestVolumeStatus_Host_DetailShortAndVerbose(t *testing.T) {
	ci.Parallel(t)

	f := newFakeHostOps(t)
	code, ui := runStatus(t, f, "-short", hostIDPlugin)
	must.Eq(t, 0, code)
	must.StrContains(t, ui.OutputWriter.String(), "data-a")
	must.StrNotContains(t, ui.OutputWriter.String(), "Allocations")
	must.StrNotContains(t, ui.OutputWriter.String(), "alloc-11")

	code, ui = runStatus(t, f, "-verbose", hostIDPlugin)
	must.Eq(t, 0, code)
	out := ui.OutputWriter.String()
	must.StrContains(t, out, "alloc-1111-2222", must.Sprint("full allocation ID"))
	must.StrContains(t, out, "2023/11/1", must.Sprint("verbose times are yyyy/mm/dd hh:mm:ss"))

	code, ui = runStatus(t, f, hostIDPlugin)
	must.Eq(t, 0, code)
	must.StrNotContains(t, ui.OutputWriter.String(), "2023/11/1")
	must.StrContains(t, ui.OutputWriter.String(), "ago")
}

// A wildcard namespace must not leak into the read of one volume.
func TestVolumeStatus_Host_DetailUsesNamespaceOfTheVolume(t *testing.T) {
	ci.Parallel(t)

	f := newFakeHostOps(t)
	code, ui := runStatus(t, f, "-namespace", "*", hostIDOther)
	must.Eq(t, 0, code, must.Sprintf("stderr: %s", ui.ErrorWriter.String()))
	must.StrContains(t, ui.OutputWriter.String(), "data-c")
	info := f.reads("/v1/volume/host/" + hostIDOther)
	must.Len(t, 1, info)
	must.Eq(t, "ns-c", info[0].Query.Get("namespace"))
}

func TestVolumeStatus_Host_PrefixMatches(t *testing.T) {
	ci.Parallel(t)

	t.Run("ambiguous host prefix lists matches", func(t *testing.T) {
		f := newFakeHostOps(t)
		code, ui := runStatus(t, f, "aaaa")
		must.Eq(t, 1, code)
		must.StrContains(t, ui.ErrorWriter.String(), "Prefix matched multiple volumes")
		must.StrContains(t, ui.ErrorWriter.String(), hostIDPlugin)
		must.StrContains(t, ui.ErrorWriter.String(), hostIDRegistered)
		must.SliceEmpty(t, f.reads("/v1/volume/host/"+hostIDPlugin))
	})

	t.Run("no match", func(t *testing.T) {
		f := newFakeHostOps(t)
		code, ui := runStatus(t, f, "zzzz")
		must.Eq(t, 1, code)
		must.StrContains(t, ui.ErrorWriter.String(), `No volumes(s) with prefix or ID "zzzz" found`)
	})

	t.Run("exact id among several prefix matches", func(t *testing.T) {
		f := newFakeHostOps(t)
		extra := *f.vols[0]
		extra.ID = hostIDPlugin + "-longer"
		f.vols = append(f.vols, &extra)
		code, ui := runStatus(t, f, hostIDPlugin)
		must.Eq(t, 0, code, must.Sprintf("stderr: %s", ui.ErrorWriter.String()))
		must.Len(t, 1, f.reads("/v1/volume/host/"+hostIDPlugin))
	})

	t.Run("one host and one csi match are ambiguous", func(t *testing.T) {
		f := newFakeHostOps(t)
		f.csi = []*api.CSIVolumeListStub{{ID: "aaaa9999-csi", Name: "csi-a", Namespace: "default", PluginID: "p"}}
		code, ui := runStatus(t, f, "aaaa1")
		must.Eq(t, 0, code)
		must.StrContains(t, ui.OutputWriter.String(), hostIDPlugin, must.Sprint("only one host volume has the prefix"))

		code, ui = runStatus(t, f, "aaaa")
		must.Eq(t, 1, code)
		stderr := ui.ErrorWriter.String()
		must.StrContains(t, stderr, "Prefix matched multiple volumes")
		must.StrContains(t, stderr, "Dynamic Host Volumes")
		must.StrContains(t, stderr, "Container Storage Interface")
		must.StrContains(t, stderr, "aaaa9999-csi")

		// A single host and a single CSI match are ambiguous too.
		f.vols = f.vols[:1]
		before := len(f.reads("/v1/volume/host/" + hostIDPlugin))
		code, ui = runStatus(t, f, "aaaa")
		must.Eq(t, 1, code)
		must.StrContains(t, ui.ErrorWriter.String(), "aaaa9999-csi")
		must.StrContains(t, ui.ErrorWriter.String(), hostIDPlugin)
		must.Len(t, before, f.reads("/v1/volume/host/"+hostIDPlugin), must.Sprint("no detail was read"))
	})

	t.Run("csi only match is unchanged", func(t *testing.T) {
		f := newFakeHostOps(t)
		code, ui := runStatus(t, f, "-type", "csi", "zzzz")
		must.Eq(t, 1, code)
		must.StrContains(t, ui.ErrorWriter.String(), `No volumes(s) with prefix or ID "zzzz" found`)
		for _, c := range f.reads("/v1/volumes") {
			must.Eq(t, "csi", c.Query.Get("type"))
		}
	})
}

// A CSI query error, such as a token with no CSI capability, must not hide a
// host volume that matched.
func TestVolumeStatus_Host_CSIErrorDoesNotHideHostMatch(t *testing.T) {
	ci.Parallel(t)

	f := newFakeHostOps(t)
	f.csiStatus = 403
	code, ui := runStatus(t, f, hostIDPlugin)
	must.Eq(t, 1, code, must.Sprint("the query was incomplete"))
	must.StrContains(t, ui.OutputWriter.String(), "data-a")
	must.StrContains(t, ui.ErrorWriter.String(), "Error querying volumes")

	// With -type host the CSI query is not made at all.
	f = newFakeHostOps(t)
	f.csiStatus = 403
	code, ui = runStatus(t, f, "-type", "host", hostIDPlugin)
	must.Eq(t, 0, code)
	must.StrContains(t, ui.OutputWriter.String(), "data-a")
}

// The same holds the other way round: a failed host query does not hide a CSI
// match, and the exit code says the answer may be incomplete. A refusal or a
// missing endpoint is not a failure here; see the access error tests below.
func TestVolumeStatus_Host_HostErrorDoesNotHideCSIMatch(t *testing.T) {
	ci.Parallel(t)

	f := newFakeHostOps(t)
	f.hostListStatus = http.StatusInternalServerError
	f.csi = []*api.CSIVolumeListStub{{ID: "csi-vol-1", Namespace: "default"}}
	code, ui := runStatus(t, f, "csi-vol")
	must.Eq(t, 1, code)
	must.StrContains(t, ui.ErrorWriter.String(), "Error querying volumes: ")
	must.StrContains(t, ui.ErrorWriter.String(), "host list refused")
	// The CSI detail was attempted: the fake has no CSI read, so its error shows.
	must.StrContains(t, ui.ErrorWriter.String(), "Error querying volume:")

	// A plain listing still shows the CSI volumes when the host list fails.
	f.csi = []*api.CSIVolumeListStub{{ID: "csi-vol-1", Name: "csi-a", Namespace: "default", PluginID: "p"}}
	code, ui = runStatus(t, f)
	must.Eq(t, 1, code)
	must.StrContains(t, ui.OutputWriter.String(), "csi-vol-1")
}

// A token without host volume read (403) or a server without the host volume
// endpoints (404) must not change the inherited CSI listing when no type is
// asked for: the host section is left out and the output and exit code are
// those of -type csi.
func TestVolumeStatus_Host_ListAccessErrorLeavesHostOut(t *testing.T) {
	ci.Parallel(t)

	for _, status := range []int{http.StatusForbidden, http.StatusNotFound} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			f := newFakeHostOps(t)
			f.hostListStatus = status
			f.csi = []*api.CSIVolumeListStub{{ID: "csi-vol-1", Name: "csi-a", Namespace: "default", PluginID: "p"}}
			code, ui := runStatus(t, f)
			must.Eq(t, 0, code)
			out := ui.OutputWriter.String()
			must.StrContains(t, out, "Container Storage Interface")
			must.StrContains(t, out, "csi-vol-1")
			must.StrNotContains(t, out, "Dynamic Host Volumes")
			must.StrNotContains(t, ui.ErrorWriter.String(), "host list refused")
			must.StrNotContains(t, ui.ErrorWriter.String(), "Error querying volumes")

			csiCode, csiUI := runStatus(t, f, "-type", "csi")
			must.Eq(t, csiCode, code)
			must.Eq(t, csiUI.OutputWriter.String(), out)
			must.Eq(t, csiUI.ErrorWriter.String(), ui.ErrorWriter.String())
		})
	}
}

// Any other host list error is reported and makes the exit code 1, but the
// CSI section is still printed.
func TestVolumeStatus_Host_ListOtherErrorStillFails(t *testing.T) {
	ci.Parallel(t)

	f := newFakeHostOps(t)
	f.hostListStatus = http.StatusInternalServerError
	f.csi = []*api.CSIVolumeListStub{{ID: "csi-vol-1", Name: "csi-a", Namespace: "default", PluginID: "p"}}
	code, ui := runStatus(t, f)
	must.Eq(t, 1, code)
	must.StrContains(t, ui.ErrorWriter.String(), "Error querying volumes: ")
	must.StrContains(t, ui.ErrorWriter.String(), "host list refused")
	must.StrContains(t, ui.OutputWriter.String(), "Container Storage Interface")
	must.StrContains(t, ui.OutputWriter.String(), "csi-vol-1")
}

// The prefix lookup without a type follows the same rule as the listing.
func TestVolumeStatus_Host_PrefixAccessErrorLeavesHostOut(t *testing.T) {
	ci.Parallel(t)

	for _, status := range []int{http.StatusForbidden, http.StatusNotFound} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			f := newFakeHostOps(t)
			f.hostListStatus = status
			f.csiRead = true
			f.csi = []*api.CSIVolumeListStub{{ID: "csi-vol-1", Name: "csi-a", Namespace: "default", PluginID: "p"}}
			code, ui := runStatus(t, f, "csi-vol")
			must.Eq(t, 0, code)
			must.StrContains(t, ui.OutputWriter.String(), "csi-vol-1")
			must.StrNotContains(t, ui.ErrorWriter.String(), "host list refused")
			must.StrNotContains(t, ui.ErrorWriter.String(), "Error querying volumes")

			csiCode, csiUI := runStatus(t, f, "-type", "csi", "csi-vol")
			must.Eq(t, csiCode, code)
			must.Eq(t, csiUI.OutputWriter.String(), ui.OutputWriter.String())
			must.Eq(t, csiUI.ErrorWriter.String(), ui.ErrorWriter.String())

			// A prefix that matches nothing is the inherited CSI answer.
			code, ui = runStatus(t, f, "zzzz")
			must.Eq(t, 1, code)
			must.Eq(t, "No volumes(s) with prefix or ID \"zzzz\" found\n", ui.ErrorWriter.String())
		})
	}

	f := newFakeHostOps(t)
	f.hostListStatus = http.StatusInternalServerError
	f.csiRead = true
	f.csi = []*api.CSIVolumeListStub{{ID: "csi-vol-1", Name: "csi-a", Namespace: "default", PluginID: "p"}}
	code, ui := runStatus(t, f, "csi-vol")
	must.Eq(t, 1, code)
	must.StrContains(t, ui.ErrorWriter.String(), "host list refused")
	must.StrContains(t, ui.OutputWriter.String(), "csi-vol-1")
}

// With -type host every host error stays an error, a refusal included.
func TestVolumeStatus_Host_TypeHostAccessErrorFails(t *testing.T) {
	ci.Parallel(t)

	for _, status := range []int{http.StatusForbidden, http.StatusNotFound} {
		t.Run(strconv.Itoa(status), func(t *testing.T) {
			f := newFakeHostOps(t)
			f.hostListStatus = status
			code, ui := runStatus(t, f, "-type", "host")
			must.Eq(t, 1, code)
			must.StrContains(t, ui.ErrorWriter.String(), "Error querying volumes: ")
			must.StrContains(t, ui.ErrorWriter.String(), "host list refused")

			code, ui = runStatus(t, f, "-type", "host", hostIDPlugin)
			must.Eq(t, 1, code)
			must.StrContains(t, ui.ErrorWriter.String(), "host list refused")
		})
	}
}

func TestPickVolume_ExactAcrossTypes(t *testing.T) {
	ci.Parallel(t)

	host := func(id, ns string) *api.HostVolumeStub { return &api.HostVolumeStub{ID: id, Namespace: ns} }
	csi := func(id, ns string) *api.CSIVolumeListStub { return &api.CSIVolumeListStub{ID: id, Namespace: ns} }

	h1, h2, c1 := host("vol-a", "one"), host("vol-a", "two"), csi("vol-a", "one")
	longer := host("vol-a-longer", "one")

	cases := []struct {
		name     string
		hosts    []*api.HostVolumeStub
		csis     []*api.CSIVolumeListStub
		id       string
		wantHost *api.HostVolumeStub
		wantCSI  *api.CSIVolumeListStub
	}{
		{"one host", []*api.HostVolumeStub{longer}, nil, "vol", longer, nil},
		{"one csi", nil, []*api.CSIVolumeListStub{c1}, "vol", nil, c1},
		{"exact host among longer", []*api.HostVolumeStub{h1, longer}, nil, "vol-a", h1, nil},
		{"exact csi among longer host", []*api.HostVolumeStub{longer}, []*api.CSIVolumeListStub{c1}, "vol-a", nil, c1},
		{"same id in two namespaces is ambiguous", []*api.HostVolumeStub{h1, h2}, nil, "vol-a", nil, nil},
		{"same id as host and csi is ambiguous", []*api.HostVolumeStub{h1}, []*api.CSIVolumeListStub{c1}, "vol-a", nil, nil},
		{"prefix of several", []*api.HostVolumeStub{h1, longer}, nil, "vol", nil, nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			gotHost, gotCSI := pickVolume(tc.hosts, tc.csis, tc.id)
			must.Eq(t, tc.wantHost, gotHost)
			must.Eq(t, tc.wantCSI, gotCSI)
		})
	}
}

func TestVolumeStatus_Host_CSIDetailStillWorks(t *testing.T) {
	ci.Parallel(t)

	f := newFakeHostOps(t)
	f.csi = []*api.CSIVolumeListStub{{ID: "csi-vol-1", Namespace: "default"}}
	code, ui := runStatus(t, f, "csi-vol")
	// The fake has no CSI detail endpoint, so the read fails; the point is that
	// the lookup reached the CSI detail and not the host one.
	must.Eq(t, 1, code)
	must.StrContains(t, ui.ErrorWriter.String(), "Error querying volume:")
	must.SliceEmpty(t, f.reads("/v1/volume/host/csi-vol-1"))
}

func TestFormatHostVolume_Fields(t *testing.T) {
	ci.Parallel(t)

	ui := cli.NewMockUi()
	m := &Meta{Ui: ui}
	vol := newFakeHostOps(t).vols[0]

	full := m.formatHostVolume(vol, false, false)
	for _, want := range []string{"ID", "Name", "Namespace", "Plugin ID", "Node ID", "Node Pool", "Capacity", "State", "Origin", "plugin-created", "Created", "Modified", "Allocations"} {
		must.StrContains(t, full, want)
	}
	short := m.formatHostVolume(vol, false, true)
	must.StrNotContains(t, short, "Allocations")
	must.StrContains(t, short, "data-a")

	// An empty volume says so rather than printing an empty table.
	empty := *vol
	empty.Attachments = nil
	must.StrContains(t, m.formatHostVolume(&empty, false, false), "No allocations")

	// A negative capacity does not wrap.
	neg := *vol
	neg.CapacityBytes = -5
	must.StrContains(t, m.formatHostVolume(&neg, false, true), "0 B")
}

// create -verbose and status print the same detail.
func TestVolumeCreate_Host_VerboseUsesSharedFormatter(t *testing.T) {
	ci.Parallel(t)

	f := newFakeHostVolumeServer(t)
	f.createVolume.State = api.HostVolumeStatePending
	ready := hostVol(api.HostVolumeStateReady, "")
	f.states = []*api.HostVolume{ready}
	code, ui := runCreate(t, f, "-verbose", writeSpec(t, hostSpecHCL))
	must.Eq(t, 0, code)

	m := &Meta{Ui: cli.NewMockUi()}
	must.StrContains(t, ui.OutputWriter.String(), m.formatHostVolume(ready, true, false))
}

// TestVolumeStatus_Host_RealAgent runs status against a real agent.
func TestVolumeStatus_Host_RealAgent(t *testing.T) {
	ci.Parallel(t)

	_, client, url := testServer(t, true, nil)
	waitForNodes(t, client)
	nodes, _, err := client.Nodes().List(nil)
	must.NoError(t, err)

	spec := writeSpec(t, `
type      = "host"
name      = "data-a"
plugin_id = "mkdir"
node_id   = "`+nodes[0].ID+`"
host_path = "`+t.TempDir()+`"
capability {
  access_mode     = "single-node-writer"
  attachment_mode = "file-system"
}
`)
	ui := cli.NewMockUi()
	must.Eq(t, 0, (&VolumeRegisterCommand{Meta: Meta{Ui: ui}}).Run([]string{"-address=" + url, spec}))

	stubs, _, err := client.HostVolumes().List(nil, nil)
	must.NoError(t, err)
	must.Len(t, 1, stubs)
	id := stubs[0].ID

	ui = cli.NewMockUi()
	must.Eq(t, 0, (&VolumeStatusCommand{Meta: Meta{Ui: ui}}).Run([]string{"-address=" + url, "-type", "host"}))
	must.StrContains(t, ui.OutputWriter.String(), "Dynamic Host Volumes")
	must.StrContains(t, ui.OutputWriter.String(), id[:8])
	must.StrContains(t, ui.OutputWriter.String(), "data-a")

	// With no -type the host section comes first and the CSI section says so.
	ui = cli.NewMockUi()
	must.Eq(t, 0, (&VolumeStatusCommand{Meta: Meta{Ui: ui}}).Run([]string{"-address=" + url}))
	must.StrContains(t, ui.OutputWriter.String(), "Dynamic Host Volumes")
	must.StrContains(t, ui.ErrorWriter.String(), "No CSI volumes")

	ui = cli.NewMockUi()
	must.Eq(t, 0, (&VolumeStatusCommand{Meta: Meta{Ui: ui}}).Run([]string{"-address=" + url, id[:8]}), must.Sprintf("stderr: %s", ui.ErrorWriter.String()))
	out := ui.OutputWriter.String()
	must.StrContains(t, out, id)
	must.StrContains(t, out, "registered")
	must.StrContains(t, out, "No allocations")

	ui = cli.NewMockUi()
	must.Eq(t, 1, (&VolumeStatusCommand{Meta: Meta{Ui: ui}}).Run([]string{"-address=" + url, "ffffffff"}))
	must.StrContains(t, ui.ErrorWriter.String(), "No volumes(s) with prefix or ID")
}
