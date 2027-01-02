// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package jobconv

import (
	"encoding/json"
	"net/http"
	"reflect"
	"testing"
	"time"

	"github.com/open-wander/wander/api"
	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/helper/pointer"
	"github.com/open-wander/wander/nomad/structs"
	"github.com/shoenig/test/must"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestJobs_ApiJobToStructsJob(t *testing.T) {
	ci.Parallel(t)

	apiJob := &api.Job{
		Stop:        new(true),
		Region:      new("global"),
		Namespace:   new("foo"),
		ID:          new("foo"),
		ParentID:    new("lol"),
		Name:        new("name"),
		Type:        new("service"),
		Priority:    new(50),
		AllAtOnce:   new(true),
		Datacenters: []string{"dc1", "dc2"},
		Constraints: []*api.Constraint{
			{
				LTarget: "a",
				RTarget: "b",
				Operand: "c",
			},
		},
		Affinities: []*api.Affinity{
			{
				LTarget: "a",
				RTarget: "b",
				Operand: "c",
				Weight:  new(int8(50)),
			},
		},
		Update: &api.UpdateStrategy{
			Stagger:          pointer.Of(1 * time.Second),
			MaxParallel:      new(5),
			HealthCheck:      pointer.Of(structs.UpdateStrategyHealthCheck_Manual),
			MinHealthyTime:   pointer.Of(1 * time.Minute),
			HealthyDeadline:  pointer.Of(3 * time.Minute),
			ProgressDeadline: pointer.Of(3 * time.Minute),
			AutoRevert:       new(false),
			Canary:           new(1),
		},
		Spreads: []*api.Spread{
			{
				Attribute: "${meta.rack}",
				Weight:    new(int8(100)),
				SpreadTarget: []*api.SpreadTarget{
					{
						Value:   "r1",
						Percent: 50,
					},
				},
			},
		},
		Periodic: &api.PeriodicConfig{
			Enabled:         new(true),
			Spec:            new("spec"),
			Specs:           []string{"spec"},
			SpecType:        new("cron"),
			ProhibitOverlap: new(true),
			TimeZone:        new("test zone"),
		},
		ParameterizedJob: &api.ParameterizedJobConfig{
			Payload:      "payload",
			MetaRequired: []string{"a", "b"},
			MetaOptional: []string{"c", "d"},
		},
		Payload: []byte("payload"),
		Meta: map[string]string{
			"foo": "bar",
		},
		UI: &api.JobUIConfig{
			Description: "Billing",
			Links: []*api.JobUILink{
				{Label: "Runbook", URL: "https://example.com/r"},
				{Label: "Dash", URL: "https://example.com/d"},
			},
		},
		Multiregion: &api.Multiregion{
			Strategy: &api.MultiregionStrategy{
				MaxParallel: new(2),
				OnFailure:   new("fail_all"),
			},
			Regions: []*api.MultiregionRegion{
				{
					Name:        "west",
					Count:       new(1),
					Datacenters: []string{"dc1", "dc2"},
					Meta:        map[string]string{"region_code": "W"},
				},
			},
		},
		TaskGroups: []*api.TaskGroup{
			{
				Name:  new("group1"),
				Count: new(5),
				Constraints: []*api.Constraint{
					{
						LTarget: "x",
						RTarget: "y",
						Operand: "z",
					},
				},
				Affinities: []*api.Affinity{
					{
						LTarget: "x",
						RTarget: "y",
						Operand: "z",
						Weight:  new(int8(100)),
					},
				},
				RestartPolicy: &api.RestartPolicy{
					Interval:        pointer.Of(1 * time.Second),
					Attempts:        new(5),
					Delay:           pointer.Of(10 * time.Second),
					Mode:            new("delay"),
					RenderTemplates: new(false),
				},
				ReschedulePolicy: &api.ReschedulePolicy{
					Interval:      pointer.Of(12 * time.Hour),
					Attempts:      new(5),
					DelayFunction: new("constant"),
					Delay:         pointer.Of(30 * time.Second),
					Unlimited:     new(true),
					MaxDelay:      pointer.Of(20 * time.Minute),
				},
				Migrate: &api.MigrateStrategy{
					MaxParallel:     new(12),
					HealthCheck:     new("task_events"),
					MinHealthyTime:  pointer.Of(12 * time.Hour),
					HealthyDeadline: pointer.Of(12 * time.Hour),
				},
				Spreads: []*api.Spread{
					{
						Attribute: "${node.datacenter}",
						Weight:    new(int8(100)),
						SpreadTarget: []*api.SpreadTarget{
							{
								Value:   "dc1",
								Percent: 100,
							},
						},
					},
				},
				EphemeralDisk: &api.EphemeralDisk{
					SizeMB:  new(100),
					Sticky:  new(true),
					Migrate: new(true),
				},
				Update: &api.UpdateStrategy{
					HealthCheck:      pointer.Of(structs.UpdateStrategyHealthCheck_Checks),
					MinHealthyTime:   pointer.Of(2 * time.Minute),
					HealthyDeadline:  pointer.Of(5 * time.Minute),
					ProgressDeadline: pointer.Of(5 * time.Minute),
					AutoRevert:       new(true),
				},
				Meta: map[string]string{
					"key": "value",
				},
				Consul: &api.Consul{
					Namespace: "team-foo",
				},
				Services: []*api.Service{
					{
						Name:              "groupserviceA",
						Tags:              []string{"a", "b"},
						CanaryTags:        []string{"d", "e"},
						EnableTagOverride: true,
						PortLabel:         "1234",
						Address:           "group.example.com",
						Kind:              "api-gateway",
						Meta: map[string]string{
							"servicemeta": "foobar",
						},
						TaggedAddresses: map[string]string{
							"wan": "1.2.3.4",
						},
						CheckRestart: &api.CheckRestart{
							Limit: 4,
							Grace: pointer.Of(11 * time.Second),
						},
						Checks: []api.ServiceCheck{
							{
								Name:          "bar",
								Type:          "http",
								Command:       "foo",
								Args:          []string{"a", "b"},
								Path:          "/check",
								Protocol:      "http",
								Method:        http.MethodPost,
								Body:          "{\"check\":\"mem\"}",
								PortLabel:     "foo",
								AddressMode:   "driver",
								GRPCService:   "foo.Bar",
								GRPCUseTLS:    true,
								Interval:      4 * time.Second,
								Timeout:       2 * time.Second,
								InitialStatus: "ok",
								CheckRestart: &api.CheckRestart{
									Limit:          3,
									IgnoreWarnings: true,
								},
								TaskName:               "task1",
								SuccessBeforePassing:   2,
								FailuresBeforeCritical: 3,
							},
						},
						Connect: &api.ConsulConnect{
							Native: false,
							SidecarService: &api.ConsulSidecarService{
								Tags:                   []string{"f", "g"},
								Port:                   "9000",
								DisableDefaultTCPCheck: true,
								Meta: map[string]string{
									"test-key": "test-value",
								},
							},
						},
					},
				},
				MaxClientDisconnect: pointer.Of(30 * time.Second),
				Tasks: []*api.Task{
					{
						Name:   "task1",
						Leader: true,
						Driver: "docker",
						User:   "mary",
						Config: map[string]any{
							"lol": "code",
						},
						Env: map[string]string{
							"hello": "world",
						},
						Constraints: []*api.Constraint{
							{
								LTarget: "x",
								RTarget: "y",
								Operand: "z",
							},
						},
						Affinities: []*api.Affinity{
							{
								LTarget: "a",
								RTarget: "b",
								Operand: "c",
								Weight:  new(int8(50)),
							},
						},
						VolumeMounts: []*api.VolumeMount{
							{
								Volume:          new("vol"),
								Destination:     new("dest"),
								ReadOnly:        new(false),
								PropagationMode: new("a"),
							},
						},
						RestartPolicy: &api.RestartPolicy{
							Interval:        pointer.Of(2 * time.Second),
							Attempts:        new(10),
							Delay:           pointer.Of(20 * time.Second),
							Mode:            new("delay"),
							RenderTemplates: new(false),
						},
						Services: []*api.Service{
							{
								Name:              "serviceA",
								Tags:              []string{"1", "2"},
								CanaryTags:        []string{"3", "4"},
								EnableTagOverride: true,
								PortLabel:         "foo",
								Address:           "task.example.com",
								Meta: map[string]string{
									"servicemeta": "foobar",
								},
								CheckRestart: &api.CheckRestart{
									Limit: 4,
									Grace: pointer.Of(11 * time.Second),
								},
								Checks: []api.ServiceCheck{
									{
										Name:                   "bar",
										Type:                   "http",
										Command:                "foo",
										Args:                   []string{"a", "b"},
										Path:                   "/check",
										Protocol:               "http",
										PortLabel:              "foo",
										AddressMode:            "driver",
										GRPCService:            "foo.Bar",
										GRPCUseTLS:             true,
										Interval:               4 * time.Second,
										Timeout:                2 * time.Second,
										InitialStatus:          "ok",
										SuccessBeforePassing:   3,
										FailuresBeforeCritical: 4,
										CheckRestart: &api.CheckRestart{
											Limit:          3,
											IgnoreWarnings: true,
										},
									},
									{
										Name:      "check2",
										Type:      "tcp",
										PortLabel: "foo",
										Interval:  4 * time.Second,
										Timeout:   2 * time.Second,
									},
								},
							},
						},
						Resources: &api.Resources{
							CPU:      new(100),
							MemoryMB: new(10),
							Networks: []*api.NetworkResource{
								{
									IP:       "10.10.11.1",
									MBits:    new(10),
									Hostname: "foobar",
									ReservedPorts: []api.Port{
										{
											Label: "http",
											Value: 80,
										},
									},
									DynamicPorts: []api.Port{
										{
											Label: "ssh",
											Value: 2000,
										},
									},
								},
							},
							Devices: []*api.RequestedDevice{
								{
									Name:  "nvidia/gpu",
									Count: new(uint64(4)),
									Constraints: []*api.Constraint{
										{
											LTarget: "x",
											RTarget: "y",
											Operand: "z",
										},
									},
									Affinities: []*api.Affinity{
										{
											LTarget: "a",
											RTarget: "b",
											Operand: "c",
											Weight:  new(int8(50)),
										},
									},
								},
								{
									Name:  "gpu",
									Count: nil,
								},
							},
						},
						Meta: map[string]string{
							"lol": "code",
						},
						KillTimeout: pointer.Of(10 * time.Second),
						KillSignal:  "SIGQUIT",
						LogConfig: &api.LogConfig{
							Disabled:      new(true),
							MaxFiles:      new(10),
							MaxFileSizeMB: new(100),
						},
						Artifacts: []*api.TaskArtifact{
							{
								GetterSource: new("source"),
								GetterOptions: map[string]string{
									"a": "b",
								},
								GetterMode:   new("dir"),
								RelativeDest: new("dest"),
							},
						},
						Vault: &api.Vault{
							Namespace:            new("ns1"),
							Policies:             []string{"a", "b", "c"},
							Env:                  new(true),
							DisableFile:          new(false),
							ChangeMode:           new("c"),
							ChangeSignal:         new("sighup"),
							Role:                 new("workloads"),
							Cluster:              new("default"),
							AllowTokenExpiration: new(true),
						},
						Templates: []*api.Template{
							{
								SourcePath:   new("source"),
								DestPath:     new("dest"),
								EmbeddedTmpl: new("embedded"),
								ChangeMode:   new("change"),
								ChangeSignal: new("signal"),
								ChangeScript: &api.ChangeScript{
									Command:          new("/bin/foo"),
									Args:             []string{"-h"},
									Timeout:          pointer.Of(5 * time.Second),
									FailOnError:      new(false),
									RunOnFirstRender: new(true),
								},
								Splay:      pointer.Of(1 * time.Minute),
								Perms:      new("666"),
								Uid:        new(1000),
								Gid:        new(1000),
								LeftDelim:  new("abc"),
								RightDelim: new("def"),
								Envvars:    new(true),
								Wait: &api.WaitConfig{
									Min: pointer.Of(5 * time.Second),
									Max: pointer.Of(10 * time.Second),
								},
								ErrMissingKey: new(true),
								Once:          new(true),
							},
						},
						DispatchPayload: &api.DispatchPayloadConfig{
							File: "fileA",
						},
					},
				},
			},
		},
		ConsulToken:       new("abc123"),
		VaultToken:        new("def456"),
		VaultNamespace:    new("ghi789"),
		Status:            new("status"),
		StatusDescription: new("status_desc"),
		Version:           new(uint64(10)),
		CreateIndex:       new(uint64(1)),
		ModifyIndex:       new(uint64(3)),
		JobModifyIndex:    new(uint64(5)),
	}

	expected := &structs.Job{
		Stop:           true,
		Region:         "global",
		Namespace:      "foo",
		VaultNamespace: "ghi789",
		ID:             "foo",
		Name:           "name",
		Type:           "service",
		Priority:       50,
		AllAtOnce:      true,
		Datacenters:    []string{"dc1", "dc2"},
		NodePool:       "",
		Constraints: []*structs.Constraint{
			{
				LTarget: "a",
				RTarget: "b",
				Operand: "c",
			},
		},
		Affinities: []*structs.Affinity{
			{
				LTarget: "a",
				RTarget: "b",
				Operand: "c",
				Weight:  50,
			},
		},
		Spreads: []*structs.Spread{
			{
				Attribute: "${meta.rack}",
				Weight:    100,
				SpreadTarget: []*structs.SpreadTarget{
					{
						Value:   "r1",
						Percent: 50,
					},
				},
			},
		},
		Update: structs.UpdateStrategy{
			Stagger:     1 * time.Second,
			MaxParallel: 5,
		},
		Periodic: &structs.PeriodicConfig{
			Enabled:         true,
			Spec:            "spec",
			Specs:           []string{"spec"},
			SpecType:        "cron",
			ProhibitOverlap: true,
			TimeZone:        "test zone",
		},
		ParameterizedJob: &structs.ParameterizedJobConfig{
			Payload:      "payload",
			MetaRequired: []string{"a", "b"},
			MetaOptional: []string{"c", "d"},
		},
		Payload: []byte("payload"),
		Meta: map[string]string{
			"foo": "bar",
		},
		UI: &structs.JobUIConfig{
			Description: "Billing",
			Links: []*structs.JobUILink{
				{Label: "Runbook", URL: "https://example.com/r"},
				{Label: "Dash", URL: "https://example.com/d"},
			},
		},
		Multiregion: &structs.Multiregion{
			Strategy: &structs.MultiregionStrategy{
				MaxParallel: 2,
				OnFailure:   "fail_all",
			},
			Regions: []*structs.MultiregionRegion{
				{
					Name:        "west",
					Count:       1,
					Datacenters: []string{"dc1", "dc2"},
					Meta:        map[string]string{"region_code": "W"},
				},
			},
		},
		TaskGroups: []*structs.TaskGroup{
			{
				Name:  "group1",
				Count: 5,
				Constraints: []*structs.Constraint{
					{
						LTarget: "x",
						RTarget: "y",
						Operand: "z",
					},
				},
				Affinities: []*structs.Affinity{
					{
						LTarget: "x",
						RTarget: "y",
						Operand: "z",
						Weight:  100,
					},
				},
				RestartPolicy: &structs.RestartPolicy{
					Interval:        1 * time.Second,
					Attempts:        5,
					Delay:           10 * time.Second,
					Mode:            "delay",
					RenderTemplates: false,
				},
				Spreads: []*structs.Spread{
					{
						Attribute: "${node.datacenter}",
						Weight:    100,
						SpreadTarget: []*structs.SpreadTarget{
							{
								Value:   "dc1",
								Percent: 100,
							},
						},
					},
				},
				ReschedulePolicy: &structs.ReschedulePolicy{
					Interval:      12 * time.Hour,
					Attempts:      5,
					DelayFunction: "constant",
					Delay:         30 * time.Second,
					Unlimited:     true,
					MaxDelay:      20 * time.Minute,
				},
				Migrate: &structs.MigrateStrategy{
					MaxParallel:     12,
					HealthCheck:     "task_events",
					MinHealthyTime:  12 * time.Hour,
					HealthyDeadline: 12 * time.Hour,
				},
				EphemeralDisk: &structs.EphemeralDisk{
					SizeMB:  100,
					Sticky:  true,
					Migrate: true,
				},
				Update: &structs.UpdateStrategy{
					Stagger:          1 * time.Second,
					MaxParallel:      5,
					HealthCheck:      structs.UpdateStrategyHealthCheck_Checks,
					MinHealthyTime:   2 * time.Minute,
					HealthyDeadline:  5 * time.Minute,
					ProgressDeadline: 5 * time.Minute,
					AutoRevert:       true,
					AutoPromote:      false,
					Canary:           1,
				},
				Meta: map[string]string{
					"key": "value",
				},
				Consul: &structs.Consul{
					Namespace: "team-foo",
				},
				Services: []*structs.Service{
					{
						Name:              "groupserviceA",
						Provider:          "consul",
						Tags:              []string{"a", "b"},
						CanaryTags:        []string{"d", "e"},
						EnableTagOverride: true,
						PortLabel:         "1234",
						AddressMode:       "auto",
						Address:           "group.example.com",
						Kind:              "api-gateway",
						Meta: map[string]string{
							"servicemeta": "foobar",
						},
						TaggedAddresses: map[string]string{
							"wan": "1.2.3.4",
						},
						OnUpdate: structs.OnUpdateRequireHealthy,
						Checks: []*structs.ServiceCheck{
							{
								Name:          "bar",
								Type:          "http",
								Command:       "foo",
								Args:          []string{"a", "b"},
								Path:          "/check",
								Protocol:      "http",
								Method:        http.MethodPost,
								Body:          "{\"check\":\"mem\"}",
								PortLabel:     "foo",
								AddressMode:   "driver",
								GRPCService:   "foo.Bar",
								GRPCUseTLS:    true,
								Interval:      4 * time.Second,
								Timeout:       2 * time.Second,
								InitialStatus: "ok",
								CheckRestart: &structs.CheckRestart{
									Grace:          11 * time.Second,
									Limit:          3,
									IgnoreWarnings: true,
								},
								TaskName:               "task1",
								OnUpdate:               structs.OnUpdateRequireHealthy,
								SuccessBeforePassing:   2,
								FailuresBeforeCritical: 3,
							},
						},
						Connect: &structs.ConsulConnect{
							Native: false,
							SidecarService: &structs.ConsulSidecarService{
								Tags:                   []string{"f", "g"},
								Port:                   "9000",
								DisableDefaultTCPCheck: true,
								Meta: map[string]string{
									"test-key": "test-value",
								},
							},
						},
					},
				},
				MaxClientDisconnect: pointer.Of(30 * time.Second),
				Tasks: []*structs.Task{
					{
						Name:   "task1",
						Driver: "docker",
						Leader: true,
						User:   "mary",
						Config: map[string]any{
							"lol": "code",
						},
						Constraints: []*structs.Constraint{
							{
								LTarget: "x",
								RTarget: "y",
								Operand: "z",
							},
						},
						Affinities: []*structs.Affinity{
							{
								LTarget: "a",
								RTarget: "b",
								Operand: "c",
								Weight:  50,
							},
						},
						Env: map[string]string{
							"hello": "world",
						},
						VolumeMounts: []*structs.VolumeMount{
							{
								Volume:          "vol",
								Destination:     "dest",
								ReadOnly:        false,
								PropagationMode: "a",
							},
						},
						RestartPolicy: &structs.RestartPolicy{
							Interval:        2 * time.Second,
							Attempts:        10,
							Delay:           20 * time.Second,
							Mode:            "delay",
							RenderTemplates: false,
						},
						Services: []*structs.Service{
							{
								Name:              "serviceA",
								Provider:          "consul",
								Tags:              []string{"1", "2"},
								CanaryTags:        []string{"3", "4"},
								EnableTagOverride: true,
								PortLabel:         "foo",
								AddressMode:       "auto",
								Address:           "task.example.com",
								Meta: map[string]string{
									"servicemeta": "foobar",
								},
								OnUpdate: structs.OnUpdateRequireHealthy,
								Checks: []*structs.ServiceCheck{
									{
										Name:                   "bar",
										Type:                   "http",
										Command:                "foo",
										Args:                   []string{"a", "b"},
										Path:                   "/check",
										Protocol:               "http",
										PortLabel:              "foo",
										AddressMode:            "driver",
										Interval:               4 * time.Second,
										Timeout:                2 * time.Second,
										InitialStatus:          "ok",
										GRPCService:            "foo.Bar",
										GRPCUseTLS:             true,
										SuccessBeforePassing:   3,
										FailuresBeforeCritical: 4,
										CheckRestart: &structs.CheckRestart{
											Limit:          3,
											Grace:          11 * time.Second,
											IgnoreWarnings: true,
										},
										OnUpdate: structs.OnUpdateRequireHealthy,
									},
									{
										Name:      "check2",
										Type:      "tcp",
										PortLabel: "foo",
										Interval:  4 * time.Second,
										Timeout:   2 * time.Second,
										CheckRestart: &structs.CheckRestart{
											Limit: 4,
											Grace: 11 * time.Second,
										},
										OnUpdate: structs.OnUpdateRequireHealthy,
									},
								},
							},
						},
						Resources: &structs.Resources{
							CPU:      100,
							MemoryMB: 10,
							Networks: []*structs.NetworkResource{
								{
									IP:       "10.10.11.1",
									MBits:    10,
									Hostname: "foobar",
									ReservedPorts: []structs.Port{
										{
											Label: "http",
											Value: 80,
										},
									},
									DynamicPorts: []structs.Port{
										{
											Label: "ssh",
											Value: 2000,
										},
									},
								},
							},
							Devices: []*structs.RequestedDevice{
								{
									Name:  "nvidia/gpu",
									Count: 4,
									Constraints: []*structs.Constraint{
										{
											LTarget: "x",
											RTarget: "y",
											Operand: "z",
										},
									},
									Affinities: []*structs.Affinity{
										{
											LTarget: "a",
											RTarget: "b",
											Operand: "c",
											Weight:  50,
										},
									},
								},
								{
									Name:  "gpu",
									Count: 1,
								},
							},
						},
						Meta: map[string]string{
							"lol": "code",
						},
						KillTimeout: 10 * time.Second,
						KillSignal:  "SIGQUIT",
						LogConfig: &structs.LogConfig{
							Disabled:      true,
							MaxFiles:      10,
							MaxFileSizeMB: 100,
						},
						Artifacts: []*structs.TaskArtifact{
							{
								GetterSource: "source",
								GetterOptions: map[string]string{
									"a": "b",
								},
								GetterMode:   "dir",
								RelativeDest: "dest",
							},
						},
						Vault: &structs.Vault{
							Namespace:            "ns1",
							Policies:             []string{"a", "b", "c"},
							Env:                  true,
							DisableFile:          false,
							ChangeMode:           "c",
							ChangeSignal:         "sighup",
							Role:                 "workloads",
							Cluster:              "default",
							AllowTokenExpiration: true,
						},
						Templates: []*structs.Template{
							{
								SourcePath:   "source",
								DestPath:     "dest",
								EmbeddedTmpl: "embedded",
								ChangeMode:   "change",
								ChangeSignal: "SIGNAL",
								ChangeScript: &structs.ChangeScript{
									Command:          "/bin/foo",
									Args:             []string{"-h"},
									Timeout:          5 * time.Second,
									FailOnError:      false,
									RunOnFirstRender: true,
								},
								Splay:      1 * time.Minute,
								Perms:      "666",
								Uid:        new(1000),
								Gid:        new(1000),
								LeftDelim:  "abc",
								RightDelim: "def",
								Envvars:    true,
								Wait: &structs.WaitConfig{
									Min: pointer.Of(5 * time.Second),
									Max: pointer.Of(10 * time.Second),
								},
								ErrMissingKey: true,
								Once:          true,
							},
						},
						DispatchPayload: &structs.DispatchPayloadConfig{
							File: "fileA",
						},
					},
				},
			},
		},

		ConsulToken: "abc123",
		VaultToken:  "def456",
	}

	structsJob := ApiJobToStructJob(apiJob)

	require.Equal(t, expected, structsJob)

	systemAPIJob := &api.Job{
		Stop:        new(true),
		Region:      new("global"),
		Namespace:   new("foo"),
		ID:          new("foo"),
		ParentID:    new("lol"),
		Name:        new("name"),
		Type:        new("system"),
		Priority:    new(50),
		AllAtOnce:   new(true),
		Datacenters: []string{"dc1", "dc2"},
		NodePool:    new("default"),
		Constraints: []*api.Constraint{
			{
				LTarget: "a",
				RTarget: "b",
				Operand: "c",
			},
		},
		TaskGroups: []*api.TaskGroup{
			{
				Name:  new("group1"),
				Count: new(5),
				Constraints: []*api.Constraint{
					{
						LTarget: "x",
						RTarget: "y",
						Operand: "z",
					},
				},
				RestartPolicy: &api.RestartPolicy{
					Interval:        pointer.Of(1 * time.Second),
					Attempts:        new(5),
					Delay:           pointer.Of(10 * time.Second),
					Mode:            new("delay"),
					RenderTemplates: new(false),
				},
				EphemeralDisk: &api.EphemeralDisk{
					SizeMB:  new(100),
					Sticky:  new(true),
					Migrate: new(true),
				},
				Meta: map[string]string{
					"key": "value",
				},
				Consul: &api.Consul{
					Namespace: "foo",
				},
				Tasks: []*api.Task{
					{
						Name:   "task1",
						Leader: true,
						Driver: "docker",
						User:   "mary",
						Config: map[string]any{
							"lol": "code",
						},
						Env: map[string]string{
							"hello": "world",
						},
						Constraints: []*api.Constraint{
							{
								LTarget: "x",
								RTarget: "y",
								Operand: "z",
							},
						},
						Resources: &api.Resources{
							CPU:      new(100),
							MemoryMB: new(10),
							Networks: []*api.NetworkResource{
								{
									IP:    "10.10.11.1",
									MBits: new(10),
									ReservedPorts: []api.Port{
										{
											Label: "http",
											Value: 80,
										},
									},
									DynamicPorts: []api.Port{
										{
											Label: "ssh",
											Value: 2000,
										},
									},
								},
							},
						},
						Meta: map[string]string{
							"lol": "code",
						},
						KillTimeout: pointer.Of(10 * time.Second),
						KillSignal:  "SIGQUIT",
						LogConfig: &api.LogConfig{
							Disabled:      new(true),
							MaxFiles:      new(10),
							MaxFileSizeMB: new(100),
						},
						Artifacts: []*api.TaskArtifact{
							{
								GetterSource:  new("source"),
								GetterOptions: map[string]string{"a": "b"},
								GetterHeaders: map[string]string{"User-Agent": "nomad"},
								GetterMode:    new("dir"),
								RelativeDest:  new("dest"),
							},
						},
						DispatchPayload: &api.DispatchPayloadConfig{
							File: "fileA",
						},
					},
				},
			},
		},
		Status:            new("status"),
		StatusDescription: new("status_desc"),
		Version:           new(uint64(10)),
		CreateIndex:       new(uint64(1)),
		ModifyIndex:       new(uint64(3)),
		JobModifyIndex:    new(uint64(5)),
	}

	expectedSystemJob := &structs.Job{
		Stop:        true,
		Region:      "global",
		Namespace:   "foo",
		ID:          "foo",
		Name:        "name",
		Type:        "system",
		Priority:    50,
		AllAtOnce:   true,
		Datacenters: []string{"dc1", "dc2"},
		NodePool:    "default",
		Constraints: []*structs.Constraint{
			{
				LTarget: "a",
				RTarget: "b",
				Operand: "c",
			},
		},
		TaskGroups: []*structs.TaskGroup{
			{
				Name:  "group1",
				Count: 5,
				Constraints: []*structs.Constraint{
					{
						LTarget: "x",
						RTarget: "y",
						Operand: "z",
					},
				},
				RestartPolicy: &structs.RestartPolicy{
					Interval:        1 * time.Second,
					Attempts:        5,
					Delay:           10 * time.Second,
					Mode:            "delay",
					RenderTemplates: false,
				},
				EphemeralDisk: &structs.EphemeralDisk{
					SizeMB:  100,
					Sticky:  true,
					Migrate: true,
				},
				Meta: map[string]string{
					"key": "value",
				},
				Consul: &structs.Consul{
					Namespace: "foo",
				},
				Tasks: []*structs.Task{
					{
						Name:   "task1",
						Driver: "docker",
						Leader: true,
						User:   "mary",
						Config: map[string]any{
							"lol": "code",
						},
						Constraints: []*structs.Constraint{
							{
								LTarget: "x",
								RTarget: "y",
								Operand: "z",
							},
						},
						Env: map[string]string{
							"hello": "world",
						},
						Resources: &structs.Resources{
							CPU:      100,
							MemoryMB: 10,
							Networks: []*structs.NetworkResource{
								{
									IP:    "10.10.11.1",
									MBits: 10,
									ReservedPorts: []structs.Port{
										{
											Label: "http",
											Value: 80,
										},
									},
									DynamicPorts: []structs.Port{
										{
											Label: "ssh",
											Value: 2000,
										},
									},
								},
							},
						},
						RestartPolicy: &structs.RestartPolicy{
							Interval:        1 * time.Second,
							Attempts:        5,
							Delay:           10 * time.Second,
							Mode:            "delay",
							RenderTemplates: false,
						},
						Meta: map[string]string{
							"lol": "code",
						},
						KillTimeout: 10 * time.Second,
						KillSignal:  "SIGQUIT",
						LogConfig: &structs.LogConfig{
							Disabled:      true,
							MaxFiles:      10,
							MaxFileSizeMB: 100,
						},
						Artifacts: []*structs.TaskArtifact{
							{
								GetterSource:  "source",
								GetterOptions: map[string]string{"a": "b"},
								GetterHeaders: map[string]string{"User-Agent": "nomad"},
								GetterMode:    "dir",
								RelativeDest:  "dest",
							},
						},
						DispatchPayload: &structs.DispatchPayloadConfig{
							File: "fileA",
						},
					},
				},
			},
		},
	}

	systemStructsJob := ApiJobToStructJob(systemAPIJob)
	require.Equal(t, expectedSystemJob, systemStructsJob)
}

func TestJobs_ApiJobToStructsJob_VolumeSticky(t *testing.T) {
	ci.Parallel(t)

	apiJob := &api.Job{
		ID:   new("sticky-job"),
		Name: new("sticky-job"),
		TaskGroups: []*api.TaskGroup{{
			Name: new("cache"),
			Volumes: map[string]*api.VolumeRequest{
				"data-a": {Name: "data-a", Type: "host", Source: "data-a", Sticky: true},
				"data-b": {Name: "data-b", Type: "host", Source: "data-b"},
			},
		}},
	}

	// The wire form carries the field under its Go name.
	raw, err := json.Marshal(apiJob)
	must.NoError(t, err)
	must.StrContains(t, string(raw), `"Sticky":true`)

	var decoded api.Job
	must.NoError(t, json.Unmarshal(raw, &decoded))

	got := ApiJobToStructJob(&decoded)
	vols := got.TaskGroups[0].Volumes
	must.True(t, vols["data-a"].Sticky)
	must.False(t, vols["data-b"].Sticky)
}

func TestJobs_ApiJobToStructsJobUpdate(t *testing.T) {
	ci.Parallel(t)

	apiJob := &api.Job{
		Update: &api.UpdateStrategy{
			Stagger:          pointer.Of(1 * time.Second),
			MaxParallel:      new(5),
			HealthCheck:      pointer.Of(structs.UpdateStrategyHealthCheck_Manual),
			MinHealthyTime:   pointer.Of(1 * time.Minute),
			HealthyDeadline:  pointer.Of(3 * time.Minute),
			ProgressDeadline: pointer.Of(3 * time.Minute),
			AutoRevert:       new(false),
			AutoPromote:      nil,
			Canary:           new(1),
		},
		TaskGroups: []*api.TaskGroup{
			{
				Update: &api.UpdateStrategy{
					Canary:     new(2),
					AutoRevert: new(true),
				},
			}, {
				Update: &api.UpdateStrategy{
					Canary:      new(3),
					AutoPromote: new(true),
				},
			},
		},
	}

	structsJob := ApiJobToStructJob(apiJob)

	// Update has been moved from job down to the groups
	jobUpdate := structs.UpdateStrategy{
		Stagger:          1000000000,
		MaxParallel:      5,
		HealthCheck:      "",
		MinHealthyTime:   0,
		HealthyDeadline:  0,
		ProgressDeadline: 0,
		AutoRevert:       false,
		AutoPromote:      false,
		Canary:           0,
	}

	// But the groups inherit settings from the job update
	group1 := structs.UpdateStrategy{
		Stagger:          1000000000,
		MaxParallel:      5,
		HealthCheck:      "manual",
		MinHealthyTime:   60000000000,
		HealthyDeadline:  180000000000,
		ProgressDeadline: 180000000000,
		AutoRevert:       true,
		AutoPromote:      false,
		Canary:           2,
	}

	group2 := structs.UpdateStrategy{
		Stagger:          1000000000,
		MaxParallel:      5,
		HealthCheck:      "manual",
		MinHealthyTime:   60000000000,
		HealthyDeadline:  180000000000,
		ProgressDeadline: 180000000000,
		AutoRevert:       false,
		AutoPromote:      true,
		Canary:           3,
	}

	require.Equal(t, jobUpdate, structsJob.Update)
	require.Equal(t, group1, *structsJob.TaskGroups[0].Update)
	require.Equal(t, group2, *structsJob.TaskGroups[1].Update)
}

// TestJobs_Matching_Resources asserts:
//
//	api.{Default,Min}Resources == structs.{Default,Min}Resources
//
// While this is an odd place to test that, this is where both are imported,
// validated, and converted.
func TestJobs_Matching_Resources(t *testing.T) {
	ci.Parallel(t)

	// api.MinResources == structs.MinResources
	structsMinRes := ApiResourcesToStructs(api.MinResources())
	assert.Equal(t, structs.MinResources(), structsMinRes)

	// api.DefaultResources == structs.DefaultResources
	structsDefaultRes := ApiResourcesToStructs(api.DefaultResources())
	assert.Equal(t, structs.DefaultResources(), structsDefaultRes)
}

func TestConversion_dereferenceInt(t *testing.T) {
	ci.Parallel(t)
	require.Equal(t, 0, dereferenceInt(nil))
	require.Equal(t, 42, dereferenceInt(new(42)))
}

func TestConversion_apiLogConfigToStructs(t *testing.T) {
	ci.Parallel(t)
	must.Nil(t, apiLogConfigToStructs(nil))
	must.Eq(t, &structs.LogConfig{
		Disabled:      true,
		MaxFiles:      2,
		MaxFileSizeMB: 8,
	}, apiLogConfigToStructs(&api.LogConfig{
		Disabled:      new(true),
		MaxFiles:      new(2),
		MaxFileSizeMB: new(8),
	}))

	// COMPAT(1.6.0): verify backwards compatibility fixes
	// Note: we're intentionally ignoring the Enabled: false case
	must.Eq(t, &structs.LogConfig{Disabled: false},
		apiLogConfigToStructs(&api.LogConfig{
			Enabled: new(false),
		}))
	must.Eq(t, &structs.LogConfig{Disabled: false},
		apiLogConfigToStructs(&api.LogConfig{
			Enabled: new(true),
		}))
	must.Eq(t, &structs.LogConfig{Disabled: false},
		apiLogConfigToStructs(&api.LogConfig{}))
	must.Eq(t, &structs.LogConfig{Disabled: false},
		apiLogConfigToStructs(&api.LogConfig{
			Disabled: new(false),
		}))
	must.Eq(t, &structs.LogConfig{Disabled: false},
		apiLogConfigToStructs(&api.LogConfig{
			Enabled:  new(false),
			Disabled: new(false),
		}))

}

// TestConversion_ConsulIdentityFields converts a task's consul block, a
// service's identity and an identity's service name to the server types. A
// service without an identity gets none.
func TestConversion_ConsulIdentityFields(t *testing.T) {
	ci.Parallel(t)

	apiJob := &api.Job{
		ID: new("j"),
		TaskGroups: []*api.TaskGroup{{
			Name: new("g"),
			Tasks: []*api.Task{{
				Name:   "t",
				Driver: "raw_exec",
				Consul: &api.Consul{Namespace: "team"},
				Services: []*api.Service{
					{Name: "web", Identity: &api.WorkloadIdentity{Name: "custom", Audience: []string{"consul.io"}, TTL: time.Hour, ServiceName: "web"}},
					{Name: "plain"},
				},
			}},
		}},
	}
	apiJob.Canonicalize()
	task := ApiJobToStructJob(apiJob).TaskGroups[0].Tasks[0]

	must.Eq(t, &structs.Consul{Namespace: "team"}, task.Consul)
	must.Eq(t, &structs.WorkloadIdentity{Name: "custom", Audience: []string{"consul.io"}, TTL: time.Hour, ServiceName: "web"}, task.Services[0].Identity)
	must.Nil(t, task.Services[1].Identity)
}

// TestConversion_Secrets converts a task's secrets, a null entry among them,
// and expects every field kept, nested config included, and the null dropped.
func TestConversion_Secrets(t *testing.T) {
	ci.Parallel(t)

	apiJob := &api.Job{
		ID: new("j"),
		TaskGroups: []*api.TaskGroup{{
			Name: new("g"),
			Tasks: []*api.Task{{
				Name:   "t",
				Driver: "raw_exec",
				Secrets: []*api.Secret{
					{Name: "a", Provider: "keystore", Path: "x", Env: map[string]string{"ADDR": "y"}},
					nil,
					{Name: "n", Provider: "nomad", Path: "nomad/jobs/web", Config: map[string]any{"opts": map[string]any{"k": []any{1}}}},
				},
			}},
		}},
	}
	apiJob.Canonicalize()
	task := ApiJobToStructJob(apiJob).TaskGroups[0].Tasks[0]

	must.Eq(t, []*structs.Secret{
		{Name: "a", Provider: "keystore", Path: "x", Env: map[string]string{"ADDR": "y"}},
		{Name: "n", Provider: "nomad", Path: "nomad/jobs/web", Config: map[string]any{"opts": map[string]any{"k": []any{1}}}},
	}, task.Secrets)
}

func TestConversion_apiResourcesToStructs(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name     string
		input    *api.Resources
		expected *structs.Resources
	}{
		{
			"nil",
			nil,
			nil,
		},
		{
			"plain",
			&api.Resources{
				CPU:      new(100),
				MemoryMB: new(200),
			},
			&structs.Resources{
				CPU:      100,
				MemoryMB: 200,
			},
		},
		{
			"with memory max",
			&api.Resources{
				CPU:         new(100),
				MemoryMB:    new(200),
				MemoryMaxMB: new(300),
			},
			&structs.Resources{
				CPU:         100,
				MemoryMB:    200,
				MemoryMaxMB: 300,
			},
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			found := ApiResourcesToStructs(c.input)
			require.Equal(t, c.expected, found)
		})
	}
}

