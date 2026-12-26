// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package nomad

import (
	"testing"

	msgpackrpc "github.com/hashicorp/net-rpc-msgpackrpc"
	"github.com/shoenig/test/must"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/testutil"
)

// The digest covers the client secret, so it is only for callers who may read
// the secret. Replication between regions compares it.
func TestACLEndpoint_ListAuthMethods_Hash(t *testing.T) {
	ci.Parallel(t)

	s, root, cleanup := TestACLServer(t, nil)
	defer cleanup()
	codec := rpcClient(t, s)
	testutil.WaitForLeader(t, s.RPC)

	method := mock.ACLOIDCAuthMethod()
	method.SetHash()
	must.NoError(t, s.fsm.State().UpsertACLAuthMethods(1000, []*structs.ACLAuthMethod{method}))
	token := mock.ACLToken()
	must.NoError(t, s.fsm.State().UpsertACLTokens(structs.MsgTypeTestSetup, 1001, []*structs.ACLToken{token}))

	cases := []struct {
		name, token string
		wantHash    bool
	}{
		{name: "anonymous"},
		{name: "unknown token", token: "00000000-0000-0000-0000-000000000000"},
		{name: "client token", token: token.SecretID},
		{name: "management token", token: root.SecretID, wantHash: true},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := &structs.ACLAuthMethodListRequest{Region: "global", AuthToken: tc.token}
			var resp structs.ACLAuthMethodListResponse
			must.NoError(t, msgpackrpc.CallWithCodec(codec, structs.ACLListAuthMethodsRPCMethod, req, &resp))
			must.Len(t, 1, resp.AuthMethods)
			must.EqOp(t, method.Name, resp.AuthMethods[0].Name)
			must.EqOp(t, tc.wantHash, len(resp.AuthMethods[0].Hash) > 0)
		})
	}
}
