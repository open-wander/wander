// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package nomad

import (
	"testing"

	msgpackrpc "github.com/hashicorp/net-rpc-msgpackrpc"
	"github.com/open-wander/wander/acl"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/nomad/mock"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/open-wander/wander/testutil"
	"github.com/shoenig/test/must"
)

// hostVolumeMountJob returns a job whose one task mounts the host volume
// source, with the read-only flag of the request, the per_alloc flag and the
// propagation mode of the mount as given.
func hostVolumeMountJob(source string, readOnly, perAlloc bool, propagation string) *structs.Job {
	job := mock.Job()
	tg := job.TaskGroups[0]
	tg.Volumes = map[string]*structs.VolumeRequest{
		"data": {Type: structs.VolumeTypeHost, Source: source, ReadOnly: readOnly, PerAlloc: perAlloc},
	}
	tg.Tasks[0].VolumeMounts = []*structs.VolumeMount{
		{Volume: "data", Destination: "/data", PropagationMode: propagation},
	}
	return job
}

// Registering a job that mounts a host volume needs submit-job in the
// namespace and a mount capability in the host_volume block of the source, and
// nothing from the host-volume-* namespace capabilities. A read-only request
// takes either mount capability, a read-write request needs mount-readwrite,
// and so does a bidirectional mount. A refusal is the fixed permission error
// and names neither the source nor a path.
func TestJobEndpoint_Register_HostVolumeMountACL(t *testing.T) {
	ci.Parallel(t)

	s1, root, cleanupS1 := TestACLServer(t, func(c *Config) {
		c.NumSchedulers = 0 // Prevent automatic dequeue
	})
	defer cleanupS1()
	testutil.WaitForLeader(t, s1.RPC)

	submit := mock.NamespacePolicy(structs.DefaultNamespace, "", []string{acl.NamespaceCapabilityReadJob, acl.NamespaceCapabilitySubmitJob})
	token := func(index uint64, name, policy string) string {
		return mock.CreatePolicyAndToken(t, s1.State(), index, name, policy).SecretID
	}
	tokens := map[string]string{
		"management":      root.SecretID,
		"submit only":     token(1001, "submit-only", submit),
		"mount-readonly":  token(1002, "mount-ro", submit+mock.HostVolumePolicy("data-a", "", []string{acl.HostVolumeCapabilityMountReadOnly})),
		"mount-readwrite": token(1003, "mount-rw", submit+mock.HostVolumePolicy("data-a", "", []string{acl.HostVolumeCapabilityMountReadWrite})),
		"read shorthand":  token(1004, "vol-read", submit+mock.HostVolumePolicy("data-a", "read", nil)),
		"write shorthand": token(1005, "vol-write", submit+mock.HostVolumePolicy("data-a", "write", nil)),
		"glob":            token(1006, "vol-glob", submit+mock.HostVolumePolicy("data-*", "write", nil)),
		"deny beats glob": token(1007, "vol-deny", submit+mock.HostVolumePolicy("data-*", "write", nil)+mock.HostVolumePolicy("data-a", "deny", nil)),
		"other volume":    token(1008, "vol-other", submit+mock.HostVolumePolicy("data-b", "write", nil)),
		"namespace host-volume-write": token(1009, "ns-hv-write", mock.NamespacePolicy(structs.DefaultNamespace, "", []string{
			acl.NamespaceCapabilityReadJob, acl.NamespaceCapabilitySubmitJob, acl.NamespaceCapabilityHostVolumeWrite})),
		"mount without submit-job": token(1010, "no-submit", mock.NamespacePolicy(structs.DefaultNamespace, "", []string{acl.NamespaceCapabilityReadJob})+
			mock.HostVolumePolicy("data-a", "write", nil)),
	}

	const (
		private       = structs.VolumeMountPropagationPrivate
		bidirectional = structs.VolumeMountPropagationBidirectional
	)

	cases := []struct {
		name  string
		job   func() *structs.Job
		token string
		allow bool
	}{
		{"read-write, management", func() *structs.Job { return hostVolumeMountJob("data-a", false, false, private) }, "management", true},
		{"read-write, submit only", func() *structs.Job { return hostVolumeMountJob("data-a", false, false, private) }, "submit only", false},
		{"read-write, mount-readonly", func() *structs.Job { return hostVolumeMountJob("data-a", false, false, private) }, "mount-readonly", false},
		{"read-write, mount-readwrite", func() *structs.Job { return hostVolumeMountJob("data-a", false, false, private) }, "mount-readwrite", true},
		{"read-write, read shorthand", func() *structs.Job { return hostVolumeMountJob("data-a", false, false, private) }, "read shorthand", false},
		{"read-write, write shorthand", func() *structs.Job { return hostVolumeMountJob("data-a", false, false, private) }, "write shorthand", true},
		{"read-write, glob", func() *structs.Job { return hostVolumeMountJob("data-a", false, false, private) }, "glob", true},
		{"read-write, deny beats glob", func() *structs.Job { return hostVolumeMountJob("data-a", false, false, private) }, "deny beats glob", false},
		{"read-write, other volume", func() *structs.Job { return hostVolumeMountJob("data-a", false, false, private) }, "other volume", false},
		{"read-write, namespace host-volume-write", func() *structs.Job { return hostVolumeMountJob("data-a", false, false, private) }, "namespace host-volume-write", false},
		{"read-write, no submit-job", func() *structs.Job { return hostVolumeMountJob("data-a", false, false, private) }, "mount without submit-job", false},
		{"read-only, submit only", func() *structs.Job { return hostVolumeMountJob("data-a", true, false, private) }, "submit only", false},
		{"read-only, mount-readonly", func() *structs.Job { return hostVolumeMountJob("data-a", true, false, private) }, "mount-readonly", true},
		{"read-only, mount-readwrite", func() *structs.Job { return hostVolumeMountJob("data-a", true, false, private) }, "mount-readwrite", true},
		{"read-only, read shorthand", func() *structs.Job { return hostVolumeMountJob("data-a", true, false, private) }, "read shorthand", true},
		{"read-only, deny beats glob", func() *structs.Job { return hostVolumeMountJob("data-a", true, false, private) }, "deny beats glob", false},
		{"read-only, namespace host-volume-write", func() *structs.Job { return hostVolumeMountJob("data-a", true, false, private) }, "namespace host-volume-write", false},
		{"per_alloc, mount-readwrite on the source", func() *structs.Job { return hostVolumeMountJob("data-a", false, true, private) }, "mount-readwrite", true},
		{"per_alloc, mount-readonly on the source", func() *structs.Job { return hostVolumeMountJob("data-a", false, true, private) }, "mount-readonly", false},
		{"per_alloc read-only, mount-readonly on the source", func() *structs.Job { return hostVolumeMountJob("data-a", true, true, private) }, "mount-readonly", true},
		{"per_alloc read-only, other volume", func() *structs.Job { return hostVolumeMountJob("data-a", true, true, private) }, "other volume", false},
		{"per_alloc, submit only", func() *structs.Job { return hostVolumeMountJob("data-a", false, true, private) }, "submit only", false},
		{"bidirectional on a read-only request, mount-readonly", func() *structs.Job { return hostVolumeMountJob("data-a", true, false, bidirectional) }, "mount-readonly", false},
		{"bidirectional on a read-only request, mount-readwrite", func() *structs.Job { return hostVolumeMountJob("data-a", true, false, bidirectional) }, "mount-readwrite", true},
		{"read-only request without a policy for another volume", func() *structs.Job { return hostVolumeMountJob("data-a", true, false, private) }, "other volume", false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			job := tc.job()
			req := &structs.JobRegisterRequest{
				Job:    job,
				Region: "global", Namespace: job.Namespace, AuthToken: tokens[tc.token],
			}
			var resp structs.JobRegisterResponse
			err := msgpackrpc.CallWithCodec(rpcClient(t, s1), "Job.Register", req, &resp)

			stored, getErr := s1.State().JobByID(nil, job.Namespace, job.ID)
			must.NoError(t, getErr)
			if tc.allow {
				must.NoError(t, err)
				must.NotNil(t, stored)
				return
			}
			must.EqError(t, err, structs.ErrPermissionDenied.Error())
			must.StrNotContains(t, err.Error(), "data-a")
			must.Nil(t, stored)
		})
	}
}

