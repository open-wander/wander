// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package migrate

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/open-wander/wander/api"
)

// Kinds name the object types in the unreadable list.
const (
	KindSource        = "source version"
	KindNamespace     = "namespace"
	KindNodePool      = "node pool"
	KindACLPolicy     = "acl policy"
	KindACLRole       = "acl role"
	KindACLToken      = "acl token"
	KindVariable      = "variable"
	KindHostVolume    = "host volume"
	KindCSIVolume     = "csi volume"
	KindJob           = "job"
	KindJobSubmission = "job submission"
)

// NoteCSIPlugins is added to the manifest when the export holds CSI volumes.
const NoteCSIPlugins = "CSI plugins are not exported as objects: they run as jobs and arrive with the jobs. " +
	"Register a CSI volume on Wander only once its plugin is healthy."

// csiVolumeFields are the fields of a CSI volume that are kept: those needed
// to register it again. Everything else, the Secrets map above all, is
// dropped. AccessMode and AttachmentMode are the single-capability form older
// releases return next to RequestedCapabilities.
var csiVolumeFields = []string{
	"ID", "Name", "Namespace", "PluginID", "ExternalID",
	"RequestedCapabilities", "AccessMode", "AttachmentMode",
	"MountOptions", "Topologies", "RequestedTopologies",
	"Capacity", "RequestedCapacityMin", "RequestedCapacityMax",
	"Parameters", "Context",
}

// Exporter reads a source cluster through its public HTTP API. It only sends
// GET requests, so it makes no change to the source.
type Exporter struct {
	// Config is the client configuration for the source. It should name no
	// namespace, so that only the namespace set per request is sent. Its
	// HttpClient is replaced by one that caps the size of each response.
	// Its address is recorded in the manifest, without user information.
	Config *api.Config

	// ExporterVersion is recorded in the manifest.
	ExporterVersion string

	// Now returns the export time; nil means time.Now.
	Now func() time.Time
}

// unreadableError marks a failure that is recorded in the unreadable list and
// does not stop the export.
type unreadableError struct{ reason string }

func (e *unreadableError) Error() string { return e.reason }

// Export reads every object the token can see. An object it cannot read is
// listed with the reason. It returns an error only when the source cannot be
// reached or answers with something that is not HTTP, because an export
// missing everything after that point would look complete.
func (x *Exporter) Export(ctx context.Context) (*Export, error) {
	now := time.Now
	if x.Now != nil {
		now = x.Now
	}
	client, err := newSourceClient(x.Config)
	if err != nil {
		return nil, fmt.Errorf("set up the source client: %w", err)
	}
	e := &Export{
		Manifest: Manifest{
			SourceAddress:   RedactAddress(x.Config.Address),
			ExporterVersion: x.ExporterVersion,
			ExportedAt:      now().UTC(),
		},
	}
	r := &run{ctx: ctx, client: client, e: e}

	steps := []func() error{
		r.sourceVersion,
		r.namespaces,
		r.nodePools,
		r.aclPolicies,
		r.aclRoles,
		r.aclTokens,
	}
	for _, step := range steps {
		if err := step(); err != nil {
			return nil, err
		}
	}
	for _, ns := range r.nsNames {
		for _, step := range []func(string) error{r.variables, r.hostVolumes, r.csiVolumes, r.jobs} {
			if err := step(ns); err != nil {
				return nil, err
			}
		}
	}

	e.count()
	if len(e.CSIVolumes) > 0 {
		e.Manifest.Notes = append(e.Manifest.Notes, NoteCSIPlugins)
	}
	return e, nil
}

type run struct {
	ctx     context.Context
	client  *api.Client
	e       *Export
	nsNames []string
}