// TestConversion_ApiJobToStructJob_Identities converts a job whose task has a
// default identity and two named ones. The server task must carry the default
// identity and both named identities, in order and with every field.
func TestConversion_ApiJobToStructJob_Identities(t *testing.T) {
	ci.Parallel(t)

	job := testJob()
	task := job.TaskGroups[0].Tasks[0]
	task.Identity = &api.WorkloadIdentity{Env: true, File: true}
	task.Identities = []*api.WorkloadIdentity{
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
	}

	converted := ApiJobToStructJob(job).TaskGroups[0].Tasks[0]
	must.Eq(t, &structs.WorkloadIdentity{Env: true, File: true}, converted.Identity)
	must.Eq(t, []*structs.WorkloadIdentity{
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
	}, converted.Identities)
}

func TestConversion_apiConnectSidecarTaskToStructs(t *testing.T) {
	ci.Parallel(t)
	require.Nil(t, apiConnectSidecarTaskToStructs(nil))
	delay := time.Duration(200)
	timeout := time.Duration(1000)
	config := make(map[string]any)
	env := make(map[string]string)
	meta := make(map[string]string)
	require.Equal(t, &structs.SidecarTask{
		Name:   "name",
		Driver: "driver",
		User:   "user",
		Config: config,
		Env:    env,
		Resources: &structs.Resources{
			CPU:      1,
			MemoryMB: 128,
		},
		Meta:        meta,
		KillTimeout: &timeout,
		LogConfig: &structs.LogConfig{
			Disabled:      true,
			MaxFiles:      2,
			MaxFileSizeMB: 8,
		},
		ShutdownDelay: &delay,
		KillSignal:    "SIGTERM",
		Identity:      &structs.WorkloadIdentity{Env: true},
		Identities:    []*structs.WorkloadIdentity{{Name: "billing", Audience: []string{"billing.example"}, TTL: time.Hour}},
	}, apiConnectSidecarTaskToStructs(&api.SidecarTask{
		Name:   "name",
		Driver: "driver",
		User:   "user",
		Config: config,
		Env:    env,
		Resources: &api.Resources{
			CPU:      new(1),
			MemoryMB: new(128),
		},
		Meta:        meta,
		KillTimeout: &timeout,
		LogConfig: &api.LogConfig{
			Disabled:      new(true),
			MaxFiles:      new(2),
			MaxFileSizeMB: new(8),
		},
		ShutdownDelay: &delay,
		KillSignal:    "SIGTERM",
		Identity:      &api.WorkloadIdentity{Env: true},
		Identities:    []*api.WorkloadIdentity{{Name: "billing", Audience: []string{"billing.example"}, TTL: time.Hour}, nil},
	}))
}

