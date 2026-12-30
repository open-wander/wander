// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package jobspec

import (
	"path/filepath"
	"strings"
	"testing"
	"time"

	capi "github.com/hashicorp/consul/api"
	"github.com/open-wander/wander/api"
	"github.com/open-wander/wander/ci"
	"github.com/stretchr/testify/require"
)

// consts copied from nomad/structs package to keep jobspec isolated from rest of nomad
const (
	// vaultChangeModeRestart restarts the task when a new token is retrieved.
	vaultChangeModeRestart = "restart"

	// vaultChangeModeSignal signals the task when a new token is retrieved.
	vaultChangeModeSignal = "signal"

	// templateChangeModeRestart marks that the task should be restarted if the
	templateChangeModeRestart = "restart"

	// templateChangeModeScript marks that ac script should be executed on
	// template re-render
	templateChangeModeScript = "script"
)

// Helper functions below are only used by this test suite
//
//go:fix inline
func int8ToPtr(i int8) *int8 {
	return new(i)
}

//go:fix inline
func uint64ToPtr(u uint64) *uint64 {
	return new(u)
}

//go:fix inline
func int64ToPtr(i int64) *int64 {
	return new(i)
}

func TestParse(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		File   string
		Result *api.Job
		Err    bool
	}{
		{
			"basic.hcl",
			&api.Job{
				ID:          new("binstore-storagelocker"),
				Name:        new("binstore-storagelocker"),
				Type:        new("batch"),
				Priority:    new(52),
				AllAtOnce:   new(true),
				Datacenters: []string{"us2", "eu1"},
				Region:      new("fooregion"),
				Namespace:   new("foonamespace"),
				NodePool:    new("dev"),
				ConsulToken: new("abc"),
				VaultToken:  new("foo"),

				Meta: map[string]string{
					"foo": "bar",
				},

				Constraints: []*api.Constraint{
					{
						LTarget: "kernel.os",
						RTarget: "windows",
						Operand: "=",
					},
					{
						LTarget: "${attr.vault.version}",
						RTarget: ">= 0.6.1",
						Operand: "semver",
					},
				},

				Affinities: []*api.Affinity{
					{
						LTarget: "${meta.team}",
						RTarget: "mobile",
						Operand: "=",
						Weight:  new(int8(50)),
					},
				},

				Spreads: []*api.Spread{
					{
						Attribute: "${meta.rack}",
						Weight:    new(int8(100)),
						SpreadTarget: []*api.SpreadTarget{
							{
								Value:   "r1",
								Percent: 40,
							},
							{
								Value:   "r2",
								Percent: 60,
							},
						},
					},
				},

				Update: &api.UpdateStrategy{
					Stagger:          new(60 * time.Second),
					MaxParallel:      new(2),
					HealthCheck:      new("manual"),
					MinHealthyTime:   new(10 * time.Second),
					HealthyDeadline:  new(10 * time.Minute),
					ProgressDeadline: new(10 * time.Minute),
					AutoRevert:       new(true),
					AutoPromote:      new(true),
					Canary:           new(1),
				},

				TaskGroups: []*api.TaskGroup{
					{
						Name: new("outside"),

						Tasks: []*api.Task{
							{
								Name:   "outside",
								Driver: "java",
								Config: map[string]any{
									"jar_path": "s3://my-cool-store/foo.jar",
								},
								Meta: map[string]string{
									"my-cool-key": "foobar",
								},
							},
						},
					},

					{
						Name:  new("binsl"),
						Count: new(5),
						Constraints: []*api.Constraint{
							{
								LTarget: "kernel.os",
								RTarget: "linux",
								Operand: "=",
							},
						},
						Volumes: map[string]*api.VolumeRequest{
							"foo": {
								Name:         "foo",
								Type:         "host",
								Source:       "/path",
								ExtraKeysHCL: nil,
							},
							"bar": {
								Name:           "bar",
								Type:           "csi",
								Source:         "bar-vol",
								ReadOnly:       true,
								AccessMode:     "single-mode-writer",
								AttachmentMode: "file-system",
								MountOptions: &api.CSIMountOptions{
									FSType: "ext4",
								},
								ExtraKeysHCL: nil,
							},
							"baz": {
								Name:   "baz",
								Type:   "csi",
								Source: "bar-vol",
								MountOptions: &api.CSIMountOptions{
									MountFlags: []string{
										"ro",
									},
								},
								PerAlloc:     true,
								ExtraKeysHCL: nil,
							},
						},
						Affinities: []*api.Affinity{
							{
								LTarget: "${node.datacenter}",
								RTarget: "dc2",
								Operand: "=",
								Weight:  new(int8(100)),
							},
						},
						Meta: map[string]string{
							"elb_mode":     "tcp",
							"elb_interval": "10",
							"elb_checks":   "3",
						},
						RestartPolicy: &api.RestartPolicy{
							Interval:        new(10 * time.Minute),
							Attempts:        new(5),
							Delay:           new(15 * time.Second),
							Mode:            new("delay"),
							RenderTemplates: new(false),
						},
						Spreads: []*api.Spread{
							{
								Attribute: "${node.datacenter}",
								Weight:    new(int8(50)),
								SpreadTarget: []*api.SpreadTarget{
									{
										Value:   "dc1",
										Percent: 50,
									},
									{
										Value:   "dc2",
										Percent: 25,
									},
									{
										Value:   "dc3",
										Percent: 25,
									},
								},
							},
						},
						StopAfterClientDisconnect: new(120 * time.Second),
						MaxRunDuration:            new(6 * time.Hour),
						MaxClientDisconnect:       new(120 * time.Hour),
						ReschedulePolicy: &api.ReschedulePolicy{
							Interval: new(12 * time.Hour),
							Attempts: new(5),
						},
						EphemeralDisk: &api.EphemeralDisk{
							Sticky: new(true),
							SizeMB: new(150),
						},
						Update: &api.UpdateStrategy{
							MaxParallel:      new(3),
							HealthCheck:      new("checks"),
							MinHealthyTime:   new(1 * time.Second),
							HealthyDeadline:  new(1 * time.Minute),
							ProgressDeadline: new(1 * time.Minute),
							AutoRevert:       new(false),
							AutoPromote:      new(false),
							Canary:           new(2),
						},
						Migrate: &api.MigrateStrategy{
							MaxParallel:     new(2),
							HealthCheck:     new("task_states"),
							MinHealthyTime:  new(11 * time.Second),
							HealthyDeadline: new(11 * time.Minute),
						},
						Tasks: []*api.Task{
							{
								Name:   "binstore",
								Driver: "docker",
								User:   "bob",
								Kind:   "connect-proxy:test",
								Config: map[string]any{
									"image": "hashicorp/binstore",
									"labels": []map[string]any{
										{
											"FOO": "bar",
										},
									},
								},
								VolumeMounts: []*api.VolumeMount{
									{
										Volume:      new("foo"),
										Destination: new("/mnt/foo"),
									},
								},
								Affinities: []*api.Affinity{
									{
										LTarget: "${meta.foo}",
										RTarget: "a,b,c",
										Operand: "set_contains",
										Weight:  new(int8(25)),
									},
								},
								RestartPolicy: &api.RestartPolicy{
									Attempts: new(10),
								},
								Services: []*api.Service{
									{
										Tags:       []string{"foo", "bar"},
										CanaryTags: []string{"canary", "bam"},
										Meta: map[string]string{
											"abc": "123",
										},
										CanaryMeta: map[string]string{
											"canary": "boom",
										},
										PortLabel: "http",
										Kind:      "api-gateway",
										Checks: []api.ServiceCheck{
											{
												Name:        "check-name",
												Type:        "tcp",
												PortLabel:   "admin",
												Interval:    10 * time.Second,
												Timeout:     2 * time.Second,
												GRPCService: "foo.Bar",
												GRPCUseTLS:  true,
												CheckRestart: &api.CheckRestart{
													Limit:          3,
													Grace:          new(10 * time.Second),
													IgnoreWarnings: true,
												},
											},
										},
									},
								},
								Env: map[string]string{
									"HELLO": "world",
									"LOREM": "ipsum",
								},
								Resources: &api.Resources{
									CPU:         new(500),
									MemoryMB:    new(128),
									MemoryMaxMB: new(256),
									Networks: []*api.NetworkResource{
										{
											MBits:         new(100),
											ReservedPorts: []api.Port{{Label: "one", Value: 1}, {Label: "two", Value: 2}, {Label: "three", Value: 3}},
											DynamicPorts:  []api.Port{{Label: "http", Value: 0}, {Label: "https", Value: 0}, {Label: "admin", Value: 0}},
										},
									},
									Devices: []*api.RequestedDevice{
										{
											Name:  "nvidia/gpu",
											Count: new(uint64(10)),
											Constraints: []*api.Constraint{
												{
													LTarget: "${device.attr.memory}",
													RTarget: "2GB",
													Operand: ">",
												},
											},
											Affinities: []*api.Affinity{
												{
													LTarget: "${device.model}",
													RTarget: "1080ti",
													Operand: "=",
													Weight:  new(int8(50)),
												},
											},
										},
										{
											Name:  "intel/gpu",
											Count: nil,
										},
									},
								},
								KillTimeout:   new(22 * time.Second),
								ShutdownDelay: 11 * time.Second,
								LogConfig: &api.LogConfig{
									MaxFiles:      new(14),
									MaxFileSizeMB: new(101),
									Disabled:      new(false),
								},
								Artifacts: []*api.TaskArtifact{
									{
										GetterSource: new("http://foo.com/artifact"),
										GetterOptions: map[string]string{
											"checksum": "md5:b8a4f3f72ecab0510a6a31e997461c5f",
										},
									},
									{
										GetterSource: new("http://bar.com/artifact"),
										RelativeDest: new("test/foo/"),
										GetterOptions: map[string]string{
											"checksum": "md5:ff1cc0d3432dad54d607c1505fb7245c",
										},
										GetterMode: new("file"),
									},
								},
								Vault: &api.Vault{
									Namespace:   new("ns1"),
									Policies:    []string{"foo", "bar"},
									Env:         new(true),
									DisableFile: new(false),
									ChangeMode:  new(vaultChangeModeRestart),
								},
								Templates: []*api.Template{
									{
										SourcePath:    new("foo"),
										DestPath:      new("foo"),
										ChangeMode:    new("foo"),
										ChangeSignal:  new("foo"),
										Splay:         new(10 * time.Second),
										Perms:         new("0644"),
										Envvars:       new(true),
										Uid:           new(-1),
										Gid:           new(-1),
										VaultGrace:    new(33 * time.Second),
										ErrMissingKey: new(true),
										Once:          new(true),
									},
									{
										SourcePath: new("bar"),
										DestPath:   new("bar"),
										ChangeMode: new(templateChangeModeScript),
										ChangeScript: &api.ChangeScript{
											Args:             []string{"-debug", "-verbose"},
											Command:          new("/bin/foo"),
											Timeout:          new(5 * time.Second),
											FailOnError:      new(false),
											RunOnFirstRender: new(true),
										},
										Splay:         new(5 * time.Second),
										Perms:         new("777"),
										Uid:           new(1001),
										Gid:           new(20),
										LeftDelim:     new("--"),
										RightDelim:    new("__"),
										ErrMissingKey: new(false),
									},
								},
								Leader:     true,
								KillSignal: "",
							},
							{
								Name:   "storagelocker",
								Driver: "docker",
								User:   "",
								Lifecycle: &api.TaskLifecycle{
									Hook:    "prestart",
									Sidecar: true,
								},
								Config: map[string]any{
									"image": "hashicorp/storagelocker",
								},
								Resources: &api.Resources{
									CPU:      new(500),
									MemoryMB: new(128),
								},
								Constraints: []*api.Constraint{
									{
										LTarget: "kernel.arch",
										RTarget: "amd64",
										Operand: "=",
									},
								},
								Vault: &api.Vault{
									Policies:             []string{"foo", "bar"},
									Env:                  new(false),
									DisableFile:          new(false),
									ChangeMode:           new(vaultChangeModeSignal),
									ChangeSignal:         new("SIGUSR1"),
									Role:                 new("workloads"),
									Cluster:              new("default"),
									AllowTokenExpiration: new(true),
								},
							},
						},
					},
				},
			},
			false,
		},

		{
			"multi-network.hcl",
			nil,
			true,
		},

		{
			"multi-resource.hcl",
			nil,
			true,
		},

		{
			"multi-vault.hcl",
			nil,
			true,
		},

		{
			"default-job.hcl",
			&api.Job{
				ID:   new("foo"),
				Name: new("foo"),
			},
			false,
		},

		{
			// The unnamed identity is the default and the named ones are listed in order.
			"identities.hcl",
			&api.Job{
				ID:   new("identities"),
				Name: new("identities"),
				TaskGroups: []*api.TaskGroup{{
					Name: new("g"),
					Tasks: []*api.Task{{
						Name:     "t",
						Identity: &api.WorkloadIdentity{Env: true, File: true},
						Identities: []*api.WorkloadIdentity{
							{
								Name:       "vault_default",
								Audience:   []string{"vault.io"},
								TTL:        time.Hour,
								Env:        true,
								ChangeMode: "restart",
							},
							{
								Name:         "reporter",
								Audience:     []string{"reporter.example", "audit.example"},
								TTL:          10 * time.Minute,
								File:         true,
								Filepath:     "local/reporter.jwt",
								ChangeMode:   "signal",
								ChangeSignal: "SIGHUP",
							},
						},
					}},
				}},
			},
			false,
		},

		{
			// A task's consul block, and identity blocks on a group and a task service.
			"consul-identities.hcl",
			&api.Job{
				ID:   new("consul-identities"),
				Name: new("consul-identities"),
				TaskGroups: []*api.TaskGroup{{
					Name: new("g"),
					Services: []*api.Service{{
						Name:      "group-svc",
						PortLabel: "http",
						Identity:  &api.WorkloadIdentity{Audience: []string{"consul.io"}, TTL: time.Hour},
					}},
					Tasks: []*api.Task{{
						Name:   "t",
						Consul: &api.Consul{Namespace: "team"},
						Services: []*api.Service{{
							Name:     "task-svc",
							Identity: &api.WorkloadIdentity{Name: "custom", Audience: []string{"consul.io"}, TTL: 30 * time.Minute},
						}},
					}},
				}},
			},
			false,
		},

		{
			"version-constraint.hcl",
			&api.Job{
				ID:   new("foo"),
				Name: new("foo"),
				Constraints: []*api.Constraint{
					{
						LTarget: "$attr.kernel.version",
						RTarget: "~> 3.2",
						Operand: api.ConstraintVersion,
					},
				},
			},
			false,
		},

		{
			"regexp-constraint.hcl",
			&api.Job{
				ID:   new("foo"),
				Name: new("foo"),
				Constraints: []*api.Constraint{
					{
						LTarget: "$attr.kernel.version",
						RTarget: "[0-9.]+",
						Operand: api.ConstraintRegex,
					},
				},
			},
			false,
		},

		{
			"set-contains-constraint.hcl",
			&api.Job{
				ID:   new("foo"),
				Name: new("foo"),
				Constraints: []*api.Constraint{
					{
						LTarget: "$meta.data",
						RTarget: "foo,bar,baz",
						Operand: api.ConstraintSetContains,
					},
				},
			},
			false,
		},

		{
			"distinctHosts-constraint.hcl",
			&api.Job{
				ID:   new("foo"),
				Name: new("foo"),
				Constraints: []*api.Constraint{
					{
						Operand: api.ConstraintDistinctHosts,
					},
				},
			},
			false,
		},

		{
			"distinctProperty-constraint.hcl",
			&api.Job{
				ID:   new("foo"),
				Name: new("foo"),
				Constraints: []*api.Constraint{
					{
						Operand: api.ConstraintDistinctProperty,
						LTarget: "${meta.rack}",
					},
				},
			},
			false,
		},

		{
			"periodic-cron.hcl",
			&api.Job{
				ID:   new("foo"),
				Name: new("foo"),
				Periodic: &api.PeriodicConfig{
					SpecType:        new(api.PeriodicSpecCron),
					Spec:            new("*/5 * * *"),
					ProhibitOverlap: new(true),
					TimeZone:        new("Europe/Minsk"),
				},
			},
			false,
		},

		{
			"periodic-crons.hcl",
			&api.Job{
				ID:   new("foo"),
				Name: new("foo"),
				Periodic: &api.PeriodicConfig{
					SpecType:        new(api.PeriodicSpecCron),
					Specs:           []string{"*/5 * * *", "*/7 * * *"},
					ProhibitOverlap: new(true),
					TimeZone:        new("Europe/Minsk"),
				},
			},
			false,
		},

		{
			"specify-job.hcl",
			&api.Job{
				ID:   new("job1"),
				Name: new("My Job"),
			},
			false,
		},

		{
			"task-nested-config.hcl",
			&api.Job{
				ID:   new("foo"),
				Name: new("foo"),
				TaskGroups: []*api.TaskGroup{
					{
						Name: new("bar"),
						Tasks: []*api.Task{
							{
								Name:   "bar",
								Driver: "docker",
								Config: map[string]any{
									"image": "hashicorp/image",
									"port_map": []map[string]any{
										{
											"db": 1234,
										},
									},
								},
							},
						},
					},
				},
			},
			false,
		},

		{
			"bad-artifact.hcl",
			nil,
			true,
		},

		{
			"artifacts.hcl",
			&api.Job{
				ID:   new("binstore-storagelocker"),
				Name: new("binstore-storagelocker"),
				TaskGroups: []*api.TaskGroup{
					{
						Name: new("binsl"),
						Tasks: []*api.Task{
							{
								Name:   "binstore",
								Driver: "docker",
								Artifacts: []*api.TaskArtifact{
									{
										GetterSource:  new("http://foo.com/bar"),
										GetterOptions: map[string]string{"foo": "bar"},
										RelativeDest:  new(""),
									},
									{
										GetterSource:  new("http://foo.com/baz"),
										GetterOptions: nil,
										RelativeDest:  nil,
									},
									{
										GetterSource:  new("http://foo.com/bam"),
										GetterOptions: nil,
										RelativeDest:  new("var/foo"),
									},
									{
										GetterSource: new("https://example.com/file.txt"),
										GetterHeaders: map[string]string{
											"User-Agent":    "nomad",
											"X-Nomad-Alloc": "alloc",
										},
									},
								},
							},
						},
					},
				},
			},
			false,
		},
		{
			"csi-plugin.hcl",
			&api.Job{
				ID:   new("binstore-storagelocker"),
				Name: new("binstore-storagelocker"),
				TaskGroups: []*api.TaskGroup{
					{
						Name: new("binsl"),
						Tasks: []*api.Task{
							{
								Name:   "binstore",
								Driver: "docker",
								CSIPluginConfig: &api.TaskCSIPluginConfig{
									ID:            "org.hashicorp.csi",
									Type:          api.CSIPluginTypeMonolith,
									MountDir:      "/csi/test",
									HealthTimeout: 1 * time.Minute,
								},
							},
						},
					},
				},
			},
			false,
		},
		{
			"service-check-initial-status.hcl",
			&api.Job{
				ID:   new("check_initial_status"),
				Name: new("check_initial_status"),
				Type: new("service"),
				TaskGroups: []*api.TaskGroup{
					{
						Name:  new("group"),
						Count: new(1),
						Tasks: []*api.Task{
							{
								Name: "task",
								Services: []*api.Service{
									{
										Tags:      []string{"foo", "bar"},
										PortLabel: "http",
										Checks: []api.ServiceCheck{
											{
												Name:          "check-name",
												Type:          "http",
												Path:          "/",
												Interval:      10 * time.Second,
												Timeout:       2 * time.Second,
												InitialStatus: capi.HealthPassing,
												Method:        "POST",
												Header: map[string][]string{
													"Authorization": {"Basic ZWxhc3RpYzpjaGFuZ2VtZQ=="},
												},
											},
										},
									},
								},
							},
						},
					},
				},
			},
			false,
		},
		{
			"service-check-pass-fail.hcl",
			&api.Job{
				ID:   new("check_pass_fail"),
				Name: new("check_pass_fail"),
				Type: new("service"),
				TaskGroups: []*api.TaskGroup{{
					Name:  new("group"),
					Count: new(1),
					Tasks: []*api.Task{{
						Name: "task",
						Services: []*api.Service{{
							Name:      "service",
							PortLabel: "http",
							Checks: []api.ServiceCheck{{
								Name:                   "check-name",
								Type:                   "http",
								Path:                   "/",
								Interval:               10 * time.Second,
								Timeout:                2 * time.Second,
								InitialStatus:          capi.HealthPassing,
								Method:                 "POST",
								SuccessBeforePassing:   3,
								FailuresBeforeCritical: 4,
							}},
						}},
					}},
				}},
			},
			false,
		},
		{
			"service-check-pass-fail.hcl",
			&api.Job{
				ID:   new("check_pass_fail"),
				Name: new("check_pass_fail"),
				Type: new("service"),
				TaskGroups: []*api.TaskGroup{{
					Name:  new("group"),
					Count: new(1),
					Tasks: []*api.Task{{
						Name: "task",
						Services: []*api.Service{{
							Name:      "service",
							PortLabel: "http",
							Checks: []api.ServiceCheck{{
								Name:                   "check-name",
								Type:                   "http",
								Path:                   "/",
								Interval:               10 * time.Second,
								Timeout:                2 * time.Second,
								InitialStatus:          capi.HealthPassing,
								Method:                 "POST",
								SuccessBeforePassing:   3,
								FailuresBeforeCritical: 4,
							}},
						}},
					}},
				}},
			},
			false,
		},
		{
			"service-check-bad-header.hcl",
			nil,
			true,
		},
		{
			"service-check-bad-header-2.hcl",
			nil,
			true,
		},
		{
			// TODO This should be pushed into the API
			"vault_inheritance.hcl",
			&api.Job{
				ID:   new("example"),
				Name: new("example"),
				TaskGroups: []*api.TaskGroup{
					{
						Name: new("cache"),
						Tasks: []*api.Task{
							{
								Name: "redis",
								Vault: &api.Vault{
									Policies:    []string{"group"},
									Env:         new(true),
									DisableFile: new(false),
									ChangeMode:  new(vaultChangeModeRestart),
								},
							},
							{
								Name: "redis2",
								Vault: &api.Vault{
									Policies:    []string{"task"},
									Env:         new(false),
									DisableFile: new(true),
									ChangeMode:  new(vaultChangeModeRestart),
								},
							},
						},
					},
					{
						Name: new("cache2"),
						Tasks: []*api.Task{
							{
								Name: "redis",
								Vault: &api.Vault{
									Policies:    []string{"job"},
									Env:         new(true),
									DisableFile: new(false),
									ChangeMode:  new(vaultChangeModeRestart),
								},
							},
						},
					},
				},
			},
			false,
		},
		{
			"parameterized_job.hcl",
			&api.Job{
				ID:   new("parameterized_job"),
				Name: new("parameterized_job"),

				ParameterizedJob: &api.ParameterizedJobConfig{
					Payload:      "required",
					MetaRequired: []string{"foo", "bar"},
					MetaOptional: []string{"baz", "bam"},
				},

				TaskGroups: []*api.TaskGroup{
					{
						Name: new("foo"),
						Tasks: []*api.Task{
							{
								Name:   "bar",
								Driver: "docker",
								DispatchPayload: &api.DispatchPayloadConfig{
									File: "foo/bar",
								},
							},
						},
					},
				},
			},
			false,
		},
		{
			"job-with-kill-signal.hcl",
			&api.Job{
				ID:   new("foo"),
				Name: new("foo"),
				TaskGroups: []*api.TaskGroup{
					{
						Name: new("bar"),
						Tasks: []*api.Task{
							{
								Name:       "bar",
								Driver:     "docker",
								KillSignal: "SIGQUIT",
								Config: map[string]any{
									"image": "hashicorp/image",
								},
							},
						},
					},
				},
			},
			false,
		},
		{
			"service-tagged-address.hcl",
			&api.Job{
				ID:   new("service_tagged_address"),
				Name: new("service_tagged_address"),
				Type: new("service"),
				TaskGroups: []*api.TaskGroup{
					{
						Name: new("group"),
						Services: []*api.Service{
							{
								Name: "service1",
								TaggedAddresses: map[string]string{
									"public_wan": "1.2.3.4",
								},
							},
						},
					},
				},
			},
			false,
		},
		{
			"service-check-driver-address.hcl",
			&api.Job{
				ID:   new("address_mode_driver"),
				Name: new("address_mode_driver"),
				Type: new("service"),
				TaskGroups: []*api.TaskGroup{
					{
						Name: new("group"),
						Tasks: []*api.Task{
							{
								Name: "task",
								Services: []*api.Service{
									{
										Name:        "http-service",
										PortLabel:   "http",
										AddressMode: "auto",
										Checks: []api.ServiceCheck{
											{
												Name:        "http-check",
												Type:        "http",
												Path:        "/",
												PortLabel:   "http",
												AddressMode: "driver",
											},
										},
									},
									{
										Name:        "random-service",
										PortLabel:   "9000",
										AddressMode: "driver",
										Checks: []api.ServiceCheck{
											{
												Name:        "random-check",
												Type:        "tcp",
												PortLabel:   "9001",
												AddressMode: "driver",
											},
										},
									},
								},
							},
						},
					},
				},
			},
			false,
		},
		{
			"service-check-restart.hcl",
			&api.Job{
				ID:   new("service_check_restart"),
				Name: new("service_check_restart"),
				Type: new("service"),
				TaskGroups: []*api.TaskGroup{
					{
						Name: new("group"),
						Tasks: []*api.Task{
							{
								Name: "task",
								Services: []*api.Service{
									{
										Name: "http-service",
										CheckRestart: &api.CheckRestart{
											Limit:          3,
											Grace:          new(10 * time.Second),
											IgnoreWarnings: true,
										},
										Checks: []api.ServiceCheck{
											{
												Name:      "random-check",
												Type:      "tcp",
												PortLabel: "9001",
											},
										},
									},
								},
							},
						},
					},
				},
			},
			false,
		},
		{
			"service-meta.hcl",
			&api.Job{
				ID:   new("service_meta"),
				Name: new("service_meta"),
				Type: new("service"),
				TaskGroups: []*api.TaskGroup{
					{
						Name: new("group"),
						Tasks: []*api.Task{
							{
								Name: "task",
								Services: []*api.Service{
									{
										Name: "http-service",
										Meta: map[string]string{
											"foo": "bar",
										},
									},
								},
							},
						},
					},
				},
			},
			false,
		},
		{
			"service-enable-tag-override.hcl",
			&api.Job{
				ID:   new("service_eto"),
				Name: new("service_eto"),
				Type: new("service"),
				TaskGroups: []*api.TaskGroup{{
					Name: new("group"),
					Tasks: []*api.Task{{
						Name: "task",
						Services: []*api.Service{{
							Name:              "example",
							EnableTagOverride: true,
						}},
					}},
				}},
			},
			false,
		},
		{
			"reschedule-job.hcl",
			&api.Job{
				ID:          new("foo"),
				Name:        new("foo"),
				Type:        new("batch"),
				Datacenters: []string{"dc1"},
				Reschedule: &api.ReschedulePolicy{
					Attempts:      new(15),
					Interval:      new(30 * time.Minute),
					DelayFunction: new("constant"),
					Delay:         new(10 * time.Second),
				},
				TaskGroups: []*api.TaskGroup{
					{
						Name:  new("bar"),
						Count: new(3),
						Tasks: []*api.Task{
							{
								Name:   "bar",
								Driver: "raw_exec",
								Config: map[string]any{
									"command": "bash",
									"args":    []any{"-c", "echo hi"},
								},
							},
						},
					},
				},
			},
			false,
		},
		{
			"reschedule-job-unlimited.hcl",
			&api.Job{
				ID:          new("foo"),
				Name:        new("foo"),
				Type:        new("batch"),
				Datacenters: []string{"dc1"},
				Reschedule: &api.ReschedulePolicy{
					DelayFunction: new("exponential"),
					Delay:         new(10 * time.Second),
					MaxDelay:      new(120 * time.Second),
					Unlimited:     new(true),
				},
				TaskGroups: []*api.TaskGroup{
					{
						Name:  new("bar"),
						Count: new(3),
						Tasks: []*api.Task{
							{
								Name:   "bar",
								Driver: "raw_exec",
								Config: map[string]any{
									"command": "bash",
									"args":    []any{"-c", "echo hi"},
								},
							},
						},
					},
				},
			},
			false,
		},
		{
			"migrate-job.hcl",
			&api.Job{
				ID:          new("foo"),
				Name:        new("foo"),
				Type:        new("batch"),
				Datacenters: []string{"dc1"},
				Migrate: &api.MigrateStrategy{
					MaxParallel:     new(2),
					HealthCheck:     new("task_states"),
					MinHealthyTime:  new(11 * time.Second),
					HealthyDeadline: new(11 * time.Minute),
				},
				TaskGroups: []*api.TaskGroup{
					{
						Name:  new("bar"),
						Count: new(3),
						Migrate: &api.MigrateStrategy{
							MaxParallel:     new(3),
							HealthCheck:     new("checks"),
							MinHealthyTime:  new(1 * time.Second),
							HealthyDeadline: new(1 * time.Minute),
						},
						Tasks: []*api.Task{
							{
								Name:   "bar",
								Driver: "raw_exec",
								Config: map[string]any{
									"command": "bash",
									"args":    []any{"-c", "echo hi"},
								},
							},
						},
					},
				},
			},
			false,
		},
		{
			"tg-network.hcl",
			&api.Job{
				ID:          new("foo"),
				Name:        new("foo"),
				Datacenters: []string{"dc1"},
				TaskGroups: []*api.TaskGroup{
					{
						Name:          new("bar"),
						ShutdownDelay: new(14 * time.Second),
						Count:         new(3),
						Networks: []*api.NetworkResource{
							{
								Mode: "bridge",
								ReservedPorts: []api.Port{
									{
										Label:       "http",
										Value:       80,
										To:          8080,
										HostNetwork: "public",
									},
								},
								DNS: &api.DNSConfig{
									Servers: []string{"8.8.8.8"},
									Options: []string{"ndots:2", "edns0"},
								},
							},
						},
						Services: []*api.Service{
							{
								Name:       "connect-service",
								Tags:       []string{"foo", "bar"},
								CanaryTags: []string{"canary", "bam"},
								PortLabel:  "1234",
								Connect: &api.ConsulConnect{
									SidecarService: &api.ConsulSidecarService{
										Tags: []string{"side1", "side2"},
										Proxy: &api.ConsulProxy{
											LocalServicePort: 8080,
											Upstreams: []*api.ConsulUpstream{
												{
													DestinationName:     "other-service",
													DestinationPeer:     "10.0.0.1:6379",
													DestinationType:     "tcp",
													LocalBindPort:       4567,
													LocalBindAddress:    "0.0.0.0",
													LocalBindSocketPath: "/var/run/testsocket.sock",
													LocalBindSocketMode: "0666",
													Datacenter:          "dc1",

													MeshGateway: &api.ConsulMeshGateway{
														Mode: "local",
													},
												},
											},
										},
									},
									SidecarTask: &api.SidecarTask{
										Resources: &api.Resources{
											CPU:      new(500),
											MemoryMB: new(1024),
										},
										Env: map[string]string{
											"FOO": "abc",
										},
										ShutdownDelay: new(5 * time.Second),
									},
								},
							},
						},
						Tasks: []*api.Task{
							{
								Name:   "bar",
								Driver: "raw_exec",
								Config: map[string]any{
									"command": "bash",
									"args":    []any{"-c", "echo hi"},
								},
								Resources: &api.Resources{
									Networks: []*api.NetworkResource{
										{
											MBits: new(10),
										},
									},
								},
							},
						},
					},
				},
			},
			false,
		},
		{
			"tg-service-check.hcl",
			&api.Job{
				ID:   new("group_service_check_script"),
				Name: new("group_service_check_script"),
				TaskGroups: []*api.TaskGroup{
					{
						Name:  new("group"),
						Count: new(1),
						Networks: []*api.NetworkResource{
							{
								Mode: "bridge",
								ReservedPorts: []api.Port{
									{
										Label: "http",
										Value: 80,
										To:    8080,
									},
								},
							},
						},
						Services: []*api.Service{
							{
								Name:      "foo-service",
								PortLabel: "http",
								OnUpdate:  "ignore",
								Checks: []api.ServiceCheck{
									{
										Name:          "check-name",
										Type:          "script",
										Command:       "/bin/true",
										Interval:      time.Duration(10 * time.Second),
										Timeout:       time.Duration(2 * time.Second),
										InitialStatus: "passing",
										TaskName:      "foo",
										OnUpdate:      "ignore",
										Body:          "post body",
									},
								},
							},
						},
						Tasks: []*api.Task{{Name: "foo"}},
					},
				},
			},
			false,
		},
		{
			"tg-service-proxy-expose.hcl",
			&api.Job{
				ID:   new("group_service_proxy_expose"),
				Name: new("group_service_proxy_expose"),
				TaskGroups: []*api.TaskGroup{{
					Name: new("group"),
					Services: []*api.Service{{
						Name: "example",
						Connect: &api.ConsulConnect{
							SidecarService: &api.ConsulSidecarService{
								Proxy: &api.ConsulProxy{
									Expose: &api.ConsulExposeConfig{
										Paths: []*api.ConsulExposePath{{
											Path:          "/health",
											Protocol:      "http",
											LocalPathPort: 2222,
											ListenerPort:  "healthcheck",
										}, {
											Path:          "/metrics",
											Protocol:      "grpc",
											LocalPathPort: 3000,
											ListenerPort:  "metrics",
										}},
									},
								},
							},
						},
					}},
				}},
			},
			false,
		},
		{
			"tg-service-connect-sidecar_task-name.hcl",
			&api.Job{
				ID:   new("sidecar_task_name"),
				Name: new("sidecar_task_name"),
				Type: new("service"),
				TaskGroups: []*api.TaskGroup{{
					Name: new("group"),
					Services: []*api.Service{{
						Name: "example",
						Connect: &api.ConsulConnect{
							Native:         false,
							SidecarService: &api.ConsulSidecarService{},
							SidecarTask: &api.SidecarTask{
								Name: "my-sidecar",
							},
						},
					}},
				}},
			},
			false,
		},
		{
			"tg-service-connect-sidecar_disablecheck.hcl",
			&api.Job{
				ID:   new("sidecar_disablecheck"),
				Name: new("sidecar_disablecheck"),
				Type: new("service"),
				TaskGroups: []*api.TaskGroup{{
					Name: new("group"),
					Services: []*api.Service{{
						Name: "example",
						Connect: &api.ConsulConnect{
							Native: false,
							SidecarService: &api.ConsulSidecarService{
								DisableDefaultTCPCheck: true,
							},
						},
					}},
				}},
			},
			false,
		},
		{
			"tg-service-connect-sidecar_meta.hcl",
			&api.Job{
				ID:   new("sidecar_meta"),
				Name: new("sidecar_meta"),
				Type: new("service"),
				TaskGroups: []*api.TaskGroup{{
					Name: new("group"),
					Services: []*api.Service{{
						Name: "example",
						Connect: &api.ConsulConnect{
							Native: false,
							SidecarService: &api.ConsulSidecarService{
								Meta: map[string]string{
									"test-key":  "test-value",
									"test-key1": "test-value1",
									"test-key2": "test-value2",
								},
							},
						},
					}},
				}},
			},
			false,
		},
		{
			"tg-service-connect-resources.hcl",
			&api.Job{
				ID:   new("sidecar_task_resources"),
				Name: new("sidecar_task_resources"),
				Type: new("service"),
				TaskGroups: []*api.TaskGroup{{
					Name: new("group"),
					Services: []*api.Service{{
						Name: "example",
						Connect: &api.ConsulConnect{
							SidecarTask: &api.SidecarTask{
								Resources: &api.Resources{
									CPU:         new(111),
									MemoryMB:    new(222),
									MemoryMaxMB: new(333),
								},
							},
						},
					}},
				}},
			},
			false,
		},
		{
			"tg-service-connect-proxy.hcl",
			&api.Job{
				ID:   new("service-connect-proxy"),
				Name: new("service-connect-proxy"),
				Type: new("service"),
				TaskGroups: []*api.TaskGroup{{
					Name: new("group"),
					Services: []*api.Service{{
						Name: "example",
						Connect: &api.ConsulConnect{
							Native: false,
							SidecarService: &api.ConsulSidecarService{
								Proxy: &api.ConsulProxy{
									LocalServiceAddress: "10.0.1.2",
									LocalServicePort:    8080,
									Expose: &api.ConsulExposeConfig{
										Paths: []*api.ConsulExposePath{{
											Path:          "/metrics",
											Protocol:      "http",
											LocalPathPort: 9001,
											ListenerPort:  "metrics",
										}, {
											Path:          "/health",
											Protocol:      "http",
											LocalPathPort: 9002,
											ListenerPort:  "health",
										}},
									},
									Upstreams: []*api.ConsulUpstream{{
										DestinationName: "upstream1",
										LocalBindPort:   2001,
									}, {
										DestinationName: "upstream2",
										LocalBindPort:   2002,
									}},
									Config: map[string]any{
										"foo": "bar",
									},
								},
							},
						},
					}},
				}},
			},
			false,
		},
		{
			"tg-service-connect-local-service.hcl",
			&api.Job{
				ID:   new("connect-proxy-local-service"),
				Name: new("connect-proxy-local-service"),
				Type: new("service"),
				TaskGroups: []*api.TaskGroup{{
					Name: new("group"),
					Services: []*api.Service{{
						Name: "example",
						Connect: &api.ConsulConnect{
							Native: false,
							SidecarService: &api.ConsulSidecarService{
								Proxy: &api.ConsulProxy{
									LocalServiceAddress: "10.0.1.2",
									LocalServicePort:    9876,
								},
							},
						},
					}},
				}},
			},
			false,
		},
		{
			"tg-service-check-expose.hcl",
			&api.Job{
				ID:   new("group_service_proxy_expose"),
				Name: new("group_service_proxy_expose"),
				TaskGroups: []*api.TaskGroup{{
					Name: new("group"),
					Services: []*api.Service{{
						Name: "example",
						Connect: &api.ConsulConnect{
							SidecarService: &api.ConsulSidecarService{
								Proxy: &api.ConsulProxy{},
							},
						},
						Checks: []api.ServiceCheck{{
							Name:   "example-check1",
							Expose: true,
						}, {
							Name:   "example-check2",
							Expose: false,
						}},
					}},
				}},
			},
			false,
		},
		{
			"tg-service-connect-native.hcl",
			&api.Job{
				ID:   new("connect_native_service"),
				Name: new("connect_native_service"),
				TaskGroups: []*api.TaskGroup{{
					Name: new("group"),
					Services: []*api.Service{{
						Name:     "example",
						TaskName: "task1",
						Connect: &api.ConsulConnect{
							Native: true,
						},
					}},
				}},
			},
			false,
		},
		{
			"tg-service-enable-tag-override.hcl",
			&api.Job{
				ID:   new("group_service_eto"),
				Name: new("group_service_eto"),
				TaskGroups: []*api.TaskGroup{{
					Name: new("group"),
					Services: []*api.Service{{
						Name:              "example",
						EnableTagOverride: true,
					}},
				}},
			},
			false,
		},
		{
			"tg-scaling-policy.hcl",
			&api.Job{
				ID:   new("elastic"),
				Name: new("elastic"),
				TaskGroups: []*api.TaskGroup{
					{
						Name: new("group"),
						Scaling: &api.ScalingPolicy{
							Type: "horizontal",
							Min:  new(int64(5)),
							Max:  new(int64(100)),
							Policy: map[string]any{
								"foo": "bar",
								"b":   true,
								"val": 5,
								"f":   .1,

								"check": []map[string]any{
									{"foo": []map[string]any{
										{"query": "some_query"},
									}},
								},
							},
							Enabled: new(false),
						},
					},
				},
			},
			false,
		},
		{
			"task-scaling-policy.hcl",
			&api.Job{
				ID:   new("foo"),
				Name: new("foo"),
				TaskGroups: []*api.TaskGroup{
					{
						Name: new("bar"),
						Tasks: []*api.Task{
							{
								Name:   "bar",
								Driver: "docker",
								ScalingPolicies: []*api.ScalingPolicy{
									{
										Type:   "vertical_cpu",
										Target: nil,
										Min:    new(int64(50)),
										Max:    new(int64(1000)),
										Policy: map[string]any{
											"test": "cpu",
										},
										Enabled: new(true),
									},
									{
										Type:   "vertical_mem",
										Target: nil,
										Min:    new(int64(128)),
										Max:    new(int64(1024)),
										Policy: map[string]any{
											"test": "mem",
										},
										Enabled: new(false),
									},
								},
							},
						},
					},
				},
			},
			false,
		},
		{
			"tg-service-connect-gateway-ingress.hcl",
			&api.Job{
				ID:   new("connect_gateway_ingress"),
				Name: new("connect_gateway_ingress"),
				TaskGroups: []*api.TaskGroup{{
					Name: new("group"),
					Services: []*api.Service{{
						Name: "ingress-gateway-service",
						Connect: &api.ConsulConnect{
							Gateway: &api.ConsulGateway{
								Proxy: &api.ConsulGatewayProxy{
									ConnectTimeout:                  new(3 * time.Second),
									EnvoyGatewayBindTaggedAddresses: true,
									EnvoyGatewayBindAddresses: map[string]*api.ConsulGatewayBindAddress{
										"listener1": {Name: "listener1", Address: "10.0.0.1", Port: 8888},
										"listener2": {Name: "listener2", Address: "10.0.0.2", Port: 8889},
									},
									EnvoyGatewayNoDefaultBind: true,
									Config:                    map[string]any{"foo": "bar"},
								},
								Ingress: &api.ConsulIngressConfigEntry{
									TLS: &api.ConsulGatewayTLSConfig{
										Enabled:       true,
										TLSMinVersion: "TLSv1_2",
										CipherSuites:  []string{"TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256"},
									},
									Listeners: []*api.ConsulIngressListener{{
										Port:     8001,
										Protocol: "tcp",
										Services: []*api.ConsulIngressService{{
											Name: "service1",
											Hosts: []string{
												"127.0.0.1:8001",
												"[::1]:8001",
											}}, {
											Name: "service2",
											Hosts: []string{
												"10.0.0.1:8001",
											}},
										}}, {
										Port:     8080,
										Protocol: "http",
										Services: []*api.ConsulIngressService{{
											Name: "nginx",
											Hosts: []string{
												"2.2.2.2:8080",
											},
										}},
									},
									},
								},
							},
						},
					}},
				}},
			},
			false,
		},
		{
			"tg-service-connect-gateway-terminating.hcl",
			&api.Job{
				ID:   new("connect_gateway_terminating"),
				Name: new("connect_gateway_terminating"),
				TaskGroups: []*api.TaskGroup{{
					Name: new("group"),
					Services: []*api.Service{{
						Name: "terminating-gateway-service",
						Connect: &api.ConsulConnect{
							Gateway: &api.ConsulGateway{
								Proxy: &api.ConsulGatewayProxy{
									ConnectTimeout:                  new(3 * time.Second),
									EnvoyGatewayBindTaggedAddresses: true,
									EnvoyGatewayBindAddresses: map[string]*api.ConsulGatewayBindAddress{
										"listener1": {Name: "listener1", Address: "10.0.0.1", Port: 8888},
										"listener2": {Name: "listener2", Address: "10.0.0.2", Port: 8889},
									},
									EnvoyGatewayNoDefaultBind: true,
									EnvoyDNSDiscoveryType:     "LOGICAL_DNS",
									Config:                    map[string]any{"foo": "bar"},
								},
								Terminating: &api.ConsulTerminatingConfigEntry{
									Services: []*api.ConsulLinkedService{{
										Name:     "service1",
										CAFile:   "ca.pem",
										CertFile: "cert.pem",
										KeyFile:  "key.pem",
									}, {
										Name: "service2",
										SNI:  "myhost",
									}},
								},
							},
						},
					}},
				}},
			},
			false,
		},
		{
			"tg-service-connect-gateway-mesh.hcl",
			&api.Job{
				ID:   new("connect_gateway_mesh"),
				Name: new("connect_gateway_mesh"),
				TaskGroups: []*api.TaskGroup{{
					Name: new("group"),
					Services: []*api.Service{{
						Name: "mesh-gateway-service",
						Connect: &api.ConsulConnect{
							Gateway: &api.ConsulGateway{
								Proxy: &api.ConsulGatewayProxy{
									Config: map[string]any{"foo": "bar"},
								},
								Mesh: &api.ConsulMeshConfigEntry{},
							},
						},
					}},
				}},
			},
			false,
		},
		{
			"tg-scaling-policy-minimal.hcl",
			&api.Job{
				ID:   new("elastic"),
				Name: new("elastic"),
				TaskGroups: []*api.TaskGroup{
					{
						Name: new("group"),
						Scaling: &api.ScalingPolicy{
							Type:    "horizontal",
							Min:     nil,
							Max:     new(int64(10)),
							Policy:  nil,
							Enabled: nil,
						},
					},
				},
			},
			false,
		},
		{
			"tg-scaling-policy-missing-max.hcl",
			nil,
			true,
		},
		{
			"tg-scaling-policy-multi-policy.hcl",
			nil,
			true,
		},
		{
			"tg-scaling-policy-with-label.hcl",
			nil,
			true,
		},
		{
			"tg-scaling-policy-invalid-type.hcl",
			nil,
			true,
		},
		{
			"task-scaling-policy-missing-name.hcl",
			nil,
			true,
		},
		{
			"task-scaling-policy-multi-name.hcl",
			nil,
			true,
		},
		{
			"task-scaling-policy-multi-cpu.hcl",
			nil,
			true,
		},
		{
			"task-scaling-policy-invalid-type.hcl",
			nil,
			true,
		},
		{
			"task-scaling-policy-invalid-resource.hcl",
			nil,
			true,
		},
		{
			"consul-namespace.hcl",
			&api.Job{
				ID:   new("consul-namespace"),
				Name: new("consul-namespace"),
				TaskGroups: []*api.TaskGroup{
					{
						Name: new("group"),
						Consul: &api.Consul{
							Namespace: "foo",
						},
					},
				},
			},
			false,
		},
		{
			"multiregion.hcl",
			&api.Job{
				ID:   new("multiregion_job"),
				Name: new("multiregion_job"),
				Multiregion: &api.Multiregion{
					Strategy: &api.MultiregionStrategy{
						MaxParallel: new(1),
						OnFailure:   new("fail_all"),
					},
					Regions: []*api.MultiregionRegion{
						{
							Name:        "west",
							Count:       new(2),
							Datacenters: []string{"west-1"},
							Meta:        map[string]string{"region_code": "W"},
						},
						{
							Name:        "east",
							Count:       new(1),
							Datacenters: []string{"east-1", "east-2"},
							Meta:        map[string]string{"region_code": "E"},
						},
					},
				},
			},
			false,
		},
		{
			"resources-cores.hcl",
			&api.Job{
				ID:   new("cores-test"),
				Name: new("cores-test"),
				TaskGroups: []*api.TaskGroup{
					{
						Count: new(5),
						Name:  new("group"),
						Tasks: []*api.Task{
							{
								Name:   "task",
								Driver: "docker",
								Resources: &api.Resources{
									Cores:    new(4),
									MemoryMB: new(128),
								},
							},
						},
					},
				},
			},
			false,
		},
		{
			"service-provider.hcl",
			&api.Job{
				ID:   new("service-provider"),
				Name: new("service-provider"),
				TaskGroups: []*api.TaskGroup{
					{
						Count: new(5),
						Name:  new("group"),
						Tasks: []*api.Task{
							{
								Name:   "task",
								Driver: "docker",
								Services: []*api.Service{
									{
										Name:     "service-provider",
										Provider: "nomad",
									},
								},
							},
						},
					},
				},
			},
			false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.File, func(t *testing.T) {
			t.Logf("Testing parse: %s", tc.File)

			path, err := filepath.Abs(filepath.Join("./test-fixtures", tc.File))
			require.NoError(t, err)

			actual, err := ParseFile(path)
			if tc.Err {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
				require.Equal(t, tc.Result, actual)
			}
		})
	}
}

