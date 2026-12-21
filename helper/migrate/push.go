// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package migrate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"iter"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/hashicorp/hcl"
	"github.com/open-wander/wander/api"
	"github.com/open-wander/wander/helper/redact"
	"github.com/open-wander/wander/jobspec2"
)

// Status is the outcome of pushing one object.
type Status string

const (
	StatusCreated     Status = "created"
	StatusWouldCreate Status = "would create"
	StatusUpdated     Status = "updated"
	StatusWouldUpdate Status = "would update"
	StatusPresent     Status = "present"

	// StatusPending is a CSI volume whose plugin is not yet healthy on the
	// target. A later push registers it.
	StatusPending Status = "pending"

	// StatusNotCreated is an object push cannot create on this target, for a
	// reason the operator has to act on.
	StatusNotCreated Status = "not created"

	// StatusFailed is an object the target refused.
	StatusFailed Status = "failed"
)

// Result is the outcome for one object. Detail and Warnings never hold a
// variable value or a CSI secret.
type Result struct {
	Kind      string
	Namespace string
	Name      string
	Status    Status
	Detail    string

	// Warnings are those the target returned when it registered a job.
	Warnings string
}

// Report lists the outcome of every object, in the order push handled them.
type Report struct {
	Results []Result
}

// Failed reports whether the target refused any object.
func (r *Report) Failed() bool {
	return slices.ContainsFunc(r.Results, func(res Result) bool { return res.Status == StatusFailed })
}

// JobRef names one job of the export.
type JobRef struct {
	Namespace string
	ID        string
}

func (j JobRef) String() string { return j.Namespace + "/" + j.ID }

// SelectJobs resolves the -job arguments against the export. A name without a
// namespace must match exactly one job, so that push never registers a job in
// a namespace the operator did not mean. Every name must be found, so that a
// typing error stops push before it creates anything.
func SelectJobs(e *Export, names []string, all bool) ([]JobRef, error) {
	if all {
		out := make([]JobRef, 0, len(e.Jobs))
		for _, j := range e.Jobs {
			out = append(out, JobRef{Namespace: j.Namespace, ID: j.ID})
		}
		return out, nil
	}
	var out []JobRef
	for _, name := range names {
		var matches []JobRef
		ns, id, qualified := strings.Cut(name, "/")
		for _, j := range e.Jobs {
			if qualified && j.Namespace == ns && j.ID == id || !qualified && j.ID == name {
				matches = append(matches, JobRef{Namespace: j.Namespace, ID: j.ID})
			}
		}
		// A job ID may itself hold a slash; the whole argument is then tried
		// as an ID before it is refused.
		if qualified && len(matches) == 0 {
			for _, j := range e.Jobs {
				if j.ID == name {
					matches = append(matches, JobRef{Namespace: j.Namespace, ID: j.ID})
				}
			}
		}
		switch len(matches) {
		case 0:
			return nil, fmt.Errorf("the export holds no job %q", name)
		case 1:
		default:
			return nil, fmt.Errorf("job %q is in more than one namespace; give it as namespace/name", name)
		}
		if !slices.Contains(out, matches[0]) {
			out = append(out, matches[0])
		}
	}
	return out, nil
}

// Pusher loads an export into a Wander cluster through its HTTP API.
type Pusher struct {
	// Client talks to the target.
	Client *api.Client

	// DryRun sends only GET requests.
	DryRun bool

	// Jobs are the jobs to register. None is registered when it is empty.
	Jobs []JobRef

	// UpdateJobs registers a selected job again when it already exists.
	UpdateJobs bool

	// CSISecrets holds the secrets of CSI volumes, keyed by
	// "namespace/volume-id".
	CSISecrets map[string]map[string]string
}

// pushError is a failure of one object; push goes on with the next.
type pushError struct{ reason string }

func (e *pushError) Error() string { return e.reason }

type pushRun struct {
	*Pusher
	ctx    context.Context
	e      *Export
	report *Report

	// newNamespaces are the namespaces a dry run would create. Nothing in
	// them exists yet, so their objects are not looked up.
	newNamespaces map[string]bool

	// policies are the ACL policy names on the target, or that a dry run
	// would create, for the role links.
	policies map[string]bool
}