func TestConversion_apiConsulExposePathsToStructs(t *testing.T) {
	ci.Parallel(t)
	require.Nil(t, apiConsulExposePathsToStructs(nil))
	require.Nil(t, apiConsulExposePathsToStructs(make([]*api.ConsulExposePath, 0)))
	require.Equal(t, []structs.ConsulExposePath{{
		Path:          "/health",
		Protocol:      "http",
		LocalPathPort: 8080,
		ListenerPort:  "hcPort",
	}}, apiConsulExposePathsToStructs([]*api.ConsulExposePath{{
		Path:          "/health",
		Protocol:      "http",
		LocalPathPort: 8080,
		ListenerPort:  "hcPort",
	}}))
}

func TestConversion_apiConsulExposeConfigToStructs(t *testing.T) {
	ci.Parallel(t)
	require.Nil(t, apiConsulExposeConfigToStructs(nil))
	require.Equal(t, &structs.ConsulExposeConfig{
		Paths: []structs.ConsulExposePath{{Path: "/health"}},
	}, apiConsulExposeConfigToStructs(&api.ConsulExposeConfig{
		Paths: []*api.ConsulExposePath{{Path: "/health"}},
	}))
}

func TestConversion_apiUpstreamsToStructs(t *testing.T) {
	ci.Parallel(t)
	require.Nil(t, apiUpstreamsToStructs(nil))
	require.Nil(t, apiUpstreamsToStructs(make([]*api.ConsulUpstream, 0)))
	require.Equal(t, []structs.ConsulUpstream{{
		DestinationName:      "upstream",
		DestinationNamespace: "ns2",
		DestinationPeer:      "10.0.0.1:6379",
		DestinationType:      "tcp",
		LocalBindPort:        8000,
		LocalBindSocketPath:  "/var/run/testsocket.sock",
		LocalBindSocketMode:  "0666",
		Datacenter:           "dc2",
		LocalBindAddress:     "127.0.0.2",
		MeshGateway:          structs.ConsulMeshGateway{Mode: "local"},
	}}, apiUpstreamsToStructs([]*api.ConsulUpstream{{
		DestinationName:      "upstream",
		DestinationNamespace: "ns2",
		DestinationPeer:      "10.0.0.1:6379",
		DestinationType:      "tcp",
		LocalBindPort:        8000,
		LocalBindSocketPath:  "/var/run/testsocket.sock",
		LocalBindSocketMode:  "0666",
		Datacenter:           "dc2",
		LocalBindAddress:     "127.0.0.2",
		MeshGateway:          &api.ConsulMeshGateway{Mode: "local"},
	}}))
}

