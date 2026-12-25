// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package stream

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/open-wander/wander/acl"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/shoenig/test/must"
)

// namespacedBatch is one event of every namespaced topic in each namespace,
// plus a Node event, which belongs to no namespace.
func namespacedBatch(index uint64, namespaces ...string) *structs.Events {
	topics := []structs.Topic{
		structs.TopicJob,
		structs.TopicAllocation,
		structs.TopicEvaluation,
		structs.TopicDeployment,
		structs.TopicService,
	}
	out := &structs.Events{Index: index}
	for _, ns := range namespaces {
		for _, topic := range topics {
			out.Events = append(out.Events, structs.Event{
				Topic: topic, Namespace: ns, Key: ns + "/" + string(topic), Index: index,
			})
		}
	}
	out.Events = append(out.Events, structs.Event{Topic: structs.TopicNode, Key: "node", Index: index})
	return out
}

func eventKeys(events []structs.Event) []string {
	keys := make([]string, 0, len(events))
	for _, e := range events {
		keys = append(keys, e.Key)
	}
	return keys
}

func namespacedKeys(namespaces ...string) []string {
	return eventKeys(namespacedBatch(0, namespaces...).Events)
}

func wildcardTopics() map[structs.Topic][]string {
	return map[structs.Topic][]string{
		structs.TopicJob:        {"*"},
		structs.TopicAllocation: {"*"},
		structs.TopicEvaluation: {"*"},
		structs.TopicDeployment: {"*"},
		structs.TopicService:    {"*"},
		structs.TopicNode:       {"*"},
	}
}

func readJobPolicy(index uint64, namespaces ...string) *structs.ACLPolicy {
	rules := mock.NodePolicy(acl.PolicyRead)
	for _, ns := range namespaces {
		rules += "\n" + mock.NamespacePolicy(ns, "", []string{acl.NamespaceCapabilityReadJob})
	}
	p := &structs.ACLPolicy{Name: "some-policy", Rules: rules, ModifyIndex: index}
	p.SetHash()
	return p
}

func TestEventBroker_WildcardNamespace_FiltersPerEvent(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name      string
		tokenType string
		allowed   []string
		expect    []string
	}{
		{name: "one namespace", allowed: []string{"dev"}, expect: namespacedKeys("dev")},
		{name: "two namespaces", allowed: []string{"dev", "prod"}, expect: namespacedKeys("dev", "prod")},
		{name: "glob namespace", allowed: []string{"pr*"}, expect: namespacedKeys("prod")},
		{name: "management", tokenType: structs.ACLManagementToken, expect: namespacedKeys("dev", "prod")},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()

			provider := &fakeACLTokenProvider{
				policy: readJobPolicy(10, tc.allowed...),
				token: &structs.ACLToken{
					SecretID: "secret", Type: tc.tokenType, Policies: []string{"some-policy"},
				},
			}
			publisher, err := NewEventBroker(ctx, &fakeACLDelegate{provider}, EventBrokerCfg{})
			must.NoError(t, err)

			sub, _, err := publisher.SubscribeWithACLCheck(&SubscribeRequest{
				Token: "secret", Namespace: "*", Topics: wildcardTopics(),
			})
			must.NoError(t, err)
			defer sub.Unsubscribe()

			batch := namespacedBatch(100, "dev", "prod")
			publisher.Publish(batch)

			got, err := sub.Next(ctx)
			must.NoError(t, err)
			must.Eq(t, tc.expect, eventKeys(got.Events))

			// the buffered batch is shared between subscribers
			must.Eq(t, namespacedKeys("dev", "prod"), eventKeys(batch.Events))
		})
	}
}

func TestEventBroker_WildcardNamespace_FollowsACLChanges(t *testing.T) {
	ci.Parallel(t)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	provider := &fakeACLTokenProvider{
		policy: readJobPolicy(10, "dev"),
		token:  &structs.ACLToken{SecretID: "secret", Policies: []string{"some-policy"}},
	}
	publisher, err := NewEventBroker(ctx, &fakeACLDelegate{provider}, EventBrokerCfg{})
	must.NoError(t, err)

	sub, _, err := publisher.SubscribeWithACLCheck(&SubscribeRequest{
		Token: "secret", Namespace: "*", Topics: wildcardTopics(),
	})
	must.NoError(t, err)
	defer sub.Unsubscribe()

	publisher.Publish(namespacedBatch(100, "dev", "prod"))
	got, err := sub.Next(ctx)
	must.NoError(t, err)
	must.Eq(t, namespacedKeys("dev"), eventKeys(got.Events))

	provider.policy = readJobPolicy(101, "prod")
	publisher.Publish(namespacedBatch(102, "dev", "prod"))

	events, err := sub.NextNoBlock()
	for err == nil && events == nil && ctx.Err() == nil {
		time.Sleep(time.Millisecond)
		events, err = sub.NextNoBlock()
	}
	must.NoError(t, err)
	must.Eq(t, namespacedKeys("prod"), eventKeys(events))
}