// get reads endpoint into out. An HTTP error status becomes an
// unreadableError whose reason holds only the status: the body is never
// used, so nothing the source says, a variable value included, can reach the
// unreadable list or the terminal. A response over the size cap stops the
// export, because the export would otherwise look complete without it.
func (r *run) get(endpoint, namespace string, out any) error {
	q := (&api.QueryOptions{Namespace: namespace}).WithContext(r.ctx)
	_, err := r.client.Raw().Query(endpoint, out, q)
	if err == nil {
		return nil
	}
	if tooLarge, ok := errors.AsType[*ResponseTooLargeError](err); ok {
		return tooLarge
	}
	if ure, ok := errors.AsType[api.UnexpectedResponseError](err); ok && ure.HasStatusCode() {
		return &unreadableError{reason: statusReason(ure.StatusCode())}
	}
	_, syntax := errors.AsType[*json.SyntaxError](err)
	_, typ := errors.AsType[*json.UnmarshalTypeError](err)
	if syntax || typ {
		return &unreadableError{reason: "the source returned a response that is not the expected JSON"}
	}
	if r.ctx.Err() != nil {
		return r.ctx.Err()
	}
	return fmt.Errorf("read %s from the source: %w", stripQuery(endpoint), err)
}

func statusReason(code int) string {
	switch code {
	case http.StatusForbidden:
		return "permission denied (HTTP 403)"
	case http.StatusNotFound:
		return "not found, or the source has no such endpoint (HTTP 404)"
	}
	text := http.StatusText(code)
	if text == "" {
		return fmt.Sprintf("HTTP %d", code)
	}
	return fmt.Sprintf("%s (HTTP %d)", text, code)
}

func isNotFound(err error) bool {
	u, ok := errors.AsType[*unreadableError](err)
	return ok && strings.HasSuffix(u.reason, "(HTTP 404)")
}

// record lists the object as unreadable when err is an unreadableError and
// reports whether the export goes on; any other error is returned.
func (r *run) record(err error, kind, namespace, name string) (bool, error) {
	if err == nil {
		return true, nil
	}
	if u, ok := errors.AsType[*unreadableError](err); ok {
		r.e.Unreadable = append(r.e.Unreadable, Unreadable{
			Kind: kind, Namespace: namespace, Name: name, Reason: u.reason,
		})
		return false, nil
	}
	return false, err
}

func (r *run) sourceVersion() error {
	var self struct {
		Config struct {
			Version struct {
				Version           string
				VersionPrerelease string
			}
		} `json:"config"`
		Member struct {
			Tags map[string]string
		} `json:"member"`
	}
	ok, err := r.record(r.get("/v1/agent/self", "", &self), KindSource, "", "")
	if !ok {
		return err
	}
	v := self.Config.Version.Version
	if v != "" && self.Config.Version.VersionPrerelease != "" {
		v += "-" + self.Config.Version.VersionPrerelease
	}
	if v == "" {
		v = self.Member.Tags["build"]
	}
	r.e.Manifest.SourceVersion = v
	return nil
}

// list reads a list endpoint as raw objects.
func (r *run) list(endpoint, namespace, kind string) ([]json.RawMessage, bool, error) {
	var out []json.RawMessage
	ok, err := r.record(r.get(endpoint, namespace, &out), kind, namespace, "")
	return out, ok, err
}

func (r *run) namespaces() error {
	items, ok, err := r.list("/v1/namespaces", "", KindNamespace)
	if err != nil {
		return err
	}
	if !ok {
		// Every cluster has the default namespace, so the namespaced objects
		// are still read from it.
		r.nsNames = []string{"default"}
		return nil
	}
	for _, raw := range items {
		var ns struct{ Name string }
		if json.Unmarshal(raw, &ns) != nil || ns.Name == "" {
			continue
		}
		r.nsNames = append(r.nsNames, ns.Name)
		r.e.Namespaces = append(r.e.Namespaces, raw)
	}
	return nil
}

func (r *run) nodePools() error {
	items, _, err := r.list("/v1/node/pools", "", KindNodePool)
	r.e.NodePools = items
	return err
}