func TestConversion_apiConsulMeshGatewayToStructs(t *testing.T) {
	ci.Parallel(t)
	require.Equal(t, structs.ConsulMeshGateway{}, apiMeshGatewayToStructs(nil))
	require.Equal(t, structs.ConsulMeshGateway{Mode: "remote"},
		apiMeshGatewayToStructs(&api.ConsulMeshGateway{Mode: "remote"}))
}

func TestConversion_apiConnectSidecarServiceProxyToStructs(t *testing.T) {
	ci.Parallel(t)
	require.Nil(t, apiConnectSidecarServiceProxyToStructs(nil))
	config := make(map[string]any)
	require.Equal(t, &structs.ConsulProxy{
		LocalServiceAddress: "192.168.30.1",
		LocalServicePort:    9000,
		Config:              map[string]any{},
		Upstreams: []structs.ConsulUpstream{{
			DestinationName: "upstream",
		}},
		Expose: &structs.ConsulExposeConfig{
			Paths: []structs.ConsulExposePath{{Path: "/health"}},
		},
	}, apiConnectSidecarServiceProxyToStructs(&api.ConsulProxy{
		LocalServiceAddress: "192.168.30.1",
		LocalServicePort:    9000,
		Config:              config,
		Upstreams: []*api.ConsulUpstream{{
			DestinationName: "upstream",
		}},
		Expose: &api.ConsulExposeConfig{
			Paths: []*api.ConsulExposePath{{
				Path: "/health",
			}},
		},
	}))
}

