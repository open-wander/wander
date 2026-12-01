// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package command

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/mitchellh/cli"
	"github.com/open-wander/wander/api"
	"github.com/open-wander/wander/ci"
	"github.com/shoenig/test/must"
)

// hvsKey is one key of the volume specification, in the HCL and the JSON form
// (which parse to the same tree), the volume it decodes to and, where the key
// has one, the fixed refusal for a value of the wrong shape.
type hvsKey struct {
	key     string
	hcl     string
	json    string
	want    *api.HostVolume
	refuse  string
	refusal string
}

func hvsKeys() []hvsKey {
	writer := &api.HostVolumeCapability{
		AccessMode: api.HostVolumeAccessModeSingleNodeWriter, AttachmentMode: api.HostVolumeAttachmentModeFilesystem,
	}
	reader := &api.HostVolumeCapability{
		AccessMode: api.HostVolumeAccessModeSingleNodeReader, AttachmentMode: api.HostVolumeAttachmentModeFilesystem,
	}
	return []hvsKey{
		{"id", `id = "vol-a"`, `"id":"vol-a"`, &api.HostVolume{ID: "vol-a"},
			`id = 5`, "id must be a string"},
		{"name", `name = "data-a"`, `"name":"data-a"`, &api.HostVolume{Name: "data-a"},
			`name = 5`, "name must be a string"},
		{"namespace", `namespace = "ns-a"`, `"namespace":"ns-a"`, &api.HostVolume{Namespace: "ns-a"},
			`namespace = 5`, "namespace must be a string"},
		// The dispatch reads the type; the decoder keeps none, so none is sent.
		{"type", `type = "host"`, `"type":"host"`, &api.HostVolume{}, "", ""},
		{"plugin_id", `plugin_id = "mkdir"`, `"plugin_id":"mkdir"`, &api.HostVolume{PluginID: "mkdir"},
			`plugin_id = 5`, "plugin_id must be a string"},
		{"node_id", `node_id = "node-a"`, `"node_id":"node-a"`, &api.HostVolume{NodeID: "node-a"},
			`node_id = 5`, "node_id must be a string"},
		{"node_pool", `node_pool = "pool-a"`, `"node_pool":"pool-a"`, &api.HostVolume{NodePool: "pool-a"},
			`node_pool = 5`, "node_pool must be a string"},
		{"host_path", `host_path = "/srv/data-a"`, `"host_path":"/srv/data-a"`, &api.HostVolume{HostPath: "/srv/data-a"},
			`host_path = 5`, "host_path must be a string"},
		{"capacity", `capacity = "3GiB"`, `"capacity":"3GiB"`, &api.HostVolume{CapacityBytes: 3 << 30},
			`capacity = "LEAKED"`, "capacity is not a valid size"},
		{"capacity_min", `capacity_min = "1GiB"`, `"capacity_min":"1GiB"`, &api.HostVolume{RequestedCapacityMinBytes: 1 << 30},
			`capacity_min = "LEAKED"`, "capacity_min is not a valid size"},
		{"capacity_max", `capacity_max = "2GiB"`, `"capacity_max":"2GiB"`, &api.HostVolume{RequestedCapacityMaxBytes: 2 << 30},
			`capacity_max = "LEAKED"`, "capacity_max is not a valid size"},
		{"parameters", "parameters {\n k1 = \"v1\"\n k2 = \"v2\"\n}", `"parameters":[{"k1":"v1","k2":"v2"}]`,
			&api.HostVolume{Parameters: map[string]string{"k1": "v1", "k2": "v2"}},
			"parameters {\n k1 = 5\n}", "parameters must be strings"},
		// Several capability blocks append, in the order given.
		{"capability",
			"capability {\n access_mode = \"single-node-writer\"\n attachment_mode = \"file-system\"\n}\n" +
				"capability {\n access_mode = \"single-node-reader-only\"\n attachment_mode = \"file-system\"\n}",
			`"capability":[{"access_mode":"single-node-writer","attachment_mode":"file-system"},` +
				`{"access_mode":"single-node-reader-only","attachment_mode":"file-system"}]`,
			&api.HostVolume{RequestedCapabilities: []*api.HostVolumeCapability{writer, reader}},
			"capability {\n bogus = \"x\"\n}", "capability has an unknown key"},
		// Several constraint blocks append; attribute, operator and value map
		// to LTarget, Operand and RTarget.
		{"constraint",
			"constraint {\n attribute = \"${meta.rack}\"\n operator = \"=\"\n value = \"r1\"\n}\n" +
				"constraint {\n attribute = \"${attr.kernel.name}\"\n operator = \"!=\"\n value = \"darwin\"\n}",
			`"constraint":[{"attribute":"${meta.rack}","operator":"=","value":"r1"},` +
				`{"attribute":"${attr.kernel.name}","operator":"!=","value":"darwin"}]`,
			&api.HostVolume{Constraints: []*api.Constraint{
				{LTarget: "${meta.rack}", Operand: "=", RTarget: "r1"},
				{LTarget: "${attr.kernel.name}", Operand: "!=", RTarget: "darwin"},
			}},
			"constraint {\n bogus = \"x\"\n}", "constraint has an unknown key"},
	}
}

