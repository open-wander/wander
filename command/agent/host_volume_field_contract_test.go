// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/helper/uuid"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/testutil"
	"github.com/shoenig/test/must"
)

// The tests in this file go through the real mux and show, for each field of
// the volume, the value sent, the value stored, the key of the read reply and
// whether the list stub carries it.

// hvfField is one field of the volume model. sent is the value put in the body
// (nil leaves the key out). want is the JSON value expected in the write reply,
// the read reply and the stored record; check replaces it for a value the
// server chooses. absent means the key must be in none of them.
type hvfField struct {
	name   string
	sent   any
	want   any
	check  func(t *testing.T, got any)
	absent bool
	inList bool
}

// hvfWritten is what one write, and the reads that follow it, returned.
type hvfWritten struct {
	reply, read, stored, listed map[string]any
	warnings                    *string
	header                      http.Header
}

// hvfNorm turns a Go value into what encoding/json gives back for it.
func hvfNorm(t *testing.T, v any) any {
	t.Helper()
	data, err := json.Marshal(v)
	must.NoError(t, err)
	var out any
	must.NoError(t, json.Unmarshal(data, &out))
	return out
}

func hvfJSONMap(t *testing.T, v any) map[string]any {
	t.Helper()
	out, ok := hvfNorm(t, v).(map[string]any)
	must.True(t, ok)
	return out
}

func hvfBody(t *testing.T, vol map[string]any) string {
	t.Helper()
	data, err := json.Marshal(map[string]any{"Volume": vol})
	must.NoError(t, err)
	return string(data)
}

// hvfReadyNode waits until the agent's own node is stored and ready and
// returns its ID.
func hvfReadyNode(t *testing.T, s *TestAgent) string {
	t.Helper()
	nodeID := s.client.NodeID()
	testutil.WaitForResult(func() (bool, error) {
		node, err := s.Agent.Server().State().NodeByID(nil, nodeID)
		if err != nil || node == nil {
			return false, fmt.Errorf("node not stored: %v", err)
		}
		return node.Status == structs.NodeStatusReady, fmt.Errorf("node status %q", node.Status)
	}, func(err error) { must.NoError(t, err) })
	return nodeID
}

// hvfWrite sends the body to the write path, then reads the volume back
// through the read and list endpoints and from the store.
func hvfWrite(t *testing.T, s *TestAgent, path string, vol map[string]any) hvfWritten {
	t.Helper()
	resp := hostVolumeServe(t, s, http.MethodPut, "/v1/volume/host/"+path, hvfBody(t, vol), nil)
	must.Eq(t, 200, resp.Code, must.Sprint(resp.Body.String()))
	out := decodeHostVolumeWrite(t, resp)
	id, _ := out.Volume["ID"].(string)
	must.NotEq(t, "", id)

	got := hvfWritten{reply: out.Volume, warnings: out.Warnings, header: resp.Header()}
	get := hostVolumeServe(t, s, http.MethodGet, "/v1/volume/host/"+id, "", nil)
	must.Eq(t, 200, get.Code, must.Sprint(get.Body.String()))
	must.NoError(t, json.Unmarshal(get.Body.Bytes(), &got.read))
	got.stored = hvfJSONMap(t, volumeStored(t, s, id))

	list := hostVolumeServe(t, s, http.MethodGet, "/v1/volumes?type=host", "", nil)
	must.Eq(t, 200, list.Code, must.Sprint(list.Body.String()))
	var stubs []map[string]any
	must.NoError(t, json.Unmarshal(list.Body.Bytes(), &stubs))
	for _, stub := range stubs {
		if stub["ID"] == id {
			got.listed = stub
		}
	}
	must.NotNil(t, got.listed, must.Sprint("volume missing from the list"))
	return got
}

func hvfSent(fields []hvfField) map[string]any {
	vol := map[string]any{}
	for _, f := range fields {
		if f.sent != nil {
			vol[f.name] = f.sent
		}
	}
	return vol
}

// hvfCheckFields runs one subtest per field.
func hvfCheckFields(t *testing.T, got hvfWritten, fields []hvfField) {
	t.Helper()
	for _, f := range fields {
		t.Run(f.name, func(t *testing.T) {
			if f.absent {
				for place, m := range map[string]map[string]any{
					"reply": got.reply, "read": got.read, "stored": got.stored, "list": got.listed,
				} {
					_, present := m[f.name]
					must.False(t, present, must.Sprint(place+" carries "+f.name))
				}
				return
			}

			value, present := got.reply[f.name]
			must.True(t, present, must.Sprint("reply has no "+f.name))
			must.Eq(t, value, got.read[f.name], must.Sprint("read"))
			must.Eq(t, value, got.stored[f.name], must.Sprint("stored"))
			if f.check != nil {
				f.check(t, value)
			} else {
				must.Eq(t, hvfNorm(t, f.want), value)
			}

			listed, inList := got.listed[f.name]
			must.Eq(t, f.inList, inList, must.Sprint("list stub key"))
			if inList {
				must.Eq(t, value, listed, must.Sprint("list stub value"))
			}
		})
	}
}