// Wander policy (owner decision 2026-12-02): Job.Plan and Job.Validate check
// the mount capabilities as Job.Register does. A token that may submit (plan)
// or read (validate) but cannot mount the volume is refused with the fixed
// permission error, which names no volume, and nothing is planned. Every
// refusal here has a twin that differs only in the mount capability.
func TestJobEndpoint_PlanAndValidate_VolumeMountACL(t *testing.T) {
	ci.Parallel(t)

	s1, root, cleanupS1 := TestACLServer(t, func(c *Config) {
		c.NumSchedulers = 0 // Prevent automatic dequeue
	})
	defer cleanupS1()
	testutil.WaitForLeader(t, s1.RPC)

	nsPolicy := func(caps ...string) string {
		return mock.NamespacePolicy(structs.DefaultNamespace, "", caps)
	}
	submit := nsPolicy(acl.NamespaceCapabilityReadJob, acl.NamespaceCapabilitySubmitJob)
	read := nsPolicy(acl.NamespaceCapabilityReadJob)
	csiMount := mock.PluginPolicy("read") + nsPolicy(acl.NamespaceCapabilityCSIMountVolume)
	n := uint64(1000)
	token := func(name, policy string) string {
		n++
		return mock.CreatePolicyAndToken(t, s1.State(), n, name, policy).SecretID
	}
	rw := func() string {
		return mock.HostVolumePolicy("data-a", "", []string{acl.HostVolumeCapabilityMountReadWrite})
	}
	ro := func() string {
		return mock.HostVolumePolicy("data-a", "", []string{acl.HostVolumeCapabilityMountReadOnly})
	}

	tokens := map[string]string{
		"management":         root.SecretID,
		"submit":             token("submit", submit),
		"submit rw":          token("submit-rw", submit+rw()),
		"submit ro":          token("submit-ro", submit+ro()),
		"submit csi":         token("submit-csi", submit+csiMount),
		"submit csi no plug": token("submit-csi-noplugin", submit+nsPolicy(acl.NamespaceCapabilityCSIMountVolume)),
		"read":               token("read", read),
		"read rw":            token("read-rw", read+rw()),
		"read ro":            token("read-ro", read+ro()),
		"read csi":           token("read-csi", read+csiMount),
		"read csi no plug":   token("read-csi-noplugin", read+nsPolicy(acl.NamespaceCapabilityCSIMountVolume)),
		"list":               token("list", nsPolicy(acl.NamespaceCapabilityListJobs)+rw()),
	}

	const (
		private       = structs.VolumeMountPropagationPrivate
		bidirectional = structs.VolumeMountPropagationBidirectional
	)
	hostJob := func(readOnly bool, propagation string) func() *structs.Job {
		return func() *structs.Job { return hostVolumeMountJob("data-a", readOnly, false, propagation) }
	}
	csiJob := func() *structs.Job {
		job := mock.Job()
		tg := job.TaskGroups[0]
		tg.Volumes = map[string]*structs.VolumeRequest{
			"data": {Type: structs.VolumeTypeCSI, Source: "csi-vol", AttachmentMode: structs.CSIVolumeAttachmentModeFilesystem,
				AccessMode: structs.CSIVolumeAccessModeMultiNodeReader, ReadOnly: true},
		}
		tg.Tasks[0].VolumeMounts = []*structs.VolumeMount{{Volume: "data", Destination: "/data"}}
		return job
	}

	cases := []struct {
		name  string
		job   func() *structs.Job
		plan  string // token for Job.Plan
		check string // token for Job.Validate
		allow bool
	}{
		{"rw host, no mount capability", hostJob(false, private), "submit", "read", false},
		{"rw host, mount-readwrite", hostJob(false, private), "submit rw", "read rw", true},
		{"rw host, mount-readonly only", hostJob(false, private), "submit ro", "read ro", false},
		{"ro host, mount-readonly", hostJob(true, private), "submit ro", "read ro", true},
		{"ro host, mount-readwrite", hostJob(true, private), "submit rw", "read rw", true},
		{"ro host, no mount capability", hostJob(true, private), "submit", "read", false},
		{"bidirectional host, mount-readonly only", hostJob(true, bidirectional), "submit ro", "read ro", false},
		{"bidirectional host, mount-readwrite", hostJob(false, bidirectional), "submit rw", "read rw", true},
		{"management", hostJob(false, bidirectional), "management", "management", true},
		{"csi, no csi-mount-volume", csiJob, "submit", "read", false},
		{"csi, csi-mount-volume without plugin read", csiJob, "submit csi no plug", "read csi no plug", false},
		{"csi, csi-mount-volume and plugin read", csiJob, "submit csi", "read csi", true},
	}

	codec := rpcClient(t, s1)
	write := func(job *structs.Job, token string) structs.WriteRequest {
		return structs.WriteRequest{Region: "global", Namespace: job.Namespace, AuthToken: tokens[token]}
	}

	for _, tc := range cases {
		t.Run("plan: "+tc.name, func(t *testing.T) {
			job := tc.job()
			var resp structs.JobPlanResponse
			err := msgpackrpc.CallWithCodec(codec, "Job.Plan",
				&structs.JobPlanRequest{Job: job, Diff: true, WriteRequest: write(job, tc.plan)}, &resp)
			if tc.allow {
				must.NoError(t, err)
				must.NotNil(t, resp.Annotations)
				return
			}
			must.EqError(t, err, structs.ErrPermissionDenied.Error())
			must.StrNotContains(t, err.Error(), "data-a")
			must.Nil(t, resp.Diff)
			must.Nil(t, resp.Annotations)
		})

		t.Run("validate: "+tc.name, func(t *testing.T) {
			job := tc.job()
			var resp structs.JobValidateResponse
			err := msgpackrpc.CallWithCodec(codec, "Job.Validate",
				&structs.JobValidateRequest{Job: job, WriteRequest: write(job, tc.check)}, &resp)
			if tc.allow {
				must.NoError(t, err)
				must.Eq(t, "", resp.Error)
				return
			}
			must.EqError(t, err, structs.ErrPermissionDenied.Error())
			must.StrNotContains(t, err.Error(), "data-a")
			must.Eq(t, "", resp.Error)
			must.SliceEmpty(t, resp.ValidationErrors)
		})
	}

	t.Run("namespace check still applies", func(t *testing.T) {
		job := hostVolumeMountJob("data-a", false, false, bidirectional)
		var plan structs.JobPlanResponse
		err := msgpackrpc.CallWithCodec(codec, "Job.Plan",
			&structs.JobPlanRequest{Job: job, WriteRequest: write(job, "read rw")}, &plan)
		must.EqError(t, err, structs.ErrPermissionDenied.Error())

		var val structs.JobValidateResponse
		err = msgpackrpc.CallWithCodec(codec, "Job.Validate",
			&structs.JobValidateRequest{Job: job, WriteRequest: write(job, "list")}, &val)
		must.EqError(t, err, structs.ErrPermissionDenied.Error())
	})

	// Validation runs before the mount check, as in Job.Register, so an
	// invalid job gets its validation text and never reaches the mount check
	// with a mount that names an undefined volume.
	t.Run("invalid job is answered with the validation text", func(t *testing.T) {
		undefined := hostVolumeMountJob("data-a", false, false, bidirectional)
		undefined.TaskGroups[0].Tasks[0].VolumeMounts[0].Volume = "missing"
		emptySource := hostVolumeMountJob("", false, false, private)

		for name, job := range map[string]*structs.Job{"undefined volume": undefined, "empty source": emptySource} {
			var resp structs.JobValidateResponse
			err := msgpackrpc.CallWithCodec(codec, "Job.Validate",
				&structs.JobValidateRequest{Job: job, WriteRequest: write(job, "read")}, &resp)
			must.NoError(t, err, must.Sprint(name))
			must.NotEq(t, "", resp.Error, must.Sprint(name))
			must.SliceNotEmpty(t, resp.ValidationErrors, must.Sprint(name))
		}
	})

	t.Run("register is refused for the same token and job", func(t *testing.T) {
		job := hostVolumeMountJob("data-a", false, false, bidirectional)
		var resp structs.JobRegisterResponse
		err := msgpackrpc.CallWithCodec(codec, "Job.Register",
			&structs.JobRegisterRequest{Job: job, WriteRequest: write(job, "submit")}, &resp)
		must.EqError(t, err, structs.ErrPermissionDenied.Error())
		must.StrNotContains(t, err.Error(), "data-a")
	})
}

