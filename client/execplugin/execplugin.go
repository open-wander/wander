// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

// -------------------------------------------------------------------------------
// Executable Plugins
//
// Project: Wander
//
// Finds the operator-installed executables that extend the client, such as
// dynamic host volume plugins and secrets plugins, and checks the version a
// plugin reports. Each kind of plugin keeps its own directory, protocol and
// node attributes; this package holds only what they have in common.
// -------------------------------------------------------------------------------

// Package execplugin discovers and runs plugins that are plain executables in
// an operator-configured directory.
package execplugin

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	goversion "github.com/hashicorp/go-version"
)

// MaxCandidates caps how many plugins one discovery pass returns. MaxIDLen
// and MaxVersionLen bound the plugin names and versions a client advertises
// as node attributes.
const (
	MaxCandidates = 32
	MaxIDLen      = 64
	MaxVersionLen = 64
)

// Reason codes for diagnostics. ReasonInvalidOutput means stdout was not a
// single JSON object, or its version was not a string. ReasonInvalidVersion
// means the version was missing, empty, too long, unsafe or not a version.
// ReasonInvalidType means the object did not name the expected plugin type.
// ReasonWritable means users other than the file's owner can write it.
// ReasonOwner means the file is owned by a user other than root or the
// agent's. ReasonUnsafeDir means the directory itself fails one of those
// checks, so none of its plugins run.
const (
	ReasonListFailed     = "list_failed"
	ReasonTooManyPlugins = "too_many_plugins"
	ReasonNotExecutable  = "not_executable"
	ReasonInvalidID      = "invalid_id"
	ReasonReservedID     = "reserved_id"
	ReasonWritable       = "writable_by_others"
	ReasonOwner          = "unsafe_owner"
	ReasonUnsafeDir      = "unsafe_directory"
	ReasonStartFailed    = "start_failed"
	ReasonTimeout        = "timeout"
	ReasonCanceled       = "canceled"
	ReasonOutputTooLarge = "output_too_large"
	ReasonNonZeroExit    = "nonzero_exit"
	ReasonInvalidOutput  = "invalid_output"
	ReasonInvalidVersion = "invalid_version"
	ReasonInvalidType    = "invalid_type"
	ReasonUnsupportedOS  = "unsupported_platform"
)

// ErrInvalidOutput, ErrInvalidType and ErrInvalidVersion tell apart the ways
// fingerprint output can be refused by ParseVersion. ErrNotFound is returned
// by Lookup when a directory holds no runnable plugin of the given name.
var (
	ErrInvalidOutput  = errors.New("invalid fingerprint output")
	ErrInvalidType    = errors.New("invalid plugin type")
	ErrInvalidVersion = errors.New("invalid version")
	ErrNotFound       = errors.New("plugin not found")
)

// Candidate is an executable regular file found directly in a plugin
// directory.
type Candidate struct {
	ID   string
	Path string
}

// Diagnostic explains why a directory entry or plugin was excluded. Its
// Detail never holds more than MaxDiagDetail bytes of plugin output, and that
// output has had its control characters removed.
type Diagnostic struct {
	ID     string
	Reason string
	Detail string
}

// String formats the diagnostic for a log line, leaving out the detail when
// there is none.
func (d Diagnostic) String() string {
	if d.Detail == "" {
		return d.ID + ": " + d.Reason
	}
	return d.ID + ": " + d.Reason + ": " + d.Detail
}

// Lister lists a directory, like os.ReadDir. Tests inject one to control the
// order and content of a listing.
type Lister func(string) ([]os.DirEntry, error)

// Rules are the checks a kind of plugin adds to the common ones. Reserved
// names belong to built-in plugins and are never run. SkipWritable excludes
// files that users other than the owner can write, and every plugin of a
// directory that group or others can write, since anyone who can write or
// replace a plugin can run code as the agent's user. CheckOwner excludes, for
// the same reason, files and directories owned by anyone but root or the
// agent's user.
type Rules struct {
	Reserved     []string
	SkipWritable bool
	CheckOwner   bool
}

// Discover lists dir, top level only, and returns its runnable plugins sorted
// by ID. A missing or unset dir yields nothing. Only entries that are
// themselves regular files qualify, so symlinks, directories, sockets and
// FIFOs are skipped silently, as are names starting with a dot. A
// time-of-check to time-of-use swap of a file is accepted: the directory is
// operator-owned, and with CheckOwner and SkipWritable that is checked.
func Discover(dir string, list Lister, rules Rules) ([]Candidate, []Diagnostic) {
	if dir == "" {
		return nil, nil
	}
	if !execBitMeaningful {
		return nil, []Diagnostic{{ID: "-", Reason: ReasonUnsupportedOS}}
	}
	// A directory that cannot be read is reported by the listing below.
	if info, err := os.Stat(dir); err == nil {
		if detail := rules.checkDir(info); detail != "" {
			return nil, []Diagnostic{{ID: "-", Reason: ReasonUnsafeDir, Detail: detail}}
		}
	}
	entries, err := list(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, []Diagnostic{{ID: "-", Reason: ReasonListFailed, Detail: Sanitize([]byte(err.Error()))}}
	}

	var cands []Candidate
	var diags []Diagnostic
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") || !entry.Type().IsRegular() {
			continue
		}
		reason := ReasonNotExecutable
		if info, err := entry.Info(); err == nil {
			reason = rules.check(name, info)
		}
		if reason != "" {
			diags = append(diags, Diagnostic{ID: Sanitize([]byte(name)), Reason: reason})
			continue
		}
		cands = append(cands, Candidate{ID: name, Path: filepath.Join(dir, name)})
	}

	sort.Slice(cands, func(i, j int) bool { return cands[i].ID < cands[j].ID })
	sort.SliceStable(diags, func(i, j int) bool { return diags[i].ID < diags[j].ID })
	if len(cands) > MaxCandidates {
		for _, c := range cands[MaxCandidates:] {
			diags = append(diags, Diagnostic{ID: c.ID, Reason: ReasonTooManyPlugins})
		}
		cands = cands[:MaxCandidates]
	}
	return cands, diags
}

