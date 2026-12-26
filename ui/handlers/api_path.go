// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package handlers

import (
	"net/url"
	"strings"
)

// apiPathSegment escapes an identifier for use as one segment of an internal
// API path, so that it cannot add query parameters or reach another endpoint.
// It refuses the values no route can carry: the agent splits the decoded path
// at each slash, and dot segments are resolved away even when nothing needs
// escaping.
func apiPathSegment(id string) (string, bool) {
	if id == "" || id == "." || id == ".." || strings.Contains(id, "/") {
		return "", false
	}
	return url.PathEscape(id), true
}

// validGeneratedID reports whether a server-generated ID reads the same however
// the API client places it, since some calls put an ID in the path, others in
// the query or the request body. Node, allocation, deployment, evaluation, ACL
// token and ACL role IDs are all generated UUIDs, so anything that would need
// escaping names no object.
func validGeneratedID(id string) bool {
	escaped, ok := apiPathSegment(id)
	return ok && escaped == id && !strings.ContainsRune(id, '&')
}

// clientRouteID returns the node ID part of a /ui/clients/ path.
func clientRouteID(path string) string {
	id := strings.TrimSuffix(strings.TrimPrefix(path, "/ui/clients/"), "/")
	for _, suffix := range []string{"/drain/cancel", "/drain", "/metadata", "/stats", "/monitor/stream", "/monitor"} {
		if trimmed, found := strings.CutSuffix(id, suffix); found {
			return trimmed
		}
	}
	return id
}