// Push creates the objects of the export that the target lacks, in an order
// where each object finds what it refers to: node pools, namespaces, ACL
// policies and roles, variables, host volumes, CSI volumes, and the selected
// jobs. It never deletes or overwrites an object, except a selected job when
// UpdateJobs is set.
//
// An object the target refuses is reported and push goes on. Push returns an
// error only when the target cannot be reached, because a report missing
// everything after that point would look complete.
func (p *Pusher) Push(ctx context.Context, e *Export) (*Report, error) {
	r := &pushRun{
		Pusher:        p,
		ctx:           ctx,
		e:             e,
		report:        &Report{},
		newNamespaces: map[string]bool{},
		policies:      map[string]bool{},
	}
	steps := []func() error{
		r.nodePools, r.namespaces, r.aclObjects, r.variables,
		r.hostVolumes, r.csiVolumes, r.jobs,
	}
	for _, step := range steps {
		if err := step(); err != nil {
			return nil, err
		}
	}
	return r.report, nil
}

func (r *pushRun) add(res Result) {
	r.report.Results = append(r.report.Results, res)
}

// created returns the status for an object that is, or in a dry run would
// be, created.
func (r *pushRun) created() Status {
	if r.DryRun {
		return StatusWouldCreate
	}
	return StatusCreated
}

// outcome adds the result of a write. A pushError becomes a failed result;
// any other error stops push.
func (r *pushRun) outcome(res Result, err error) error {
	if err == nil {
		r.add(res)
		return nil
	}
	if pe, ok := errors.AsType[*pushError](err); ok {
		res.Status, res.Detail = StatusFailed, pe.reason
		r.add(res)
		return nil
	}
	return err
}

// classify turns a request error into a pushError when the target answered,
// and leaves it as it is when the target could not be reached. withBody adds
// the target's message, minus the given secret values; it is false for
// requests whose answer may hold a value that must not be printed.
func (r *pushRun) classify(err error, withBody bool, secrets ...string) error {
	if err == nil {
		return nil
	}
	if ure, ok := errors.AsType[api.UnexpectedResponseError](err); ok && ure.HasStatusCode() {
		reason := statusReason(ure.StatusCode())
		if withBody && ure.HasBody() {
			reason = fmt.Sprintf("%s: %s", reason, boundMessage(ure.Body(), secrets))
		}
		return &pushError{reason: reason}
	}
	if r.ctx.Err() != nil {
		return r.ctx.Err()
	}
	return fmt.Errorf("the target cannot be reached: %w", err)
}

// boundMessage removes the secret values from a message and limits its
// length. The values go first, so a cut cannot leave part of one behind.
func boundMessage(msg string, secrets []string) string {
	msg = strings.TrimSpace(redact.String(msg, secrets))
	const limit = 400
	if len(msg) > limit {
		msg = msg[:limit] + "..."
	}
	return msg
}

// exists reads endpoint into out and reports whether the object exists. A
// 404 means it does not. out may be nil.
func (r *pushRun) exists(endpoint, namespace string, out any) (bool, error) {
	return r.lookup(endpoint, namespace, out, true)
}

// lookup is exists with a choice of whether an error keeps the target's
// message; it does not for an answer that may hold a value.
func (r *pushRun) lookup(endpoint, namespace string, out any, withBody bool) (bool, error) {
	if out == nil {
		out = new(json.RawMessage)
	}
	q := (&api.QueryOptions{Namespace: namespace}).WithContext(r.ctx)
	_, err := r.Client.Raw().Query(endpoint, out, q)
	if err == nil {
		return true, nil
	}
	if ure, ok := errors.AsType[api.UnexpectedResponseError](err); ok && ure.StatusCode() == http.StatusNotFound {
		return false, nil
	}
	return false, r.classify(err, withBody)
}

