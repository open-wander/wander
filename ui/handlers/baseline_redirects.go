package handlers

import (
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

// validNamespaceName matches the namespace names the server accepts. A
// baseline URL carries the namespace after the last @, and checking it here
// keeps a job or variable whose name merely contains @ from being misread.
var validNamespaceName = regexp.MustCompile(`^[a-zA-Z0-9-]{1,128}$`)

// redirectToUIPath sends the browser from a Nomad 1.6.5 UI URL to the Wander
// page that serves it. The redirect is temporary, as the /ui/ to /ui/jobs
// landing redirect is, because some targets depend on live cluster state and
// a cached permanent redirect could outlive it. The region is kept, and the
// namespace too unless the caller has already resolved one from the path.
func redirectToUIPath(w http.ResponseWriter, r *http.Request, path string, query url.Values) {
	// Every target is built from a fixed local prefix and escaped components;
	// refuse anything else rather than risk an open redirect.
	if !strings.HasPrefix(path, "/ui/") {
		http.NotFound(w, r)
		return
	}
	if query == nil {
		query = url.Values{}
	}
	incoming := r.URL.Query()
	for _, key := range []string{"namespace", "region"} {
		if query.Get(key) == "" && incoming.Get(key) != "" {
			query.Set(key, incoming.Get(key))
		}
	}
	target := path
	if encoded := query.Encode(); encoded != "" {
		target += "?" + encoded
	}
	http.Redirect(w, r, target, http.StatusFound) // #nosec G710 -- redirect target is a fixed /ui/ path plus escaped components, so it cannot leave this host
}

func isReadMethod(method string) bool {
	return method == http.MethodGet || method == http.MethodHead
}

// serveCSIIndex answers /ui/csi, which the baseline UI sent on to the volume
// list.
func serveCSIIndex(w http.ResponseWriter, r *http.Request) {
	if !isReadMethod(r.Method) {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	redirectToUIPath(w, r, "/ui/csi/volumes", nil)
}

// serveOptimizeIndex answers /ui/optimize. The baseline OSS UI sent it to the
// job list because the optimisation pages are Enterprise-only.
func serveOptimizeIndex(w http.ResponseWriter, r *http.Request) {
	if !isReadMethod(r.Method) {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	redirectToUIPath(w, r, "/ui/jobs", nil)
}

// parseBaselineJobPath splits a baseline job URL of the form
// /ui/jobs/{id}@{namespace}/{segment}. It works on the escaped path so that a
// segment holding an escaped slash stays one segment, while a child job ID may
// arrive with its slash escaped or not.
func parseBaselineJobPath(escapedPath string) (jobID, namespace, segment string, ok bool) {
	rest, found := strings.CutPrefix(escapedPath, "/ui/jobs/")
	if !found {
		return "", "", "", false
	}
	slash := strings.LastIndex(rest, "/")
	if slash == -1 {
		return "", "", "", false
	}
	head, err := url.PathUnescape(rest[:slash])
	if err != nil {
		return "", "", "", false
	}
	segment, err = url.PathUnescape(rest[slash+1:])
	if err != nil || !isUsablePathSegment(segment) {
		return "", "", "", false
	}
	at := strings.LastIndex(head, "@")
	if at == -1 {
		return "", "", "", false
	}
	jobID, namespace = head[:at], head[at+1:]
	if !isUsablePathSegment(jobID) || !validNamespaceName.MatchString(namespace) {
		return "", "", "", false
	}
	return jobID, namespace, segment, true
}

// isUsablePathSegment rejects values that would be empty or collapse to a
// different path once escaped and cleaned by the redirect.
func isUsablePathSegment(value string) bool {
	return value != "" && value != "." && value != ".."
}

// redirectBaselineJobPath serves the baseline task-group and dispatch URLs,
// which Wander cannot read as a job page because the segment after the
// namespace is not one of its tabs. It reports whether it wrote a response.
func redirectBaselineJobPath(w http.ResponseWriter, r *http.Request) bool {
	if !isReadMethod(r.Method) {
		return false
	}
	jobID, namespace, segment, ok := parseBaselineJobPath(r.URL.EscapedPath())
	// Tabs are static routes in the baseline router as well, so they win over
	// a task group of the same name.
	if !ok || isJobDetailTab(segment) {
		return false
	}
	query := url.Values{"namespace": {namespace}}
	jobPath := "/ui/jobs/" + url.PathEscape(jobID)
	if segment == "dispatch" {
		// Wander dispatches from a dialog on the job page, not a page of its own.
		redirectToUIPath(w, r, jobPath, query)
		return true
	}
	redirectToUIPath(w, r, jobPath+"/taskgroups/"+url.PathEscape(segment), query)
	return true
}

// redirectSplitJobPage is for a job page whose route ID matched no job as a
// whole. The namespace switcher keeps the path and changes the query, so a
// baseline id@namespace address can arrive with a namespace that disagrees with
// it; the page it names is then the one to show. rest is the part of the path
// after the job. Only reads may fall back like this: a write must never move to
// a namespace the request did not select. It reports whether it wrote a
// response.
func redirectSplitJobPage(w http.ResponseWriter, r *http.Request, routeID, rest string) bool {
	jobName, namespace, ok := cutJobNamespace(routeID)
	if !ok || !isReadMethod(r.Method) || !isUsablePathSegment(jobName) {
		return false
	}
	if resolved, _ := splitJobReference(r, routeID); resolved != routeID {
		return false
	}
	query := r.URL.Query()
	query.Set("namespace", namespace)
	redirectToUIPath(w, r, "/ui/jobs/"+url.PathEscape(jobName)+rest, query)
	return true
}

// redirectBaselineVariablePath serves /ui/variables/var/{path}@{namespace}
// and its /edit form. The server rejects @ in variable paths, so no Wander
// variable URL can carry one and the redirect cannot shadow a variable.
func redirectBaselineVariablePath(w http.ResponseWriter, r *http.Request) bool {
	if !isReadMethod(r.Method) {
		return false
	}
	rest, found := strings.CutPrefix(r.URL.Path, "/ui/variables/var/")
	if !found {
		return false
	}
	at := strings.LastIndex(rest, "@")
	if at == -1 {
		return false
	}
	variablePath := rest[:at]
	namespace := strings.TrimSuffix(rest[at+1:], "/edit")
	if !validVariablePath.MatchString(variablePath) || !validNamespaceName.MatchString(namespace) {
		return false
	}
	redirectToUIPath(w, r, "/ui/variables/"+url.PathEscape(variablePath), url.Values{"namespace": {namespace}})
	return true
}

// baselineVariableFallback maps a variable path that Wander found no variable
// at onto the baseline meaning of its leading var/ or path/ segment. It is
// only consulted after the lookup, so a real variable under either prefix
// keeps its URL.
func baselineVariableFallback(variablePath string) (string, url.Values, bool) {
	if rest, found := strings.CutPrefix(variablePath, "var/"); found {
		if !validVariablePath.MatchString(rest) {
			return "", nil, false
		}
		// Without @ the baseline UI read the variable from the default
		// namespace.
		return "/ui/variables/" + url.PathEscape(rest), url.Values{"namespace": {"default"}}, true
	}
	if variablePath == "path" {
		return "/ui/variables", url.Values{"view": {"tree"}}, true
	}
	if rest, found := strings.CutPrefix(variablePath, "path/"); found {
		rest = strings.Trim(rest, "/")
		query := url.Values{"view": {"tree"}}
		if rest != "" {
			// Wander has no page for one folder of the tree; searching for the
			// prefix narrows the tree to it.
			query.Set("search", rest)
		}
		return "/ui/variables", query, true
	}
	return "", nil, false
}
