// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package allocrunner

import (
	"crypto/ed25519"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	jwt "github.com/golang-jwt/jwt/v5"
	consulapi "github.com/hashicorp/consul/api"
	"github.com/shoenig/test/must"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/client/consul"
	cstate "github.com/open-wander/wander/client/state"
	cstructs "github.com/open-wander/wander/client/structs"
	"github.com/open-wander/wander/helper/testlog"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/nomad/structs/config"
)

// testConsulACL is a Consul that issues a token per requested_by. A login
// whose requested_by is in refuse gets that status every time, and one in
// flaky gets it once. Token lookups get self, or succeed when it is zero. It
// records each login as "<requested_by> <auth method>" and each logout's
// token.
type testConsulACL struct {
	refuse  map[string]int
	flaky   map[string]int
	self    int
	mu      sync.Mutex
	logins  []string
	logouts []string
}

func (f *testConsulACL) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch r.URL.Path {
	case "/v1/acl/login":
		var params consulapi.ACLLoginParams
		_ = json.NewDecoder(r.Body).Decode(&params)
		by := params.Meta["requested_by"]
		f.logins = append(f.logins, by+" "+params.AuthMethod)
		status := f.refuse[by]
		if code, ok := f.flaky[by]; ok {
			status = code
			delete(f.flaky, by)
		}
		if status != 0 {
			w.WriteHeader(status)
			_, _ = w.Write([]byte("Permission denied"))
			return
		}
		_ = json.NewEncoder(w).Encode(consulapi.ACLToken{AccessorID: "accessor-" + by, SecretID: "secret-" + by})
	case "/v1/acl/token/self":
		if f.self != 0 {
			w.WriteHeader(f.self)
			return
		}
		_, _ = w.Write([]byte(`{}`))
	case "/v1/acl/logout":
		f.logouts = append(f.logouts, r.Header.Get("X-Consul-Token"))
	}
}

func (f *testConsulACL) seen() (logins, logouts []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.logins...), append([]string(nil), f.logouts...)
}

// testConsulLoginAlloc returns an allocation with two tasks, "web" with a
// consul_default identity and "side" without, a group service "api" and a
// task service "db" on web, each holding a signed identity token.
func testConsulLoginAlloc(t *testing.T) *structs.Allocation {
	t.Helper()
	alloc := mock.Alloc()
	tg := alloc.Job.TaskGroups[0]
	web := tg.Tasks[0]
	web.Identities = []*structs.WorkloadIdentity{{Name: structs.ConsulTaskIdentityName, Audience: []string{"consul.io"}}}
	web.Services = []*structs.Service{{Name: "db", Provider: structs.ServiceProviderConsul,
		Identity: &structs.WorkloadIdentity{Name: "consul-service_web-db-", ServiceName: "db"}}}
	side := web.Copy()
	side.Name, side.Identities, side.Services = "side", nil, nil
	tg.Tasks = append(tg.Tasks, side)
	tg.Services = []*structs.Service{{Name: "api", Provider: structs.ServiceProviderConsul,
		Identity: &structs.WorkloadIdentity{Name: "consul-service_api-", ServiceName: "api"}}}

	_, key, err := ed25519.GenerateKey(nil)
	must.NoError(t, err)
	claims := jwt.RegisteredClaims{ExpiresAt: jwt.NewNumericDate(time.Now().Add(time.Hour))}
	token, err := jwt.NewWithClaims(jwt.SigningMethodEdDSA, claims).SignedString(key)
	must.NoError(t, err)
	for _, owned := range tg.NamedIdentities() {
		alloc.SetNamedIdentityToken(structs.WorkloadIdentityRef{Owner: owned.Owner, IdentityName: owned.Identity.Name}, token)
	}
	return alloc
}

// testConsulLoginHook returns a login hook for alloc against f, with the
// state store it saves to, and a function that returns the events each task
// was sent.
func testConsulLoginHook(t *testing.T, alloc *structs.Allocation, f *testConsulACL, db cstate.StateDB) (*consulLoginHook, func() map[string][]string) {
	t.Helper()
	srv := httptest.NewServer(f)
	t.Cleanup(srv.Close)
	logins, err := consul.NewLogins(&config.ConsulConfig{Addr: strings.TrimPrefix(srv.URL, "http://")})
	must.NoError(t, err)

	var mu sync.Mutex
	events := map[string][]string{}
	h := newConsulLoginHook(consulLoginHookConfig{
		alloc:     func() *structs.Allocation { return alloc },
		logins:    logins,
		consul:    &config.ConsulConfig{TaskAuthMethod: "tasks", ServiceAuthMethod: "services"},
		nodeID:    "node-1",
		resources: cstructs.NewAllocHookResources(),
		stateDB:   db,
		emit: func(task string, event *structs.TaskEvent) {
			mu.Lock()
			defer mu.Unlock()
			events[task] = append(events[task], event.DisplayMessage)
		},
		logger: testlog.HCLogger(t),
	})
	h.backoff = func(int) time.Duration { return time.Millisecond }
	return h, func() map[string][]string {
		mu.Lock()
		defer mu.Unlock()
		return events
	}
}

var (
	testWebOwner = structs.TaskIdentityOwner("web")
	testAPIOwner = structs.WorkloadIdentityOwner{Kind: structs.WorkloadIdentityOwnerService, Name: "/api/"}
	testDBOwner  = structs.WorkloadIdentityOwner{Kind: structs.WorkloadIdentityOwnerService, Name: "web/db/"}
)

