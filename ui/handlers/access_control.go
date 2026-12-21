package handlers

import (
	"net/http"
	"strings"

	"github.com/open-wander/wander/ui/templates/components"
	"github.com/open-wander/wander/ui/templates/pages/accesscontrol"
	"github.com/open-wander/wander/ui/templates/partials/accesscontrolpartials"
)

const (
	aclBasePath     = "/ui/access-control"
	aclPoliciesPath = aclBasePath + "/policies"
	aclTokensPath   = aclBasePath + "/tokens"
	aclRolesPath    = aclBasePath + "/roles"

	legacyPoliciesPath = "/ui/policies"
	legacyTokensPath   = "/ui/tokens"
	legacyRolesPath    = "/ui/roles"
)

// AccessControlHandler provides the Nomad 1.6.5-compatible ACL overview and
// delegates resource pages to Wander's independently implemented handlers.
type AccessControlHandler struct {
	handler    *Handler
	policies   *PoliciesHandler
	management *ACLManagementHandler
}

func NewAccessControlHandler(handler *Handler) *AccessControlHandler {
	return &AccessControlHandler{
		handler:    handler,
		policies:   NewPoliciesHandler(handler),
		management: NewACLManagementHandler(handler),
	}
}

func (h *AccessControlHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimSuffix(r.URL.Path, "/")
	if h.isKnownRoute(path) && h.serveACLDisabled(w, r) {
		return
	}
	switch {
	case path == aclBasePath:
		h.serveOverview(w, r)
	case path == aclPoliciesPath || strings.HasPrefix(path, aclPoliciesPath+"/"):
		h.policies.ServeHTTP(w, r)
	case path == aclTokensPath || strings.HasPrefix(path, aclTokensPath+"/"):
		h.management.ServeTokensHTTP(w, r)
	case path == aclRolesPath || strings.HasPrefix(path, aclRolesPath+"/"):
		h.management.ServeRolesHTTP(w, r)
	default:
		h.handler.renderPageNotFound(w, r, "The page you requested could not be found.")
	}
}

func (h *AccessControlHandler) isKnownRoute(path string) bool {
	for _, base := range []string{aclPoliciesPath, aclTokensPath, aclRolesPath} {
		if path == base || strings.HasPrefix(path, base+"/") {
			return true
		}
	}
	return path == aclBasePath
}

// serveACLDisabled answers when the server-validated token state in the
// request context says the cluster has no ACLs, and reports whether it did.
// An absent or unknown state is treated as enabled, so the management check
// still refuses the request.
func (h *AccessControlHandler) serveACLDisabled(w http.ResponseWriter, r *http.Request) bool {
	perms := GetPermissionsFromRequest(r)
	if perms == nil || perms.ACLEnabled() {
		return false
	}
	switch r.Method {
	case http.MethodGet, http.MethodHead:
	case http.MethodPost, http.MethodPut, http.MethodDelete:
		// Nothing can be written to a cluster without ACLs, so the request
		// never reaches the ACL write handlers.
		w.Header().Set("Allow", "GET, HEAD")
		w.WriteHeader(http.StatusConflict)
		_, _ = w.Write([]byte("ACL is disabled: this cluster does not have Access Control Lists enabled.\n"))
		return true
	default:
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return true
	}
	props := h.handler.BaseLayoutProps(r, "Access Control - Wander", "Manage Wander access control", aclBasePath, []components.Breadcrumb{
		{Label: "Home", URL: "/ui/"},
		{Label: "Access Control"},
	})
	h.management.renderComponents(w, r, accesscontrol.Disabled(props), accesscontrolpartials.Disabled(), "render access control disabled state")
	return true
}

func (h *AccessControlHandler) serveOverview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.Header().Set("Allow", http.MethodGet)
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if !h.management.requireManagement(w, r) {
		return
	}

	client, queryOptions, ok := h.management.readableClient(w, r)
	if !ok {
		return
	}
	policies, ok := h.management.listPolicies(w, r, client, queryOptions, "list ACL policies")
	if !ok {
		return
	}
	tokens, _, err := client.ACLTokens().List(queryOptions)
	if err != nil {
		h.management.renderAPIError(w, r, err, "list ACL tokens")
		return
	}
	roles, _, err := client.ACLRoles().List(queryOptions)
	if err != nil {
		h.management.renderAPIError(w, r, err, "list ACL roles")
		return
	}

	counts := accesscontrolpartials.Counts{
		Policies: len(policies),
		Tokens:   len(tokens),
		Roles:    len(roles),
	}
	props := h.handler.BaseLayoutProps(r, "Access Control - Wander", "Manage Wander access control", aclBasePath, []components.Breadcrumb{
		{Label: "Home", URL: "/ui/"},
		{Label: "Access Control"},
	})
	h.management.renderComponents(w, r, accesscontrol.Overview(props, counts), accesscontrolpartials.Overview(counts), "render access control overview")
}

func rewritePathPrefix(from, to string, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		clone := r.Clone(r.Context())
		urlCopy := *r.URL
		urlCopy.Path = to + strings.TrimPrefix(r.URL.Path, from)
		urlCopy.RawPath = ""
		clone.URL = &urlCopy
		next.ServeHTTP(w, clone)
	})
}