// With ACLs disabled neither endpoint checks the mounts.
func TestJobEndpoint_PlanAndValidate_VolumeMountACLDisabled(t *testing.T) {
	ci.Parallel(t)

	s1, cleanupS1 := TestServer(t, func(c *Config) {
		c.NumSchedulers = 0
	})
	defer cleanupS1()
	testutil.WaitForLeader(t, s1.RPC)
	codec := rpcClient(t, s1)

	job := hostVolumeMountJob("data-a", false, false, structs.VolumeMountPropagationBidirectional)
	write := structs.WriteRequest{Region: "global", Namespace: job.Namespace}

	var plan structs.JobPlanResponse
	must.NoError(t, msgpackrpc.CallWithCodec(codec, "Job.Plan",
		&structs.JobPlanRequest{Job: job, WriteRequest: write}, &plan))

	var val structs.JobValidateResponse
	must.NoError(t, msgpackrpc.CallWithCodec(codec, "Job.Validate",
		&structs.JobValidateRequest{Job: job, WriteRequest: write}, &val))
	must.Eq(t, "", val.Error)
}

func TestJobEndpoint_allowVolumeMounts(t *testing.T) {
	ci.Parallel(t)

	aclFor := func(rules ...string) *acl.ACL {
		var policies []*acl.Policy
		for _, r := range rules {
			p, err := acl.Parse(r)
			must.NoError(t, err)
			policies = append(policies, p)
		}
		a, err := acl.NewACL(false, policies)
		must.NoError(t, err)
		return a
	}
	ns := structs.DefaultNamespace
	csi := aclFor(mock.NamespacePolicy(ns, "", []string{acl.NamespaceCapabilityCSIMountVolume}), mock.PluginPolicy("read"))
	rwOnly := aclFor(mock.HostVolumePolicy("data-a", "", []string{acl.HostVolumeCapabilityMountReadWrite}))
	roOnly := aclFor(mock.HostVolumePolicy("data-a", "", []string{acl.HostVolumeCapabilityMountReadOnly}))
	none := aclFor(mock.NamespacePolicy(ns, "", []string{acl.NamespaceCapabilitySubmitJob}))

	hostJob := func(readOnly bool, propagation string) *structs.Job {
		return hostVolumeMountJob("data-a", readOnly, false, propagation)
	}
	nilVolume := hostJob(false, structs.VolumeMountPropagationBidirectional)
	nilVolume.TaskGroups[0].Volumes = nil
	nilVolume.TaskGroups[0].Tasks[0].VolumeMounts[0].Volume = "missing"
	unknownType := hostJob(false, structs.VolumeMountPropagationPrivate)
	unknownType.TaskGroups[0].Volumes["data"].Type = "other"
	csiJob := hostJob(true, structs.VolumeMountPropagationPrivate)
	csiJob.TaskGroups[0].Volumes["data"].Type = structs.VolumeTypeCSI

	cases := []struct {
		name  string
		acl   *acl.ACL
		job   *structs.Job
		allow bool
	}{
		{"no volumes", none, mock.Job(), true},
		{"nil volume is skipped", none, nilVolume, true},
		{"read-only with mount-readonly", roOnly, hostJob(true, structs.VolumeMountPropagationPrivate), true},
		{"read-only with mount-readwrite", rwOnly, hostJob(true, structs.VolumeMountPropagationPrivate), true},
		{"read-only without capability", none, hostJob(true, structs.VolumeMountPropagationPrivate), false},
		{"read-write with mount-readwrite", rwOnly, hostJob(false, structs.VolumeMountPropagationPrivate), true},
		{"read-write with mount-readonly", roOnly, hostJob(false, structs.VolumeMountPropagationPrivate), false},
		{"bidirectional with mount-readwrite", rwOnly, hostJob(false, structs.VolumeMountPropagationBidirectional), true},
		{"bidirectional read-only request with mount-readonly", roOnly, hostJob(true, structs.VolumeMountPropagationBidirectional), false},
		{"csi with capabilities", csi, csiJob, true},
		{"csi without capabilities", none, csiJob, false},
		{"unknown type", rwOnly, unknownType, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			must.Eq(t, tc.allow, allowVolumeMounts(tc.acl, ns, tc.job))
		})
	}
}