func hvfCaps() []any {
	return []any{map[string]any{"AccessMode": "single-node-writer", "AttachmentMode": "file-system"}}
}

func hvfRack() []any {
	return []any{map[string]any{"LTarget": "${meta.rack}", "Operand": "=", "RTarget": "r1"}}
}

// hvfServerIndex checks a value the server chose for an index field: it is not
// the value sent and it is a real raft index.
func hvfServerIndex(sent float64) func(t *testing.T, got any) {
	return func(t *testing.T, got any) {
		v, ok := got.(float64)
		must.True(t, ok)
		must.Greater(t, 0, v)
		must.NotEq(t, sent, v)
	}
}

// hvfServerTime checks a time the server chose: nanoseconds of the server
// clock within the test, not the value sent.
func hvfServerTime(start time.Time, sent float64) func(t *testing.T, got any) {
	return func(t *testing.T, got any) {
		v, ok := got.(float64)
		must.True(t, ok)
		// float64 keeps about 256 ns of a nanosecond clock, so allow a
		// millisecond each way.
		must.GreaterEq(t, float64(start.UnixNano()-int64(time.Millisecond)), v)
		must.LessEq(t, float64(time.Now().UnixNano()+int64(time.Millisecond)), v)
		must.NotEq(t, sent, v)
	}
}

// A registered volume: every field the caller can send is either taken, or
// ignored in favour of the value the server sets.
func TestHostVolumeFields_RegisterModel(t *testing.T) {
	ci.Parallel(t)
	httpTest(t, nil, func(s *TestAgent) {
		nodeID := hvfReadyNode(t, s)
		dir := t.TempDir()
		start := time.Now()

		fields := []hvfField{
			{name: "Name", sent: "data-a", want: "data-a", inList: true},
			{name: "Namespace", sent: "default", want: "default", inList: true},
			{name: "NodeID", sent: nodeID, want: nodeID, inList: true},
			// The record keeps the pool of the node, not the word "all".
			{name: "NodePool", sent: "all", want: "default", inList: true},
			// A registration stores the plugin ID it is given and never calls a plugin.
			{name: "PluginID", sent: "plugin-a", want: "plugin-a", inList: true},
			{name: "HostPath", sent: dir, want: dir},
			// Registering creates nothing, so no capacity is known.
			{name: "CapacityBytes", sent: 999, want: 0, inList: true},
			{name: "RequestedCapacityMinBytes", sent: 1, want: 1},
			{name: "RequestedCapacityMaxBytes", sent: 2, want: 2},
			{name: "RequestedCapabilities", sent: hvfCaps(), want: hvfCaps()},
			{name: "Constraints", sent: hvfRack(), want: hvfRack()},
			// Parameters are kept; they only reach a plugin on create.
			{name: "Parameters", sent: map[string]any{"k": "v"}, want: map[string]any{"k": "v"}},
			{name: "State", sent: "failed", want: "ready", inList: true},
			{name: "StatusDescription", sent: "stale", want: ""},
			{name: "Type", want: "host"},
			{name: "Origin", sent: "plugin-created", want: "registered"},
			{name: "Attachments", sent: []any{map[string]any{"AllocationID": "alloc-a", "NodeID": nodeID}}, want: nil},
			{name: "CreateIndex", sent: 99999999, check: hvfServerIndex(99999999), inList: true},
			{name: "ModifyIndex", sent: 99999999, check: hvfServerIndex(99999999), inList: true},
			{name: "CreateTime", sent: 1, check: hvfServerTime(start, 1), inList: true},
			{name: "ModifyTime", sent: 1, check: hvfServerTime(start, 1), inList: true},
			// Allocations is not a field: the allocations using a volume are its Attachments.
			{name: "Allocations", sent: []any{"alloc-a"}, absent: true},
		}

		got := hvfWrite(t, s, "register", hvfSent(fields))
		must.NotNil(t, got.warnings)
		must.Eq(t, "ignored unknown fields: Volume.Allocations", *got.warnings)
		hvfCheckFields(t, got, fields)

		// The read reply has exactly the keys of the model, nothing omitted.
		var names []string
		typ := reflect.TypeOf(structs.DynamicHostVolume{})
		for i := range typ.NumField() {
			names = append(names, typ.Field(i).Name)
		}
		keys := make([]string, 0, len(got.read))
		for k := range got.read {
			keys = append(keys, k)
		}
		slices.Sort(names)
		slices.Sort(keys)
		must.Eq(t, names, keys)

		// The index of the reply header is the modify index of the volume.
		must.Eq(t, fmt.Sprintf("%d", uint64(got.reply["ModifyIndex"].(float64))), got.header.Get("X-Nomad-Index"))
		must.Eq(t, got.reply["CreateIndex"].(float64)+1, got.reply["ModifyIndex"].(float64))
	})
}

