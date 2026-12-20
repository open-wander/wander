package handlers

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/open-wander/wander/api"
	"github.com/open-wander/wander/ui/templates/components"
	"github.com/open-wander/wander/ui/templates/partials/topologypartials"
)

func TestTopologyProjectsDeterministicMultiDatacenterGraph(t *testing.T) {
	backend := newTopologyBackend(t)
	defer backend.Close()
	handler := NewTopologyHandler(newJobsTestHandler(t, backend.URL))
	request := requestWithToken(http.MethodGet, "/ui/topology?namespace=team-a&region=west")

	data, err := handler.getTopologyData(request, GetTokenFromRequest(request))
	if err != nil {
		t.Fatalf("get topology data: %v", err)
	}
	if data.TotalNodes != 3 || data.ReadyNodes != 2 || data.TotalAllocations != 3 {
		t.Fatalf("unexpected complete topology totals: %#v", data)
	}
	if data.VisibleNodes != 3 || data.VisibleAllocations != 3 {
		t.Fatalf("unexpected visible topology totals: %#v", data)
	}
	if len(data.Datacenters) != 2 || data.Datacenters[0].Name != "dc1" || data.Datacenters[1].Name != "dc2" {
		t.Fatalf("datacenters are not deterministic: %#v", data.Datacenters)
	}
	dc1 := data.Datacenters[0]
	if len(dc1.Nodes) != 2 || dc1.Nodes[0].Name != "alpha" || dc1.Nodes[1].Name != "beta" {
		t.Fatalf("dc1 nodes are not deterministic: %#v", dc1.Nodes)
	}
	allocations := dc1.Nodes[1].AllocationItems
	if len(allocations) != 2 || allocations[0].JobID != "alpha-job" || allocations[1].JobID != "beta-job" {
		t.Fatalf("allocation overlays are not deterministic: %#v", allocations)
	}
	if allocations[0].DetailURL != "/ui/allocations/alloc-pending?namespace=team-a&region=west" ||
		allocations[0].JobURL != "/ui/jobs/alpha-job?namespace=team-a&region=west" {
		t.Fatalf("allocation links lost scope: %#v", allocations[0])
	}
	if strings.Join(data.FilterOptions.Datacenters, ",") != "dc1,dc2" ||
		strings.Join(data.FilterOptions.AllocationStatuses, ",") != "complete,pending,running" {
		t.Fatalf("unexpected topology filter options: %#v", data.FilterOptions)
	}
}

func TestTopologyFiltersAndSelectsNodeAllocationRelationship(t *testing.T) {
	backend := newTopologyBackend(t)
	defer backend.Close()
	target := "/ui/topology?namespace=team-a&region=west&metric=memory&allocation_status=running" +
		"&node_pool=default&datacenter=dc1&class=general&state=ready&version=0.3.0" +
		"&selected_node=node-beta&selected_allocation=alloc-running"
	body := renderTopology(t, backend.URL, target)
	for _, expected := range []string{
		"Metrics", "Allocation Status", "Node Pool", "Datacenter", "Class", "State", "Version",
		`data-topology-node-id="node-beta"`, `data-topology-allocation-id="alloc-running"`,
		`data-selected="true"`, `aria-label="Allocations connected to beta"`,
		"beta-job", "web", "100 MHz", "32.0 MB", "Showing 1 client(s) and 1 allocation(s)",
		`data-topology-capacity-map="node-beta"`, `data-topology-resource="memory"`,
		`data-topology-resource-segment="alloc-running"`, "Allocation reservation map",
		"Segments show scheduler reservations", "32.0 MB memory reserved",
	} {
		if !strings.Contains(body, expected) {
			t.Fatalf("topology body missing %q: %s", expected, body)
		}
	}
	for _, unexpected := range []string{"node-alpha", "node-zeta", "alloc-pending", "alloc-complete"} {
		if strings.Contains(body, unexpected) {
			t.Fatalf("topology body unexpectedly contains %q", unexpected)
		}
	}
	if strings.Contains(body, "CPU allocated") || !strings.Contains(body, "Memory allocated") {
		t.Fatalf("metric selection did not control resource presentation: %s", body)
	}
	if strings.Contains(body, `data-topology-resource="cpu"`) {
		t.Fatalf("memory metric rendered a CPU capacity track: %s", body)
	}
}

