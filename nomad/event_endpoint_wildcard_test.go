// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package nomad

import (
	"context"
	"testing"
	"time"

	"github.com/open-wander/wander/acl"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/stream"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/testutil"
	"github.com/shoenig/test/must"
)

// The job events come from real state writes, so this covers the broker as the
// Event.Stream endpoint drives it, including ACL objects read from live state.
func TestEventStream_WildcardNamespace_ACL(t *testing.T) {
	ci.Parallel(t)

	s, root, cleanup := TestACLServer(t, func(c *Config) { c.NumSchedulers = 0 })
	defer cleanup()
	testutil.WaitForLeader(t, s.RPC)
	store := s.fsm.State()

	must.NoError(t, store.UpsertNamespaces(1000, []*structs.Namespace{{Name: "dev"}, {Name: "prod"}}))

	readJob := []string{acl.NamespaceCapabilityReadJob}
	token := mock.CreatePolicyAndToken(t, store, 1001, "wildcard",
		mock.NamespacePolicy("dev", "", readJob))

	publisher, err := store.EventBroker()
	must.NoError(t, err)

	subscribe := func(secretID string) *stream.Subscription {
		sub, _, err := publisher.SubscribeWithACLCheck(&stream.SubscribeRequest{
			Token:     secretID,
			Namespace: structs.AllNamespacesWildcard,
			Topics:    map[structs.Topic][]string{structs.TopicJob: {"*"}},
		})
		must.NoError(t, err)
		t.Cleanup(sub.Unsubscribe)
		return sub
	}
	devSub, rootSub := subscribe(token.SecretID), subscribe(root.SecretID)

	upsert := func(index uint64, ns, id string) {
		job := mock.Job()
		job.Namespace, job.ID = ns, id
		must.NoError(t, store.UpsertJob(structs.JobRegisterRequestType, index, nil, job))
	}

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	// collect reads until the job named last arrives
	collect := func(sub *stream.Subscription, last string) []string {
		var keys []string
		for {
			events, err := sub.Next(ctx)
			must.NoError(t, err)
			for _, e := range events.Events {
				keys = append(keys, e.Key)
				if e.Key == last {
					return keys
				}
			}
		}
	}

	upsert(1010, "prod", "prod-1")
	upsert(1011, "dev", "dev-1")
	must.Eq(t, []string{"dev-1"}, collect(devSub, "dev-1"))
	must.Eq(t, []string{"prod-1", "dev-1"}, collect(rootSub, "dev-1"))

	// move the token's access from dev to prod
	mock.CreatePolicy(t, store, 1020, "wildcard", mock.NamespacePolicy("prod", "", readJob))
	upsert(1021, "dev", "dev-2")
	upsert(1022, "prod", "prod-2")
	must.Eq(t, []string{"prod-2"}, collect(devSub, "prod-2"))
	must.Eq(t, []string{"dev-2", "prod-2"}, collect(rootSub, "prod-2"))
}
