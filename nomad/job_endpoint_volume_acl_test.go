// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package nomad

import (
	"strings"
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
				Job:          job,
				WriteRequest: structs.WriteRequest{Region: "global", Namespace: job.Namespace, AuthToken: tokens[tc.token]},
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

// Only Job.Register checks the mount capabilities. Job.Plan needs submit-job
// alone and Job.Validate needs read-job alone, so a token that cannot mount the
// volume can still plan and validate the job, and the same job is refused when
// it is registered.
func TestJobEndpoint_PlanAndValidate_HostVolumeMountNotChecked(t *testing.T) {
	ci.Parallel(t)

	s1, _, cleanupS1 := TestACLServer(t, func(c *Config) {
		c.NumSchedulers = 0 // Prevent automatic dequeue
	})
	defer cleanupS1()
	testutil.WaitForLeader(t, s1.RPC)

	submitPolicy := mock.NamespacePolicy(structs.DefaultNamespace, "", []string{acl.NamespaceCapabilityReadJob, acl.NamespaceCapabilitySubmitJob})
	submit := mock.CreatePolicyAndToken(t, s1.State(), 1001, "submit", submitPolicy).SecretID
	readOnly := mock.CreatePolicyAndToken(t, s1.State(), 1002, "read-job",
		mock.NamespacePolicy(structs.DefaultNamespace, "", []string{acl.NamespaceCapabilityReadJob})).SecretID
	listOnly := mock.CreatePolicyAndToken(t, s1.State(), 1003, "list-jobs",
		mock.NamespacePolicy(structs.DefaultNamespace, "", []string{acl.NamespaceCapabilityListJobs})).SecretID

	codec := rpcClient(t, s1)
	write := func(job *structs.Job, token string) structs.WriteRequest {
		return structs.WriteRequest{Region: "global", Namespace: job.Namespace, AuthToken: token}
	}

	t.Run("plan", func(t *testing.T) {
		job := hostVolumeMountJob("data-a", false, false, structs.VolumeMountPropagationBidirectional)
		var resp structs.JobPlanResponse
		must.NoError(t, msgpackrpc.CallWithCodec(codec, "Job.Plan",
			&structs.JobPlanRequest{Job: job, WriteRequest: write(job, submit)}, &resp))

		err := msgpackrpc.CallWithCodec(codec, "Job.Plan",
			&structs.JobPlanRequest{Job: job, WriteRequest: write(job, readOnly)}, &resp)
		must.EqError(t, err, structs.ErrPermissionDenied.Error())
	})

	t.Run("validate", func(t *testing.T) {
		job := hostVolumeMountJob("data-a", false, false, structs.VolumeMountPropagationBidirectional)
		var resp structs.JobValidateResponse
		must.NoError(t, msgpackrpc.CallWithCodec(codec, "Job.Validate",
			&structs.JobValidateRequest{Job: job, WriteRequest: write(job, readOnly)}, &resp))
		must.Eq(t, "", resp.Error)

		err := msgpackrpc.CallWithCodec(codec, "Job.Validate",
			&structs.JobValidateRequest{Job: job, WriteRequest: write(job, listOnly)}, &resp)
		must.EqError(t, err, structs.ErrPermissionDenied.Error())
	})

	t.Run("register is refused for the same token and job", func(t *testing.T) {
		job := hostVolumeMountJob("data-a", false, false, structs.VolumeMountPropagationBidirectional)
		var resp structs.JobRegisterResponse
		err := msgpackrpc.CallWithCodec(codec, "Job.Register",
			&structs.JobRegisterRequest{Job: job, WriteRequest: write(job, submit)}, &resp)
		must.EqError(t, err, structs.ErrPermissionDenied.Error())
		must.False(t, strings.Contains(err.Error(), "data-a"))
	})
}

// A request that job validation refuses is answered with the validation text,
// whatever the token may do: validation runs before the permission checks. The
// text names the request error and nothing the token could not already read in
// its own job.
func TestJobEndpoint_Register_HostVolumeValidationBeforeACL(t *testing.T) {
	ci.Parallel(t)

	s1, _, cleanupS1 := TestACLServer(t, func(c *Config) {
		c.NumSchedulers = 0 // Prevent automatic dequeue
	})
	defer cleanupS1()
	testutil.WaitForLeader(t, s1.RPC)

	noAccess := mock.CreatePolicyAndToken(t, s1.State(), 1001, "no-access",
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
				Job:          job,
				WriteRequest: structs.WriteRequest{Region: "global", Namespace: job.Namespace, AuthToken: noAccess},
			}
			var resp structs.JobRegisterResponse
			err := msgpackrpc.CallWithCodec(rpcClient(t, s1), "Job.Register", req, &resp)
			must.Error(t, err)
			must.StrContains(t, err.Error(), tc.want)
			must.StrNotContains(t, err.Error(), "Permission denied")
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
			Job:          job,
			WriteRequest: structs.WriteRequest{Region: "global", Namespace: job.Namespace, AuthToken: token},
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