// readEach reads a list endpoint, then each listed object from
// get(key), where key is the string field idField of the list item. An object
// that cannot be read is listed under the value of labelField, which reads
// better than an ID where the list item has a name.
func (r *run) readEach(listEndpoint, ns, kind, idField, labelField string, get func(key string) string) ([]json.RawMessage, error) {
	stubs, _, err := r.list(listEndpoint, ns, kind)
	if err != nil {
		return nil, err
	}
	var out []json.RawMessage
	for _, raw := range stubs {
		var stub map[string]any
		if json.Unmarshal(raw, &stub) != nil {
			continue
		}
		key, _ := stub[idField].(string)
		if key == "" {
			continue
		}
		label, _ := stub[labelField].(string)
		if label == "" {
			label = key
		}
		var full json.RawMessage
		ok, err := r.record(r.get(get(key), ns, &full), kind, ns, label)
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, full)
		}
	}
	return out, nil
}

func (r *run) aclPolicies() (err error) {
	r.e.ACLPolicies, err = r.readEach("/v1/acl/policies", "", KindACLPolicy, "Name", "Name",
		func(name string) string { return "/v1/acl/policy/" + url.PathEscape(name) })
	return err
}

func (r *run) aclRoles() (err error) {
	r.e.ACLRoles, err = r.readEach("/v1/acl/roles", "", KindACLRole, "ID", "Name",
		func(id string) string { return "/v1/acl/role/" + url.PathEscape(id) })
	return err
}

// aclTokens reads the token list into a type that has no field for the
// accessor ID or the secret ID, so neither can reach the export.
func (r *run) aclTokens() error {
	var stubs []struct {
		Name           string
		Type           string
		Policies       []string
		Roles          []struct{ Name string }
		Global         bool
		ExpirationTime *time.Time
	}
	ok, err := r.record(r.get("/v1/acl/tokens", "", &stubs), KindACLToken, "", "")
	if !ok {
		return err
	}
	for _, s := range stubs {
		t := Token{
			Name:           s.Name,
			Type:           s.Type,
			Policies:       s.Policies,
			Roles:          []string{},
			Global:         s.Global,
			ExpirationTime: s.ExpirationTime,
		}
		if t.Policies == nil {
			t.Policies = []string{}
		}
		for _, role := range s.Roles {
			t.Roles = append(t.Roles, role.Name)
		}
		r.e.Tokens = append(r.e.Tokens, t)
	}
	return nil
}

func (r *run) variables(ns string) error {
	vars, err := r.readEach("/v1/vars", ns, KindVariable, "Path", "Path",
		func(path string) string { return "/v1/var/" + escapePath(path) })
	r.e.Variables = append(r.e.Variables, vars...)
	return err
}

func (r *run) hostVolumes(ns string) error {
	vols, err := r.readEach("/v1/volumes?type=host", ns, KindHostVolume, "ID", "ID",
		func(id string) string { return "/v1/volume/host/" + url.PathEscape(id) })
	r.e.HostVolumes = append(r.e.HostVolumes, vols...)
	return err
}

func (r *run) csiVolumes(ns string) error {
	vols, err := r.readEach("/v1/volumes?type=csi", ns, KindCSIVolume, "ID", "ID",
		func(id string) string { return "/v1/volume/csi/" + url.PathEscape(id) })
	if err != nil {
		return err
	}
	for _, raw := range vols {
		v, ok := reduceCSIVolume(ns, raw)
		if !ok {
			r.e.Unreadable = append(r.e.Unreadable, Unreadable{Kind: KindCSIVolume, Namespace: ns,
				Reason: "the source returned a CSI volume that is not the expected JSON"})
			continue
		}
		r.e.CSIVolumes = append(r.e.CSIVolumes, v)
	}
	return nil
}

