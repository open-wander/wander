package handlers

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/open-wander/wander/api"
	"github.com/open-wander/wander/ui/templates/components"
	"github.com/open-wander/wander/ui/templates/partials/serverspartials"
)

func TestServerSortOptions(t *testing.T) {
	for _, test := range []struct {
		query      string
		wantColumn string
		wantDir    string
	}{
		{wantColumn: "leader", wantDir: "desc"},
		{query: "sort=name", wantColumn: "name", wantDir: "asc"},
		{query: "sort=isLeader&desc=true", wantColumn: "leader", wantDir: "desc"},
		{query: "sort=port&dir=desc", wantColumn: "port", wantDir: "desc"},
		{query: "sort=unknown&dir=asc", wantColumn: "leader", wantDir: "desc"},
	} {
		query, err := url.ParseQuery(test.query)
		if err != nil {
			t.Fatal(err)
		}
		column, direction := serverSortOptions(query)
		if column != test.wantColumn || direction != test.wantDir {
			t.Fatalf("serverSortOptions(%q) = (%q, %q), want (%q, %q)", test.query, column, direction, test.wantColumn, test.wantDir)
		}
	}
}

func TestSortAndPaginateServers(t *testing.T) {
	servers := []serverspartials.ServerSummary{
		{Name: "server-c", Leader: false, Port: "4649"},
		{Name: "server-a", Leader: true, Port: "4647"},
		{Name: "server-b", Leader: false, Port: "4648"},
	}
	sortServers(servers, "leader", "desc")
	if servers[0].Name != "server-a" {
		t.Fatalf("leader-first sort started with %q", servers[0].Name)
	}
	sortServers(servers, "port", "asc")
	page := paginateServers(servers, 2, 2)
	if len(page) != 1 || page[0].Name != "server-c" {
		t.Fatalf("second page = %#v, want server-c", page)
	}
	if got := boundedServerPage(99, len(servers), 2); got != 2 {
		t.Fatalf("boundedServerPage = %d, want 2", got)
	}
}

func TestServerAddressAndSortedTags(t *testing.T) {
	member := &api.AgentMember{Addr: "2001:db8::1", Port: 4648, Tags: map[string]string{"port": "4647", "z": "last", "a": "first"}}
	if got := serverRPCAddress(member); got != "[2001:db8::1]:4647" {
		t.Fatalf("serverRPCAddress = %q", got)
	}
	tags := sortedServerTags(member.Tags)
	if len(tags) != 3 || tags[0].Name != "a" || tags[2].Name != "z" {
		t.Fatalf("sorted tags = %#v", tags)
	}
}

func TestServerListURLPreservesRegion(t *testing.T) {
	if got := serverListURL("region with spaces"); got != "/ui/servers?region=region+with+spaces" {
		t.Fatalf("serverListURL = %q", got)
	}
}

func TestServersListAndDetailInheritedContract(t *testing.T) {
	handler := newServersTestHandler(t, `{"ServerRegion":"global","ServerDC":"dc1","Members":[{"Name":"server-1","Addr":"127.0.0.1","Port":4648,"Status":"alive","Tags":{"build":"1.6.5","dc":"dc1","port":"4647","region":"global","wander_version":"0.3.0"}}]}`)
	render := func(target string) *httptest.ResponseRecorder {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, target, nil))
		return response
	}

	listResponse := render("/ui/servers")
	for _, expected := range []string{"Port", "Version", "4648", "0.3.0", "True"} {
		assertHTTPResponse(t, listResponse, http.StatusOK, expected)
	}

	detailResponse := render("/ui/servers/server-1")
	assertHTTPResponse(t, detailResponse, http.StatusOK, "127.0.0.1:4647")
	body := detailResponse.Body.String()
	buildIndex := strings.Index(body, ">build<")
	regionIndex := strings.Index(body, ">region<")
	if buildIndex < 0 || regionIndex < 0 || buildIndex > regionIndex || !strings.Contains(body, "data-copy-button") {
		t.Fatalf("server detail did not render sorted copyable tags: %s", body)
	}
}