func TestTopologyRendersTruthfulEmptyFilterState(t *testing.T) {
	backend := newTopologyBackend(t)
	defer backend.Close()
	request := requestWithToken(http.MethodGet, "/ui/topology?namespace=team-a&region=west&datacenter=missing")
	response := httptest.NewRecorder()
	NewTopologyHandler(newJobsTestHandler(t, backend.URL)).ServeHTTP(response, request)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "No clients match these filters") {
		t.Fatalf("unexpected empty topology response: status=%d body=%s", response.Code, response.Body.String())
	}
}

func TestTopologyVersionFilterOptionsUseWanderVersion(t *testing.T) {
	nodes := []*api.NodeListStub{
		topologyNodeFixture("node-b", "b", "dc1", "default", "", "0.3.0", api.NodeStatusReady),
		topologyNodeFixture("node-a", "a", "dc1", "default", "", "0.2.0", api.NodeStatusReady),
		topologyNodeFixture("node-c", "c", "dc1", "default", "", "", api.NodeStatusReady),
		topologyNodeFixture("node-d", "d", "dc1", "default", "", "0.3.0", api.NodeStatusReady),
		nil,
	}
	got := topologyFilterOptions(nodes, nil).Versions
	want := []string{"0.2.0", "0.3.0", components.UnknownWanderVersion}
	if !slices.Equal(got, want) {
		t.Fatalf("version options = %q, want %q", got, want)
	}
}

func TestTopologyNodeMatchesWanderVersion(t *testing.T) {
	current := topologyNodeFixture("node-new", "new", "dc1", "default", "", "0.3.0", api.NodeStatusReady)
	legacy := topologyNodeFixture("node-old", "old", "dc1", "default", "", "", api.NodeStatusReady)
	for _, test := range []struct {
		name       string
		version    string
		wantNew    bool
		wantLegacy bool
	}{
		{name: "no filter", version: "", wantNew: true, wantLegacy: true},
		{name: "wander release", version: "0.3.0", wantNew: true, wantLegacy: false},
		{name: "unknown", version: components.UnknownWanderVersion, wantNew: false, wantLegacy: true},
		{name: "compatibility version matches nothing", version: "1.6.5", wantNew: false, wantLegacy: false},
	} {
		t.Run(test.name, func(t *testing.T) {
			filters := topologypartials.Filters{Version: test.version}
			if got := topologyNodeMatches(current, filters); got != test.wantNew {
				t.Errorf("current node match = %t, want %t", got, test.wantNew)
			}
			if got := topologyNodeMatches(legacy, filters); got != test.wantLegacy {
				t.Errorf("legacy node match = %t, want %t", got, test.wantLegacy)
			}
		})
	}
}

func TestTopologyPageShowsWanderVersion(t *testing.T) {
	backend := newTopologyBackend(t)
	defer backend.Close()
	for _, test := range []struct {
		name          string
		query         string
		wantNodes     []string
		unwantedNodes []string
		wantText      []string
		unwantedText  []string
	}{
		{
			name:      "all nodes",
			wantNodes: []string{"node-alpha", "node-beta", "node-zeta"},
			wantText: []string{
				`<option value="0.3.0">0.3.0</option>`, `<option value="0.3.1">0.3.1</option>`,
				`<option value="unknown">Unknown</option>`,
				`title="This client does not report its Wander version">unknown</span>`,
			},
			unwantedText: []string{`<option value="1.6.5"`, `>1.6.5<`},
		},
		{
			name:          "unknown version",
			query:         "&version=unknown",
			wantNodes:     []string{"node-alpha"},
			unwantedNodes: []string{"node-beta", "node-zeta"},
			wantText:      []string{`<option value="unknown" selected>Unknown</option>`, "Showing 1 client(s)"},
		},
		{
			name:          "wander release",
			query:         "&version=0.3.1",
			wantNodes:     []string{"node-zeta"},
			unwantedNodes: []string{"node-alpha", "node-beta"},
			wantText:      []string{"data-topology-node-version>Version: <span", ">0.3.1</span>", "Showing 1 client(s)"},
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			body := renderTopology(t, backend.URL, "/ui/topology?namespace=team-a&region=west"+test.query)
			for _, node := range test.wantNodes {
				assertContainsAll(t, body, `data-topology-node-id="`+node+`"`)
			}
			for _, node := range test.unwantedNodes {
				assertNotContainsAll(t, body, `data-topology-node-id="`+node+`"`)
			}
			assertContainsAll(t, body, test.wantText...)
			assertNotContainsAll(t, body, test.unwantedText...)
		})
	}
}