// A request that job validation refuses is answered with the validation text
// to a token that may submit but not mount: validation runs before the mount
// check. A token that may not submit is refused before validation and learns
// nothing from it.
func TestJobEndpoint_Register_HostVolumeValidationBeforeACL(t *testing.T) {
	ci.Parallel(t)

	s1, _, cleanupS1 := TestACLServer(t, func(c *Config) {
		c.NumSchedulers = 0 // Prevent automatic dequeue
	})
	defer cleanupS1()
	testutil.WaitForLeader(t, s1.RPC)

	noMount := mock.CreatePolicyAndToken(t, s1.State(), 1001, "no-mount",
		mock.NamespacePolicy(structs.DefaultNamespace, "", []string{acl.NamespaceCapabilityReadJob, acl.NamespaceCapabilitySubmitJob})).SecretID
	noSubmit := mock.CreatePolicyAndToken(t, s1.State(), 1002, "no-submit",
		mock.NamespacePolicy(structs.DefaultNamespace, "", []string{acl.NamespaceCapabilityReadJob})).SecretID

	cases := []struct {
		name string
		edit func(*structs.VolumeRequest)
		want string
	}{
		{"sticky and per_alloc", func(v *structs.VolumeRequest) { v.Sticky, v.PerAlloc = true, true }, "volume cannot be per_alloc and sticky at the same time"},
		{"block-device", func(v *structs.VolumeRequest) { v.AttachmentMode = structs.CSIVolumeAttachmentModeBlockDevice }, "host volumes cannot have attachment mode block-device"},
		{"empty source", func(v *structs.VolumeRequest) { v.Source = "" }, "volume has an empty source"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			job := hostVolumeMountJob("data-a", false, false, structs.VolumeMountPropagationPrivate)
			tc.edit(job.TaskGroups[0].Volumes["data"])
			req := &structs.JobRegisterRequest{
				Job:    job,
				Region: "global", Namespace: job.Namespace, AuthToken: noMount,
			}
			var resp structs.JobRegisterResponse
			err := msgpackrpc.CallWithCodec(rpcClient(t, s1), "Job.Register", req, &resp)
			must.Error(t, err)
			must.StrContains(t, err.Error(), tc.want)
			must.StrNotContains(t, err.Error(), "Permission denied")

			req.AuthToken = noSubmit
			err = msgpackrpc.CallWithCodec(rpcClient(t, s1), "Job.Register", req, &resp)
			must.EqError(t, err, structs.ErrPermissionDenied.Error())
		})
	}
}