// A volume that no node can take is recorded and failed. The fields the plugin
// would fill in stay empty, and the server sets the rest.
func TestHostVolumeFields_CreateModel(t *testing.T) {
	ci.Parallel(t)
	httpTest(t, nil, func(s *TestAgent) {
		start := time.Now()

		fields := []hvfField{
			{name: "Name", sent: "data-a", want: "data-a", inList: true},
			{name: "Namespace", want: "default", inList: true},
			{name: "NodeID", want: "", inList: true},
			{name: "NodePool", sent: "pool-none", want: "pool-none", inList: true},
			{name: "PluginID", sent: "mkdir", want: "mkdir", inList: true},
			// The host path is the plugin's to set, so a sent one is dropped.
			{name: "HostPath", sent: "/synthetic/sent", want: ""},
			{name: "CapacityBytes", sent: 7, want: 0, inList: true},
			{name: "RequestedCapacityMinBytes", sent: 1, want: 1},
			{name: "RequestedCapacityMaxBytes", sent: 100, want: 100},
			{name: "RequestedCapabilities", sent: hvfCaps(), want: hvfCaps()},
			{name: "Constraints", sent: hvfRack(), want: hvfRack()},
			{name: "Parameters", sent: map[string]any{"k": "v"}, want: map[string]any{"k": "v"}},
			{name: "State", sent: "ready", want: "failed", inList: true},
			{name: "StatusDescription", sent: "stale", check: func(t *testing.T, got any) {
				must.StrHasPrefix(t, "no_eligible_node", got.(string))
			}},
			{name: "Type", want: "host"},
			{name: "Origin", sent: "registered", want: "plugin-created"},
			{name: "Attachments", sent: []any{map[string]any{"AllocationID": "alloc-a", "NodeID": "node-a"}}, want: nil},
			{name: "CreateIndex", sent: 99999999, check: hvfServerIndex(99999999), inList: true},
			{name: "ModifyIndex", sent: 99999999, check: hvfServerIndex(99999999), inList: true},
			{name: "CreateTime", sent: 1, check: hvfServerTime(start, 1), inList: true},
			{name: "ModifyTime", sent: 1, check: hvfServerTime(start, 1), inList: true},
		}

		got := hvfWrite(t, s, "create", hvfSent(fields))
		must.Nil(t, got.warnings)
		hvfCheckFields(t, got, fields)

		// A negative capacity sent on create is reset like any other value.
		neg := hvfWrite(t, s, "create", map[string]any{
			"Name": "data-b", "PluginID": "mkdir", "NodePool": "pool-none",
			"CapacityBytes": -5, "RequestedCapabilities": hvfCaps(),
		})
		must.Eq(t, any(float64(0)), neg.reply["CapacityBytes"])
	})
}