// Each key of the specification decodes to its field, in both syntaxes, and
// to nothing else; a value of the wrong shape is refused with a fixed text.
func TestHostVolumeSpecFields_Keys(t *testing.T) {
	ci.Parallel(t)

	for _, tc := range hvsKeys() {
		t.Run(tc.key, func(t *testing.T) {
			t.Run("hcl", func(t *testing.T) {
				spec := "type = \"host\"\n" + tc.hcl
				if tc.key == "type" {
					spec = tc.hcl
				}
				vol, err := decodeHostSpec(t, spec)
				must.NoError(t, err)
				must.Eq(t, tc.want, vol)
			})
			t.Run("json", func(t *testing.T) {
				spec := `{"type":"host",` + tc.json + `}`
				if tc.key == "type" {
					spec = `{` + tc.json + `}`
				}
				vol, err := decodeHostSpec(t, spec)
				must.NoError(t, err)
				must.Eq(t, tc.want, vol)
			})
			if tc.refuse != "" {
				t.Run("refused", func(t *testing.T) {
					_, err := decodeHostSpec(t, "type = \"host\"\n"+tc.refuse)
					must.EqError(t, err, tc.refusal)
					must.StrNotContains(t, err.Error(), "LEAKED")
				})
			}
		})
	}
}

// A key that may be given once is refused when given twice, in both syntaxes.
func TestHostVolumeSpecFields_KeyTwice(t *testing.T) {
	ci.Parallel(t)

	for _, tc := range []struct{ key, hcl, json string }{
		{"id", "id = \"a\"\nid = \"b\"", `"id":"a","id":"b"`},
		{"name", "name = \"a\"\nname = \"b\"", `"name":"a","name":"b"`},
		{"namespace", "namespace = \"a\"\nnamespace = \"b\"", `"namespace":"a","namespace":"b"`},
		{"plugin_id", "plugin_id = \"a\"\nplugin_id = \"b\"", `"plugin_id":"a","plugin_id":"b"`},
		{"node_id", "node_id = \"a\"\nnode_id = \"b\"", `"node_id":"a","node_id":"b"`},
		{"node_pool", "node_pool = \"a\"\nnode_pool = \"b\"", `"node_pool":"a","node_pool":"b"`},
		{"host_path", "host_path = \"/a\"\nhost_path = \"/b\"", `"host_path":"/a","host_path":"/b"`},
		{"capacity", "capacity = \"1\"\ncapacity = \"2\"", `"capacity":"1","capacity":"2"`},
		{"capacity_min", "capacity_min = \"1\"\ncapacity_min = \"2\"", `"capacity_min":"1","capacity_min":"2"`},
		{"capacity_max", "capacity_max = \"1\"\ncapacity_max = \"2\"", `"capacity_max":"1","capacity_max":"2"`},
		{"parameters", "parameters {\n a = \"b\"\n}\nparameters {\n c = \"d\"\n}", `"parameters":{"a":"b"},"parameters":{"c":"d"}`},
	} {
		t.Run(tc.key, func(t *testing.T) {
			_, err := decodeHostSpec(t, "type = \"host\"\n"+tc.hcl)
			must.EqError(t, err, "volume specification gives a key twice")
			_, err = decodeHostSpec(t, `{"type":"host",`+tc.json+`}`)
			must.EqError(t, err, "volume specification gives a key twice")
		})
	}
}

