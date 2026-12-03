// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package nomad

import (
	"context"
	"encoding/base64"
	"net"
	"net/rpc"
	"testing"
	"time"

	msgpackrpc "github.com/hashicorp/net-rpc-msgpackrpc"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/helper/pool"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/testutil"
	"github.com/shoenig/test/must"
)

// unsignedToken returns a JWT with the given header and an invalid signature.
func unsignedToken(header string) string {
	enc := func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }
	return enc(header) + "." + enc(`{}`) + "." + enc("signature")
}

func TestEncrypter_VerifyClaim_KeyIDType(t *testing.T) {
	ci.Parallel(t)

	e := &Encrypter{keyring: map[string]*keyset{}}
	for _, kid := range []string{`1`, `true`, `{}`, `["a"]`} {
		t.Run(kid, func(t *testing.T) {
			_, err := e.VerifyClaim(unsignedToken(`{"alg":"EdDSA","kid":` + kid + `}`))
			must.ErrorContains(t, err, "key ID header")
		})
	}
}

// A token with a malformed key ID header is refused over RPC, and the server
// keeps serving.
func TestRPC_MalformedKeyIDHeader(t *testing.T) {
	ci.Parallel(t)

	s1, _, cleanup := TestACLServer(t, func(c *Config) { c.NumSchedulers = 0 })
	t.Cleanup(cleanup)
	testutil.WaitForLeader(t, s1.RPC)
	codec := rpcClient(t, s1)

	req := &structs.JobListRequest{QueryOptions: structs.QueryOptions{
		Region:    "global",
		Namespace: structs.DefaultNamespace,
		AuthToken: unsignedToken(`{"alg":"EdDSA","kid":1}`),
	}}
	var resp structs.JobListResponse
	err := msgpackrpc.CallWithCodec(codec, "Job.List", req, &resp)
	must.Error(t, err)

	var ping struct{}
	must.NoError(t, msgpackrpc.CallWithCodec(codec, "Status.Ping", &structs.GenericRequest{}, &ping))
}

type panicEndpoint struct{}

func (panicEndpoint) Do(_ *struct{}, _ *struct{}) error { panic("test panic") }

// A panic in an RPC handler closes that connection instead of stopping the
// server process.
func TestRPC_HandlerPanicClosesConnection(t *testing.T) {
	ci.Parallel(t)

	s1, cleanup := TestServer(t, func(c *Config) { c.NumSchedulers = 0 })
	t.Cleanup(cleanup)

	server := rpc.NewServer()
	must.NoError(t, server.RegisterName("Panic", panicEndpoint{}))

	serverConn, clientConn := net.Pipe()
	done := make(chan struct{})
	go func() {
		defer close(done)
		s1.rpcHandler.handleNomadConn(context.Background(), serverConn, server)
	}()

	client := rpc.NewClientWithCodec(pool.NewClientCodec(clientConn))
	t.Cleanup(func() { _ = client.Close() })
	err := client.Call("Panic.Do", &struct{}{}, &struct{}{})
	must.Error(t, err)

	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("connection handler did not return after the panic")
	}
}