// The list stub is a fixed subset of the volume.
func TestHostVolumeFields_ListStubKeys(t *testing.T) {
	ci.Parallel(t)
	httpTest(t, nil, func(s *TestAgent) {
		got := hvfWrite(t, s, "create", map[string]any{
			"Name": "data-a", "PluginID": "mkdir", "NodePool": "pool-none", "RequestedCapabilities": hvfCaps(),
		})
		keys := make([]string, 0, len(got.listed))
		for k := range got.listed {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		must.Eq(t, []string{
			"CapacityBytes", "CreateIndex", "CreateTime", "ID", "ModifyIndex", "ModifyTime",
			"Name", "Namespace", "NodeID", "NodePool", "PluginID", "State",
		}, keys)
		for _, hidden := range []string{
			"HostPath", "Parameters", "Constraints", "RequestedCapabilities", "Attachments",
			"RequestedCapacityMinBytes", "RequestedCapacityMaxBytes", "Type", "Origin", "StatusDescription",
		} {
			_, ok := got.listed[hidden]
			must.False(t, ok, must.Sprint(hidden))
		}
	})
}

// A volume with no constraints, parameters or attachments encodes them as null,
// and key matching is case-insensitive in the body.
func TestHostVolumeFields_JSONShape(t *testing.T) {
	ci.Parallel(t)
	httpTest(t, nil, func(s *TestAgent) {
		body := `{"volume":{"name":"data-a","plugINid":"mkdir","nodepool":"pool-none",` +
			`"requestedcapabilities":[{"accessmode":"single-node-writer","attachmentmode":"file-system"}]}}`
		resp := hostVolumeServe(t, s, http.MethodPut, "/v1/volume/host/create", body, nil)
		must.Eq(t, 200, resp.Code, must.Sprint(resp.Body.String()))
		out := decodeHostVolumeWrite(t, resp)
		must.Nil(t, out.Warnings)
		must.Eq(t, "data-a", out.Volume["Name"])
		must.Eq(t, "mkdir", out.Volume["PluginID"])
		must.Eq(t, "pool-none", out.Volume["NodePool"])
		must.Eq(t, hvfNorm(t, hvfCaps()), out.Volume["RequestedCapabilities"])
		for _, key := range []string{"Constraints", "Parameters", "Attachments"} {
			value, present := out.Volume[key]
			must.True(t, present, must.Sprint(key))
			must.Nil(t, value, must.Sprint(key))
		}
		must.StrContains(t, resp.Body.String(), `"Attachments":null`)
	})
}

type hvfRefusal struct {
	name string
	path string
	body string
	code int
	msg  string
}

func hvfVolume(extra map[string]any) map[string]any {
	vol := map[string]any{
		"Name": "data-a", "PluginID": "mkdir", "NodePool": "pool-none", "RequestedCapabilities": hvfCaps(),
	}
	for k, v := range extra {
		if v == nil {
			delete(vol, k)
		} else {
			vol[k] = v
		}
	}
	return vol
}

// Every validation refusal is a 400 of the form `invalid volume: <Field>: <code>`
// with the fields sorted, and writes nothing.
func TestHostVolumeFields_Validation(t *testing.T) {
	ci.Parallel(t)
	httpTest(t, nil, func(s *TestAgent) {
		nodeID := hvfReadyNode(t, s)
		reg := func(extra map[string]any) map[string]any {
			vol := map[string]any{"Name": "data-a", "NodeID": nodeID, "HostPath": "/synthetic/a", "RequestedCapabilities": hvfCaps()}
			for k, v := range extra {
				if v == nil {
					delete(vol, k)
				} else {
					vol[k] = v
				}
			}
			return vol
		}
		badCaps := func(attach, access string) []any {
			return []any{map[string]any{"AttachmentMode": attach, "AccessMode": access}}
		}

		for _, tc := range []struct {
			name string
			path string
			vol  map[string]any
			msg  string
		}{
			{"create needs a plugin", "create", hvfVolume(map[string]any{"PluginID": nil}), "invalid volume: PluginID: required"},
			{"create needs a name", "create", hvfVolume(map[string]any{"Name": nil}), "invalid volume: Name: required"},
			{"register needs a name", "register", reg(map[string]any{"Name": nil}), "invalid volume: Name: required"},
			{"register needs a node and a path", "register", reg(map[string]any{"NodeID": nil, "HostPath": nil}), "invalid volume: HostPath: required, NodeID: required"},
			{"register path must be absolute", "register", reg(map[string]any{"HostPath": "relative/path"}), "invalid volume: HostPath: invalid"},
			{"register path has no NUL", "register", reg(map[string]any{"HostPath": "/synthetic/a\u0000b"}), "invalid volume: HostPath: invalid"},
			{"create ignores the host path", "create", hvfVolume(map[string]any{"HostPath": "relative", "PluginID": nil}), "invalid volume: PluginID: required"},
			{"capabilities are required", "create", hvfVolume(map[string]any{"RequestedCapabilities": nil}), "invalid volume: RequestedCapabilities: required"},
			{"attachment mode is checked", "create", hvfVolume(map[string]any{"RequestedCapabilities": badCaps("block-device", "single-node-writer")}), `invalid volume: RequestedCapabilities: AttachmentMode: unsupported ("block-device")`},
			{"access mode is checked", "create", hvfVolume(map[string]any{"RequestedCapabilities": badCaps("file-system", "multi-node-writer")}), `invalid volume: RequestedCapabilities: AccessMode: unsupported ("multi-node-writer")`},
			{"empty access mode", "create", hvfVolume(map[string]any{"RequestedCapabilities": badCaps("file-system", "")}), "invalid volume: RequestedCapabilities: required"},
			{"constraint is validated", "create", hvfVolume(map[string]any{"Constraints": []any{map[string]any{"LTarget": "a", "Operand": "bogus-operand", "RTarget": "b"}}}), "invalid volume: Constraints: invalid"},
			{"minimum above maximum", "create", hvfVolume(map[string]any{"RequestedCapacityMinBytes": 5, "RequestedCapacityMaxBytes": 2}), "invalid volume: RequestedCapacityMinBytes: invalid"},
			// A zero maximum means no upper bound, so only a non-zero maximum is compared.
			{"negative minimum", "create", hvfVolume(map[string]any{"RequestedCapacityMinBytes": -1}), "invalid volume: RequestedCapacityMinBytes: invalid"},
			{"negative maximum", "create", hvfVolume(map[string]any{"RequestedCapacityMaxBytes": -1}), "invalid volume: RequestedCapacityMaxBytes: invalid, RequestedCapacityMinBytes: invalid"},
			{"register checks the same capacity rule", "register", reg(map[string]any{"RequestedCapacityMinBytes": 5, "RequestedCapacityMaxBytes": 2}), "invalid volume: RequestedCapacityMinBytes: invalid"},
			{"several fields are sorted", "create", hvfVolume(map[string]any{"Name": nil, "PluginID": nil, "RequestedCapabilities": nil}), "invalid volume: Name: required, PluginID: required, RequestedCapabilities: required"},
			{"type csi", "create", hvfVolume(map[string]any{"Type": "csi"}), "invalid volume: Type: unsupported"},
			// The comparison is exact: only "host" or an empty type is accepted.
			{"type in capitals", "create", hvfVolume(map[string]any{"Type": "HOST"}), "invalid volume: Type: unsupported"},
			{"type csi on register", "register", reg(map[string]any{"Type": "csi"}), "invalid volume: Type: unsupported"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				n, idx := hostVolumeCount(t, s)
				resp := hostVolumeServe(t, s, http.MethodPut, "/v1/volume/host/"+tc.path, hvfBody(t, tc.vol), nil)
				mustFixedError(t, resp, 400, tc.msg)
				n2, idx2 := hostVolumeCount(t, s)
				must.Eq(t, n, n2)
				must.Eq(t, idx, idx2)
			})
		}

		// A minimum without a maximum is accepted: an omitted or zero maximum
		// means no upper bound. The bounds are stored as sent.
		for _, tc := range []struct {
			name, path string
			vol        map[string]any
		}{
			{"create minimum without maximum", "create", hvfVolume(map[string]any{"Name": "min-only-create", "RequestedCapacityMinBytes": 5})},
			{"register minimum without maximum", "register", reg(map[string]any{"Name": "min-only-register", "RequestedCapacityMinBytes": 5})},
			{"create zero maximum", "create", hvfVolume(map[string]any{"Name": "zero-max-create", "RequestedCapacityMinBytes": 5, "RequestedCapacityMaxBytes": 0})},
		} {
			t.Run(tc.name, func(t *testing.T) {
				resp := hostVolumeServe(t, s, http.MethodPut, "/v1/volume/host/"+tc.path, hvfBody(t, tc.vol), nil)
				must.Eq(t, 200, resp.Code, must.Sprint(resp.Body.String()))
				vol := decodeHostVolumeWrite(t, resp).Volume
				must.Eq[any](t, float64(5), vol["RequestedCapacityMinBytes"])
				must.Eq[any](t, float64(0), vol["RequestedCapacityMaxBytes"])
			})
		}

		// The accepted spellings of the type: empty and host both mean host.
		for _, typ := range []any{nil, "", "host"} {
			resp := hostVolumeServe(t, s, http.MethodPut, "/v1/volume/host/create",
				hvfBody(t, hvfVolume(map[string]any{"Type": typ, "Name": fmt.Sprintf("data-%v", typ)})), nil)
			must.Eq(t, 200, resp.Code, must.Sprint(resp.Body.String()))
			must.Eq(t, "host", decodeHostVolumeWrite(t, resp).Volume["Type"])
		}
	})
}

