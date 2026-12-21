package handlers

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/hashicorp/go-hclog"

	"github.com/open-wander/wander/ui/templates/components"
	"github.com/open-wander/wander/ui/templates/layouts"
)

// renderPageChrome serves one request through the HTMX middleware and Render,
// as a page handler does after building its layout props with build.
func renderPageChrome(headers map[string]string, build func(handler *Handler, r *http.Request)) string {
	handler := NewHandler(hclog.NewNullLogger())
	server := HTMXMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if build != nil {
			build(handler, r)
		}
		_ = Render(w, r, mockFullPage("page body"), mockPartial("page body"))
	}))
	request := httptest.NewRequest(http.MethodGet, "/ui/topology", nil)
	for name, value := range headers {
		request.Header.Set(name, value)
	}
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	return response.Body.String()
}

func buildTopologyProps(handler *Handler, r *http.Request) {
	handler.BaseLayoutProps(r, "Topology - Wander", "", "/ui/topology", []components.Breadcrumb{
		{Label: "Home", URL: "/ui/"},
		{Label: "Cluster", URL: ""},
		{Label: "Topology", URL: ""},
	})
}

var mainContentNavigation = map[string]string{HXRequest: "true", HXTarget: mainContentTarget}

func TestRenderRefreshesPageChromeOnlyForMainContentNavigation(t *testing.T) {
	for _, test := range []struct {
		name         string
		headers      map[string]string
		buildProps   bool
		wantChrome   bool
		wantFullPage bool
	}{
		{
			name:       "navigation into main content",
			headers:    mainContentNavigation,
			buildProps: true,
			wantChrome: true,
		},
		{
			name:       "tab swap inside the page",
			headers:    map[string]string{HXRequest: "true", HXTarget: "allocation-detail-panel"},
			buildProps: true,
		},
		{
			name:       "table refresh inside the page",
			headers:    map[string]string{HXRequest: "true", HXTarget: "allocations-table-container"},
			buildProps: true,
		},
		{
			name:       "request without a target",
			headers:    map[string]string{HXRequest: "true"},
			buildProps: true,
		},
		{
			name:       "history restore",
			headers:    map[string]string{HXRequest: "true", HXTarget: mainContentTarget, HXHistoryRestoreRequest: "true"},
			buildProps: true,
		},
		{
			name:    "handler without layout props",
			headers: mainContentNavigation,
		},
		{
			name:         "full page load",
			headers:      map[string]string{},
			buildProps:   true,
			wantFullPage: true,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			build := buildTopologyProps
			if !test.buildProps {
				build = nil
			}
			body := renderPageChrome(test.headers, build)

			wantPrefix := "<div>page body</div>"
			if test.wantFullPage {
				wantPrefix = "<html><body>page body</body></html>"
			}
			if !strings.HasPrefix(body, wantPrefix) {
				t.Fatalf("body does not start with the page content %q: %s", wantPrefix, body)
			}
			chrome := strings.TrimPrefix(body, wantPrefix)
			if !test.wantChrome {
				if chrome != "" {
					t.Fatalf("unexpected page chrome after the content: %s", chrome)
				}
				return
			}
			for _, expected := range []string{
				"<title>Topology - Wander</title>",
				`id="page-breadcrumbs"`,
				`hx-swap-oob="outerHTML"`,
				`aria-label="Breadcrumb"`,
				`id="sidebar-section-main" hx-swap-oob="innerHTML"`,
				`id="sidebar-section-cluster" hx-swap-oob="innerHTML"`,
				`id="sidebar-section-system" hx-swap-oob="innerHTML"`,
			} {
				if !strings.Contains(chrome, expected) {
					t.Errorf("page chrome missing %s: %s", expected, chrome)
				}
			}
			if !strings.HasPrefix(chrome, "<title>") {
				t.Errorf("htmx only takes a top-level <title> as the document title: %s", chrome)
			}
			crumbs := chrome[strings.Index(chrome, `id="page-breadcrumbs"`):strings.Index(chrome, `id="sidebar-section-main"`)]
			for _, label := range []string{"Home", "Cluster", "Topology"} {
				if !strings.Contains(crumbs, label) {
					t.Errorf("breadcrumbs missing %q: %s", label, crumbs)
				}
			}
			active := strings.Count(chrome, `aria-current="page"`)
			if active != 1 || !strings.Contains(chrome, `href="/ui/topology"`) {
				t.Errorf("sidebar update marks %d items current, want only Topology: %s", active, chrome)
			}
			topology := strings.Index(chrome, `href="/ui/topology"`)
			current := strings.Index(chrome, `aria-current="page"`)
			if current < topology {
				t.Errorf("the current sidebar item is not Topology: %s", chrome)
			}
		})
	}
}

func TestRenderPageChromeFollowsTheLastLayoutProps(t *testing.T) {
	body := renderPageChrome(mainContentNavigation, func(handler *Handler, r *http.Request) {
		handler.BaseLayoutProps(r, "Jobs - Wander", "", "/ui/jobs", []components.Breadcrumb{{Label: "Jobs"}})
		handler.BaseLayoutProps(r, "boathouse - Wander", "", "/ui/jobs", []components.Breadcrumb{
			{Label: "Jobs", URL: "/ui/jobs"},
			{Label: "boathouse"},
		})
	})
	if !strings.Contains(body, "<title>boathouse - Wander</title>") || !strings.Contains(body, "boathouse") {
		t.Fatalf("page chrome does not use the layout props built last: %s", body)
	}
}

