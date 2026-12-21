package handlers

import (
	"bytes"
	"context"
	"net/http"

	"github.com/open-wander/wander/ui/templates/components"
	"github.com/open-wander/wander/ui/templates/layouts"
)

// NavigationErrorHeader marks an error response the client has to swap into
// #main-content. htmx does not swap error statuses, so the client opts in on
// this header alone and the server decides what counts as a navigation.
const NavigationErrorHeader = "X-Wander-Navigation-Error"

// mainContentTarget is the element id that page navigations swap into.
// Requests aimed at any other element (tabs, tables, polling fragments) only
// replace part of the current page, which keeps its header and sidebar.
const mainContentTarget = "main-content"

const pageChromeKey contextKey = "page_chrome"

// pageChrome records the layout props a handler built for this request. The
// handlers build them for every request but hand only the partial to Render
// on an htmx request, so this is how Render learns the page's breadcrumbs,
// title and current path without each handler passing them again.
type pageChrome struct {
	props *layouts.PageLayoutProps
}

// withPageChrome gives the request somewhere for BaseLayoutProps to record
// the page's layout props.
func withPageChrome(ctx context.Context) context.Context {
	return context.WithValue(ctx, pageChromeKey, &pageChrome{})
}

func recordPageChrome(r *http.Request, props layouts.PageLayoutProps) {
	if chrome, ok := r.Context().Value(pageChromeKey).(*pageChrome); ok {
		chrome.props = &props
	}
}

// pageNavigationChrome returns the layout props to refresh the page chrome
// with, when the request is an htmx navigation into #main-content and its
// handler built layout props. History restores are excluded: htmx swaps
// their response into the whole history element.
func pageNavigationChrome(r *http.Request) (layouts.PageLayoutProps, bool) {
	if GetTarget(r) != mainContentTarget || r.Header.Get(HXHistoryRestoreRequest) == "true" {
		return layouts.PageLayoutProps{}, false
	}
	chrome, ok := r.Context().Value(pageChromeKey).(*pageChrome)
	if !ok || chrome.props == nil {
		return layouts.PageLayoutProps{}, false
	}
	return *chrome.props, true
}

// isPageNavigation reports whether the request is an htmx navigation into
// #main-content, as opposed to a tab, table or polling request. Only GET
// counts: forms also post into #main-content, and pushing a form's action URL
// into history would make Back or a reload resubmit it as a GET.
func isPageNavigation(r *http.Request) bool {
	return r.Method == http.MethodGet && IsHTMXFromRequest(r) && GetTarget(r) == mainContentTarget && r.Header.Get(HXHistoryRestoreRequest) != "true"
}

// navigationErrorProps builds the chrome for an error page without calling
// the cluster, which may be the very thing that failed. A section crumb the
// handler recorded is kept, but the last crumb always becomes the error label.
func navigationErrorProps(r *http.Request, title, label string) layouts.PageLayoutProps {
	props := layouts.PageLayoutProps{
		Title:       title + " - Wander",
		CurrentPath: r.URL.Path,
	}
	if permissions := GetPermissionsFromRequest(r); permissions != nil {
		props.ShowAccessControl = permissions.IsManagement()
	}

	crumbs := []components.Breadcrumb{{Label: "Home", URL: "/ui/"}}
	if chrome, ok := r.Context().Value(pageChromeKey).(*pageChrome); ok && chrome.props != nil && len(chrome.props.Breadcrumbs) >= 2 {
		recorded := chrome.props.Breadcrumbs
		crumbs = append([]components.Breadcrumb{}, recorded[:len(recorded)-1]...)
	} else if section, path, ok := components.SidebarSectionFor(r.URL.Path); ok {
		crumbs = append(crumbs, components.Breadcrumb{Label: section, URL: path})
	}
	props.Breadcrumbs = append(crumbs, components.Breadcrumb{Label: label})
	return props
}

// navigationErrorContainerClass matches the container in components/main.templ.
const navigationErrorContainerClass = "container mx-auto px-4 py-6 lg:px-6 lg:py-8 max-w-7xl"

// writeNavigationError answers an htmx navigation that ended on an error: the
// error partial plus the refreshed chrome, marked so the client swaps it, and
// the pushed URL so the address bar and Back match what is shown.
func writeNavigationError(w http.ResponseWriter, r *http.Request, status int, title, label, partial string) bool {
	if !isPageNavigation(r) {
		return false
	}
	var buf bytes.Buffer
	// The swap replaces the padded container that Main renders, so restore it.
	buf.WriteString(`<div class="` + navigationErrorContainerClass + `">`)
	buf.WriteString(partial)
	buf.WriteString("</div>")
	if err := layouts.PageChromeUpdate(navigationErrorProps(r, title, label)).Render(r.Context(), &buf); err != nil {
		return false
	}
	w.Header().Set(NavigationErrorHeader, "true")
	w.Header().Set("HX-Push-Url", r.URL.RequestURI())
	writeErrorHTML(w, status, buf.String())
	return true
}