// Sizes use binary and decimal suffixes, the empty string is zero, and a
// number or a malformed string is refused for each size key.
func TestHostVolumeSpecFields_Sizes(t *testing.T) {
	ci.Parallel(t)

	for _, tc := range []struct {
		in   string
		want int64
		bad  bool
	}{
		{in: "10GiB", want: 10 << 30},
		{in: "20G", want: 20_000_000_000},
		{in: "512MiB", want: 512 << 20},
		{in: "1024", want: 1024},
		{in: "", want: 0},
		{in: "ten", bad: true},
		{in: "100EiB", bad: true},
	} {
		for _, key := range []string{"capacity", "capacity_min", "capacity_max"} {
			t.Run(key+"/"+tc.in, func(t *testing.T) {
				vol, err := decodeHostSpec(t, "type = \"host\"\n"+key+" = \""+tc.in+"\"")
				if tc.bad {
					must.EqError(t, err, key+" is not a valid size")
					return
				}
				must.NoError(t, err)
				got := map[string]int64{
					"capacity": vol.CapacityBytes, "capacity_min": vol.RequestedCapacityMinBytes,
					"capacity_max": vol.RequestedCapacityMaxBytes,
				}
				must.Eq(t, tc.want, got[key])
			})
		}
	}
}

// hvsRecorder is a server that records the query namespace and the volume of
// each write, so the tests can tell what the command sent and where.
type hvsRecorder struct {
	*httptest.Server
	namespaces []string
	volumes    []*api.HostVolume
}

// runCreateAt runs volume create against the address and returns its exit code.
func runCreateAt(t *testing.T, address string, args ...string) int {
	t.Helper()
	cmd := &VolumeCreateCommand{Meta: Meta{Ui: cli.NewMockUi()}}
	return cmd.Run(append([]string{"-address=" + address}, args...))
}

func newHvsRecorder(t *testing.T) *hvsRecorder {
	t.Helper()
	r := &hvsRecorder{}
	r.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		var body api.HostVolumeCreateRequest
		must.NoError(t, json.NewDecoder(req.Body).Decode(&body))
		r.namespaces = append(r.namespaces, req.URL.Query().Get("namespace"))
		r.volumes = append(r.volumes, body.Volume)
		_ = json.NewEncoder(w).Encode(&api.HostVolumeWriteResponse{
			Volume: &api.HostVolume{ID: "vol-1", State: api.HostVolumeStateReady},
		})
	}))
	t.Cleanup(r.Close)
	return r
}