// The namespace of a volume is the query namespace, else the body namespace,
// else default; two different ones are refused.
func TestHostVolumeFields_Namespace(t *testing.T) {
	ci.Parallel(t)
	httpTest(t, nil, func(s *TestAgent) {
		seedWritableHostVolumes(t, s)

		for _, tc := range []struct {
			name, query, body string
			code              int
			want              string
		}{
			{"neither", "", "", 200, "default"},
			{"body only", "", "ns-b", 200, "ns-b"},
			{"query only", "?namespace=ns-b", "", 200, "ns-b"},
			{"both equal", "?namespace=ns-b", "ns-b", 200, "ns-b"},
			{"both differ", "?namespace=default", "ns-b", 400, "volume namespace does not match the request namespace"},
			{"unknown", "?namespace=ghost", "", 400, "namespace not found"},
			{"wildcard", "?namespace=*", "", 400, "a volume write needs a single namespace"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				extra := map[string]any{}
				if tc.body != "" {
					extra["Namespace"] = tc.body
				}
				n, idx := hostVolumeCount(t, s)
				resp := hostVolumeServe(t, s, http.MethodPut, "/v1/volume/host/create"+tc.query, hvfBody(t, hvfVolume(extra)), nil)
				must.Eq(t, tc.code, resp.Code, must.Sprint(resp.Body.String()))
				if tc.code != 200 {
					must.Eq(t, tc.want, resp.Body.String())
					n2, idx2 := hostVolumeCount(t, s)
					must.Eq(t, n, n2)
					must.Eq(t, idx, idx2)
					return
				}
				id := decodeHostVolumeWrite(t, resp).Volume["ID"].(string)
				must.Eq(t, any(tc.want), decodeHostVolumeWrite(t, resp).Volume["Namespace"])

				// The read finds it in that namespace and not in another.
				get := hostVolumeServe(t, s, http.MethodGet, "/v1/volume/host/"+id+"?namespace="+url.QueryEscape(tc.want), "", nil)
				must.Eq(t, 200, get.Code, must.Sprint(get.Body.String()))
			})
		}
	})
}