// reduceCSIVolume keeps the fields in csiVolumeFields. It notes whether the
// source volume had secrets without keeping them; a source that redacts the
// values still returns the keys, which is enough to know they are needed.
func reduceCSIVolume(ns string, raw json.RawMessage) (CSIVolume, bool) {
	var full map[string]json.RawMessage
	if json.Unmarshal(raw, &full) != nil {
		return CSIVolume{}, false
	}
	var id string
	_ = json.Unmarshal(full["ID"], &id)
	kept := make(map[string]json.RawMessage, len(csiVolumeFields))
	for _, f := range csiVolumeFields {
		if v, ok := full[f]; ok {
			kept[f] = v
		}
	}
	var secrets map[string]json.RawMessage
	if raw, ok := full["Secrets"]; ok {
		// A Secrets value that is not an object is treated as present, so
		// that a shape change cannot hide that secrets are needed.
		if json.Unmarshal(raw, &secrets) != nil && string(raw) != "null" {
			secrets = map[string]json.RawMessage{"": nil}
		}
	}
	vol, err := json.Marshal(kept)
	if err != nil {
		return CSIVolume{}, false
	}
	return CSIVolume{Namespace: ns, ID: id, SecretsRequired: len(secrets) > 0, Volume: vol}, true
}

func (r *run) jobs(ns string) error {
	stubs, _, err := r.list("/v1/jobs", ns, KindJob)
	if err != nil {
		return err
	}
	for _, raw := range stubs {
		var s struct{ ID, ParentID string }
		if json.Unmarshal(raw, &s) != nil || s.ID == "" {
			continue
		}
		if s.ParentID != "" {
			r.e.Manifest.Counts.SkippedChildJobs++
			continue
		}
		if err := r.job(ns, s.ID); err != nil {
			return err
		}
	}
	return nil
}

func (r *run) job(ns, id string) error {
	var full json.RawMessage
	ok, err := r.record(r.get("/v1/job/"+url.PathEscape(id), ns, &full), KindJob, ns, id)
	if !ok {
		return err
	}
	var meta struct{ Version uint64 }
	if err := json.Unmarshal(full, &meta); err != nil {
		_, err := r.record(&unreadableError{reason: "the source returned a job that is not the expected JSON"}, KindJob, ns, id)
		return err
	}
	j := Job{Namespace: ns, ID: id, Version: meta.Version, JSON: full}

	// A source that kept no job file for this version answers 404, which
	// is the normal case for jobs registered through the API; the job is
	// then kept as JSON only and nothing is listed.
	var sub json.RawMessage
	endpoint := "/v1/job/" + url.PathEscape(id) + "/submission?version=" + strconv.FormatUint(meta.Version, 10)
	subErr := r.get(endpoint, ns, &sub)
	switch {
	case subErr == nil:
		if string(sub) != "null" {
			j.Submission = sub
		}
	case isNotFound(subErr):
	default:
		if _, err := r.record(subErr, KindJobSubmission, ns, id); err != nil {
			return err
		}
	}
	r.e.Jobs = append(r.e.Jobs, j)
	return nil
}

// escapePath escapes each segment of a variable path and keeps the slashes,
// which the variables endpoint expects as they are.
func escapePath(p string) string {
	segs := strings.Split(strings.Trim(p, "/"), "/")
	for i, s := range segs {
		segs[i] = url.PathEscape(s)
	}
	return strings.Join(segs, "/")
}

func stripQuery(endpoint string) string {
	path, _, _ := strings.Cut(endpoint, "?")
	return path
}

// RedactAddress removes user information, a query and a fragment from the
// source address, so that no credential in the URL reaches the manifest or
// the terminal.
func RedactAddress(addr string) string {
	u, err := url.Parse(addr)
	if err != nil || u.Host == "" {
		// An address that does not parse is not echoed, because it is not
		// known which part of it might be a credential.
		return ""
	}
	u.User = nil
	u.RawQuery = ""
	u.Fragment = ""
	return u.String()
}
