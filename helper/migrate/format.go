// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// Package migrate holds the export file that moves the configuration and jobs
// of a cluster that cannot be upgraded in place to Wander: the format, its
// encryption, and the export that reads a source cluster through its public
// HTTP API.
package migrate

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"
)

const (
	// FormatName identifies the decrypted content, so that a reader never
	// mistakes another age-encrypted JSON document for an export.
	FormatName = "wander-migrate-export"

	// FormatVersion is raised whenever a reader of the previous version would
	// misread a file. A reader refuses any version newer than its own.
	FormatVersion = 1
)

// Export is the decrypted content of an export file. The manifest is the
// first field so that it is also the first thing in the encoded document.
//
// Objects from the source are kept as the raw JSON the source returned, so
// that fields of a later source release that Wander's own types lack are not
// lost. Tokens and CSI volumes are the exceptions: they are reduced to the
// fields listed on their types, because the rest of what the source returns
// for them holds secrets.
type Export struct {
	Manifest Manifest `json:"manifest"`

	Namespaces  []json.RawMessage `json:"namespaces"`
	NodePools   []json.RawMessage `json:"node_pools"`
	ACLPolicies []json.RawMessage `json:"acl_policies"`
	ACLRoles    []json.RawMessage `json:"acl_roles"`

	// Variables are the full variables, items included.
	Variables   []json.RawMessage `json:"variables"`
	HostVolumes []json.RawMessage `json:"host_volumes"`
	CSIVolumes  []CSIVolume       `json:"csi_volumes"`
	Jobs        []Job             `json:"jobs"`
	Tokens      []Token           `json:"tokens"`
	Unreadable  []Unreadable      `json:"unreadable"`

	// Signed is set by Read when the file carried a signature. It is not
	// part of the document.
	Signed bool `json:"-"`
}

// Manifest describes the export. It is inside the encryption like everything
// else.
type Manifest struct {
	Format        string `json:"format"`
	FormatVersion int    `json:"format_version"`

	// SourceAddress never carries user information from the URL.
	SourceAddress string `json:"source_address"`

	// SourceVersion is empty when the source did not say.
	SourceVersion   string    `json:"source_version"`
	ExporterVersion string    `json:"exporter_version"`
	ExportedAt      time.Time `json:"exported_at"`
	Counts          Counts    `json:"counts"`

	// Notes are fixed explanations for the operator, for example that CSI
	// plugins arrive as jobs. They never hold data from the source.
	Notes []string `json:"notes,omitempty"`
}

// Counts holds the number of each object type in the export.
type Counts struct {
	Namespaces  int `json:"namespaces"`
	NodePools   int `json:"node_pools"`
	ACLPolicies int `json:"acl_policies"`
	ACLRoles    int `json:"acl_roles"`
	Variables   int `json:"variables"`
	HostVolumes int `json:"host_volumes"`
	CSIVolumes  int `json:"csi_volumes"`
	Jobs        int `json:"jobs"`
	Tokens      int `json:"tokens"`
	Unreadable  int `json:"unreadable"`

	// CSIVolumesWithSecrets counts the CSI volumes whose secrets the operator
	// has to supply again on push.
	CSIVolumesWithSecrets int `json:"csi_volumes_with_secrets"`

	// SkippedChildJobs counts the dispatched and periodic child jobs, which
	// are not exported because their parent creates them again.
	SkippedChildJobs int `json:"skipped_child_jobs"`
}

// Job is one job of the source at its current version.
type Job struct {
	Namespace string `json:"namespace"`
	ID        string `json:"id"`
	Version   uint64 `json:"version"`

	// Submission is the job submission object as the source returned it
	// (Source, Format, VariableFlags, Variables). It is absent when the source
	// kept no job file for this version.
	Submission json.RawMessage `json:"submission,omitempty"`

	// JSON is the job the API returns. It is always kept, so that push has
	// the namespace and the fallback when there is no submission.
	JSON json.RawMessage `json:"json"`
}

// HasSubmission reports whether the job file it was submitted with is kept.
func (j *Job) HasSubmission() bool {
	return len(j.Submission) > 0 && string(j.Submission) != "null"
}

// CSIVolume is a CSI volume registration without its secrets.
type CSIVolume struct {
	Namespace string `json:"namespace"`
	ID        string `json:"id"`

	// SecretsRequired is set when the source volume had secrets. They are
	// never exported; the operator supplies them on push.
	SecretsRequired bool `json:"secrets_required"`

	// Volume holds only the fields in csiVolumeFields, as the source returned
	// them.
	Volume json.RawMessage `json:"volume"`
}

// Token describes an ACL token for the operator to create on Wander. Tokens
// are never migrated, so no accessor ID or secret ID is ever kept.
type Token struct {
	Name           string     `json:"name"`
	Type           string     `json:"type"`
	Policies       []string   `json:"policies"`
	Roles          []string   `json:"roles"`
	Global         bool       `json:"global"`
	ExpirationTime *time.Time `json:"expiration_time,omitempty"`
}

// Unreadable is an object, or a list of objects, the export could not read.
type Unreadable struct {
	Kind      string `json:"kind"`
	Namespace string `json:"namespace,omitempty"`
	Name      string `json:"name,omitempty"`
	Reason    string `json:"reason"`
}

// ErrFormat is returned for a decrypted document that is not an export this
// release can read.
var ErrFormat = errors.New("not a Wander migration export")

// Encode writes the export as JSON. It sets the format fields so that no
// caller can write a file without them.
func Encode(w io.Writer, e *Export) error {
	e.Manifest.Format = FormatName
	e.Manifest.FormatVersion = FormatVersion
	return json.NewEncoder(w).Encode(e)
}

// Decode reads an export and refuses a document of another format or of a
// newer format version.
func Decode(r io.Reader) (*Export, error) {
	var e Export
	if err := json.NewDecoder(r).Decode(&e); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrFormat, err)
	}
	if e.Manifest.Format != FormatName {
		return nil, ErrFormat
	}
	if e.Manifest.FormatVersion < 1 || e.Manifest.FormatVersion > FormatVersion {
		return nil, fmt.Errorf("%w: format version %d is not supported by this release (it reads up to %d)",
			ErrFormat, e.Manifest.FormatVersion, FormatVersion)
	}
	return &e, nil
}

// count sets the manifest counts from the objects.
func (e *Export) count() {
	c := &e.Manifest.Counts
	c.Namespaces = len(e.Namespaces)
	c.NodePools = len(e.NodePools)
	c.ACLPolicies = len(e.ACLPolicies)
	c.ACLRoles = len(e.ACLRoles)
	c.Variables = len(e.Variables)
	c.HostVolumes = len(e.HostVolumes)
	c.CSIVolumes = len(e.CSIVolumes)
	c.Jobs = len(e.Jobs)
	c.Tokens = len(e.Tokens)
	c.Unreadable = len(e.Unreadable)
	c.CSIVolumesWithSecrets = 0
	for _, v := range e.CSIVolumes {
		if v.SecretsRequired {
			c.CSIVolumesWithSecrets++
		}
	}
}