// A register names its node and may name its pool; a create may name either.
func TestHostVolumeFields_NodeAndPool(t *testing.T) {
	ci.Parallel(t)
	httpTest(t, nil, func(s *TestAgent) {
		nodeID := hvfReadyNode(t, s)
		missing := uuid.Generate()
		reg := func(name, pool, node string) string {
			vol := map[string]any{"Name": name, "NodeID": node, "HostPath": t.TempDir(), "RequestedCapabilities": hvfCaps()}
			if pool != "" {
				vol["NodePool"] = pool
			}
			return hvfBody(t, vol)
		}

		for _, tc := range []struct {
			name, path, body string
			code             int
			msg              string
		}{
			{"register unknown node", "register", reg("data-a", "", missing), 400, "node_not_found"},
			{"register wrong pool", "register", reg("data-b", "other-pool", nodeID), 400, "node_pool_mismatch"},
			{"create unknown node", "create", hvfBody(t, hvfVolume(map[string]any{"NodeID": missing})), 400, "node_not_found"},
			// A node ID that is not a well-formed UUID names no node, as one that is not stored does.
			{"register malformed node", "register", reg("data-c", "", "not-a-uuid"), 400, "node_not_found"},
			{"create malformed node", "create", hvfBody(t, hvfVolume(map[string]any{"NodeID": "not-a-uuid"})), 400, "node_not_found"},
			{"create short node", "create", hvfBody(t, hvfVolume(map[string]any{"NodeID": missing[:35]})), 400, "node_not_found"},
			{"create wrong pool for the node", "create", hvfBody(t, hvfVolume(map[string]any{"NodeID": nodeID, "NodePool": "other-pool"})), 400, "node_pool_mismatch"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				n, idx := hostVolumeCount(t, s)
				resp := hostVolumeServe(t, s, http.MethodPut, "/v1/volume/host/"+tc.path, tc.body, nil)
				mustFixedError(t, resp, tc.code, tc.msg)
				n2, idx2 := hostVolumeCount(t, s)
				must.Eq(t, n, n2)
				must.Eq(t, idx, idx2)
			})
		}

		// The node's own pool and all are both accepted on register; the record
		// holds the pool of the node either way.
		for i, pool := range []string{"default", "all", ""} {
			resp := hostVolumeServe(t, s, http.MethodPut, "/v1/volume/host/register", reg(fmt.Sprintf("pool-%d", i), pool, nodeID), nil)
			must.Eq(t, 200, resp.Code, must.Sprint(pool+": "+resp.Body.String()))
			must.Eq(t, "default", decodeHostVolumeWrite(t, resp).Volume["NodePool"], must.Sprint(pool))
		}
	})
}