func TestRenderPageChromeEscapesBreadcrumbsAndTitle(t *testing.T) {
	body := renderPageChrome(mainContentNavigation, func(handler *Handler, r *http.Request) {
		handler.BaseLayoutProps(r, `<script>x</script>`, "", "/ui/jobs", []components.Breadcrumb{{Label: `<img src=x onerror=y>`}})
	})
	if strings.Contains(body, "<script>x") || strings.Contains(body, "<img src=x") {
		t.Fatalf("page chrome did not escape job-controlled text: %s", body)
	}
}

func TestRouterTopologyNavigationRefreshesPageChrome(t *testing.T) {
	backend := newTopologyBackend(t)
	defer backend.Close()
	router := NewRouter(newJobsTestHandler(t, backend.URL))

	request := httptest.NewRequest(http.MethodGet, "/ui/topology?namespace=team-a&region=west", nil)
	request.Header.Set(HXRequest, "true")
	request.Header.Set(XNomadToken, "browser-token")
	request.Header.Set(HXTarget, mainContentTarget)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	if response.Code != http.StatusOK {
		t.Fatalf("topology status = %d, body: %s", response.Code, response.Body.String())
	}
	body := response.Body.String()
	if strings.Contains(body, "<html") {
		t.Fatalf("htmx navigation returned the full page")
	}
	for _, expected := range []string{
		"<title>Topology - Wander</title>",
		`id="page-breadcrumbs" class="flex min-w-0" hx-swap-oob="outerHTML"`,
		`id="sidebar-section-main" hx-swap-oob="innerHTML"`,
	} {
		if !strings.Contains(body, expected) {
			t.Errorf("topology navigation missing %s", expected)
		}
	}
}

func TestRouterMissingJobNavigationSwapsNotFoundPage(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v1/acl/token/self":
			http.Error(w, "ACL support disabled", http.StatusBadRequest)
		case r.URL.Path == "/v1/namespaces" || r.URL.Path == "/v1/regions":
			_, _ = w.Write([]byte("[]"))
		default:
			http.Error(w, "job not found", http.StatusNotFound)
		}
	}))
	defer backend.Close()
	router := NewRouter(newJobsTestHandler(t, backend.URL))

	for _, test := range []struct {
		name       string
		headers    map[string]string
		wantMarker bool
		wantFull   bool
	}{
		{name: "navigation into main content", headers: mainContentNavigation, wantMarker: true},
		{name: "full page load", headers: map[string]string{}, wantFull: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			request := httptest.NewRequest(http.MethodGet, "/ui/jobs/no-such-job?namespace=default", nil)
			for name, value := range test.headers {
				request.Header.Set(name, value)
			}
			response := httptest.NewRecorder()
			router.ServeHTTP(response, request)

			if response.Code != http.StatusNotFound {
				t.Fatalf("status = %d, want 404; body: %s", response.Code, response.Body.String())
			}
			body := response.Body.String()
			if !strings.Contains(body, `Job &#34;no-such-job&#34; could not be found.`) {
				t.Errorf("body does not name the missing job: %s", body)
			}
			if got := response.Header().Get(NavigationErrorHeader) == "true"; got != test.wantMarker {
				t.Errorf("navigation error marker = %v, want %v", got, test.wantMarker)
			}
			if test.wantMarker {
				if push := response.Header().Get("HX-Push-Url"); push != "/ui/jobs/no-such-job?namespace=default" {
					t.Errorf("HX-Push-Url = %q", push)
				}
				if !strings.Contains(body, "<title>Not found - Wander</title>") {
					t.Errorf("navigation error lacks the page chrome: %s", body)
				}
			}
			if got := strings.Contains(body, "<html"); got != test.wantFull {
				t.Errorf("full page = %v, want %v", got, test.wantFull)
			}
		})
	}
}

