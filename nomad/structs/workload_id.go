// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/hashicorp/go-multierror"
	"github.com/open-wander/wander/helper/args"
)

// WorkloadIdentityDefaultName names the identity that authenticates a task to
// the API, and WorkloadIdentityDefaultAudience is that identity's fixed audience,
// the reference binary's, so roles written for its tokens accept Wander's.
const (
	WorkloadIdentityDefaultName     = "default"
	WorkloadIdentityDefaultAudience = "nomadproject.io"
)

// WorkloadIdentityMinTTL is the shortest ttl a named identity may have. Every
// renewal is a Raft write, and clients renew at about half the ttl.
const WorkloadIdentityMinTTL = time.Minute

// ConsulTaskIdentityName is the identity a task logs in to Consul with. The
// servers add it from consul.task_identity to tasks covered by a consul block.
const ConsulTaskIdentityName = "consul_default"

// ConsulServiceIdentityPrefix starts the name of every Consul service's
// identity. The rest of the name is the task, the service and the port label.
const ConsulServiceIdentityPrefix = "consul-service_"

// ConsulServiceIdentityName returns the name of a Consul service's identity:
// the prefix, the task for a task's service, the service name as written and
// the port label. The names match the reference's, so binding rules written
// for its tokens work unchanged; a service without a port keeps the trailing
// dash for the same reason.
func ConsulServiceIdentityName(task *Task, service *Service) string {
	if task == nil {
		return ConsulServiceIdentityPrefix + service.Name + "-" + service.PortLabel
	}
	return ConsulServiceIdentityPrefix + task.Name + "-" + service.Name + "-" + service.PortLabel
}

// validIdentityName is the pattern every identity name must match.
var validIdentityName = regexp.MustCompile(`^[a-zA-Z0-9-_]{1,128}$`)

// WorkloadIdentity is the jobspec block which determines if and how a workload
// identity is signed for a task or a Consul service, and exposed to the task.
type WorkloadIdentity struct {
	// Env injects the Workload Identity into the Task's environment if
	// set.
	Env bool

	// File writes the Workload Identity into the Task's secrets directory
	// if set.
	File bool

	Name         string
	Audience     []string
	ChangeMode   string
	ChangeSignal string
	Filepath     string
	TTL          time.Duration

	// ServiceName is the service a Consul service identity belongs to. The
	// servers set it when the job is admitted; it is empty on a task's
	// identities.
	ServiceName string
}

func (wi *WorkloadIdentity) Copy() *WorkloadIdentity {
	if wi == nil {
		return nil
	}
	cp := *wi
	cp.Audience = slices.Clone(wi.Audience)
	return &cp
}

func (wi *WorkloadIdentity) Equal(other *WorkloadIdentity) bool {
	if wi == nil || other == nil {
		return wi == other
	}

	return wi.Name == other.Name &&
		slices.Equal(wi.Audience, other.Audience) &&
		wi.ChangeMode == other.ChangeMode &&
		wi.ChangeSignal == other.ChangeSignal &&
		wi.Env == other.Env &&
		wi.File == other.File &&
		wi.Filepath == other.Filepath &&
		wi.TTL == other.TTL &&
		wi.ServiceName == other.ServiceName
}

// Validate returns every problem with one identity's own fields. An unnamed
// identity counts as the default, a named one must have an audience, and rules
// that span identities live on the task.
func (wi *WorkloadIdentity) Validate() error {
	var mErr multierror.Error
	if wi.isDefault() {
		if wi.TTL > 0 {
			mErr.Errors = append(mErr.Errors, errors.New("ttl for default identity not yet supported"))
		}
	} else if !validIdentityName.MatchString(wi.Name) {
		mErr.Errors = append(mErr.Errors, fmt.Errorf("invalid name %q. Must match regex %s", wi.Name, validIdentityName))
	}
	if !wi.isDefault() && len(wi.Audience) == 0 {
		mErr.Errors = append(mErr.Errors, errors.New("aud must be set on a named identity"))
	}
	if !wi.isDefault() && wi.TTL != 0 && wi.TTL < WorkloadIdentityMinTTL {
		mErr.Errors = append(mErr.Errors, fmt.Errorf("ttl must be at least %s", WorkloadIdentityMinTTL))
	}

	switch wi.ChangeMode {
	case "", ChangeModeNoop, ChangeModeRestart:
	case ChangeModeSignal:
		if wi.ChangeSignal == "" {
			mErr.Errors = append(mErr.Errors, fmt.Errorf("change_signal must be specified when using change_mode=%q", ChangeModeSignal))
		}
	default:
		mErr.Errors = append(mErr.Errors, fmt.Errorf("invalid change_mode %q: must be one of %s, %s, %s",
			wi.ChangeMode, ChangeModeNoop, ChangeModeRestart, ChangeModeSignal))
	}

	// The client writes the token through a root on the task directory, so it must stay inside it
	if wi.Filepath != "" && !filepath.IsLocal(strings.TrimLeft(filepath.ToSlash(wi.Filepath), "/")) {
		mErr.Errors = append(mErr.Errors, errors.New("filepath must stay inside the task directory"))
	}
	return mErr.ErrorOrNil()
}

// Warnings returns the reference binary's warnings for a named identity with no
// expiry, or with env and no restart. The default identity never warns.
func (wi *WorkloadIdentity) Warnings() error {
	if wi.isDefault() {
		return nil
	}

	var mErr multierror.Error
	if wi.TTL == 0 {
		mErr.Errors = append(mErr.Errors, errors.New("identities without an expiration are insecure"))
	}
	if wi.Env && wi.ChangeMode != ChangeModeRestart {
		mErr.Errors = append(mErr.Errors, fmt.Errorf("using env=true without change_mode=%q may result in task not getting updated identity", ChangeModeRestart))
	}
	return mErr.ErrorOrNil()
}

