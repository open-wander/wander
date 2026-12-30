// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package nomad

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/helper/testlog"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/nomad/structs/config"
	"github.com/shoenig/test/must"
)

// silentVault returns the config for a Vault server that accepts requests and
// never answers them, and a channel that receives a value for each request.
func silentVault(t *testing.T) (*config.VaultConfig, <-chan struct{}) {
	t.Helper()
	requests := make(chan struct{}, 100)
	release := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		requests <- struct{}{}
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	t.Cleanup(func() {
		close(release)
		srv.Close()
	})
	return &config.VaultConfig{
		Enabled: new(true),
		Token:   "token",
		Addr:    srv.URL,
	}, requests
}

func waitOrFail(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
	}
}

// Test that a request that Vault does not answer does not hold up a stop or a
// change of the configuration.
func TestVaultClient_InterruptsRequests(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name string
		stop func(*vaultClient) error
	}{
		{name: "stop", stop: func(c *vaultClient) error {
			c.Stop()
			return nil
		}},
		{name: "disable", stop: func(c *vaultClient) error {
			return c.SetConfig(&config.VaultConfig{Enabled: new(false)})
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			conf, requests := silentVault(t)
			client, err := NewVaultClient(conf, testlog.HCLogger(t), nil, nil)
			must.NoError(t, err)
			waitOrFail(t, requests, "the first request")

			start := time.Now()
			must.NoError(t, tc.stop(client))
			must.Less(t, 10*time.Second, time.Since(start))
			must.False(t, client.Running())
		})
	}
}

// Test that an interrupted revocation is reported, as the caller deletes the
// accessors from the state store once they are revoked.
func TestVaultClient_ParallelRevoke_Cancel(t *testing.T) {
	ci.Parallel(t)

	conf, _ := silentVault(t)
	client, err := NewVaultClient(conf, testlog.HCLogger(t), nil, nil)
	must.NoError(t, err)
	defer client.Stop()
	client.SetActive(true)
	client.l.Lock()
	client.connEstablished = true
	client.l.Unlock()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	// The handlers may or may not start a request, so try more than once.
	for range 50 {
		err := client.parallelRevoke(ctx, []*structs.VaultAccessor{{Accessor: "a"}, {Accessor: "b"}})
		must.Error(t, err)
	}
}