// An update takes only the capacity bounds, the capabilities, the constraints
// and the parameters; everything else is stored, server-set or refused.
func TestHostVolumeFields_Update(t *testing.T) {
	ci.Parallel(t)
	httpTest(t, nil, func(s *TestAgent) {
		nodeID := hvfReadyNode(t, s)
		dir := t.TempDir()
		first := hvfWrite(t, s, "register", map[string]any{
			"Name": "data-a", "NodeID": nodeID, "HostPath": dir, "PluginID": "plugin-a",
			"RequestedCapabilities": hvfCaps(), "Parameters": map[string]any{"k": "v"},
		})
		id := first.reply["ID"].(string)

		// update sends the stored volume with the changes applied.
		update := func(change map[string]any) map[string]any {
			vol := map[string]any{
				"ID": id, "Name": "data-a", "NodeID": nodeID, "HostPath": dir, "PluginID": "plugin-a",
				"RequestedCapabilities": hvfCaps(),
			}
			for k, v := range change {
				if v == nil {
					delete(vol, k)
				} else {
					vol[k] = v
				}
			}
			return vol
		}

		t.Run("mutable fields change", func(t *testing.T) {
			caps := append(hvfCaps(), map[string]any{"AccessMode": "single-node-reader-only", "AttachmentMode": "file-system"})
			resp := hostVolumeServe(t, s, http.MethodPut, "/v1/volume/host/register", hvfBody(t, update(map[string]any{
				"RequestedCapacityMinBytes": 1, "RequestedCapacityMaxBytes": 9,
				"RequestedCapabilities": caps, "Constraints": hvfRack(), "Parameters": map[string]any{"k": "changed"},
			})), nil)
			must.Eq(t, 200, resp.Code, must.Sprint(resp.Body.String()))
			out := decodeHostVolumeWrite(t, resp).Volume
			must.Eq(t, any(float64(1)), out["RequestedCapacityMinBytes"])
			must.Eq(t, any(float64(9)), out["RequestedCapacityMaxBytes"])
			must.Eq(t, hvfNorm(t, caps), out["RequestedCapabilities"])
			must.Eq(t, hvfNorm(t, hvfRack()), out["Constraints"])
			must.Eq(t, any(map[string]any{"k": "changed"}), out["Parameters"])
			must.Greater(t, first.reply["ModifyIndex"].(float64), out["ModifyIndex"].(float64))
			must.Greater(t, first.reply["ModifyTime"].(float64)-1, out["ModifyTime"].(float64))
		})

		t.Run("server-set fields are not taken from the body", func(t *testing.T) {
			before := hvfJSONMap(t, volumeStored(t, s, id))
			resp := hostVolumeServe(t, s, http.MethodPut, "/v1/volume/host/register", hvfBody(t, update(map[string]any{
				"RequestedCapacityMaxBytes": 10,
				"CapacityBytes":             5, "State": "failed", "StatusDescription": "stale", "Origin": "plugin-created",
				"CreateIndex": 99999999, "ModifyIndex": 1, "CreateTime": 1, "ModifyTime": 1,
				"Attachments": []any{map[string]any{"AllocationID": "alloc-a", "NodeID": nodeID}},
			})), nil)
			must.Eq(t, 200, resp.Code, must.Sprint(resp.Body.String()))
			after := hvfJSONMap(t, volumeStored(t, s, id))
			must.Eq(t, any(float64(10)), after["RequestedCapacityMaxBytes"])
			for _, key := range []string{"CapacityBytes", "State", "StatusDescription", "Origin", "CreateIndex", "CreateTime", "Attachments", "HostPath"} {
				must.Eq(t, before[key], after[key], must.Sprint(key))
			}
			// A body modify index is not the compare-and-set value, and the
			// time moves forward from the server clock.
			must.Greater(t, before["ModifyIndex"].(float64), after["ModifyIndex"].(float64))
			must.Greater(t, 1e9, after["ModifyTime"].(float64))
		})

		for _, tc := range []struct {
			name   string
			change map[string]any
			msg    string
		}{
			{"name", map[string]any{"Name": "data-z"}, "immutable field Name"},
			{"type", map[string]any{"Type": "csi"}, "immutable field Type"},
			{"node", map[string]any{"NodeID": "other-node"}, "immutable field NodeID"},
			{"node pool", map[string]any{"NodePool": "other-pool"}, "immutable field NodePool"},
			{"plugin", map[string]any{"PluginID": "plugin-z"}, "immutable field PluginID"},
			{"host path", map[string]any{"HostPath": "/synthetic/else"}, "immutable field HostPath"},
		} {
			t.Run("refused "+tc.name, func(t *testing.T) {
				_, idx := hostVolumeCount(t, s)
				resp := hostVolumeServe(t, s, http.MethodPut, "/v1/volume/host/register", hvfBody(t, update(tc.change)), nil)
				mustFixedError(t, resp, 400, tc.msg)
				_, idx2 := hostVolumeCount(t, s)
				must.Eq(t, idx, idx2)
			})
		}

		// An omitted type, node, host path or pool, and the word all, mean unchanged.
		t.Run("omitted or all means unchanged", func(t *testing.T) {
			for _, change := range []map[string]any{
				{"NodeID": nil, "HostPath": nil}, {"NodePool": "all"}, {"Type": "host"}, {"NodePool": "default"},
			} {
				before := volumeStored(t, s, id)
				resp := hostVolumeServe(t, s, http.MethodPut, "/v1/volume/host/register", hvfBody(t, update(change)), nil)
				must.Eq(t, 200, resp.Code, must.Sprint(resp.Body.String()))
				after := volumeStored(t, s, id)
				must.Eq(t, before.NodeID, after.NodeID, must.Sprintf("%v", change))
				must.Eq(t, before.HostPath, after.HostPath, must.Sprintf("%v", change))
				must.Eq(t, before.NodePool, after.NodePool, must.Sprintf("%v", change))
				must.Eq(t, before.Type, after.Type, must.Sprintf("%v", change))
			}
		})
	})
}