func TestConversion_apiConnectSidecarServiceToStructs(t *testing.T) {
	ci.Parallel(t)
	require.Nil(t, apiConnectSidecarTaskToStructs(nil))
	require.Equal(t, &structs.ConsulSidecarService{
		Tags: []string{"foo"},
		Port: "myPort",
		Proxy: &structs.ConsulProxy{
			LocalServiceAddress: "192.168.30.1",
		},
		Meta: map[string]string{
			"test-key": "test-value",
		},
	}, apiConnectSidecarServiceToStructs(&api.ConsulSidecarService{
		Tags: []string{"foo"},
		Port: "myPort",
		Proxy: &api.ConsulProxy{
			LocalServiceAddress: "192.168.30.1",
		},
		Meta: map[string]string{
			"test-key": "test-value",
		},
	}))
}

func TestConversion_ApiConsulConnectToStructs(t *testing.T) {
	ci.Parallel(t)

	t.Run("nil", func(t *testing.T) {
		require.Nil(t, ApiConsulConnectToStructs(nil))
	})

	t.Run("sidecar", func(t *testing.T) {
		require.Equal(t, &structs.ConsulConnect{
			Native:         false,
			SidecarService: &structs.ConsulSidecarService{Port: "myPort"},
			SidecarTask:    &structs.SidecarTask{Name: "task"},
		}, ApiConsulConnectToStructs(&api.ConsulConnect{
			Native:         false,
			SidecarService: &api.ConsulSidecarService{Port: "myPort"},
			SidecarTask:    &api.SidecarTask{Name: "task"},
		}))
	})

	t.Run("gateway proxy", func(t *testing.T) {
		require.Equal(t, &structs.ConsulConnect{
			Gateway: &structs.ConsulGateway{
				Proxy: &structs.ConsulGatewayProxy{
					ConnectTimeout:                  pointer.Of(3 * time.Second),
					EnvoyGatewayBindTaggedAddresses: true,
					EnvoyGatewayBindAddresses: map[string]*structs.ConsulGatewayBindAddress{
						"service": {
							Address: "10.0.0.1",
							Port:    9000,
						}},
					EnvoyGatewayNoDefaultBind: true,
					EnvoyDNSDiscoveryType:     "STRICT_DNS",
					Config: map[string]any{
						"foo": "bar",
					},
				},
			},
		}, ApiConsulConnectToStructs(&api.ConsulConnect{
			Gateway: &api.ConsulGateway{
				Proxy: &api.ConsulGatewayProxy{
					ConnectTimeout:                  pointer.Of(3 * time.Second),
					EnvoyGatewayBindTaggedAddresses: true,
					EnvoyGatewayBindAddresses: map[string]*api.ConsulGatewayBindAddress{
						"service": {
							Address: "10.0.0.1",
							Port:    9000,
						},
					},
					EnvoyGatewayNoDefaultBind: true,
					EnvoyDNSDiscoveryType:     "STRICT_DNS",
					Config: map[string]any{
						"foo": "bar",
					},
				},
			},
		}))
	})

	t.Run("gateway ingress", func(t *testing.T) {
		require.Equal(t, &structs.ConsulConnect{
			Gateway: &structs.ConsulGateway{
				Ingress: &structs.ConsulIngressConfigEntry{
					TLS: &structs.ConsulGatewayTLSConfig{
						Enabled:       true,
						TLSMinVersion: "TLSv1_2",
						TLSMaxVersion: "TLSv1_3",
						CipherSuites:  []string{"TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256"},
					},
					Listeners: []*structs.ConsulIngressListener{{
						Port:     1111,
						Protocol: "http",
						Services: []*structs.ConsulIngressService{{
							Name:  "ingress1",
							Hosts: []string{"host1"},
						}},
					}},
				},
			},
		}, ApiConsulConnectToStructs(
			&api.ConsulConnect{
				Gateway: &api.ConsulGateway{
					Ingress: &api.ConsulIngressConfigEntry{
						TLS: &api.ConsulGatewayTLSConfig{
							Enabled:       true,
							TLSMinVersion: "TLSv1_2",
							TLSMaxVersion: "TLSv1_3",
							CipherSuites:  []string{"TLS_ECDHE_ECDSA_WITH_AES_128_GCM_SHA256"},
						},
						Listeners: []*api.ConsulIngressListener{{
							Port:     1111,
							Protocol: "http",
							Services: []*api.ConsulIngressService{{
								Name:  "ingress1",
								Hosts: []string{"host1"},
							}},
						}},
					},
				},
			},
		))
	})

	t.Run("gateway terminating", func(t *testing.T) {
		require.Equal(t, &structs.ConsulConnect{
			Gateway: &structs.ConsulGateway{
				Terminating: &structs.ConsulTerminatingConfigEntry{
					Services: []*structs.ConsulLinkedService{{
						Name:     "linked-service",
						CAFile:   "ca.pem",
						CertFile: "cert.pem",
						KeyFile:  "key.pem",
						SNI:      "linked.consul",
					}},
				},
			},
		}, ApiConsulConnectToStructs(&api.ConsulConnect{
			Gateway: &api.ConsulGateway{
				Terminating: &api.ConsulTerminatingConfigEntry{
					Services: []*api.ConsulLinkedService{{
						Name:     "linked-service",
						CAFile:   "ca.pem",
						CertFile: "cert.pem",
						KeyFile:  "key.pem",
						SNI:      "linked.consul",
					}},
				},
			},
		}))
	})

	t.Run("gateway mesh", func(t *testing.T) {
		require.Equal(t, &structs.ConsulConnect{
			Gateway: &structs.ConsulGateway{
				Mesh: &structs.ConsulMeshConfigEntry{
					// nothing
				},
			},
		}, ApiConsulConnectToStructs(&api.ConsulConnect{
			Gateway: &api.ConsulGateway{
				Mesh: &api.ConsulMeshConfigEntry{
					// nothing
				},
			},
		}))
	})

	t.Run("native", func(t *testing.T) {
		require.Equal(t, &structs.ConsulConnect{
			Native: true,
		}, ApiConsulConnectToStructs(&api.ConsulConnect{
			Native: true,
		}))
	})
}

