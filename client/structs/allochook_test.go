// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"testing"

	"github.com/shoenig/test/must"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/structs"
)

// TestAllocHookResources_ServiceTokens looks up the tokens of group and task
// services whose identity names collide, through interpolated copies whose
// port label changed. Each service gets its own login's token, and a service
// without an identity gets none.
func TestAllocHookResources_ServiceTokens(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name string
		task *structs.Task
	}{
		{name: "group services"},
		{name: "task services", task: &structs.Task{Name: "t"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			resources := NewAllocHookResources()
			services := []*structs.Service{
				{Name: "web", PortLabel: "http-x"},
				{Name: "web-http", PortLabel: "x"},
			}
			for _, service := range services {
				service.Identity = &structs.WorkloadIdentity{
					Name:        structs.ConsulServiceIdentityName(tc.task, service),
					ServiceName: service.Name,
				}
				resources.SetConsulLogin(structs.ServiceIdentityOwner(tc.task, service), ConsulLogin{Token: "token-" + service.Name})
			}
			must.Eq(t, services[0].Identity.Name, services[1].Identity.Name)
			plain := &structs.Service{Name: "plain", PortLabel: "http"}

			tokens := resources.ServiceTokens(tc.task, append(services, plain))
			for _, service := range services {
				interpolated := service.Copy()
				interpolated.PortLabel = "interpolated"
				must.Eq(t, "token-"+service.Name, tokens(interpolated))
			}
			must.Eq(t, "", tokens(plain))
		})
	}
}
