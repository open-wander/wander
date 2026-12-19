// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"sync"

	"github.com/open-wander/wander/client/pluginmanager/csimanager"
	"github.com/open-wander/wander/helper"
	"github.com/open-wander/wander/nomad/structs"
)

// AllocHookResources contains data that is provided by AllocRunner Hooks for
// consumption by TaskRunners. This should be instantiated once in the
// AllocRunner and then only accessed via getters and setters that hold the
// lock.
type AllocHookResources struct {
	csiMounts    map[string]*csimanager.MountInfo
	consulLogins map[structs.WorkloadIdentityOwner]ConsulLogin

	mu sync.RWMutex
}

// ConsulLogin is the outcome of a task's or service's Consul login: its token,
// or the error Consul refused the login with.
type ConsulLogin struct {
	Token string
	Err   error
}

func NewAllocHookResources() *AllocHookResources {
	return &AllocHookResources{
		csiMounts:    map[string]*csimanager.MountInfo{},
		consulLogins: map[structs.WorkloadIdentityOwner]ConsulLogin{},
	}
}

// GetConsulLogin returns the outcome of owner's Consul login, which is empty
// when the owner did not log in or a task runs without an alloc runner.
func (a *AllocHookResources) GetConsulLogin(owner structs.WorkloadIdentityOwner) ConsulLogin {
	if a == nil {
		return ConsulLogin{}
	}
	a.mu.RLock()
	defer a.mu.RUnlock()

	return a.consulLogins[owner]
}

// ServiceTokens returns the Consul login token of each of services, which task
// owns, or nil for group services. The services hooks register are
// interpolated copies whose port label may differ from the one the owner is
// named by, so tokens are looked up by the identity's service and identity
// names, which interpolation leaves alone. The identity name alone can be
// shared: web on port http-x and web-http on port x both get
// consul-service_web-http-x.
func (a *AllocHookResources) ServiceTokens(task *structs.Task, services []*structs.Service) func(*structs.Service) string {
	type key struct{ service, identity string }
	tokens := make(map[key]string)
	for _, service := range services {
		if id := service.Identity; id != nil {
			tokens[key{id.ServiceName, id.Name}] = a.GetConsulLogin(structs.ServiceIdentityOwner(task, service)).Token
		}
	}
	return func(service *structs.Service) string {
		if id := service.Identity; id != nil {
			return tokens[key{id.ServiceName, id.Name}]
		}
		return ""
	}
}

// SetConsulLogin stores the outcome of owner's Consul login for the task and
// service hooks.
func (a *AllocHookResources) SetConsulLogin(owner structs.WorkloadIdentityOwner, login ConsulLogin) {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.consulLogins[owner] = login
}

// GetCSIMounts returns a copy of the CSI mount info previously written by the
// CSI allocrunner hook
func (a *AllocHookResources) GetCSIMounts() map[string]*csimanager.MountInfo {
	a.mu.RLock()
	defer a.mu.RUnlock()

	return helper.DeepCopyMap(a.csiMounts)
}

// SetCSIMounts stores the CSI mount info for later use by the volume taskrunner
// hook
func (a *AllocHookResources) SetCSIMounts(m map[string]*csimanager.MountInfo) {
	a.mu.Lock()
	defer a.mu.Unlock()

	a.csiMounts = m
}
