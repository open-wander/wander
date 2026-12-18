// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package migratetest

import (
	"encoding/json"
	"time"

	"github.com/open-wander/wander/helper/migrate"
)

// Values in the export that push must never print.
const (
	// TargetVariableValue is the value of a variable that already exists on
	// the target.
	TargetVariableValue = "target-value-must-not-print"

	// SuppliedCSIValue is a value from the CSI secrets file.
	SuppliedCSIValue = "csi-supplied-secret-must-not-print"

	// JobVariableValue is a variable the web job was submitted with.
	JobVariableValue = "nginx:1.27"
)

// WebJobSource is the HCL2 job file of the web job. It needs the variables
// it was submitted with: image from a -var flag and count from a var file.
const WebJobSource = `
variable "image" {
  type = string
}

variable "count" {
  type    = number
  default = 1
}

job "web" {
  datacenters = ["dc1"]

  group "web" {
    count = var.count

    task "server" {
      driver = "docker"

      config {
        image = var.image
      }
    }
  }
}
`

// NodeID is the node of the host volume that the target also has.
const NodeID = "node-1111-aaaa"

// Export returns an export with objects of every type: two namespaces, the
// built-in node pools and one more, an ACL policy and a role, two variables,
// a host volume on a node the target has and one on a node it lacks, a CSI
// volume with secrets and one without, and jobs with a job file, without
// one, and with one Wander cannot parse.
func Export() *migrate.Export {
	raw := func(s string) json.RawMessage { return json.RawMessage(s) }
	expiry := time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)
	sub, _ := json.Marshal(map[string]any{
		"Source":        WebJobSource,
		"Format":        "hcl2",
		"VariableFlags": map[string]string{"image": JobVariableValue},
		"Variables":     "count = 2\n",
	})
	e := &migrate.Export{
		Manifest: migrate.Manifest{
			Format:        migrate.FormatName,
			FormatVersion: migrate.FormatVersion,
			SourceAddress: "https://nomad.example:4646",
			SourceVersion: "2.0.6",
		},
		NodePools: []json.RawMessage{
			raw(`{"Name":"all"}`), raw(`{"Name":"default"}`),
			raw(`{"Name":"gpu","Description":"GPU nodes","CreateIndex":7}`),
		},
		Namespaces: []json.RawMessage{
			raw(`{"Name":"default","Description":"Default shared namespace"}`),
			raw(`{"Name":"team","Description":"Team","NodePoolConfiguration":{"Default":"gpu"},"FutureNamespaceField":true}`),
		},
		ACLPolicies: []json.RawMessage{raw(`{"Name":"readonly","Rules":"namespace \"*\" { policy = \"read\" }"}`)},
		ACLRoles:    []json.RawMessage{raw(`{"ID":"source-role-id","Name":"ops","Policies":[{"Name":"readonly"}]}`)},
		Variables: []json.RawMessage{
			raw(`{"Namespace":"default","Path":"app/db","Items":{"password":"` + VariableValue + `","user":"app"}}`),
			raw(`{"Namespace":"team","Path":"team/cfg","Items":{"token":"` + VariableValue + `"}}`),
		},
		HostVolumes: []json.RawMessage{
			raw(`{"ID":"hv-1","Name":"data","Namespace":"default","NodeID":"` + NodeID + `","HostPath":"/srv/data",` +
				`"PluginID":"mkdir","RequestedCapabilities":[{"AttachmentMode":"file-system","AccessMode":"single-node-writer"}],` +
				`"State":"ready","CapacityBytes":100}`),
			raw(`{"ID":"hv-2","Name":"logs","Namespace":"default","NodeID":"node-gone-bbbb","HostPath":"/srv/logs",` +
				`"RequestedCapabilities":[{"AttachmentMode":"file-system","AccessMode":"single-node-writer"}]}`),
		},
		CSIVolumes: []migrate.CSIVolume{
			{Namespace: "default", ID: "nfs-a", SecretsRequired: true,
				Volume: raw(`{"ID":"nfs-a","Name":"nfs-a","PluginID":"nfs","ExternalID":"srv/a",` +
					`"RequestedCapabilities":[{"AccessMode":"multi-node-multi-writer","AttachmentMode":"file-system"}]}`)},
			{Namespace: "team", ID: "nfs-b",
				Volume: raw(`{"ID":"nfs-b","Name":"nfs-b","PluginID":"nfs","ExternalID":"srv/b",` +
					`"RequestedCapabilities":[{"AccessMode":"multi-node-multi-writer","AttachmentMode":"file-system"}]}`)},
		},
		Jobs: []migrate.Job{
			{Namespace: "default", ID: "web", Version: 3, Submission: sub,
				JSON: raw(`{"ID":"web","Name":"web","Namespace":"default","Version":3}`)},
			{Namespace: "default", ID: "batch", Version: 0,
				JSON: raw(`{"ID":"batch","Name":"batch","Namespace":"default","Type":"batch","FutureJobField":{"x":1}}`)},
			{Namespace: "default", ID: "broken", Version: 1,
				Submission: raw(`{"Source":"job \"broken\" { group {","Format":"hcl2"}`),
				JSON:       raw(`{"ID":"broken","Name":"broken","Namespace":"default"}`)},
			{Namespace: "team", ID: "nfs-node", Version: 0,
				JSON: raw(`{"ID":"nfs-node","Name":"nfs-node","Namespace":"team","Type":"system"}`)},
		},
		Tokens: []migrate.Token{
			{Name: "deployer", Type: "client", Policies: []string{"readonly"}, Roles: []string{"ops"},
				Global: true, ExpirationTime: &expiry},
			{Name: "admin", Type: "management", Policies: []string{}, Roles: []string{}},
		},
	}
	return e
}
