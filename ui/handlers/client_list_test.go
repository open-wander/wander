package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/open-wander/wander/api"
	"github.com/open-wander/wander/ui/templates/components"
	"github.com/open-wander/wander/ui/templates/partials/clientspartials"
)

func TestClientListKeepsRowsWhenAllocationSummaryFails(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/nodes" {
			_ = json.NewEncoder(w).Encode([]*api.NodeListStub{{ID: "node-1", Name: "worker", Status: "ready"}})
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer backend.Close()

	clientsList := getTestClientsList(t, backend.URL)
	if len(clientsList) != 1 || clientsList[0].AllocationsAvailable || clientsList[0].ResourcesAvailable {
		t.Fatalf("partial allocation failure = %#v", clientsList)
	}
}

func TestClientListDistinguishesEmptyDeniedAndUnavailable(t *testing.T) {
	assertClientListState(t, http.StatusOK, http.StatusOK, "No clients found")
	assertClientListState(t, http.StatusForbidden, http.StatusForbidden, "Access Denied")
	assertClientListState(t, http.StatusServiceUnavailable, http.StatusServiceUnavailable, "Cluster Unavailable")
}

func TestClientListPaginationRendersOnlyTablePartial(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte("[]"))
	}))
	defer backend.Close()

	request := httptest.NewRequest(http.MethodGet, "/ui/clients?page=2", nil)
	request.Header.Set("HX-Request", "true")
	request.Header.Set("HX-Target", "clients-table-container")
	response := httptest.NewRecorder()
	NewClientsHandler(newJobsTestHandler(t, backend.URL)).ServeHTTP(response, request)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d; body: %s", response.Code, response.Body.String())
	}
	body := response.Body.String()
	if !strings.Contains(body, "No clients found") || strings.Contains(body, "<h1") {
		t.Fatalf("pagination response is not table-only: %s", body)
	}
}

func assertClientListState(t *testing.T, backendCode, wantCode int, wantText string) {
	t.Helper()
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/nodes" {
			w.WriteHeader(backendCode)
			if backendCode == http.StatusOK {
				_, _ = w.Write([]byte("[]"))
			}
			return
		}
		_, _ = w.Write([]byte("[]"))
	}))
	defer backend.Close()

	handler := NewClientsHandler(newJobsTestHandler(t, backend.URL))
	request := httptest.NewRequest(http.MethodGet, "/ui/clients", nil)
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != wantCode {
		t.Fatalf("status = %d, want %d; body: %s", response.Code, wantCode, response.Body.String())
	}
	if !containsBodyText(response.Body.String(), wantText) {
		t.Fatalf("body does not contain %q: %s", wantText, response.Body.String())
	}
}

func containsBodyText(body, text string) bool {
	return strings.Contains(body, text)
}

func TestClientListComposesFilters(t *testing.T) {
	handler := &ClientsHandler{}
	clientsList := clientListFixtures()

	filtered := handler.applyFilters(clientsList, clientspartials.ClientFilters{
		Status: "ready", Datacenter: "dc1", NodePool: "batch", NodeClass: "gpu",
		Version: "0.3.0", Volume: "models", Search: "worker",
	})
	if len(filtered) != 1 || filtered[0].ID != "node-b" {
		t.Fatalf("filtered clients = %#v, want node-b", filtered)
	}

	options := handler.extractFilterOptions(clientsList)
	if len(options.NodePools) != 2 || len(options.Versions) != 2 || len(options.Volumes) != 2 {
		t.Fatalf("incomplete filter options: %#v", options)
	}
}

func TestClientListSortAndPaginationAreDeterministic(t *testing.T) {
	handler := &ClientsHandler{}
	clientsList := clientListFixtures()
	clientsList = append(clientsList, clientspartials.ClientSummary{ID: "node-c", Name: "alpha", Allocations: 1})

	handler.sortClients(clientsList, "name", "asc")
	if clientsList[0].ID != "node-a" || clientsList[1].ID != "node-c" {
		t.Fatalf("name sort = %#v", clientsList)
	}
	page := paginateClients(clientsList, 2, 2)
	if len(page) != 1 || page[0].ID != "node-b" {
		t.Fatalf("second page = %#v", page)
	}

	handler.sortClients(clientsList, "allocations", "desc")
	if clientsList[0].ID != "node-b" {
		t.Fatalf("allocation sort = %#v", clientsList)
	}
}

func TestClientListShowsWanderVersion(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/v1/nodes" {
			_ = json.NewEncoder(w).Encode([]*api.NodeListStub{
				{ID: "node-new", Name: "current", Status: "ready", Version: "1.6.5", WanderVersion: "0.3.0-dev"},
				{ID: "node-old", Name: "older", Status: "ready", Version: "1.6.5"},
			})
			return
		}
		_, _ = w.Write([]byte("[]"))
	}))
	defer backend.Close()

	clientsList := getTestClientsList(t, backend.URL)
	got := map[string]string{}
	for _, client := range clientsList {
		got[client.ID] = client.Version
	}
	want := map[string]string{"node-new": "0.3.0-dev", "node-old": components.UnknownWanderVersion}
	for id, version := range want {
		if got[id] != version {
			t.Errorf("client %s version = %q, want %q", id, got[id], version)
		}
	}

	response := httptest.NewRecorder()
	NewClientsHandler(newJobsTestHandler(t, backend.URL)).ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/ui/clients", nil))
	body := response.Body.String()
	for _, text := range []string{">0.3.0-dev<", ">unknown<", `<option value="unknown"`} {
		if !strings.Contains(body, text) {
			t.Errorf("client list does not contain %q", text)
		}
	}
	if strings.Contains(body, ">1.6.5<") {
		t.Error("client list shows the Nomad compatibility version")
	}
}