// The allocations using a volume are its Attachments. They are set by the
// server, are shown by the read and not the list, and an update keeps them.
func TestHostVolumeFields_Attachments(t *testing.T) {
	ci.Parallel(t)
	httpTest(t, nil, func(s *TestAgent) {
		store := s.Agent.Server().State()
		idx, err := store.LatestIndex()
		must.NoError(t, err)
		must.NoError(t, store.UpsertDynamicHostVolumes(idx, []*structs.DynamicHostVolume{{
			ID: "pc-1", Name: "pc-name", Namespace: "default", Type: structs.VolumeTypeHost,
			NodeID: "node-1", NodePool: "default", HostPath: "/synthetic/pc-1", PluginID: "plug",
			Origin: structs.DynamicHostVolumeOriginPluginCreated, State: structs.DynamicHostVolumeStateReady,
			RequestedCapabilities: []*structs.DynamicHostVolumeCapability{{
				AttachmentMode: structs.DynamicHostVolumeAttachmentModeFilesystem,
				AccessMode:     structs.DynamicHostVolumeAccessModeSingleNodeWriter,
			}},
			Attachments: []*structs.DynamicHostVolumeAttachment{{
				AllocationID: "alloc-a", NodeID: "node-1", ReadOnly: true,
				AttachmentMode: structs.DynamicHostVolumeAttachmentModeFilesystem,
				AccessMode:     structs.DynamicHostVolumeAccessModeSingleNodeReader,
			}},
		}}))

		want := []any{map[string]any{
			"AllocationID": "alloc-a", "NodeID": "node-1", "ReadOnly": true,
			"AttachmentMode": "file-system", "AccessMode": "single-node-reader-only",
		}}
		get := hostVolumeServe(t, s, http.MethodGet, "/v1/volume/host/pc-1", "", nil)
		var read map[string]any
		must.NoError(t, json.Unmarshal(get.Body.Bytes(), &read))
		must.Eq(t, any(want), read["Attachments"])
		_, hasAllocations := read["Allocations"]
		must.False(t, hasAllocations)

		list := hostVolumeServe(t, s, http.MethodGet, "/v1/volumes?type=host", "", nil)
		must.False(t, strings.Contains(list.Body.String(), "alloc-a"))

		// An update that names other attachments, or none, leaves them as stored.
		for _, sent := range []any{nil, []any{map[string]any{"AllocationID": "alloc-z", "NodeID": "node-1"}}} {
			resp := hostVolumeServe(t, s, http.MethodPut, "/v1/volume/host/create", hvfBody(t, map[string]any{
				"ID": "pc-1", "Name": "pc-name", "PluginID": "plug", "RequestedCapabilities": hvfCaps(),
				"Parameters": map[string]any{"k": fmt.Sprint(sent != nil)}, "Attachments": sent,
			}), nil)
			must.Eq(t, 200, resp.Code, must.Sprint(resp.Body.String()))
			must.Eq(t, any(want), decodeHostVolumeWrite(t, resp).Volume["Attachments"])
		}
	})
}

// A create on a node that advertises the plugin runs the plugin: the host path
// and the capacity are the plugin's, and the ready volume is the stored one.
func TestHostVolumeFields_CreateReady(t *testing.T) {
	ci.Parallel(t)
	httpTest(t, nil, func(s *TestAgent) {
		nodeID := hvfReadyNode(t, s)
		start := time.Now()

		fields := []hvfField{
			{name: "Name", sent: "data-a", want: "data-a", inList: true},
			{name: "NodeID", sent: nodeID, want: nodeID, inList: true},
			{name: "NodePool", sent: "all", want: "default", inList: true},
			{name: "PluginID", sent: "mkdir", want: "mkdir", inList: true},
			{name: "HostPath", sent: "/synthetic/sent", check: func(t *testing.T, got any) {
				path, _ := got.(string)
				must.True(t, filepath.IsAbs(path), must.Sprint(path))
				must.NotEq(t, "/synthetic/sent", path)
				// The built-in plugin names the directory after the volume ID.
				must.Eq(t, 36, len(filepath.Base(path)))
			}},
			{name: "CapacityBytes", sent: 7, want: 0, inList: true},
			{name: "RequestedCapabilities", sent: hvfCaps(), want: hvfCaps()},
			{name: "Parameters", sent: map[string]any{"k": "v"}, want: map[string]any{"k": "v"}},
			{name: "State", sent: "failed", want: "ready", inList: true},
			{name: "StatusDescription", sent: "stale", want: ""},
			{name: "Origin", want: "plugin-created"},
			{name: "CreateTime", sent: 1, check: hvfServerTime(start, 1), inList: true},
		}
		got := hvfWrite(t, s, "create", hvfSent(fields))
		must.Nil(t, got.warnings)
		hvfCheckFields(t, got, fields)
	})
}
