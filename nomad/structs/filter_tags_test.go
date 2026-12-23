// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package structs

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/open-wander/wander/ci"
	"github.com/shoenig/test/must"
)

// walkFilterFields visits every exported field a list filter expression can
// reach from typ. visit reports whether to carry on into the field's type.
func walkFilterFields(typ reflect.Type, seen map[reflect.Type]bool, visit func(owner reflect.Type, f reflect.StructField) bool) {
	for {
		switch typ.Kind() {
		case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Map:
			typ = typ.Elem()
			continue
		}
		break
	}
	if typ.Kind() != reflect.Struct || seen[typ] {
		return
	}
	seen[typ] = true

	for i := range typ.NumField() {
		f := typ.Field(i)
		if f.IsExported() && visit(typ, f) {
			walkFilterFields(f.Type, seen, visit)
		}
	}
}

// canHoldSecret reports whether a field's type can carry free-form data.
func canHoldSecret(typ reflect.Type) bool {
	switch typ.Kind() {
	case reflect.String, reflect.Map, reflect.Interface:
		return true
	case reflect.Pointer:
		return canHoldSecret(typ.Elem())
	case reflect.Slice, reflect.Array:
		return typ.Elem().Kind() == reflect.Uint8 || canHoldSecret(typ.Elem())
	}
	return false
}

// TestFilterTags_EveryFieldDecided makes a newly added field on a listed type
// force a decision: hide it from list filters, or record here that a caller may
// filter on it.
func TestFilterTags_EveryFieldDecided(t *testing.T) {
	ci.Parallel(t)

	allowed := map[string]bool{}
	for typ, fields := range filterableFields {
		for _, field := range strings.Fields(fields) {
			allowed[typ+"."+field] = true
		}
	}

	seen := map[reflect.Type]bool{}
	var undecided, fullOnly []string
	used := map[string]bool{}

	roots := []any{Node{}, Allocation{}, Job{}, CSIVolume{}, VariableEncrypted{}, Evaluation{}}
	for _, root := range roots {
		walkFilterFields(reflect.TypeOf(root), seen, func(owner reflect.Type, f reflect.StructField) bool {
			name := owner.Name() + "." + f.Name
			full := f.Tag.Get("filter") == "-"
			list := f.Tag.Get("filter_list") == "-"
			if full && !list {
				fullOnly = append(fullOnly, name)
			}
			if full {
				return false
			}
			// A field hidden only from listers is still walked, because a
			// reader can select what is under it.
			if !list && canHoldSecret(f.Type) {
				if allowed[name] {
					used[name] = true
				} else {
					undecided = append(undecided, name)
				}
			}
			return true
		})
	}

	var stale []string
	for name := range allowed {
		if !used[name] {
			stale = append(stale, name)
		}
	}

	slices.Sort(undecided)
	slices.Sort(stale)
	must.SliceEmpty(t, fullOnly, must.Sprint("fields hidden from readers must be hidden from listers too"))
	must.SliceEmpty(t, undecided, must.Sprintf("tag these or allow them:\n%s", strings.Join(undecided, "\n")))
	must.SliceEmpty(t, stale, must.Sprintf("remove from the allowlist:\n%s", strings.Join(stale, "\n")))
}

// TestFilterTags_UnrestrictedTypes checks that list endpoints which apply no
// redaction serve types with nothing hidden in them. The job list redacts its
// filter, so its response must not return anything the filter hides.
func TestFilterTags_UnrestrictedTypes(t *testing.T) {
	ci.Parallel(t)

	roots := []any{JobListStub{}, ACLToken{}, Deployment{}, ServiceRegistration{}, NodePool{},
		DynamicHostVolume{}, DynamicHostVolumeClaim{}}
	for _, root := range roots {
		typ := reflect.TypeOf(root)
		t.Run(typ.Name(), func(t *testing.T) {
			walkFilterFields(typ, map[reflect.Type]bool{}, func(owner reflect.Type, f reflect.StructField) bool {
				must.Eq(t, "", f.Tag.Get("filter")+f.Tag.Get("filter_list"),
					must.Sprintf("%s.%s is hidden", owner.Name(), f.Name))
				return true
			})
		})
	}
}