// A namespaced topic without a namespace must not reach a token which may only
// read some namespaces. Node events have none and follow node read.
func TestEventBroker_WildcardNamespace_EmptyNamespace(t *testing.T) {
	ci.Parallel(t)

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	provider := &fakeACLTokenProvider{
		policy: readJobPolicy(10, "dev"),
		token:  &structs.ACLToken{SecretID: "secret", Policies: []string{"some-policy"}},
	}
	publisher, err := NewEventBroker(ctx, &fakeACLDelegate{provider}, EventBrokerCfg{})
	must.NoError(t, err)

	sub, _, err := publisher.SubscribeWithACLCheck(&SubscribeRequest{
		Token: "secret", Namespace: "*", Topics: wildcardTopics(),
	})
	must.NoError(t, err)
	defer sub.Unsubscribe()

	publisher.Publish(&structs.Events{Index: 100, Events: []structs.Event{
		{Topic: structs.TopicJob, Key: "no-namespace", Index: 100},
		{Topic: structs.TopicNode, Key: "node", Index: 100},
	}})

	got, err := sub.Next(ctx)
	must.NoError(t, err)
	must.Eq(t, []string{"node"}, eventKeys(got.Events))
}

func TestEventBroker_WildcardNamespace_ResolveErrors(t *testing.T) {
	ci.Parallel(t)

	expired := time.Now().Add(-time.Hour)

	cases := []struct {
		name   string
		change func(*fakeACLTokenProvider)
		expect error
	}{
		{
			name: "expired token",
			change: func(p *fakeACLTokenProvider) {
				p.token = &structs.ACLToken{SecretID: "secret", ExpirationTime: &expired}
			},
			expect: structs.ErrTokenExpired,
		},
		{
			name:   "deleted token",
			change: func(p *fakeACLTokenProvider) { p.token = nil },
			expect: ErrSubscriptionClosed,
		},
		{
			name:   "lookup failure",
			change: func(p *fakeACLTokenProvider) { p.tokenErr = errors.New("lookup failed") },
			expect: ErrSubscriptionClosed,
		},
	}

	reads := []struct {
		name string
		next func(context.Context, *Subscription) ([]structs.Event, error)
	}{
		{"blocking", func(ctx context.Context, s *Subscription) ([]structs.Event, error) {
			events, err := s.Next(ctx)
			return events.Events, err
		}},
		{"non-blocking", func(ctx context.Context, s *Subscription) ([]structs.Event, error) {
			events, err := s.NextNoBlock()
			for err == nil && events == nil && ctx.Err() == nil {
				time.Sleep(time.Millisecond)
				events, err = s.NextNoBlock()
			}
			return events, err
		}},
	}

	for _, tc := range cases {
		for _, read := range reads {
			t.Run(tc.name+" "+read.name, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
				defer cancel()

				provider := &fakeACLTokenProvider{
					policy: readJobPolicy(10, "dev"),
					token:  &structs.ACLToken{SecretID: "secret", Policies: []string{"some-policy"}},
				}
				publisher, err := NewEventBroker(ctx, &fakeACLDelegate{provider}, EventBrokerCfg{})
				must.NoError(t, err)

				sub, _, err := publisher.SubscribeWithACLCheck(&SubscribeRequest{
					Token: "secret", Namespace: "*", Topics: wildcardTopics(),
				})
				must.NoError(t, err)
				defer sub.Unsubscribe()

				tc.change(provider)
				publisher.Publish(namespacedBatch(100, "dev"))

				events, err := read.next(ctx, sub)
				must.ErrorIs(t, err, tc.expect)
				must.SliceEmpty(t, events)
			})
		}
	}
}

func TestEventBroker_WildcardNamespace_ExplicitNamespaceRefused(t *testing.T) {
	ci.Parallel(t)

	ctx := t.Context()

	provider := &fakeACLTokenProvider{
		policy: readJobPolicy(10, "dev"),
		token:  &structs.ACLToken{SecretID: "secret", Policies: []string{"some-policy"}},
	}
	publisher, err := NewEventBroker(ctx, &fakeACLDelegate{provider}, EventBrokerCfg{})
	must.NoError(t, err)

	_, _, err = publisher.SubscribeWithACLCheck(&SubscribeRequest{
		Token: "secret", Namespace: "prod", Topics: wildcardTopics(),
	})
	must.ErrorIs(t, err, structs.ErrPermissionDenied)
}