func TestClientListUnknownVersionFiltersSearchesAndSorts(t *testing.T) {
	handler := &ClientsHandler{}
	clientsList := []clientspartials.ClientSummary{
		{ID: "node-a", Name: "alpha", Version: "0.3.0"},
		{ID: "node-b", Name: "beta", Version: components.UnknownWanderVersion},
		{ID: "node-c", Name: "gamma", Version: "0.3.1-dev"},
	}

	options := handler.extractFilterOptions(clientsList)
	if strings.Join(options.Versions, ",") != "0.3.0,0.3.1-dev,unknown" {
		t.Errorf("version options = %v", options.Versions)
	}

	for _, test := range []struct {
		name    string
		filters clientspartials.ClientFilters
		wantIDs string
	}{
		{name: "filter unknown", filters: clientspartials.ClientFilters{Version: "unknown"}, wantIDs: "node-b"},
		{name: "filter release", filters: clientspartials.ClientFilters{Version: "0.3.0"}, wantIDs: "node-a"},
		{name: "search unknown", filters: clientspartials.ClientFilters{Search: "unknown"}, wantIDs: "node-b"},
		{name: "search prerelease", filters: clientspartials.ClientFilters{Search: "-dev"}, wantIDs: "node-c"},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := clientIDs(handler.applyFilters(clientsList, test.filters)); got != test.wantIDs {
				t.Errorf("filtered IDs = %q, want %q", got, test.wantIDs)
			}
		})
	}

	handler.sortClients(clientsList, "version", "asc")
	if got := clientIDs(clientsList); got != "node-a,node-c,node-b" {
		t.Errorf("ascending version sort = %q", got)
	}
	handler.sortClients(clientsList, "version", "desc")
	if got := clientIDs(clientsList); got != "node-c,node-a,node-b" {
		t.Errorf("descending version sort = %q", got)
	}
}

func getTestClientsList(t *testing.T, backendURL string) []clientspartials.ClientSummary {
	t.Helper()
	request := httptest.NewRequest(http.MethodGet, "/ui/clients", nil)
	clientsList, err := NewClientsHandler(newJobsTestHandler(t, backendURL)).getClientsList(request, "")
	if err != nil {
		t.Fatalf("get clients list: %v", err)
	}
	return clientsList
}

func clientIDs(clientsList []clientspartials.ClientSummary) string {
	ids := make([]string, 0, len(clientsList))
	for _, client := range clientsList {
		ids = append(ids, client.ID)
	}
	return strings.Join(ids, ",")
}

func clientListFixtures() []clientspartials.ClientSummary {
	return []clientspartials.ClientSummary{
		{ID: "node-a", Name: "alpha", Status: "ready", Datacenter: "dc2", NodePool: "default", NodeClass: "general", Version: "0.2.4", Volumes: []string{"cache"}, Allocations: 1},
		{ID: "node-b", Name: "worker", Status: "ready", Datacenter: "dc1", NodePool: "batch", NodeClass: "gpu", Version: "0.3.0", Volumes: []string{"models"}, Allocations: 4},
	}
}

func TestClientListVersionSortUsesVersionOrder(t *testing.T) {
	build := func() []clientspartials.ClientSummary {
		return []clientspartials.ClientSummary{
			{ID: "n1", Version: "0.10.0"},
			{ID: "n2", Version: "unknown"},
			{ID: "n3", Version: "0.9.0"},
			{ID: "n4", Version: "0.3.0-dev"},
			{ID: "n5", Version: ""},
		}
	}
	handler := &ClientsHandler{}
	for direction, want := range map[string]string{
		"asc":  "n4,n3,n1,n2,n5",
		"desc": "n1,n3,n4,n5,n2",
	} {
		list := build()
		handler.sortClients(list, "version", direction)
		if got := clientIDs(list); got != want {
			t.Fatalf("%s version sort = %s, want %s", direction, got, want)
		}
	}
}

func TestClientListVersionFilterOptionsUseVersionOrder(t *testing.T) {
	handler := &ClientsHandler{}
	options := handler.extractFilterOptions([]clientspartials.ClientSummary{
		{ID: "a", Version: "0.10.0"}, {ID: "b", Version: "0.9.0"}, {ID: "c", Version: "0.3.0-dev"}, {ID: "d", Version: "unknown"},
	})
	if got, want := strings.Join(options.Versions, ","), "0.3.0-dev,0.9.0,0.10.0,unknown"; got != want {
		t.Fatalf("versions = %s, want %s", got, want)
	}
}