// The mount check reads the policies of the token at each submission. A
// change of the policy applies to the next submission, and a job that was
// accepted earlier stays registered.
func TestJobEndpoint_Register_HostVolumeMountACLFollowsPolicy(t *testing.T) {
	ci.Parallel(t)

	s1, _, cleanupS1 := TestACLServer(t, func(c *Config) {
		c.NumSchedulers = 0 // Prevent automatic dequeue
	})
	defer cleanupS1()
	testutil.WaitForLeader(t, s1.RPC)

	submit := mock.NamespacePolicy(structs.DefaultNamespace, "", []string{acl.NamespaceCapabilityReadJob, acl.NamespaceCapabilitySubmitJob})
	token := mock.CreatePolicyAndToken(t, s1.State(), 1001, "mount-change",
		submit+mock.HostVolumePolicy("data-a", "", []string{acl.HostVolumeCapabilityMountReadWrite})).SecretID

	codec := rpcClient(t, s1)
	register := func(job *structs.Job) error {
		req := &structs.JobRegisterRequest{
			Job:    job,
			Region: "global", Namespace: job.Namespace, AuthToken: token,
		}
		var resp structs.JobRegisterResponse
		return msgpackrpc.CallWithCodec(codec, "Job.Register", req, &resp)
	}

	first := hostVolumeMountJob("data-a", false, false, structs.VolumeMountPropagationPrivate)
	must.NoError(t, register(first))

	changed := &structs.ACLPolicy{
		Name:  "mount-change",
		Rules: submit + mock.HostVolumePolicy("data-a", "", []string{acl.HostVolumeCapabilityMountReadOnly}),
	}
	changed.SetHash()
	must.NoError(t, s1.State().UpsertACLPolicies(structs.MsgTypeTestSetup, 2000, []*structs.ACLPolicy{changed}))

	second := hostVolumeMountJob("data-a", false, false, structs.VolumeMountPropagationPrivate)
	must.EqError(t, register(second), structs.ErrPermissionDenied.Error())
	must.EqError(t, register(first), structs.ErrPermissionDenied.Error())

	readOnly := hostVolumeMountJob("data-a", true, false, structs.VolumeMountPropagationPrivate)
	must.NoError(t, register(readOnly))

	stored, err := s1.State().JobByID(nil, first.Namespace, first.ID)
	must.NoError(t, err)
	must.NotNil(t, stored)
	must.Eq(t, uint64(0), stored.Version)
}
