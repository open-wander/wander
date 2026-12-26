// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package hostvolume

import (
	"os"
	"path/filepath"
	"slices"

	hvstate "github.com/open-wander/wander/client/hostvolume/state"
)

// within reports whether p is the directory dir or lies below it. When it
// does, child is the entry of dir that holds p, or "" when p is dir itself.
// Directories are compared by file identity, so a symlink or a
// case-insensitive file system cannot hide the relation. A path that cannot
// be inspected is reported as not within.
func within(dir, p string) (child string, ok bool) {
	di, err := os.Stat(dir)
	if err != nil {
		return "", false
	}
	cur, err := filepath.EvalSymlinks(p)
	if err != nil {
		return "", false
	}
	for {
		if fi, err := os.Stat(cur); err == nil && os.SameFile(fi, di) {
			return child, true
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return "", false
		}
		child, cur = cur, parent
	}
}

// sameFile reports whether a and b name the same existing file.
func sameFile(a, b string) bool {
	ai, err := os.Stat(a)
	if err != nil {
		return false
	}
	bi, err := os.Stat(b)
	return err == nil && os.SameFile(ai, bi)
}

// registerAllowed reports whether the operator's list of directories, if any,
// covers path p.
func (m *Manager) registerAllowed(p string) bool {
	if len(m.cfg.RegisterAllowedPaths) == 0 {
		return true
	}
	return slices.ContainsFunc(m.cfg.RegisterAllowedPaths, func(dir string) bool {
		_, ok := within(dir, p)
		return ok
	})
}

// registeredOverlap returns why path p cannot be registered as volume id, or
// "" when it can. Deleting a plugin volume removes its directory, so a
// registered path must not be the managed volumes directory, lie inside
// another volume's directory under it, or lie inside a plugin volume's path.
// The volume's own directory under the managed directory stays allowed.
func (m *Manager) registeredOverlap(id, p string) string {
	if m.cfg.Ops != nil && m.cfg.Ops.VolumesDir != "" {
		dir := m.cfg.Ops.VolumesDir
		// sameFile is false for the managed directory itself (child "").
		if child, ok := within(dir, p); ok && !sameFile(child, filepath.Join(dir, id)) {
			return "path is the managed volumes directory or inside another volume's directory"
		}
	}
	for _, vp := range m.pathsOf(hvstate.KindPlugin, id) {
		if _, ok := within(vp, p); ok {
			return "path is inside another volume's directory"
		}
	}
	return ""
}

// registeredInside reports whether a registered volume other than id lies
// at or under path p. Earlier versions accepted such registrations, so a
// delete or built-in create checks for them before touching p.
func (m *Manager) registeredInside(id, p string) bool {
	for _, rp := range m.pathsOf(hvstate.KindRegistered, id) {
		if _, ok := within(p, rp); ok {
			return true
		}
	}
	return false
}

// pathsOf returns the paths of this node's volumes of the given kind, except
// volume id. The file system is inspected after the lock is released.
func (m *Manager) pathsOf(kind hvstate.Kind, exceptID string) []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []string
	for vid, e := range m.entries {
		if vid != exceptID && e.rec.Kind == kind && e.rec.NodeID == m.cfg.NodeID && e.rec.Path != "" {
			out = append(out, e.rec.Path)
		}
	}
	return out
}
