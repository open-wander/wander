// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/hashicorp/go-msgpack/codec"
	"github.com/open-wander/wander/ci"
	"github.com/shoenig/test/must"
)

func uiLinks(n int) []*JobUILink {
	out := make([]*JobUILink, n)
	for i := range out {
		out[i] = &JobUILink{Label: "l", URL: "https://example.com/x"}
	}
	return out
}

func TestJobUIConfig_Validate(t *testing.T) {
	ci.Parallel(t)

	link := func(label, url string) *JobUIConfig {
		return &JobUIConfig{Links: []*JobUILink{{Label: "ok", URL: "https://ok.example"}, {Label: label, URL: url}}}
	}

	cases := []struct {
		name string
		ui   *JobUIConfig
		want string // empty means valid
	}{
		{"nil", nil, ""},
		{"empty", &JobUIConfig{}, ""},
		{"20 links", &JobUIConfig{Links: uiLinks(20)}, ""},
		{"21 links", &JobUIConfig{Links: uiLinks(21)}, "ui.link has 21"},
		{"nil link", &JobUIConfig{Links: []*JobUILink{nil}}, "ui.link[0]: missing"},
		{"empty label", link("", "https://a.example"), "ui.link[1].label"},
		{"empty url", link("x", ""), "ui.link[1].url"},
		{"javascript", link("x", "javascript:alert(1)"), "ui.link[1].url"},
		{"ftp", link("x", "ftp://x"), "ui.link[1].url"},
		{"upper case scheme", link("x", "HTTPS://Example.com"), ""},
		{"no host", link("x", "http://"), "ui.link[1].url"},
		{"relative", link("x", "/relative"), "ui.link[1].url"},
		{"unparsable", link("x", "http://[::1"), "ui.link[1].url"},
		{"description at cap", &JobUIConfig{Description: strings.Repeat("a", 65536)}, ""},
		{"description over cap", &JobUIConfig{Description: strings.Repeat("a", 65537)}, "ui.description"},
		{"label at cap", link(strings.Repeat("a", 256), "https://a.example"), ""},
		{"label over cap", link(strings.Repeat("a", 257), "https://a.example"), "ui.link[1].label"},
		{"url at cap", link("x", "https://a.example/"+strings.Repeat("a", 2048-len("https://a.example/"))), ""},
		{"url over cap", link("x", "https://a.example/"+strings.Repeat("a", 2049-len("https://a.example/"))), "ui.link[1].url"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.ui.Validate()
			if tc.want == "" {
				must.NoError(t, err)
				return
			}
			must.Error(t, err)
			must.StrContains(t, err.Error(), tc.want)
		})
	}
}

func TestJob_Validate_UI(t *testing.T) {
	ci.Parallel(t)

	job := testJob()
	must.NoError(t, job.Validate())

	job.UI = &JobUIConfig{Links: []*JobUILink{{Label: "x", URL: "javascript:alert(1)"}}}
	err := job.Validate()
	must.Error(t, err)
	must.StrContains(t, err.Error(), "ui.link[0].url")
}

func TestJobUIConfig_Copy(t *testing.T) {
	ci.Parallel(t)

	var nilUI *JobUIConfig
	must.Nil(t, nilUI.Copy())

	orig := &JobUIConfig{Description: "d", Links: []*JobUILink{{Label: "a", URL: "https://a.example"}}}
	job := &Job{UI: orig}
	cp := job.Copy().UI
	must.Eq(t, orig, cp)

	cp.Links[0].Label = "changed"
	cp.Links = append(cp.Links, &JobUILink{Label: "b"})
	must.Eq(t, "a", orig.Links[0].Label)
	must.SliceLen(t, 1, orig.Links)
}