func renderTopology(t *testing.T, backendURL, target string) string {
	t.Helper()
	response := httptest.NewRecorder()
	NewTopologyHandler(newJobsTestHandler(t, backendURL)).ServeHTTP(response, requestWithToken(http.MethodGet, target))
	if response.Code != http.StatusOK {
		t.Fatalf("topology status = %d, body: %s", response.Code, response.Body.String())
	}
	return response.Body.String()
}

func newTopologyBackend(t *testing.T) *httptest.Server {
	t.Helper()
	nodes := []*api.NodeListStub{
		topologyNodeFixture("node-zeta", "zeta", "dc2", "gpu", "compute", "0.3.1", api.NodeStatusReady),
		topologyNodeFixture("node-beta", "beta", "dc1", "default", "general", "0.3.0", api.NodeStatusReady),
		// alpha stands for a Nomad 1.6.5 client that reports no Wander version.
		topologyNodeFixture("node-alpha", "alpha", "dc1", "default", "general", "", api.NodeStatusDown),
	}
	allocations := []*api.AllocationListStub{
		topologyAllocationFixture("alloc-running", "node-beta", "beta-job", "web", api.AllocClientStatusRunning, 100, 32),
		topologyAllocationFixture("alloc-pending", "node-beta", "alpha-job", "worker", api.AllocClientStatusPending, 50, 16),
		topologyAllocationFixture("alloc-complete", "node-alpha", "old-job", "batch", api.AllocClientStatusComplete, 25, 8),
		topologyAllocationFixture("alloc-gpu", "node-zeta", "gpu-job", "trainer", api.AllocClientStatusRunning, 200, 64),
	}
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/v1/nodes":
			assertTopologyScope(t, r)
			writeJSON(t, w, nodes)
		case "/v1/allocations":
			assertTopologyScope(t, r)
			if r.URL.Query().Get("namespace") != "team-a" {
				t.Errorf("allocation namespace = %q", r.URL.Query().Get("namespace"))
			}
			writeJSON(t, w, allocations)
		case "/v1/namespaces", "/v1/regions":
			_, _ = w.Write([]byte("[]"))
		default:
			http.NotFound(w, r)
		}
	}))
}

func assertTopologyScope(t *testing.T, r *http.Request) {
	t.Helper()
	if r.URL.Query().Get("resources") != "true" {
		t.Errorf("%s omitted resources=true", r.URL.Path)
	}
	if r.URL.Query().Get("region") != "west" {
		t.Errorf("%s region = %q", r.URL.Path, r.URL.Query().Get("region"))
	}
	if r.Header.Get("X-Nomad-Token") != "browser-token" {
		t.Errorf("%s token = %q", r.URL.Path, r.Header.Get("X-Nomad-Token"))
	}
}

func topologyNodeFixture(id, name, datacenter, nodePool, nodeClass, wanderVersion, status string) *api.NodeListStub {
	node := testResourceNode(1000, 2048, 10_000, 100, 128, 100)
	node.ID, node.Name, node.Datacenter = id, name, datacenter
	node.NodePool, node.NodeClass = nodePool, nodeClass
	// Every node reports the pinned compatibility version, so a filter or
	// label that used it could not tell the nodes apart.
	node.Version, node.WanderVersion = "1.6.5", wanderVersion
	node.Status = status
	node.SchedulingEligibility = api.NodeSchedulingEligible
	return node
}

func topologyAllocationFixture(id, nodeID, jobID, taskGroup, status string, cpu, memoryMB int64) *api.AllocationListStub {
	allocation := testAllocation(id, nodeID, status, cpu, memoryMB, 10)
	allocation.Namespace = "team-a"
	allocation.JobID = jobID
	allocation.TaskGroup = taskGroup
	allocation.DesiredStatus = api.AllocDesiredStatusRun
	return allocation
}

func TestTopologyVersionFilterOptionsUseVersionOrder(t *testing.T) {
	nodes := []*api.NodeListStub{
		topologyNodeFixture("node-a", "a", "dc1", "default", "", "0.10.0", api.NodeStatusReady),
		topologyNodeFixture("node-b", "b", "dc1", "default", "", "0.9.0", api.NodeStatusReady),
		topologyNodeFixture("node-c", "c", "dc1", "default", "", "0.9.0-dev", api.NodeStatusReady),
		topologyNodeFixture("node-d", "d", "dc1", "default", "", "", api.NodeStatusReady),
	}
	got := topologyFilterOptions(nodes, nil).Versions
	want := []string{"0.9.0-dev", "0.9.0", "0.10.0", components.UnknownWanderVersion}
	if !slices.Equal(got, want) {
		t.Fatalf("version options = %q, want %q", got, want)
	}
}