func TestServersShowWanderVersion(t *testing.T) {
	for _, test := range []struct {
		name        string
		tags        string
		wantVersion string
		wantMuted   bool
	}{
		{
			name:        "wander server",
			tags:        `{"build":"1.6.5","port":"4647","wander_version":"0.3.0"}`,
			wantVersion: "0.3.0",
		},
		{
			name:        "server without wander_version",
			tags:        `{"build":"1.6.5","port":"4647"}`,
			wantVersion: components.UnknownWanderVersion,
			wantMuted:   true,
		},
		{
			name:        "empty wander_version",
			tags:        `{"build":"1.6.5","port":"4647","wander_version":""}`,
			wantVersion: components.UnknownWanderVersion,
			wantMuted:   true,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			handler := newServersTestHandler(t, `{"ServerRegion":"global","ServerDC":"dc1","Members":[{"Name":"server-1","Addr":"127.0.0.1","Port":4648,"Status":"alive","Tags":`+test.tags+`}]}`)
			render := func(target string) string {
				response := httptest.NewRecorder()
				handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, target, nil))
				if response.Code != http.StatusOK {
					t.Fatalf("%s status = %d", target, response.Code)
				}
				return response.Body.String()
			}
			muted := `title="This server does not report its Wander version">` + test.wantVersion + `</span>`

			list := render("/ui/servers")
			cell := list[strings.Index(list, "data-server-version"):]
			cell = cell[:strings.Index(cell, "</td>")]
			if !strings.Contains(cell, ">"+test.wantVersion+"</span>") {
				t.Errorf("version cell = %q, want %q", cell, test.wantVersion)
			}
			if strings.Contains(cell, "1.6.5") {
				t.Errorf("version cell shows the Nomad compatibility version: %q", cell)
			}
			if got := strings.Contains(cell, muted); got != test.wantMuted {
				t.Errorf("version cell muted = %t, want %t: %q", got, test.wantMuted, cell)
			}

			detail := render("/ui/servers/server-1")
			row := detail[strings.Index(detail, "data-server-wander-version"):]
			row = row[:strings.Index(row, "</dd>")]
			if !strings.Contains(row, "Wander version") || !strings.Contains(row, ">"+test.wantVersion+"</span>") {
				t.Errorf("detail version row = %q, want %q", row, test.wantVersion)
			}
			if got := strings.Contains(row, muted); got != test.wantMuted {
				t.Errorf("detail version muted = %t, want %t: %q", got, test.wantMuted, row)
			}
			if strings.Contains(detail, "Nomad API compatibility") {
				t.Error("server detail shows a Nomad API compatibility field")
			}
			// The raw build tag stays in the tag list because it is real data.
			if !strings.Contains(detail, ">build<") || !strings.Contains(detail, ">1.6.5<") {
				t.Error("server detail dropped the raw build tag")
			}
		})
	}
}

func TestServerSortAndEqualityUseWanderVersion(t *testing.T) {
	servers := []serverspartials.ServerSummary{
		{Name: "server-b", Version: "0.3.0"},
		{Name: "server-a", Version: components.UnknownWanderVersion},
		{Name: "server-c", Version: "0.2.0"},
	}
	sortServers(servers, "version", "asc")
	var got []string
	for _, server := range servers {
		got = append(got, server.Name)
	}
	if want := []string{"server-c", "server-b", "server-a"}; !slices.Equal(got, want) {
		t.Fatalf("version sort = %q, want %q", got, want)
	}
}

func TestServerVersionSortUsesVersionOrder(t *testing.T) {
	build := func() []serverspartials.ServerSummary {
		return []serverspartials.ServerSummary{
			{Name: "s1", Version: "0.10.0"},
			{Name: "s2", Version: components.UnknownWanderVersion},
			{Name: "s3", Version: "0.9.0"},
			{Name: "s4", Version: "0.3.0-dev"},
		}
	}
	for direction, want := range map[string][]string{
		"asc":  {"s4", "s3", "s1", "s2"},
		"desc": {"s1", "s3", "s4", "s2"},
	} {
		list := build()
		sortServers(list, "version", direction)
		var got []string
		for _, s := range list {
			got = append(got, s.Name)
		}
		if !slices.Equal(got, want) {
			t.Fatalf("%s = %q, want %q", direction, got, want)
		}
	}
}