func TestBadPorts(t *testing.T) {
	ci.Parallel(t)

	path, err := filepath.Abs(filepath.Join("./test-fixtures", "bad-ports.hcl"))
	if err != nil {
		t.Fatalf("Can't get absolute path for file: %s", err)
	}

	_, err = ParseFile(path)

	if !strings.Contains(err.Error(), errPortLabel.Error()) {
		t.Fatalf("\nExpected error\n  %s\ngot\n  %v", errPortLabel, err)
	}
}

func TestOverlappingPorts(t *testing.T) {
	ci.Parallel(t)

	path, err := filepath.Abs(filepath.Join("./test-fixtures", "overlapping-ports.hcl"))
	if err != nil {
		t.Fatalf("Can't get absolute path for file: %s", err)
	}

	_, err = ParseFile(path)

	if err == nil {
		t.Fatalf("Expected an error")
	}

	if !strings.Contains(err.Error(), "found a port label collision") {
		t.Fatalf("Expected collision error; got %v", err)
	}
}

func TestIncorrectKey(t *testing.T) {
	ci.Parallel(t)

	path, err := filepath.Abs(filepath.Join("./test-fixtures", "basic_wrong_key.hcl"))
	if err != nil {
		t.Fatalf("Can't get absolute path for file: %s", err)
	}

	_, err = ParseFile(path)

	if err == nil {
		t.Fatalf("Expected an error")
	}

	if !strings.Contains(err.Error(), "* group: 'binsl', task: 'binstore', service (0): 'foo', check -> invalid key: nterval") {
		t.Fatalf("Expected key error; got %v", err)
	}
}

