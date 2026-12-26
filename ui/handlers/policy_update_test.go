// SPDX-License-Identifier: MPL-2.0

package handlers

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/open-wander/wander/api"
	"github.com/shoenig/test/must"
)

func TestPolicyUpdate(t *testing.T) {
	const rules = `namespace "default" { policy = "read" }`
	job := &api.JobACL{Namespace: "default", JobID: "web"}

	// multipartRequest is what the editor sends: a FormData body.
	multipartRequest := func(t *testing.T, fields map[string]string) *http.Request {
		var body bytes.Buffer
		w := multipart.NewWriter(&body)
		for k, v := range fields {
			must.NoError(t, w.WriteField(k, v))
		}
		must.NoError(t, w.Close())
		request := managementRequest(http.MethodPost, aclPoliciesPath+"/read-jobs", nil)
		out := httptest.NewRequest(http.MethodPost, request.URL.Path, &body).WithContext(context.WithoutCancel(request.Context()))
		out.Header.Set("Content-Type", w.FormDataContentType())
		return out
	}
	formRequest := func(_ *testing.T, fields map[string]string) *http.Request {
		form := url.Values{}
		for k, v := range fields {
			form.Set(k, v)
		}
		return managementRequest(http.MethodPost, aclPoliciesPath+"/read-jobs", form)
	}

	encodings := map[string]func(*testing.T, map[string]string) *http.Request{
		"multipart":  multipartRequest,
		"urlencoded": formRequest,
	}
	cases := []struct {
		name  string
		rules string
		code  int
	}{
		{name: "rules are kept", rules: rules, code: http.StatusOK},
		{name: "empty rules are refused", rules: "", code: http.StatusBadRequest},
	}
	for encoding, request := range encodings {
		for _, tc := range cases {
			t.Run(encoding+" "+tc.name, func(t *testing.T) {
				var updated *api.ACLPolicy
				backend := newACLManagementBackend(t, func(w http.ResponseWriter, r *http.Request) bool {
					if r.URL.Path != "/v1/acl/policy/read-jobs" {
						return false
					}
					if r.Method == http.MethodGet {
						writeJSON(t, w, api.ACLPolicy{Name: "read-jobs", Rules: "old", JobACL: job})
						return true
					}
					must.NoError(t, json.NewDecoder(r.Body).Decode(&updated))
					return true
				})
				defer backend.Close()

				handler := NewPoliciesHandler(newJobsTestHandler(t, backend.URL))
				response := httptest.NewRecorder()
				handler.ServeHTTP(response, request(t, map[string]string{"description": "new", "rules": tc.rules}))

				must.Eq(t, tc.code, response.Code)
				if tc.code != http.StatusOK {
					must.Nil(t, updated)
					// The editor shows the response body.
					must.StrContains(t, response.Body.String(), "Rules are required")
					return
				}
				must.NotNil(t, updated)
				must.Eq(t, rules, updated.Rules)
				must.Eq(t, "new", updated.Description)
				must.Eq(t, job, updated.JobACL)
			})
		}
	}
}