// Lookup finds one plugin by name with the same checks as Discover, for an
// operation that runs a plugin some time after its directory was listed. It
// returns ErrNotFound when the file is missing or would not be listed.
func Lookup(dir, id string, rules Rules) (Candidate, error) {
	if dir == "" || !execBitMeaningful || ValidateID(id) != nil {
		return Candidate{}, ErrNotFound
	}
	dirInfo, err := os.Stat(dir)
	if err != nil || rules.checkDir(dirInfo) != "" {
		return Candidate{}, ErrNotFound
	}
	path := filepath.Join(dir, id)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || rules.check(id, info) != "" {
		return Candidate{}, ErrNotFound
	}
	return Candidate{ID: id, Path: path}, nil
}

// check returns the reason a regular file named name cannot be run as a
// plugin, or an empty string when it can.
func (r Rules) check(name string, info fs.FileInfo) string {
	switch {
	case info.Mode()&0o111 == 0:
		return ReasonNotExecutable
	case ValidateID(name) != nil:
		return ReasonInvalidID
	case slices.Contains(r.Reserved, name):
		return ReasonReservedID
	case r.SkipWritable && info.Mode()&0o022 != 0:
		return ReasonWritable
	case r.CheckOwner && !trustedOwner(info):
		return ReasonOwner
	}
	return ""
}

// checkDir returns why no plugin in the directory info describes can be run,
// or an empty string when they can. Only the directory itself is checked,
// not its parents.
func (r Rules) checkDir(info fs.FileInfo) string {
	switch {
	case r.SkipWritable && info.Mode()&0o022 != 0:
		return "writable by group or others"
	case r.CheckOwner && !trustedOwner(info):
		return "not owned by root or the agent's user"
	}
	return ""
}

// trustedOwner reports whether root or the agent's own user owns the file
// info describes. A file whose owner cannot be read is not trusted.
func trustedOwner(info fs.FileInfo) bool {
	uid, ok := owner(info)
	return ok && (uid == 0 || uid == os.Geteuid())
}

// ValidateID checks a plugin ID: 1 to MaxIDLen characters from
// [A-Za-z0-9._-], not starting with a dot.
func ValidateID(id string) error {
	if id == "" || len(id) > MaxIDLen || id[0] == '.' {
		return errors.New("invalid plugin id")
	}
	for i := 0; i < len(id); i++ {
		if !idChar(id[i]) {
			return errors.New("invalid plugin id")
		}
	}
	return nil
}

// idChar reports whether c may appear in a plugin ID. Versions use the same
// characters and a plus sign.
func idChar(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' ||
		c == '.' || c == '_' || c == '-'
}

// ParseVersion validates fingerprint stdout. It must be exactly one JSON
// object, optionally surrounded by whitespace, with a string "version" field
// and, when typ is set, a "type" field equal to typ. Unknown fields are
// ignored; anything after the object, including a second object, is
// rejected. The version must be non-empty, at most MaxVersionLen bytes, made
// only of [A-Za-z0-9._+-], which is safe as a node attribute value, and
// accepted by go-version. It is returned exactly as the plugin printed it.
func ParseVersion(stdout []byte, typ string) (string, error) {
	dec := json.NewDecoder(bytes.NewReader(stdout))
	var obj map[string]json.RawMessage
	if err := dec.Decode(&obj); err != nil || obj == nil {
		return "", ErrInvalidOutput
	}
	if _, err := dec.Token(); err != io.EOF {
		return "", ErrInvalidOutput
	}
	if typ != "" {
		var got string
		if json.Unmarshal(obj["type"], &got) != nil || got != typ {
			return "", ErrInvalidType
		}
	}
	raw, ok := obj["version"]
	if !ok || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return "", ErrInvalidVersion
	}
	var v string
	if err := json.Unmarshal(raw, &v); err != nil {
		return "", ErrInvalidOutput
	}
	if v == "" || len(v) > MaxVersionLen {
		return "", ErrInvalidVersion
	}
	for i := 0; i < len(v); i++ {
		if c := v[i]; !idChar(c) && c != '+' {
			return "", ErrInvalidVersion
		}
	}
	if _, err := goversion.NewVersion(v); err != nil {
		return "", ErrInvalidVersion
	}
	return v, nil
}