func TestNavigationErrorsRefreshPageChromeOnlyForNavigation(t *testing.T) {
	renderers := map[string]struct {
		status int
		title  string
		label  string
		render func(h *Handler, w http.ResponseWriter, r *http.Request)
	}{
		"forbidden": {http.StatusForbidden, "Forbidden - Wander", "Forbidden", func(h *Handler, w http.ResponseWriter, r *http.Request) {
			h.RenderForbidden(w, r, ForbiddenError{Message: "no <access>"})
		}},
		"not found": {http.StatusNotFound, "Not found - Wander", "Not found", func(h *Handler, w http.ResponseWriter, r *http.Request) {
			h.RenderNotFound(w, r, NotFoundError{Message: "missing"})
		}},
		"unavailable": {http.StatusServiceUnavailable, "Cluster unavailable - Wander", "Cluster unavailable", func(h *Handler, w http.ResponseWriter, r *http.Request) {
			h.RenderClusterUnavailable(w, r, ClusterUnavailableError{Message: "down"})
		}},
	}
	requests := []struct {
		name       string
		headers    map[string]string
		navigation bool
		htmx       bool
	}{
		{"navigation", mainContentNavigation, true, true},
		{"partial", map[string]string{HXRequest: "true", HXTarget: "allocations-table-container"}, false, true},
		{"history restore", map[string]string{HXRequest: "true", HXTarget: mainContentTarget, HXHistoryRestoreRequest: "true"}, false, true},
		{"full page", nil, false, false},
	}
	for rname, rc := range renderers {
		for _, req := range requests {
			t.Run(rname+"/"+req.name, func(t *testing.T) {
				handler := NewHandler(hclog.NewNullLogger())
				server := HTMXMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					rc.render(handler, w, r)
				}))
				request := httptest.NewRequest(http.MethodGet, "/ui/jobs/missing?namespace=default", nil)
				for name, value := range req.headers {
					request.Header.Set(name, value)
				}
				response := httptest.NewRecorder()
				server.ServeHTTP(response, request)
				body := response.Body.String()

				if response.Code != rc.status {
					t.Fatalf("status = %d, want %d", response.Code, rc.status)
				}
				marker := response.Header().Get(NavigationErrorHeader)
				push := response.Header().Get("HX-Push-Url")
				if req.navigation {
					if marker != "true" || push != "/ui/jobs/missing?namespace=default" {
						t.Fatalf("marker %q push %q", marker, push)
					}
					for _, want := range []string{"<title>" + rc.title + "</title>", rc.label} {
						if !strings.Contains(body, want) {
							t.Errorf("body missing %q:\n%s", want, body)
						}
					}
					// The sidebar update also links to /ui/jobs, so look only
					// inside the breadcrumb trail for the section crumb.
					if !strings.Contains(body, `<div class="`+navigationErrorContainerClass+`">`) {
						t.Errorf("error panel lacks the padded container:\n%s", body)
					}
					crumbs := breadcrumbFragment(t, body)
					for _, want := range []string{`href="/ui/jobs"`, ">Jobs<", rc.label} {
						if !strings.Contains(crumbs, want) {
							t.Errorf("breadcrumbs missing %q:\n%s", want, crumbs)
						}
					}
					return
				}
				if marker != "" || push != "" {
					t.Errorf("unexpected marker %q push %q", marker, push)
				}
				if strings.Contains(body, `id="page-breadcrumbs"`) && req.htmx {
					t.Errorf("partial carries page chrome")
				}
				if !req.htmx && !strings.Contains(body, "<html") {
					t.Errorf("full page request did not get a full page")
				}
			})
		}
	}
}

func TestNavigationErrorKeepsRecordedSectionButReplacesLastCrumb(t *testing.T) {
	handler := NewHandler(hclog.NewNullLogger())
	server := HTMXMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		recordPageChrome(r, layouts.PageLayoutProps{Breadcrumbs: []components.Breadcrumb{
			{Label: "Home", URL: "/ui/"}, {Label: "Jobs", URL: "/ui/jobs"}, {Label: "stale-job"},
		}})
		handler.RenderNotFound(w, r, NotFoundError{})
	}))
	request := httptest.NewRequest(http.MethodGet, "/ui/jobs/stale-job", nil)
	request = request.WithContext(withPageChrome(request.Context()))
	for name, value := range mainContentNavigation {
		request.Header.Set(name, value)
	}
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	body := response.Body.String()
	crumbs := breadcrumbFragment(t, body)
	if strings.Contains(body, "stale-job") || !strings.Contains(crumbs, "Not found") || !strings.Contains(crumbs, `href="/ui/jobs"`) {
		t.Errorf("breadcrumbs not refreshed:\n%s", crumbs)
	}
}

func TestNavigationErrorIgnoresFormPosts(t *testing.T) {
	handler := NewHandler(hclog.NewNullLogger())
	server := HTMXMiddleware(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		handler.RenderNotFound(w, r, NotFoundError{})
	}))
	request := httptest.NewRequest(http.MethodPost, "/ui/acl/policies/new", strings.NewReader("name=x"))
	for name, value := range mainContentNavigation {
		request.Header.Set(name, value)
	}
	response := httptest.NewRecorder()
	server.ServeHTTP(response, request)
	if marker, push := response.Header().Get(NavigationErrorHeader), response.Header().Get("HX-Push-Url"); marker != "" || push != "" {
		t.Errorf("form post treated as navigation: marker %q push %q", marker, push)
	}
}

// breadcrumbFragment returns the page-breadcrumbs element from body, up to
// the end of its trail, so assertions cannot be satisfied by the sidebar.
func breadcrumbFragment(t *testing.T, body string) string {
	t.Helper()
	start := strings.Index(body, `id="page-breadcrumbs"`)
	if start < 0 {
		t.Fatalf("no breadcrumbs in body:\n%s", body)
	}
	rest := body[start:]
	if end := strings.Index(rest, "</nav>"); end >= 0 {
		return rest[:end]
	}
	t.Fatalf("breadcrumbs have no trail:\n%s", rest)
	return ""
}
