// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package raftutil

import (
	"encoding/json"
	"testing"

	"github.com/hashicorp/raft"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/shoenig/test/must"
)

// The printed log is shared when debugging, so it must not carry credentials
// that older servers wrote into it.
func TestDecode_RedactsCredentials(t *testing.T) {
	ci.Parallel(t)

	const secret = "do-not-print-me"

	node := mock.Node()
	node.SecretID = secret

	aclToken := mock.ACLToken()
	aclToken.SecretID = secret

	alloc := mock.Alloc()
	alloc.SignedIdentities = map[string]string{"web": secret}

	job := mock.Job()
	job.VaultToken = secret
	job.ConsulToken = secret

	eval := mock.Eval()
	eval.LeaderACL = secret

	volume := &structs.CSIVolume{
		ID:           "vol",
		Secrets:      structs.CSISecrets{"password": secret},
		MountOptions: &structs.CSIMountOptions{MountFlags: []string{secret}},
	}

	write := structs.WriteRequest{AuthToken: secret}

	authMethod := mock.ACLOIDCAuthMethod()
	authMethod.Config.OIDCClientSecret = secret

	testCases := []struct {
		name    string
		msgType structs.MessageType
		req     any
		// keeps is a value that must still be printed
		keeps string
	}{
		{
			name:    "node secret and request token",
			msgType: structs.NodeRegisterRequestType,
			req:     &structs.NodeRegisterRequest{Node: node, WriteRequest: write},
			keeps:   node.ID,
		},
		{
			name:    "ACL token secret",
			msgType: structs.ACLTokenUpsertRequestType,
			req:     &structs.ACLTokenUpsertRequest{Tokens: []*structs.ACLToken{aclToken}},
			keeps:   aclToken.AccessorID,
		},
		{
			name:    "one time secret",
			msgType: structs.OneTimeTokenUpsertRequestType,
			req: &structs.OneTimeToken{
				AccessorID:      aclToken.AccessorID,
				OneTimeSecretID: secret,
			},
			keeps: aclToken.AccessorID,
		},
		{
			name:    "job tokens",
			msgType: structs.JobRegisterRequestType,
			req:     &structs.JobRegisterRequest{Job: job},
			keeps:   job.ID,
		},
		{
			name:    "leader token on an evaluation",
			msgType: structs.EvalUpdateRequestType,
			req:     &structs.EvalUpdateRequest{Evals: []*structs.Evaluation{eval}},
			keeps:   eval.ID,
		},
		{
			name:    "signed workload identities",
			msgType: structs.AllocUpdateRequestType,
			req:     &structs.AllocUpdateRequest{Alloc: []*structs.Allocation{alloc}},
			keeps:   alloc.ID,
		},
		{
			name:    "CSI secrets and mount flags",
			msgType: structs.CSIVolumeRegisterRequestType,
			req:     &structs.CSIVolumeRegisterRequest{Volumes: []*structs.CSIVolume{volume}},
			keeps:   volume.ID,
		},
		{
			name:    "OIDC client secret",
			msgType: structs.ACLAuthMethodsUpsertRequestType,
			req:     &structs.ACLAuthMethodUpsertRequest{AuthMethods: []*structs.ACLAuthMethod{authMethod}},
			keeps:   authMethod.Name,
		},
		{
			name:    "ACL bootstrap secret",
			msgType: structs.ACLTokenBootstrapRequestType,
			req:     &structs.ACLTokenBootstrapRequest{BootstrapSecret: secret, Token: mock.ACLToken()},
			keeps:   "BootstrapSecret",
		},
		{
			name:    "signed identity token",
			msgType: structs.AllocSigningKeysRequestType,
			req: map[string]any{"Tokens": []any{map[string]any{
				"AllocID": alloc.ID,
				"Token":   secret,
			}}},
			keeps: alloc.ID,
		},
		{
			name:    "variable items",
			msgType: structs.VarApplyStateRequestType,
			req:     map[string]any{"Var": map[string]any{"Items": map[string]string{"password": secret}}},
			keeps:   "Items",
		},
		{
			name:    "job submission",
			msgType: structs.JobRegisterRequestType,
			req: &structs.JobRegisterRequest{Job: job, Submission: &structs.JobSubmission{
				Source:        secret,
				VariableFlags: map[string]string{"password": secret},
				Variables:     secret,
				Format:        "hcl2",
			}},
			keeps: "hcl2",
		},
		{
			name:    "batch deregister",
			msgType: structs.JobBatchDeregisterRequestType,
			req: &structs.JobBatchDeregisterRequest{
				Jobs: map[structs.NamespacedID]*structs.JobDeregisterOptions{
					{Namespace: "default", ID: "web"}: {},
				},
				Evals:        []*structs.Evaluation{eval},
				WriteRequest: write,
			},
			keeps: eval.ID,
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			data, err := structs.Encode(tc.msgType, tc.req)
			must.NoError(t, err)

			msg, err := decode(&raft.Log{Type: raft.LogCommand, Data: data})
			must.NoError(t, err)

			out, err := json.Marshal(msg)
			must.NoError(t, err)

			must.StrNotContains(t, string(out), secret)
			must.StrContains(t, string(out), redacted)
			must.StrContains(t, string(out), tc.keeps)
		})
	}
}
