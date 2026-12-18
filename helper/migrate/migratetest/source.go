// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// Package migratetest provides a fake source cluster for tests of the
// migration export. It answers only the read endpoints the export uses, with
// response shapes taken from the public HTTP API documentation.
package migratetest

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

// Secret values in the fake source. A test asserts that none of them is ever
// printed, and that the token IDs never reach the export.
const (
	Token          = "fake-source-token"
	VariableValue  = "variable-value-must-not-print"
	CSISecretValue = "csi-secret-must-not-export"
	AccessorID     = "accessor-id-must-not-export"
	SecretID       = "secret-id-must-not-export"
)

// Response is what the fake returns for one request.
type Response struct {
	Status int
	Body   string
}

// Source is a fake source cluster. Routes are keyed by path and the encoded
// query, for example "/v1/jobs?namespace=default".
type Source struct {
	*httptest.Server

	mu      sync.Mutex
	Routes  map[string]Response
	methods []string
}

// Methods returns the HTTP methods of every request received.
func (s *Source) Methods() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.methods...)
}

// NewSource starts a fake source with the routes of Full. A request without
// the token is answered with 403; an unknown route with 404.
func NewSource(t testing.TB) *Source {
	t.Helper()
	s := &Source{Routes: Full()}
	s.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.methods = append(s.methods, r.Method)
		key := r.URL.Path
		if q := r.URL.Query().Encode(); q != "" {
			key += "?" + q
		}
		resp, ok := s.Routes[key]
		s.mu.Unlock()

		if r.Header.Get("X-Nomad-Token") != Token {
			http.Error(w, "Permission denied", http.StatusForbidden)
			return
		}
		if !ok {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		status := resp.Status
		if status == 0 {
			status = http.StatusOK
		}
		if status != http.StatusOK {
			// The body of an error carries a secret, so a test notices if
			// the export ever passes an error body on.
			http.Error(w, "denied "+VariableValue, status)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(resp.Body))
	}))
	t.Cleanup(s.Close)
	return s
}

// Full returns the routes of a source with two namespaces and one object of
// each type, a job with a job file and one without, a periodic child job, a
// CSI volume with secrets, and fields a later release might add.
func Full() map[string]Response {
	ok := func(body string) Response { return Response{Body: body} }
	return map[string]Response{
		"/v1/agent/self": ok(`{"config":{"Version":{"Version":"2.0.6","VersionPrerelease":""}},"member":{"Tags":{"build":"2.0.6"}}}`),
		"/v1/namespaces": ok(`[{"Name":"default","Description":"Default shared namespace"},{"Name":"team","Description":"Team","FutureNamespaceField":true}]`),
		"/v1/node/pools": ok(`[{"Name":"all"},{"Name":"default"},{"Name":"gpu","Description":"GPU nodes"}]`),

		"/v1/acl/policies":        ok(`[{"Name":"readonly"}]`),
		"/v1/acl/policy/readonly": ok(`{"Name":"readonly","Rules":"namespace \"*\" { policy = \"read\" }"}`),
		"/v1/acl/roles":           ok(`[{"ID":"role-1","Name":"ops"}]`),
		"/v1/acl/role/role-1":     ok(`{"ID":"role-1","Name":"ops","Policies":[{"Name":"readonly"}]}`),
		"/v1/acl/tokens": ok(`[{"AccessorID":"` + AccessorID + `","SecretID":"` + SecretID + `","Name":"deployer","Type":"client",` +
			`"Policies":["readonly"],"Roles":[{"ID":"role-1","Name":"ops"}],"Global":true,"ExpirationTime":"2027-01-01T00:00:00Z"}]`),

		"/v1/vars?namespace=default":       ok(`[{"Namespace":"default","Path":"app/db"}]`),
		"/v1/var/app/db?namespace=default": ok(`{"Namespace":"default","Path":"app/db","Items":{"password":"` + VariableValue + `"}}`),
		"/v1/vars?namespace=team":          ok(`[]`),

		"/v1/volumes?namespace=default&type=host": ok(`[{"ID":"hv-1","Name":"data"}]`),
		"/v1/volume/host/hv-1?namespace=default":  ok(`{"ID":"hv-1","Name":"data","Namespace":"default","NodeID":"node-1","HostPath":"/srv/data"}`),
		"/v1/volumes?namespace=team&type=host":    ok(`[]`),

		"/v1/volumes?namespace=default&type=csi": ok(`[{"ID":"csi-1"}]`),
		"/v1/volume/csi/csi-1?namespace=default": ok(`{"ID":"csi-1","Name":"db","Namespace":"default","PluginID":"aws-ebs","ExternalID":"vol-123",` +
			`"RequestedCapabilities":[{"AccessMode":"single-node-writer","AttachmentMode":"file-system"}],` +
			`"MountOptions":{"FsType":"ext4"},"Topologies":[{"Segments":{"zone":"a"}}],"Capacity":10737418240,` +
			`"Parameters":{"type":"gp3"},"Context":{"k":"v"},"Secrets":{"key":"` + CSISecretValue + `"},` +
			`"Allocations":[],"Schedulable":true}`),
		"/v1/volumes?namespace=team&type=csi": ok(`[]`),

		"/v1/jobs?namespace=default": ok(`[{"ID":"web","Namespace":"default"},{"ID":"batch","Namespace":"default"},` +
			`{"ID":"batch/periodic-1700000000","ParentID":"batch","Namespace":"default"}]`),
		"/v1/job/web?namespace=default": ok(`{"ID":"web","Name":"web","Namespace":"default","Version":3,"FutureJobField":{"x":1}}`),
		"/v1/job/web/submission?namespace=default&version=3": ok(`{"Source":"job \"web\" {}","Format":"hcl2",` +
			`"VariableFlags":{"image":"nginx"},"Variables":""}`),
		"/v1/job/batch?namespace=default": ok(`{"ID":"batch","Name":"batch","Namespace":"default","Version":0}`),
		"/v1/jobs?namespace=team":         ok(`[]`),
	}
}