func TestJobs_apiJobUIToStructs(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name string
		in   *api.JobUIConfig
		want *structs.JobUIConfig
	}{
		{"empty", &api.JobUIConfig{}, &structs.JobUIConfig{}},
		{
			"description only",
			&api.JobUIConfig{Description: "d"},
			&structs.JobUIConfig{Description: "d"},
		},
		{
			"links in order",
			&api.JobUIConfig{Links: []*api.JobUILink{{Label: "b", URL: "u2"}, {Label: "a", URL: "u1"}}},
			&structs.JobUIConfig{Links: []*structs.JobUILink{{Label: "b", URL: "u2"}, {Label: "a", URL: "u1"}}},
		},
		{
			"nil link kept",
			&api.JobUIConfig{Links: []*api.JobUILink{nil, {Label: "a", URL: "u"}}},
			&structs.JobUIConfig{Links: []*structs.JobUILink{nil, {Label: "a", URL: "u"}}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := apiJobUIToStructs(tc.in)
			must.Eq(t, tc.want, got)

			// The result must not share storage with the request: changing
			// the input afterwards leaves the converted value as it was.
			if tc.in != nil {
				tc.in.Description = "changed"
				for _, l := range tc.in.Links {
					if l != nil {
						l.Label, l.URL = "changed", "changed"
					}
				}
				must.Eq(t, tc.want, got)
			}
		})
	}

	t.Run("job without ui stays nil", func(t *testing.T) {
		j := ApiJobToStructJob(&api.Job{ID: new("x"), Name: new("x")})
		must.Nil(t, j.UI)
	})
}