func TestJobUIConfig_Encoding(t *testing.T) {
	ci.Parallel(t)

	job := &Job{ID: "j", UI: &JobUIConfig{
		Description: "d",
		Links:       []*JobUILink{{Label: "a", URL: "https://a.example"}},
	}}

	checkKeys := func(t *testing.T, m map[string]any) {
		ui, ok := m["Ui"].(map[string]any)
		must.True(t, ok)
		must.MapContainsKey(t, ui, "Description")
		links, ok := ui["Links"].([]any)
		must.True(t, ok)
		l, ok := links[0].(map[string]any)
		must.True(t, ok)
		must.MapContainsKey(t, l, "Label")
		must.MapContainsKey(t, l, "Url")
		must.MapNotContainsKey(t, l, "URL")
	}

	t.Run("msgpack", func(t *testing.T) {
		var buf bytes.Buffer
		must.NoError(t, codec.NewEncoder(&buf, MsgpackHandle).Encode(job))
		var out Job
		must.NoError(t, codec.NewDecoder(bytes.NewReader(buf.Bytes()), MsgpackHandle).Decode(&out))
		must.Eq(t, job.UI, out.UI)
		var m map[string]any
		must.NoError(t, codec.NewDecoder(bytes.NewReader(buf.Bytes()), MsgpackHandle).Decode(&m))
		checkKeys(t, m)
	})

	t.Run("codec json", func(t *testing.T) {
		var buf bytes.Buffer
		must.NoError(t, codec.NewEncoder(&buf, JsonHandle).Encode(job))
		var out Job
		must.NoError(t, codec.NewDecoder(bytes.NewReader(buf.Bytes()), JsonHandle).Decode(&out))
		must.Eq(t, job.UI, out.UI)
		var m map[string]any
		must.NoError(t, json.Unmarshal(buf.Bytes(), &m))
		checkKeys(t, m)
	})

	t.Run("encoding/json", func(t *testing.T) {
		b, err := json.Marshal(job)
		must.NoError(t, err)
		var out Job
		must.NoError(t, json.Unmarshal(b, &out))
		must.Eq(t, job.UI, out.UI)
		var m map[string]any
		must.NoError(t, json.Unmarshal(b, &m))
		checkKeys(t, m)
	})
}

func TestJobDiff_UI(t *testing.T) {
	ci.Parallel(t)

	a := &JobUIConfig{Description: "d", Links: []*JobUILink{{Label: "a", URL: "https://a.example"}}}
	cases := []struct {
		name     string
		old, new *JobUIConfig
		typ      DiffType
		fields   int
		links    int
	}{
		{"identical", a, a.Copy(), DiffTypeNone, 0, 0},
		{"both nil", nil, nil, DiffTypeNone, 0, 0},
		{"added", nil, a, DiffTypeAdded, 1, 1},
		{"removed", a, nil, DiffTypeDeleted, 1, 1},
		{"description edited", a, &JobUIConfig{Description: "e", Links: a.Links}, DiffTypeEdited, 1, 0},
		{"link added", a, &JobUIConfig{Description: "d", Links: append(uiLinks(0), a.Links[0], &JobUILink{Label: "b", URL: "https://b.example"})}, DiffTypeEdited, 0, 1},
		{"link removed", a, &JobUIConfig{Description: "d"}, DiffTypeEdited, 0, 1},
		{"link url edited", a, &JobUIConfig{Description: "d", Links: []*JobUILink{{Label: "a", URL: "https://z.example"}}}, DiffTypeEdited, 0, 2},
		{"nil link entry", a, &JobUIConfig{Description: "d", Links: []*JobUILink{nil}}, DiffTypeEdited, 0, 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			d, err := (&Job{UI: tc.old}).Diff(&Job{UI: tc.new}, false)
			must.NoError(t, err)
			var ui *ObjectDiff
			for _, o := range d.Objects {
				if o.Name == "UI" {
					ui = o
				}
			}
			if tc.typ == DiffTypeNone {
				must.Nil(t, ui)
				return
			}
			must.NotNil(t, ui)
			must.Eq(t, tc.typ, ui.Type)
			must.SliceLen(t, tc.fields, ui.Fields)
			must.SliceLen(t, tc.links, ui.Objects)
		})
	}
}