// TestCSIMountOptions_Redacted covers the form of the mount flags which the
// volume read response and the volume list filter share.
func TestCSIMountOptions_Redacted(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name string
		in   *CSIMountOptions
		want *CSIMountOptions
	}{
		{name: "nil"},
		{name: "no flags", in: &CSIMountOptions{FSType: "ext4"}, want: &CSIMountOptions{FSType: "ext4"}},
		{name: "flags", in: &CSIMountOptions{FSType: "ext4", MountFlags: []string{"a", "b"}},
			want: &CSIMountOptions{FSType: "ext4", MountFlags: []string{"[REDACTED]"}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			before := tc.in.Copy()
			must.Eq(t, tc.want, tc.in.Redacted())
			must.Eq(t, before, tc.in.Copy())
		})
	}
}

// filterableFields lists, by type, the fields holding free-form data that any
// caller of a list endpoint may filter on.
var filterableFields = map[string]string{
	"Affinity": "LTarget Operand RTarget",
	"AllocMetric": "ClassExhausted ClassFiltered ConstraintFiltered " +
		"DimensionExhausted NodesAvailable QuotaExhausted " +
		"ResourcesExhausted Scores",
	"AllocNetworkStatus":      "Address InterfaceName",
	"AllocState":              "Value",
	"AllocatedDeviceResource": "DeviceIDs Name Type Vendor",
	"AllocatedPortMapping":    "HostIP Label",
	"AllocatedResources":      "TaskLifecycles Tasks",
	"Allocation": "ClientDescription ClientStatus DeploymentID DesiredDescription " +
		"DesiredStatus EvalID FollowupEvalID ID JobID Name Namespace " +
		"NextAllocation NodeID NodeName PreemptedAllocations " +
		"PreemptedByAllocation PreviousAllocation SigningKeyIDs TaskGroup " +
		"TaskResources TaskStates",
	"Attribute":       "String Unit",
	"CSIInfo":         "AllocID HealthDescription PluginID Provider ProviderVersion",
	"CSIMountOptions": "FSType",
	"CSINodeInfo":     "ID",
	"CSITopology":     "Segments",
	"CSIVolume": "AccessMode AttachmentMode CloneID ExternalID ID Name Namespace " +
		"PluginID Provider ProviderVersion SnapshotID",
	"CSIVolumeCapability":     "AccessMode AttachmentMode",
	"CSIVolumeClaim":          "AccessMode AllocationID AttachmentMode ExternalNodeID NodeID",
	"ClientHostNetworkConfig": "CIDR Interface Name ReservedPorts",
	"ClientHostVolumeConfig":  "ID Name Namespace Path",
	"Constraint":              "LTarget Operand RTarget",
	"Consul":                  "Namespace",
	"ConsulExposePath":        "ListenerPort Protocol",
	"ConsulGatewayProxy":      "EnvoyDNSDiscoveryType EnvoyGatewayBindAddresses",
	"ConsulGatewayTLSConfig":  "CipherSuites TLSMaxVersion TLSMinVersion",
	"ConsulIngressListener":   "Protocol",
	"ConsulIngressService":    "Hosts Name",
	"ConsulLinkedService":     "CAFile CertFile KeyFile Name SNI",
	"ConsulMeshGateway":       "Mode",
	"ConsulProxy":             "LocalServiceAddress",
	"ConsulSidecarService":    "Port",
	"ConsulUpstream": "Datacenter DestinationName DestinationNamespace DestinationPeer " +
		"DestinationType LocalBindAddress LocalBindSocketMode " +
		"LocalBindSocketPath",
	"DNSConfig":             "Options Searches Servers",
	"DispatchPayloadConfig": "File",
	"DrainMetadata":         "AccessorID Meta Status",
	"DriverInfo":            "Attributes HealthDescription",
	"Evaluation": "BlockedEval ClassEligibility DeploymentID FailedTGAllocs ID " +
		"JobID Namespace NextEval NodeID PreviousEval QueuedAllocations " +
		"QuotaLimitReached Status StatusDescription TriggeredBy Type",
	"EvaluationStub": "BlockedEval DeploymentID ID JobID Namespace NextEval NodeID " +
		"PreviousEval Status StatusDescription TriggeredBy Type",
	"Job": "ConsulNamespace Datacenters ID Meta Name Namespace NodePool " +
		"ParentID Region Status StatusDescription Type VaultNamespace",
	"JobUIConfig":     "Description",
	"JobUILink":       "Label URL",
	"MigrateStrategy": "HealthCheck",
	// Meta is returned by the list response.
	"MultiregionRegion":   "Datacenters Meta Name NodePool",
	"MultiregionStrategy": "OnFailure",
	"NetworkResource":     "CIDR Device Hostname IP Mode",
	"Node": "Attributes CSIControllerPlugins CSINodePlugins CgroupParent " +
		"ComputedClass Datacenter Drivers HTTPAddr HostNetworks " +
		"HostVolumes ID Links Meta Name NodeClass NodePool " +
		"SchedulingEligibility Status StatusDescription",
	"NodeDevice":                   "HealthDescription ID",
	"NodeDeviceLocality":           "PciBusID",
	"NodeDeviceResource":           "Attributes Name Type Vendor",
	"NodeEvent":                    "Details Message Subsystem",
	"NodeNetworkAddress":           "Address Alias Family Gateway ReservedPorts",
	"NodeNetworkResource":          "Device MacAddress Mode",
	"NodeReservedNetworkResources": "ReservedHostPorts",
	"NodeScoreMeta":                "NodeID Scores",
	"ParameterizedJobConfig":       "MetaOptional MetaRequired Payload",
	"PeriodicConfig":               "Spec SpecType Specs TimeZone",
	"Port":                         "HostNetwork Label",
	"RequestedDevice":              "Name",
	"RescheduleEvent":              "PrevAllocID PrevNodeID",
	"ReschedulePolicy":             "DelayFunction",
	"RestartPolicy":                "Mode",
	"ScalingPolicy":                "ID Target Type",
	"Secret":                       "Config Env Name Path Provider",
	"Service":                      "AddressMode Name Namespace OnUpdate PortLabel Provider TaskName",
	"ServiceCheck": "AddressMode InitialStatus Method Name OnUpdate " +
		"PortLabel Protocol TLSServerName TaskName Type",
	"SidecarTask":         "Driver KillSignal Name User",
	"Spread":              "Attribute",
	"SpreadTarget":        "Value",
	"Task":                "Driver KillSignal Kind Name User",
	"TaskArtifact":        "GetterMode RelativeDest",
	"TaskCSIPluginConfig": "ID MountDir StagePublishBaseDir Type",
	"TaskEvent": "Details DisplayMessage DownloadError DriverError DriverMessage " +
		"FailedSibling GenericSource KillError KillReason Message " +
		"RestartReason SetupError TaskSignal TaskSignalReason Type " +
		"ValidationError VaultError",
	"TaskGroup":           "Name Volumes",
	"TaskHandle":          "DriverState",
	"TaskLifecycleConfig": "Hook",
	"TaskState":           "State",
	"Template": "ChangeMode ChangeSignal DestPath LeftDelim Perms RightDelim " +
		"SourcePath",
	"UpdateStrategy":   "HealthCheck",
	"VariableMetadata": "Namespace Path",
	"Vault":            "ChangeMode ChangeSignal Cluster Namespace Policies Role",
	"VolumeMount":      "Destination PropagationMode Volume",
	"VolumeRequest":    "AccessMode AttachmentMode Name Source Type",
	"WorkloadIdentity": "Audience ChangeMode ChangeSignal Filepath Name ServiceName",
}