// fillNonZero sets every exported field of the struct v points to.
func fillNonZero(t *testing.T, v any) {
	t.Helper()
	rv := reflect.ValueOf(v).Elem()
	for i := range rv.NumField() {
		f := rv.Field(i)
		if !f.CanSet() {
			continue
		}
		switch f.Kind() {
		case reflect.String:
			f.SetString("x")
		default:
			t.Fatalf("unhandled kind %s for field %s", f.Kind(), rv.Type().Field(i).Name)
		}
	}
}

func TestJobs_apiJobUIToStructs_AllFields(t *testing.T) {
	ci.Parallel(t)

	must.Eq(t, reflect.TypeFor[structs.JobUILink]().NumField(), reflect.TypeFor[api.JobUILink]().NumField())
	must.Eq(t, reflect.TypeFor[structs.JobUIConfig]().NumField(), reflect.TypeFor[api.JobUIConfig]().NumField())

	link := &api.JobUILink{}
	fillNonZero(t, link)
	cfg := &api.JobUIConfig{Links: []*api.JobUILink{link}}
	cfg.Description = "x"

	out := apiJobUIToStructs(cfg)
	must.NotEq(t, "", out.Description)
	must.SliceLen(t, 1, out.Links)
	ol := reflect.ValueOf(out.Links[0]).Elem()
	for i := range ol.NumField() {
		must.False(t, ol.Field(i).IsZero(), must.Sprintf("field %s not converted", ol.Type().Field(i).Name))
	}
}

// testJob is the smallest canonicalised api.Job with one group and one task,
// for the tests that only need somewhere to hang a block.
func testJob() *api.Job {
	job := &api.Job{
		Region:      new("global"),
		ID:          new("example"),
		Name:        new("example"),
		Type:        new("service"),
		Priority:    new(50),
		Datacenters: []string{"dc1"},
		TaskGroups: []*api.TaskGroup{{
			Name:  new("web"),
			Count: new(1),
			Tasks: []*api.Task{{
				Name:   "web",
				Driver: "exec",
				Config: map[string]any{"command": "/bin/date"},
			}},
		}},
	}
	job.Canonicalize()
	return job
}