// isDefault reports whether the identity is the default one, either unnamed or
// named "default".
func (wi *WorkloadIdentity) isDefault() bool {
	return wi.Name == "" || wi.Name == WorkloadIdentityDefaultName
}

// identityErrors validates the task's default and named identities, wrapping
// each identity's problems with its name. A named identity may not be a second
// default or repeat another's name.
func (t *Task) identityErrors() []error {
	var errs []error
	if t.Identity != nil {
		if err := t.Identity.Validate(); err != nil {
			errs = append(errs, fmt.Errorf("Identity %q is invalid: %w", WorkloadIdentityDefaultName, err))
		}
	}

	seen := make(map[string]bool, len(t.Identities))
	for _, wi := range t.Identities {
		switch {
		case wi.isDefault():
			errs = append(errs, fmt.Errorf("only one default identity is allowed, unnamed or named %q", WorkloadIdentityDefaultName))
		case seen[wi.Name]:
			errs = append(errs, fmt.Errorf("identity %q is declared more than once", wi.Name))
		default:
			seen[wi.Name] = true
			if err := wi.Validate(); err != nil {
				errs = append(errs, fmt.Errorf("Identity %q is invalid: %w", wi.Name, err))
			}
		}
	}
	return errs
}

// GetIdentity returns the task's identity with the given name, checking the
// default identity and then the named ones. It returns nil when there is none.
func (t *Task) GetIdentity(name string) *WorkloadIdentity {
	if t == nil {
		return nil
	}
	if t.Identity != nil && t.Identity.Name == name {
		return t.Identity
	}
	for _, wi := range t.Identities {
		if wi != nil && wi.Name == name {
			return wi
		}
	}
	return nil
}

// WorkloadIdentityOwnerTask is the kind of owner a task is. Named identities
// are signed, stored, renewed and delivered by owner, so each kind of owner
// shares that plumbing instead of having its own.
const WorkloadIdentityOwnerTask = "task"

// WorkloadIdentityOwnerService is the kind of owner a Consul service is. Its
// token logs the service in to Consul to register it.
const WorkloadIdentityOwnerService = "service"

// WorkloadIdentityOwner names what in a task group a named identity belongs
// to: its kind and its name within the group.
type WorkloadIdentityOwner struct {
	Kind string
	Name string
}

// TaskIdentityOwner returns the owner for the task with the given name. It is
// how every caller names a task as the owner of its identities.
func TaskIdentityOwner(name string) WorkloadIdentityOwner {
	return WorkloadIdentityOwner{Kind: WorkloadIdentityOwnerTask, Name: name}
}

// ServiceIdentityOwner returns the owner for a service, with a nil task for a
// group service. Its name joins the task, the service name and the port label
// with "/", which validation keeps unique in a group. The identity name is not
// unique: group service "t-web" and task t's service "web" share one.
func ServiceIdentityOwner(task *Task, service *Service) WorkloadIdentityOwner {
	var taskName string
	if task != nil {
		taskName = task.Name
	}
	return WorkloadIdentityOwner{
		Kind: WorkloadIdentityOwnerService,
		Name: strings.Join([]string{taskName, service.Name, service.PortLabel}, "/"),
	}
}

// String names the owner the way error messages refer to it, such as
// `task "web"`.
func (o WorkloadIdentityOwner) String() string {
	return fmt.Sprintf("%s %q", o.Kind, o.Name)
}

// OwnedWorkloadIdentity is a named identity together with the owner it
// belongs to, as the group's enumeration of identities returns it.
type OwnedWorkloadIdentity struct {
	Owner    WorkloadIdentityOwner
	Identity *WorkloadIdentity
}

// signsServiceIdentity reports whether the servers sign the service's
// identity: only a Consul service's, and only when its name is known at
// submission. A name interpolated on the client would put the wrong service in
// the token, so such a service registers with the client agent's token, as it
// does in the reference.
func signsServiceIdentity(service *Service) bool {
	if service.Identity == nil || args.ContainsEnv(service.Name) {
		return false
	}
	return service.IsConsul()
}

// NamedIdentities returns every named identity in the group with its owner, in
// order: the tasks', then each Consul service's the servers sign. It is the only
// place that knows which kinds of owner exist. Signing, renewal and key
// retention all iterate it.
func (tg *TaskGroup) NamedIdentities() []OwnedWorkloadIdentity {
	if tg == nil {
		return nil
	}
	var owned []OwnedWorkloadIdentity
	for _, task := range tg.Tasks {
		if task == nil {
			continue
		}
		for _, wi := range task.Identities {
			if wi != nil {
				owned = append(owned, OwnedWorkloadIdentity{Owner: TaskIdentityOwner(task.Name), Identity: wi})
			}
		}
	}
	for task, service := range tg.AllServices() {
		if signsServiceIdentity(service) {
			owned = append(owned, OwnedWorkloadIdentity{Owner: ServiceIdentityOwner(task, service), Identity: service.Identity})
		}
	}
	return owned
}

// NamedIdentity returns the named identity ref names in the group, or nil.
func (tg *TaskGroup) NamedIdentity(ref WorkloadIdentityRef) *WorkloadIdentity {
	for _, owned := range tg.NamedIdentities() {
		if owned.Owner == ref.Owner && owned.Identity.Name == ref.IdentityName {
			return owned.Identity
		}
	}
	return nil
}