// What the commands send for the keys that have a rule of their own: the
// capacity is sent as written, no type is sent, the spec namespace is sent in
// the body and the namespace of the command in the query, and the type
// dispatch ignores case and needs a value.
func TestHostVolumeSpecFields_WhatIsSent(t *testing.T) {
	ci.Parallel(t)

	t.Run("capacity and type", func(t *testing.T) {
		f := newFakeHostVolumeServer(t)
		f.createVolume.State = api.HostVolumeStateReady
		code, _ := runCreate(t, f, "-detach", writeSpec(t, "type = \"host\"\nname = \"data-a\"\ncapacity = \"3GiB\"\n"+
			"capability {\n access_mode = \"single-node-writer\"\n attachment_mode = \"file-system\"\n}"))
		must.Eq(t, 0, code)
		must.Eq(t, int64(3<<30), f.createReq[0].Volume.CapacityBytes)
		must.Eq(t, "", f.createReq[0].Volume.Type)
	})

	t.Run("namespace of the spec and of the command", func(t *testing.T) {
		for _, tc := range []struct {
			name, spec string
			args       []string
			wantQuery  string
			wantBody   string
		}{
			{"spec only", "namespace = \"ns-spec\"", nil, "", "ns-spec"},
			{"neither", "", nil, "", ""},
			// The command does not override the spec: both are sent as given
			// and the server refuses a pair that differs.
			{"both", "namespace = \"ns-spec\"", []string{"-namespace=ns-cli"}, "ns-cli", "ns-spec"},
			{"command only", "", []string{"-namespace=ns-cli"}, "ns-cli", ""},
		} {
			t.Run(tc.name, func(t *testing.T) {
				rec := newHvsRecorder(t)
				code := runCreateAt(t, rec.URL, append(tc.args, "-detach", writeSpec(t, "type = \"host\"\nname = \"data-a\"\n"+tc.spec))...)
				must.Eq(t, 0, code)
				must.Eq(t, []string{tc.wantQuery}, rec.namespaces)
				must.Eq(t, tc.wantBody, rec.volumes[0].Namespace)
			})
		}
	})

	t.Run("type dispatch", func(t *testing.T) {
		for _, tc := range []struct {
			name, typ string
			code      int
			err       string
		}{
			{"lower", "host", 0, ""},
			{"capitals", "HOST", 0, ""},
			{"mixed", "Host", 0, ""},
			{"missing", "", 1, "Error unknown volume type: "},
			{"unknown", "bogus", 1, "Error unknown volume type: bogus"},
		} {
			t.Run(tc.name, func(t *testing.T) {
				f := newFakeHostVolumeServer(t)
				f.createVolume.State = api.HostVolumeStateReady
				spec := "name = \"data-a\""
				if tc.typ != "" {
					spec = "type = \"" + tc.typ + "\"\n" + spec
				}
				code, ui := runCreate(t, f, "-detach", writeSpec(t, spec))
				must.Eq(t, tc.code, code)
				if tc.err != "" {
					must.StrContains(t, ui.ErrorWriter.String(), tc.err)
					must.SliceEmpty(t, f.createReq)
					return
				}
				must.Len(t, 1, f.createReq)
				must.Eq(t, "", f.createReq[0].Volume.Type)
			})
		}
	})
}

// The block keys refuse a value of the wrong shape with a text that names the
// block and never the value.
func TestHostVolumeSpecFields_BlockShapes(t *testing.T) {
	ci.Parallel(t)

	for _, tc := range []struct {
		name string
		spec string
		want string
	}{
		{"capability is a string", "capability = \"LEAKED\"", "capability must be a block"},
		{"capability key twice", "capability {\n access_mode = \"a\"\n access_mode = \"b\"\n}", "capability gives a key twice"},
		{"capability value is a number", "capability {\n attachment_mode = 5\n}", "capability values must be strings"},
		{"constraint is a string", "constraint = \"LEAKED\"", "constraint must be a block"},
		{"constraint key twice", "constraint {\n value = \"a\"\n value = \"b\"\n}", "constraint gives a key twice"},
		{"constraint value is a number", "constraint {\n value = 5\n}", "constraint values must be strings"},
		{"constraint is labelled", "constraint \"LEAKED\" {\n value = \"a\"\n}", "volume specification has an unknown key"},
		{"parameters is a string", "parameters = \"LEAKED\"", "parameters must be a block"},
		{"parameters key twice", "parameters {\n a = \"b\"\n a = \"c\"\n}", "parameters gives a key twice"},
		{"parameters value is a number", "parameters {\n a = 5\n}", "parameters must be strings"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := decodeHostSpec(t, "type = \"host\"\n"+tc.spec)
			must.EqError(t, err, tc.want)
			must.StrNotContains(t, err.Error(), "LEAKED")
		})
	}
}
