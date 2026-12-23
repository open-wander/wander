// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

//go:build !windows

package execplugin

import (
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"

	"github.com/open-wander/wander/ci"
	"github.com/shoenig/test/must"
)

func writePlugin(t *testing.T, dir, name, body string, mode os.FileMode) string {
	t.Helper()
	p := filepath.Join(dir, name)
	must.NoError(t, os.WriteFile(p, []byte("#!/bin/sh\n"+body+"\n"), mode))
	must.NoError(t, os.Chmod(p, mode))
	return p
}

// rulesDir holds one file for each rule a plugin kind can add, beside a
// plugin every kind runs.
func rulesDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	// t.TempDir follows the umask, which can leave the directory group-writable.
	must.NoError(t, os.Chmod(dir, 0o755))
	writePlugin(t, dir, "good", "echo 1", 0o755)
	writePlugin(t, dir, "nomad", "echo 1", 0o755)
	writePlugin(t, dir, "groupw", "echo 1", 0o775)
	writePlugin(t, dir, "worldw", "echo 1", 0o757)
	writePlugin(t, dir, "noexec", "echo 1", 0o644)
	writePlugin(t, dir, ".hidden", "echo 1", 0o755)
	must.NoError(t, os.Symlink(filepath.Join(dir, "good"), filepath.Join(dir, "link")))
	return dir
}

func TestDiscover_Rules(t *testing.T) {
	ci.Parallel(t)
	dir := rulesDir(t)

	cases := []struct {
		name  string
		rules Rules
		ids   []string
		diags map[string]string
	}{
		{
			name: "no rules",
			ids:  []string{"good", "groupw", "nomad", "worldw"},
			diags: map[string]string{
				"noexec": ReasonNotExecutable,
			},
		},
		{
			name:  "reserved and writable",
			rules: Rules{Reserved: []string{"nomad", "vault"}, SkipWritable: true},
			ids:   []string{"good"},
			diags: map[string]string{
				"groupw": ReasonWritable,
				"nomad":  ReasonReservedID,
				"noexec": ReasonNotExecutable,
				"worldw": ReasonWritable,
			},
		},
		{
			name:  "owned by the agent's user",
			rules: Rules{CheckOwner: true},
			ids:   []string{"good", "groupw", "nomad", "worldw"},
			diags: map[string]string{
				"noexec": ReasonNotExecutable,
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cands, diags := Discover(dir, os.ReadDir, tc.rules)
			var ids []string
			for _, c := range cands {
				ids = append(ids, c.ID)
				must.Eq(t, filepath.Join(dir, c.ID), c.Path)
			}
			must.Eq(t, tc.ids, ids)
			got := map[string]string{}
			for _, d := range diags {
				got[d.ID] = d.Reason
			}
			must.Eq(t, tc.diags, got)
		})
	}
}

func TestLookup(t *testing.T) {
	ci.Parallel(t)
	dir := rulesDir(t)
	strict := Rules{Reserved: []string{"nomad"}, SkipWritable: true}

	cases := []struct {
		name  string
		dir   string
		id    string
		rules Rules
		found bool
	}{
		{name: "plugin", dir: dir, id: "good", rules: strict, found: true},
		{name: "missing", dir: dir, id: "gone", rules: strict},
		{name: "unset dir", id: "good", rules: strict},
		{name: "dot name", dir: dir, id: ".hidden", rules: strict},
		{name: "symlink", dir: dir, id: "link", rules: strict},
		{name: "not executable", dir: dir, id: "noexec", rules: strict},
		{name: "reserved", dir: dir, id: "nomad", rules: strict},
		{name: "reserved for another kind", dir: dir, id: "nomad", found: true},
		{name: "writable", dir: dir, id: "worldw", rules: strict},
		{name: "writable allowed", dir: dir, id: "worldw", found: true},
		{name: "path traversal", dir: filepath.Join(dir, "sub"), id: "../good", rules: strict},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, err := Lookup(tc.dir, tc.id, tc.rules)
			if !tc.found {
				must.ErrorIs(t, err, ErrNotFound)
				return
			}
			must.NoError(t, err)
			must.Eq(t, Candidate{ID: tc.id, Path: filepath.Join(tc.dir, tc.id)}, c)
		})
	}
}

// A plugin directory that group or others can write runs none of its plugins
// under SkipWritable, when it is listed or when a plugin is looked up.
func TestDiscover_UnsafeDir(t *testing.T) {
	ci.Parallel(t)
	dir := t.TempDir()
	writePlugin(t, dir, "good", "echo 1", 0o755)
	must.NoError(t, os.Chmod(dir, 0o775))
	strict := Rules{SkipWritable: true}

	cands, diags := Discover(dir, os.ReadDir, strict)
	must.SliceEmpty(t, cands)
	must.Eq(t, []Diagnostic{{ID: "-", Reason: ReasonUnsafeDir, Detail: "writable by group or others"}}, diags)
	_, err := Lookup(dir, "good", strict)
	must.ErrorIs(t, err, ErrNotFound)

	cands, _ = Discover(dir, os.ReadDir, Rules{})
	must.Len(t, 1, cands)
	_, err = Lookup(dir, "good", Rules{})
	must.NoError(t, err)
}

// ownedInfo stands in for the info of a file owned by another user, which a
// test that is not run as root cannot create.
type ownedInfo struct {
	fs.FileInfo
	mode fs.FileMode
	sys  any
}

// Mode returns the mode the test chose.
func (i ownedInfo) Mode() fs.FileMode { return i.mode }