// decoded yields each object that decodes into T and has a key. An object
// that does not is reported as not created rather than skipped, so that the
// report accounts for every object in the export.
func decoded[T any](r *pushRun, kind string, raws []json.RawMessage, key func(*T) string) iter.Seq[*T] {
	return func(yield func(*T) bool) {
		for _, raw := range raws {
			v := new(T)
			if json.Unmarshal(raw, v) != nil || key(v) == "" {
				r.add(Result{Kind: kind, Status: StatusNotCreated,
					Detail: "the export holds an object that is not the expected JSON"})
				continue
			}
			if !yield(v) {
				return
			}
		}
	}
}

func (r *pushRun) writeOptions(namespace string) *api.WriteOptions {
	return (&api.WriteOptions{Namespace: namespace}).WithContext(r.ctx)
}

// builtinNodePools exist on every cluster and cannot be changed.
var builtinNodePools = []string{"all", "default"}

func (r *pushRun) nodePools() error {
	for pool := range decoded(r, KindNodePool, r.e.NodePools, func(p *api.NodePool) string { return p.Name }) {
		res := Result{Kind: KindNodePool, Name: pool.Name}
		if slices.Contains(builtinNodePools, pool.Name) {
			res.Status, res.Detail = StatusPresent, "built in"
			r.add(res)
			continue
		}
		err := r.createIfMissing(&res, "/v1/node/pool/"+url.PathEscape(pool.Name), "", func() error {
			pool.CreateIndex, pool.ModifyIndex = 0, 0
			_, err := r.Client.NodePools().Register(pool, r.writeOptions(""))
			return r.classify(err, true)
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// createIfMissing reports the object as present when the target has it at
// endpoint, and otherwise runs create, unless this is a dry run.
func (r *pushRun) createIfMissing(res *Result, endpoint, namespace string, create func() error) error {
	found, err := r.exists(endpoint, namespace, nil)
	if err == nil && found {
		res.Status = StatusPresent
		r.add(*res)
		return nil
	}
	if err == nil {
		res.Status = r.created()
		if !r.DryRun {
			err = create()
		}
	}
	return r.outcome(*res, err)
}

func (r *pushRun) namespaces() error {
	for ns := range decoded(r, KindNamespace, r.e.Namespaces, func(n *api.Namespace) string { return n.Name }) {
		res := Result{Kind: KindNamespace, Name: ns.Name}
		before := len(r.report.Results)
		err := r.createIfMissing(&res, "/v1/namespace/"+url.PathEscape(ns.Name), "", func() error {
			ns.CreateIndex, ns.ModifyIndex = 0, 0
			_, err := r.Client.Namespaces().Register(ns, r.writeOptions(""))
			return r.classify(err, true)
		})
		if err != nil {
			return err
		}
		if r.DryRun && r.report.Results[before].Status == StatusWouldCreate {
			r.newNamespaces[ns.Name] = true
		}
	}
	return nil
}

// aclDisabledMessage is the error the target returns for any ACL endpoint
// when ACLs are not enabled.
const aclDisabledMessage = "ACL support disabled"

// aclEnabled asks the target whether ACLs are enabled.
func (r *pushRun) aclEnabled() (bool, error) {
	var out json.RawMessage
	_, err := r.Client.Raw().Query("/v1/acl/policies", &out, (&api.QueryOptions{}).WithContext(r.ctx))
	if err == nil {
		return true, nil
	}
	if ure, ok := errors.AsType[api.UnexpectedResponseError](err); ok &&
		ure.StatusCode() == http.StatusBadRequest && strings.Contains(ure.Body(), aclDisabledMessage) {
		return false, nil
	}
	// Any other answer, a 403 for a token without management rights above
	// all, is left to the individual requests to report.
	if _, ok := errors.AsType[api.UnexpectedResponseError](err); ok {
		return true, nil
	}
	return false, r.classify(err, false)
}

func (r *pushRun) aclObjects() error {
	if len(r.e.ACLPolicies) == 0 && len(r.e.ACLRoles) == 0 {
		return nil
	}
	enabled, err := r.aclEnabled()
	if err != nil {
		return err
	}
	if !enabled {
		for _, kind := range []struct {
			name string
			raws []json.RawMessage
		}{{KindACLPolicy, r.e.ACLPolicies}, {KindACLRole, r.e.ACLRoles}} {
			for _, raw := range kind.raws {
				var named struct{ Name string }
				_ = json.Unmarshal(raw, &named)
				r.add(Result{Kind: kind.name, Name: named.Name, Status: StatusNotCreated,
					Detail: "ACLs are disabled on the target"})
			}
		}
		return nil
	}
	if err := r.aclPolicies(); err != nil {
		return err
	}
	return r.aclRoles()
}

func (r *pushRun) aclPolicies() error {
	for pol := range decoded(r, KindACLPolicy, r.e.ACLPolicies, func(p *api.ACLPolicy) string { return p.Name }) {
		res := Result{Kind: KindACLPolicy, Name: pol.Name}
		err := r.createIfMissing(&res, "/v1/acl/policy/"+url.PathEscape(pol.Name), "", func() error {
			pol.CreateIndex, pol.ModifyIndex = 0, 0
			_, err := r.Client.ACLPolicies().Upsert(pol, r.writeOptions(""))
			return r.classify(err, true)
		})
		if err != nil {
			return err
		}
		if last := r.report.Results[len(r.report.Results)-1]; last.Status != StatusFailed {
			r.policies[pol.Name] = true
		}
	}
	return nil
}

// sourceRole is a role as the source returns it. Its ID is not read.
type sourceRole struct {
	Name, Description string
	Policies          []struct{ Name string }
}

// aclRoles creates roles by name. The target assigns new IDs: a source ID is
// never reused, so that a role on Wander cannot be mistaken for the source's.
func (r *pushRun) aclRoles() error {
	for src := range decoded(r, KindACLRole, r.e.ACLRoles, func(r *sourceRole) string { return r.Name }) {
		res := Result{Kind: KindACLRole, Name: src.Name}
		found, err := r.exists("/v1/acl/role/name/"+url.PathEscape(src.Name), "", nil)
		if err == nil && found {
			res.Status = StatusPresent
			r.add(res)
			continue
		}
		if err == nil {
			role := &api.ACLRole{Name: src.Name, Description: src.Description}
			var missing []string
			for _, p := range src.Policies {
				role.Policies = append(role.Policies, &api.ACLRolePolicyLink{Name: p.Name})
				if !r.policies[p.Name] {
					known, perr := r.exists("/v1/acl/policy/"+url.PathEscape(p.Name), "", nil)
					if perr != nil {
						err = perr
						break
					}
					if !known {
						missing = append(missing, p.Name)
					}
				}
			}
			if err == nil && len(missing) > 0 {
				res.Status = StatusNotCreated
				res.Detail = "linked policies are not on the target: " + strings.Join(missing, ", ")
				r.add(res)
				continue
			}
			if err == nil {
				res.Status = r.created()
				if !r.DryRun {
					_, _, werr := r.Client.ACLRoles().Create(role, r.writeOptions(""))
					err = r.classify(werr, true)
				}
			}
		}
		if err := r.outcome(res, err); err != nil {
			return err
		}
	}
	return nil
}

// variables creates each variable that the target lacks with a check-and-set
// index of 0, so that a variable created in the meantime is never
// overwritten. An existing variable is left alone; only whether its keys
// differ is reported. No value is ever put in a result.
func (r *pushRun) variables() error {
	for v := range decoded(r, KindVariable, r.e.Variables, func(v *api.Variable) string { return v.Path }) {
		res := Result{Kind: KindVariable, Namespace: v.Namespace, Name: v.Path}
		if r.newNamespaces[v.Namespace] {
			res.Status = StatusWouldCreate
			r.add(res)
			continue
		}
		var existing api.Variable
		found, err := r.lookup("/v1/var/"+escapePath(v.Path), v.Namespace, &existing, false)
		if err == nil && found {
			res.Status = StatusPresent
			res.Detail = keyDifference(v.Items, existing.Items)
			r.add(res)
			continue
		}
		if err == nil {
			res.Status = r.created()
			if !r.DryRun {
				create := &api.Variable{Namespace: v.Namespace, Path: v.Path, Items: v.Items}
				_, _, werr := r.Client.Variables().CheckedCreate(create, r.writeOptions(v.Namespace))
				if _, ok := errors.AsType[api.ErrCASConflict](werr); ok {
					res.Status, res.Detail = StatusPresent, "created on the target while push ran; not overwritten"
					werr = nil
				}
				err = r.classify(werr, false)
			}
		}
		if err := r.outcome(res, err); err != nil {
			return err
		}
	}
	return nil
}

// keyDifference describes how the keys of an existing variable differ from
// the export. It names keys only, never values.
func keyDifference(exported, target api.VariableItems) string {
	var onlyExport, onlyTarget []string
	for k := range exported {
		if _, ok := target[k]; !ok {
			onlyExport = append(onlyExport, k)
		}
	}
	for k := range target {
		if _, ok := exported[k]; !ok {
			onlyTarget = append(onlyTarget, k)
		}
	}
	if len(onlyExport) == 0 && len(onlyTarget) == 0 {
		return "not overwritten; same keys"
	}
	slices.Sort(onlyExport)
	slices.Sort(onlyTarget)
	parts := []string{"not overwritten; keys differ"}
	if len(onlyExport) > 0 {
		parts = append(parts, "only in the export: "+strings.Join(onlyExport, ", "))
	}
	if len(onlyTarget) > 0 {
		parts = append(parts, "only on the target: "+strings.Join(onlyTarget, ", "))
	}
	return strings.Join(parts, "; ")
}

// hostVolumes registers the host volumes of the export. A registration
// adopts a directory that already exists on a node, so it needs the node: a
// volume whose source node is not part of the target cannot be registered and
// is reported for the operator to register by hand.
func (r *pushRun) hostVolumes() error {
	for v := range decoded(r, KindHostVolume, r.e.HostVolumes, func(v *api.HostVolume) string { return v.Name }) {
		res := Result{Kind: KindHostVolume, Namespace: v.Namespace, Name: v.Name}
		err := r.hostVolume(&res, v)
		if err := r.outcome(res, err); err != nil {
			return err
		}
	}
	return nil
}

func (r *pushRun) hostVolume(res *Result, v *api.HostVolume) error {
	if !r.newNamespaces[v.Namespace] {
		var stubs []api.HostVolumeStub
		if _, err := r.exists("/v1/volumes?type=host", v.Namespace, &stubs); err != nil {
			return err
		}
		for _, s := range stubs {
			if s.Name == v.Name && s.NodeID == v.NodeID {
				res.Status = StatusPresent
				return nil
			}
		}
	}
	if v.NodeID == "" {
		res.Status, res.Detail = StatusNotCreated, "the export names no node for this volume"
		return nil
	}
	found, err := r.exists("/v1/node/"+url.PathEscape(v.NodeID), "", nil)
	if err != nil {
		return err
	}
	if !found {
		res.Status = StatusNotCreated
		res.Detail = fmt.Sprintf("node %s of the source is not in this cluster; register the volume with "+
			"'wander volume register' on the node that holds its directory", v.NodeID)
		return nil
	}
	res.Status = r.created()
	if r.DryRun {
		return nil
	}
	vol := &api.HostVolume{
		Name:                      v.Name,
		Namespace:                 v.Namespace,
		Type:                      "host",
		NodeID:                    v.NodeID,
		HostPath:                  v.HostPath,
		PluginID:                  v.PluginID,
		RequestedCapacityMinBytes: v.RequestedCapacityMinBytes,
		RequestedCapacityMaxBytes: v.RequestedCapacityMaxBytes,
		RequestedCapabilities:     v.RequestedCapabilities,
		Constraints:               v.Constraints,
		Parameters:                v.Parameters,
	}
	_, _, err = r.Client.HostVolumes().Register(&api.HostVolumeRegisterRequest{Volume: vol}, r.writeOptions(v.Namespace))
	return r.classify(err, true)
}

// csiVolumes registers each CSI volume whose plugin is healthy on the
// target. The plugin arrives as a job, so on the first push it is usually
// missing; the volume is then pending and a later push registers it.
func (r *pushRun) csiVolumes() error {
	for _, cv := range r.e.CSIVolumes {
		res := Result{Kind: KindCSIVolume, Namespace: cv.Namespace, Name: cv.ID}
		err := r.csiVolume(&res, cv)
		if err := r.outcome(res, err); err != nil {
			return err
		}
	}
	return nil
}

func (r *pushRun) csiVolume(res *Result, cv CSIVolume) error {
	key := cv.Namespace + "/" + cv.ID
	secrets := r.CSISecrets[key]
	secretValues := slices.Collect(maps.Values(secrets))

	if !r.newNamespaces[cv.Namespace] {
		found, err := r.exists("/v1/volume/csi/"+url.PathEscape(cv.ID), cv.Namespace, nil)
		if err != nil {
			return err
		}
		if found {
			res.Status = StatusPresent
			return nil
		}
	}
	if cv.SecretsRequired && len(secrets) == 0 {
		res.Status = StatusNotCreated
		res.Detail = "the volume needs secrets; supply them for " + key + " with -csi-secrets-file"
		return nil
	}
	var vol api.CSIVolume
	if err := json.Unmarshal(cv.Volume, &vol); err != nil {
		res.Status, res.Detail = StatusNotCreated, "the export holds a volume that is not the expected JSON"
		return nil
	}
	if vol.PluginID == "" {
		res.Status, res.Detail = StatusNotCreated, "the export names no plugin for this volume"
		return nil
	}
	healthy, why, err := r.pluginHealthy(vol.PluginID)
	if err != nil {
		return err
	}
	if !healthy {
		res.Status = StatusPending
		res.Detail = fmt.Sprintf("plugin %q %s; push the plugin jobs, then run push again", vol.PluginID, why)
		return nil
	}
	res.Status = r.created()
	if r.DryRun {
		return nil
	}
	vol.ID, vol.Namespace = cv.ID, cv.Namespace
	vol.Secrets = secrets
	_, err = r.Client.CSIVolumes().Register(&vol, r.writeOptions(cv.Namespace))
	return r.classify(err, true, secretValues...)
}

// pluginHealthy reports whether the CSI plugin has a healthy node, and a
// healthy controller where it needs one. why says what is missing.
func (r *pushRun) pluginHealthy(id string) (bool, string, error) {
	var plugin api.CSIPlugin
	found, err := r.exists("/v1/plugin/csi/"+url.PathEscape(id), "", &plugin)
	switch {
	case err != nil:
		return false, "", err
	case !found:
		return false, "is not running on the target", nil
	case plugin.NodesHealthy == 0:
		return false, "has no healthy node", nil
	case plugin.ControllerRequired && plugin.ControllersHealthy == 0:
		return false, "has no healthy controller", nil
	}
	return true, "", nil
}

// jobs registers the selected jobs, from the job file where the source kept
// one and Wander's parser reads it, and otherwise from the JSON job.
func (r *pushRun) jobs() error {
	for _, ref := range r.Jobs {
		idx := slices.IndexFunc(r.e.Jobs, func(j Job) bool { return j.Namespace == ref.Namespace && j.ID == ref.ID })
		if idx < 0 {
			continue
		}
		job := &r.e.Jobs[idx]
		res := Result{Kind: KindJob, Namespace: job.Namespace, Name: job.ID}
		err := r.job(&res, job)
		if err := r.outcome(res, err); err != nil {
			return err
		}
	}
	return nil
}

func (r *pushRun) job(res *Result, job *Job) error {
	update := false
	if !r.newNamespaces[job.Namespace] {
		found, err := r.exists("/v1/job/"+url.PathEscape(job.ID), job.Namespace, nil)
		if err != nil {
			return err
		}
		if found && !r.UpdateJobs {
			res.Status, res.Detail = StatusPresent, "not registered again; give -update-jobs to register it"
			return nil
		}
		update = found
	}

	parsed, sub, why := ParseSubmission(job)
	if parsed != nil {
		res.Detail = "from the job file"
	} else {
		res.Detail = "from the JSON job: " + why
	}
	switch {
	case update && r.DryRun:
		res.Status = StatusWouldUpdate
	case update:
		res.Status = StatusUpdated
	default:
		res.Status = r.created()
	}
	if r.DryRun {
		return nil
	}

	var resp *api.JobRegisterResponse
	var err error
	wo := r.writeOptions(job.Namespace)
	if parsed != nil {
		resp, _, err = r.Client.Jobs().RegisterOpts(parsed, &api.RegisterOptions{Submission: sub}, wo)
	} else {
		// The JSON job is sent as the source returned it, so that the
		// target sees, and warns about, fields it does not know.
		var out api.JobRegisterResponse
		_, err = r.Client.Raw().Write("/v1/jobs", struct{ Job json.RawMessage }{job.JSON}, &out, wo)
		resp = &out
	}
	if err != nil {
		return r.classify(err, true)
	}
	res.Warnings = resp.Warnings
	return nil
}

// ParseSubmission parses the job file of an exported job with Wander's HCL2
// parser, with the variables it was submitted with. It returns the job and the
// submission to attach, or nil and the reason the JSON job has to be used.
//
// Files and environment variables of the machine running push are not made
// available to the parser: the job file comes from another cluster, and the
// variables it was submitted with are part of the submission.
func ParseSubmission(job *Job) (*api.Job, *api.JobSubmission, string) {
	if !job.HasSubmission() {
		return nil, nil, "the source kept no job file"
	}
	var sub api.JobSubmission
	if err := json.Unmarshal(job.Submission, &sub); err != nil {
		return nil, nil, "the job file in the export is not the expected JSON"
	}
	if sub.Format != "" && sub.Format != "hcl2" {
		return nil, nil, fmt.Sprintf("the job file is %s, which push does not parse", sub.Format)
	}
	keys := slices.Sorted(maps.Keys(sub.VariableFlags))
	args := make([]string, 0, len(keys))
	for _, k := range keys {
		args = append(args, k+"="+sub.VariableFlags[k])
	}
	parsed, err := jobspec2.ParseWithConfig(&jobspec2.ParseConfig{
		Path:       job.ID + ".nomad.hcl",
		Body:       []byte(sub.Source),
		ArgVars:    args,
		VarContent: sub.Variables,
		Envs:       []string{},
		AllowFS:    false,
	})
	if err != nil {
		// A diagnostic may quote a variable the job was submitted with.
		values := slices.Collect(maps.Values(sub.VariableFlags))
		return nil, nil, "the job file does not parse with Wander's parser: " + boundMessage(err.Error(), values)
	}
	ns := job.Namespace
	parsed.Namespace = &ns
	sub.Format = "hcl2"
	sub.Canonicalize()
	return parsed, &sub, ""
}

// ParseCSISecrets reads the CSI secrets file: an HCL or JSON map of
// "namespace/volume-id" to a map of strings. Errors never quote the file,
// because any part of it may be a secret.
func ParseCSISecrets(data []byte) (map[string]map[string]string, error) {
	errShape := errors.New("the CSI secrets file is not an HCL or JSON map of namespace/volume-id to a map of strings")
	out := map[string]map[string]string{}
	// JSON is read with the JSON decoder, which refuses a truncated
	// document that the HCL parser would accept.
	if trimmed := bytes.TrimSpace(data); len(trimmed) > 0 && trimmed[0] == '{' {
		if err := json.Unmarshal(trimmed, &out); err != nil {
			return nil, errShape
		}
	} else if err := hcl.Decode(&out, string(data)); err != nil {
		return nil, errShape
	}
	for key := range out {
		ns, id, ok := strings.Cut(key, "/")
		if !ok || ns == "" || id == "" {
			return nil, fmt.Errorf("the CSI secrets file has a key that is not namespace/volume-id: %q", key)
		}
	}
	return out, nil
}
