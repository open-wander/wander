// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package agent

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/shoenig/test/must"
)

// A job whose body names no namespace takes the one in the query string, after
// the target of its scaling policy has been built. Who may read the policy has
// to follow the namespace the job is in, not the one the target records.
func TestHTTP_ScalingPolicy_NamespaceFromQuery(t *testing.T) {
	ci.Parallel(t)

	httpACLTest(t, nil, func(s *TestAgent) {
		store := s.Agent.server.State()

		prod := mock.Namespace()
		prod.Name = "prod"
		must.NoError(t, store.UpsertNamespaces(900, []*structs.Namespace{prod}))

		prodToken := mock.CreatePolicyAndToken(t, store, 902, "prod-scale",
			`namespace "prod" { policy = "scale" }`)
		defaultToken := mock.CreatePolicyAndToken(t, store, 904, "default-scale",
			`namespace "default" { policy = "scale" }`)

		body := `{"Job":{"ID":"scaled","Name":"scaled","Type":"service","Datacenters":["dc1"],
			"TaskGroups":[{"Name":"g","Count":1,"Scaling":{"Min":1,"Max":3,"Enabled":true,"Policy":{}},
			"Tasks":[{"Name":"t","Driver":"mock_driver","Resources":{"CPU":100,"MemoryMB":64}}]}]}}`

		do := func(method, url, payload string, token *structs.ACLToken) *httptest.ResponseRecorder {
			req, err := http.NewRequest(method, url, strings.NewReader(payload))
			must.NoError(t, err)
			setToken(req, token)
			w := httptest.NewRecorder()
			s.Server.mux.ServeHTTP(w, req)
			return w
		}

		register := do(http.MethodPut, "/v1/jobs?namespace=prod", body, s.RootToken)
		must.Eq(t, http.StatusOK, register.Code, must.Sprint(register.Body.String()))

		job, err := store.JobByID(nil, "prod", "scaled")
		must.NoError(t, err)
		must.NotNil(t, job)
		id := job.TaskGroups[0].Scaling.ID

		cases := []struct {
			name      string
			namespace string
			token     *structs.ACLToken
			status    int
		}{
			{name: "rights on the job's namespace", namespace: "prod", token: prodToken, status: http.StatusOK},
			{name: "rights on default only", namespace: "default", token: defaultToken, status: http.StatusNotFound},
			{name: "management token", namespace: "prod", token: s.RootToken, status: http.StatusOK},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				got := do(http.MethodGet, "/v1/scaling/policy/"+id+"?namespace="+tc.namespace, "", tc.token)
				must.Eq(t, tc.status, got.Code, must.Sprint(got.Body.String()))
			})
		}
	})
}