// Sys returns the owner the test chose, or nil for an unknown owner.
func (i ownedInfo) Sys() any { return i.sys }

// Under CheckOwner only root and the agent's user may own a plugin or its
// directory, and one whose owner cannot be read is refused.
func TestRules_Owner(t *testing.T) {
	ci.Parallel(t)
	euid := uint32(os.Geteuid())

	cases := []struct {
		name    string
		sys     any
		trusted bool
	}{
		{name: "root", sys: &syscall.Stat_t{Uid: 0}, trusted: true},
		{name: "agent user", sys: &syscall.Stat_t{Uid: euid}, trusted: true},
		{name: "other user", sys: &syscall.Stat_t{Uid: euid + 1}},
		{name: "unknown owner", sys: nil},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			file := ownedInfo{mode: 0o755, sys: tc.sys}
			dir := ownedInfo{mode: fs.ModeDir | 0o755, sys: tc.sys}
			for _, r := range []Rules{{}, {CheckOwner: true}} {
				wantFile, wantDir := "", ""
				if r.CheckOwner && !tc.trusted {
					wantFile, wantDir = ReasonOwner, "not owned by root or the agent's user"
				}
				must.Eq(t, wantFile, r.check("p", file))
				must.Eq(t, wantDir, r.checkDir(dir))
			}
		})
	}
}

func TestParseVersion_Type(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name    string
		typ     string
		stdout  string
		version string
		err     error
	}{
		{name: "matching type", typ: "secrets", stdout: `{"type": "secrets", "version": "1.2.3"}`, version: "1.2.3"},
		{name: "v prefix kept", typ: "secrets", stdout: `{"type": "secrets", "version": "v1.0.0"}`, version: "v1.0.0"},
		{name: "prerelease and metadata", typ: "secrets", stdout: `{"type": "secrets", "version": "1.0.0-beta.1+meta"}`, version: "1.0.0-beta.1+meta"},
		{name: "extra field", typ: "secrets", stdout: `{"type": "secrets", "version": "1.0.0", "x": 1}`, version: "1.0.0"},
		{name: "no type", typ: "secrets", stdout: `{"version": "1.0.0"}`, err: ErrInvalidType},
		{name: "other type", typ: "secrets", stdout: `{"type": "host_volume", "version": "1.0.0"}`, err: ErrInvalidType},
		{name: "null type", typ: "secrets", stdout: `{"type": null, "version": "1.0.0"}`, err: ErrInvalidType},
		{name: "number type", typ: "secrets", stdout: `{"type": 1, "version": "1.0.0"}`, err: ErrInvalidType},
		{name: "no version", typ: "secrets", stdout: `{"type": "secrets"}`, err: ErrInvalidVersion},
		{name: "null version", typ: "secrets", stdout: `{"type": "secrets", "version": null}`, err: ErrInvalidVersion},
		{name: "number version", typ: "secrets", stdout: `{"type": "secrets", "version": 1}`, err: ErrInvalidOutput},
		{name: "trailing object", typ: "secrets", stdout: `{"type": "secrets", "version": "1.0.0"}{}`, err: ErrInvalidOutput},
		{name: "type ignored when not expected", stdout: `{"type": "anything", "version": "1.0.0"}`, version: "1.0.0"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v, err := ParseVersion([]byte(tc.stdout), tc.typ)
			if tc.err != nil {
				must.ErrorIs(t, err, tc.err)
				return
			}
			must.NoError(t, err)
			must.Eq(t, tc.version, v)
		})
	}
}

func TestRun_Dir(t *testing.T) {
	ci.Parallel(t)
	p := writePlugin(t, t.TempDir(), "p", "pwd", 0o755)

	res, err := Run(context.Background(), Command{Path: p, Dir: "/", Limits: Limits{Stdout: 64, Stderr: 64}})
	must.NoError(t, err)
	must.Eq(t, "/\n", string(res.Stdout))
}

func TestRun_StopSignal(t *testing.T) {
	ci.Parallel(t)
	p := writePlugin(t, t.TempDir(), "p", "trap 'echo term; exit 7' TERM\nsleep 30 &\nwait", 0o755)

	cases := []struct {
		name   string
		stop   syscall.Signal
		stdout string
		err    string
	}{
		{name: "default kills", err: "signal: killed"},
		{name: "terminate", stop: syscall.SIGTERM, stdout: "term\n", err: "exit status 7"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
			defer cancel()
			res, err := Run(ctx, Command{Path: p, Stop: tc.stop, Limits: Limits{Stdout: 64, Stderr: 64}})
			must.EqError(t, err, tc.err)
			must.Eq(t, tc.stdout, string(res.Stdout))
		})
	}
}

func TestRun_DiscardStderr(t *testing.T) {
	ci.Parallel(t)
	p := writePlugin(t, t.TempDir(), "p", "head -c 1048576 /dev/zero >&2\necho ok", 0o755)

	cases := []struct {
		name     string
		discard  bool
		overflow bool
	}{
		{name: "limited", overflow: true},
		{name: "discarded", discard: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			limits := Limits{Stdout: 64, Stderr: 8, DiscardStderr: tc.discard}
			res, err := Run(context.Background(), Command{Path: p, Env: []string{"PATH=/usr/bin:/bin"}, Limits: limits})
			must.Eq(t, tc.overflow, res.Overflow)
			if tc.overflow {
				return
			}
			must.NoError(t, err)
			must.Eq(t, "ok\n", string(res.Stdout))
			must.SliceEmpty(t, res.Stderr)
		})
	}
}
