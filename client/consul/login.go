// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Consul Workload Logins
//
// Project: Wander
//
// Logs tasks and services in to Consul with their workload identities, checks
// a token recovered after a client restart, and logs it out when the
// allocation stops. No request carries the client agent's own token.
// -------------------------------------------------------------------------------

package consul

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"

	consulapi "github.com/hashicorp/consul/api"

	"github.com/open-wander/wander/client/identitylogin"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/nomad/structs/config"
)

// Logins logs workloads in to Consul and out again.
type Logins struct {
	acl *consulapi.ACL
}

// NewLogins builds the login client from the agent's Consul settings. With
// the token empty the API library falls back to CONSUL_HTTP_TOKEN and
// CONSUL_HTTP_TOKEN_FILE, so an empty token file is set as well.
func NewLogins(cfg *config.ConsulConfig) (*Logins, error) {
	apiCfg, err := cfg.ApiConfig()
	if err != nil {
		return nil, err
	}
	apiCfg.Token = ""
	apiCfg.TokenFile = os.DevNull
	client, err := consulapi.NewClient(apiCfg)
	if err != nil {
		return nil, err
	}
	return &Logins{acl: client.ACL()}, nil
}

// Backend returns the login backend for one workload. authMethod is the auth
// method it logs in with; nodeID and requestedBy go into the token's metadata
// so an operator can tell whose token it is.
func (l *Logins) Backend(authMethod, nodeID, requestedBy string) *LoginBackend {
	return &LoginBackend{
		acl:        l.acl,
		authMethod: authMethod,
		meta:       map[string]string{"node_id": nodeID, "requested_by": requestedBy},
	}
}

// Check reports whether Consul still holds token. An error marked
// recoverable means Consul could not answer.
func (l *Logins) Check(ctx context.Context, token string) error {
	_, _, err := l.acl.TokenReadSelf((&consulapi.QueryOptions{Token: token}).WithContext(ctx))
	return sortError(err)
}

// Logout destroys a token from a login.
func (l *Logins) Logout(ctx context.Context, token string) error {
	_, err := l.acl.Logout((&consulapi.WriteOptions{Token: token}).WithContext(ctx))
	return err
}

// LoginBackend logs one workload in to Consul with its identity token.
type LoginBackend struct {
	acl        *consulapi.ACL
	authMethod string
	meta       map[string]string
}

// Name returns how messages refer to Consul.
func (b *LoginBackend) Name() string {
	return "Consul"
}

// Login exchanges jwt for a Consul token.
func (b *LoginBackend) Login(ctx context.Context, jwt string) (identitylogin.Result, error) {
	params := &consulapi.ACLLoginParams{AuthMethod: b.authMethod, BearerToken: jwt, Meta: b.meta}
	token, _, err := b.acl.Login(params, (&consulapi.WriteOptions{}).WithContext(ctx))
	if err != nil {
		return identitylogin.Result{}, sortError(fmt.Errorf("auth method %q: %w", b.authMethod, err))
	}
	return identitylogin.Result{Token: token.SecretID, Accessor: token.AccessorID}, nil
}

// IsRefusal reports whether Consul refused a request: a 4xx reply other than
// 429. Anything else, such as an outage, may succeed when tried again.
func IsRefusal(err error) bool {
	var status consulapi.StatusError
	return errors.As(err, &status) && status.Code >= 400 && status.Code < 500 && status.Code != http.StatusTooManyRequests
}

// sortError marks err recoverable unless Consul refused the request. Consul
// answers a bad or expired JWT with 500, so those are retried like an outage.
func sortError(err error) error {
	if err == nil || IsRefusal(err) {
		return err
	}
	return structs.NewRecoverableError(err, true)
}
