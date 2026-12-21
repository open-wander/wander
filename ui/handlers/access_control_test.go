package handlers

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/open-wander/wander/api"
	"github.com/shoenig/test/must"
)

func TestAccessControlOverviewShowsLiveResourceCounts(t *testing.T) {
	backend := newAccessControlBackend(t, []api.ACLTokenListStub{{AccessorID: "one"}, {AccessorID: "two"}})
	defer backend.Close()

	handler := NewAccessControlHandler(newJobsTestHandler(t, backend.URL))
	response := serveAccessControl(t, handler, aclBasePath)

	must.StrContains(t, response.Body.String(), "Access Control")
	must.StrContains(t, response.Body.String(), aclPoliciesPath+"/new")
	must.StrContains(t, response.Body.String(), aclTokensPath+"/new")
	must.StrContains(t, response.Body.String(), aclRolesPath+"/new")
	must.StrContains(t, response.Body.String(), ">2</span>")
}

func TestLegacyAccessControlAliasUsesCanonicalLinks(t *testing.T) {
	backend := newAccessControlBackend(t, []api.ACLTokenListStub{})
	defer backend.Close()

	handler := NewAccessControlHandler(newJobsTestHandler(t, backend.URL))
	alias := rewritePathPrefix(legacyTokensPath, aclTokensPath, handler)
	response := serveAccessControl(t, alias, legacyTokensPath)

	must.StrContains(t, response.Body.String(), aclTokensPath+"/new")
	must.StrNotContains(t, response.Body.String(), `href="`+legacyTokensPath+`/new`)
}

func TestAccessControlOverviewRejectsUnsupportedMethods(t *testing.T) {
	response := httptest.NewRecorder()
	NewAccessControlHandler(NewHandler(nil)).ServeHTTP(response, managementRequest(http.MethodPost, aclBasePath, nil))
	must.Eq(t, http.StatusMethodNotAllowed, response.Code)
	must.Eq(t, http.MethodGet, response.Header().Get("Allow"))
}

func newAccessControlBackend(t *testing.T, tokens []api.ACLTokenListStub) *httptest.Server {
	t.Helper()
	return newACLManagementBackend(t, func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/v1/acl/tokens" {
			return false
		}
		writeJSON(t, w, tokens)
		return true
	})
}

func serveAccessControl(t *testing.T, handler http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, managementRequest(http.MethodGet, path, nil))
	must.Eq(t, http.StatusOK, response.Code)
	return response
}

func aclStateRequest(method, path string, info *ACLTokenInfo, htmx bool) *http.Request {
	request := httptest.NewRequest(method, path, strings.NewReader(""))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if htmx {
		request.Header.Set("HX-Request", "true")
	}
	if info == nil {
		return request
	}
	return request.WithContext(WithPermissions(request.Context(), NewUserPermissions(info)))
}

func TestAccessControlWithACLsDisabled(t *testing.T) {
	var backendCalls atomic.Int32
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/v1/acl/") {
			backendCalls.Add(1)
		}
		http.NotFound(w, r)
	}))
	defer backend.Close()

	handler := NewAccessControlHandler(newJobsTestHandler(t, backend.URL))
	disabled := &ACLTokenInfo{IsValid: true, ACLEnabled: false}
	paths := []string{
		aclBasePath, aclPoliciesPath, aclPoliciesPath + "/new", aclPoliciesPath + "/x",
		aclTokensPath, aclTokensPath + "/new", aclRolesPath, aclRolesPath + "/new",
	}
	for _, path := range paths {
		for _, htmx := range []bool{false, true} {
			t.Run(fmt.Sprintf("GET %s htmx=%t", path, htmx), func(t *testing.T) {
				response := httptest.NewRecorder()
				handler.ServeHTTP(response, aclStateRequest(http.MethodGet, path, disabled, htmx))
				must.Eq(t, http.StatusOK, response.Code)
				must.StrContains(t, response.Body.String(), "ACL is disabled")
				must.StrNotContains(t, response.Body.String(), "requires a management token")
				must.Eq(t, htmx, !strings.Contains(strings.ToLower(response.Body.String()), "<!doctype html"))
			})
		}
		for _, method := range []string{http.MethodPost, http.MethodDelete} {
			t.Run(method+" "+path, func(t *testing.T) {
				response := httptest.NewRecorder()
				handler.ServeHTTP(response, aclStateRequest(method, path, disabled, false))
				must.Eq(t, http.StatusConflict, response.Code)
				must.StrContains(t, response.Body.String(), "ACL is disabled")
			})
		}
	}
	t.Run("unknown sub-path stays 404", func(t *testing.T) {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, aclStateRequest(http.MethodGet, aclBasePath+"/not-a-route", disabled, false))
		must.Eq(t, http.StatusNotFound, response.Code)
	})
	t.Run("legacy alias", func(t *testing.T) {
		response := httptest.NewRecorder()
		rewritePathPrefix(legacyTokensPath, aclTokensPath, handler).ServeHTTP(response, aclStateRequest(http.MethodGet, legacyTokensPath, disabled, false))
		must.Eq(t, http.StatusOK, response.Code)
		must.StrContains(t, response.Body.String(), "ACL is disabled")
	})
	must.Eq(t, int32(0), backendCalls.Load())
}

func TestAccessControlFailsClosedWhenACLStateIsNotDisabled(t *testing.T) {
	for name, info := range map[string]*ACLTokenInfo{
		"no permissions in context": nil,
		"unknown token info":        {IsValid: false, ACLEnabled: true},
		"client token":              {Token: &api.ACLToken{Type: "client"}, IsValid: true, ACLEnabled: true},
	} {
		t.Run(name, func(t *testing.T) {
			handler := NewAccessControlHandler(NewHandler(nil))
			response := httptest.NewRecorder()
			handler.ServeHTTP(response, aclStateRequest(http.MethodGet, aclTokensPath, info, false))
			must.Eq(t, http.StatusForbidden, response.Code)
			must.StrContains(t, response.Body.String(), "management token")
			must.StrNotContains(t, response.Body.String(), "ACL is disabled")
		})
	}
}