// TestConsulLoginHook_LoginAndLogout logs in the task with a Consul identity
// and both services, each with its own auth method and requested_by, and
// hands the tokens to the other hooks. Once the allocation stops every token
// is logged out and the saved list cleared.
func TestConsulLoginHook_LoginAndLogout(t *testing.T) {
	ci.Parallel(t)

	f := &testConsulACL{}
	alloc := testConsulLoginAlloc(t)
	db := cstate.NewMemDB(testlog.HCLogger(t))
	h, _ := testConsulLoginHook(t, alloc, f, db)

	must.NoError(t, h.Prerun())
	logins, _ := f.seen()
	must.Eq(t, []string{"nomad_task_web tasks", "nomad_service_api services", "nomad_service_db services"}, logins)
	must.Eq(t, cstructs.ConsulLogin{Token: "secret-nomad_task_web"}, h.resources.GetConsulLogin(testWebOwner))
	must.Eq(t, cstructs.ConsulLogin{Token: "secret-nomad_service_api"}, h.resources.GetConsulLogin(testAPIOwner))
	must.Eq(t, cstructs.ConsulLogin{Token: "secret-nomad_service_db"}, h.resources.GetConsulLogin(testDBOwner))
	must.Eq(t, cstructs.ConsulLogin{}, h.resources.GetConsulLogin(structs.TaskIdentityOwner("side")))
	saved, err := db.GetAllocConsulTokens(alloc.ID)
	must.NoError(t, err)
	must.Len(t, 3, saved.Tokens)

	must.NoError(t, consulLogoutHook{login: h}.Postrun())
	_, logouts := f.seen()
	must.Eq(t, []string{"secret-nomad_task_web", "secret-nomad_service_api", "secret-nomad_service_db"}, logouts)
	saved, err = db.GetAllocConsulTokens(alloc.ID)
	must.NoError(t, err)
	must.Nil(t, saved)
}

// TestConsulLoginHook_Refused has Consul refuse one login. A refused service
// login fails the allocation, naming the service; a refused task login is
// left for the task to fail on, and the other logins go ahead.
func TestConsulLoginHook_Refused(t *testing.T) {
	ci.Parallel(t)

	t.Run("service", func(t *testing.T) {
		f := &testConsulACL{refuse: map[string]int{"nomad_service_api": http.StatusForbidden}}
		h, _ := testConsulLoginHook(t, testConsulLoginAlloc(t), f, cstate.NewMemDB(testlog.HCLogger(t)))
		err := h.Prerun()
		must.ErrorContains(t, err, `Consul login for service "api" refused`)
		must.ErrorContains(t, err, "Permission denied")
	})

	t.Run("task", func(t *testing.T) {
		f := &testConsulACL{refuse: map[string]int{"nomad_task_web": http.StatusForbidden}}
		h, _ := testConsulLoginHook(t, testConsulLoginAlloc(t), f, cstate.NewMemDB(testlog.HCLogger(t)))
		must.NoError(t, h.Prerun())
		login := h.resources.GetConsulLogin(testWebOwner)
		must.Eq(t, "", login.Token)
		must.ErrorContains(t, login.Err, `auth method "tasks"`)
		must.Eq(t, "secret-nomad_service_api", h.resources.GetConsulLogin(testAPIOwner).Token)
	})
}

// TestConsulLoginHook_RetryEvents fails each login once with a reply a retry
// can fix. Every login goes ahead on its retry, and the first failure is told
// to the login's tasks once: a task's to it, a group service's to every task.
func TestConsulLoginHook_RetryEvents(t *testing.T) {
	ci.Parallel(t)

	f := &testConsulACL{flaky: map[string]int{
		"nomad_task_web":    http.StatusInternalServerError,
		"nomad_service_api": http.StatusInternalServerError,
	}}
	h, events := testConsulLoginHook(t, testConsulLoginAlloc(t), f, cstate.NewMemDB(testlog.HCLogger(t)))
	must.NoError(t, h.Prerun())
	must.Eq(t, "secret-nomad_task_web", h.resources.GetConsulLogin(testWebOwner).Token)

	got := events()
	must.Len(t, 2, got["web"])
	must.Len(t, 1, got["side"])
	for _, event := range append(got["web"], got["side"]...) {
		must.StrContains(t, event, "Consul: failed to log in, retrying")
	}
}

// TestConsulLoginHook_Restore runs the hook again on a restarted client with
// the saved tokens. A token Consul still holds, or cannot vouch for while
// unreachable, is kept; one Consul no longer holds leads to a new login.
func TestConsulLoginHook_Restore(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name   string
		self   int
		logins int
	}{
		{name: "held", logins: 3},
		{name: "unreachable", self: http.StatusInternalServerError, logins: 3},
		{name: "gone", self: http.StatusForbidden, logins: 6},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &testConsulACL{}
			alloc := testConsulLoginAlloc(t)
			db := cstate.NewMemDB(testlog.HCLogger(t))
			first, _ := testConsulLoginHook(t, alloc, f, db)
			must.NoError(t, first.Prerun())

			f.self = tc.self
			restored, _ := testConsulLoginHook(t, alloc, f, db)
			must.NoError(t, restored.Prerun())
			logins, _ := f.seen()
			must.Len(t, tc.logins, logins)
			must.Eq(t, "secret-nomad_task_web", restored.resources.GetConsulLogin(testWebOwner).Token)
			saved, err := db.GetAllocConsulTokens(alloc.ID)
			must.NoError(t, err)
			must.Len(t, 3, saved.Tokens)
		})
	}
}
