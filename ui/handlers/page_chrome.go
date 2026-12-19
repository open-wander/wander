package handlers

import (
	"context"
	"net/http"

	"github.com/open-wander/wander/ui/templates/layouts"
)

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