// TestPortParsing validates that the removal of the mapstructure tags on the
// Port struct don't cause issues with HCL 1 parsing.
//
// TODO: in the future, see if we need `mapstructure` tags on any of the API
func TestPortParsing(t *testing.T) {
	ci.Parallel(t)

	var err error
	var path string
	var job *api.Job

	path, err = filepath.Abs(filepath.Join("./test-fixtures", "parse-ports.hcl"))
	require.NoError(t, err, "Can't get absolute path for file: parse-ports.hcl")

	job, err = ParseFile(path)
	require.NoError(t, err, "cannot parse job")
	require.NotNil(t, job)
	require.Len(t, job.TaskGroups, 1)
	require.Len(t, job.TaskGroups[0].Networks, 1)
	require.Len(t, job.TaskGroups[0].Networks[0].ReservedPorts, 1)
	require.Len(t, job.TaskGroups[0].Networks[0].DynamicPorts, 1)
	require.Equal(t, 9000, job.TaskGroups[0].Networks[0].ReservedPorts[0].Value)
	require.Equal(t, 0, job.TaskGroups[0].Networks[0].DynamicPorts[0].Value)
}

// TestParse_ServiceIdentityOnce parses a service with two identity blocks,
// which is refused because a service has one identity.
func TestParse_ServiceIdentityOnce(t *testing.T) {
	ci.Parallel(t)

	_, err := Parse(strings.NewReader(`
job "j" {
  group "g" {
    service {
      name = "web"
      identity {
        aud = ["a.example"]
      }
      identity {
        aud = ["b.example"]
      }
    }
  }
}`))
	require.ErrorContains(t, err, "cannot have more than 1 identity block")
}

func TestParse_VolumeSticky(t *testing.T) {
	ci.Parallel(t)

	hcl := `
job "example" {
  group "cache" {
    volume "data-a" {
      type   = "host"
      source = "data-a"
      sticky = true
    }

    task "simple" {
      driver = "raw_exec"
      config {
        command = "/bin/true"
      }
    }
  }
}
`
	job, err := Parse(strings.NewReader(hcl))
	require.NoError(t, err)
	require.True(t, job.TaskGroups[0].Volumes["data-a"].Sticky)
}
