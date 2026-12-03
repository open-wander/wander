// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package hostvolume

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/shoenig/test/must"
)

// A registered path must not lie where deleting another volume would remove
// it: the managed volumes directory itself, another volume's directory under
// it, or the path of a plugin volume. Registering the volume's own directory
// stays allowed (TestManager_RegisteredUnderManagedRootIsNeverRemoved).
func TestManager_AddRegisteredRefusesOverlap(t *testing.T) {
	e := newMgrEnv(t)
	e.installPlugin()
	m := e.manager()
	_, err := m.Create(ctx5(t), "plug", e.req("vol-b", "bname"))
	must.NoError(t, err)
	volB := filepath.Join(e.volumes, "vol-b")
	must.NoError(t, os.Mkdir(filepath.Join(volB, "sub"), 0o700))

	// A plugin volume outside the managed directory.
	ext := t.TempDir()
	must.NoError(t, func() error { r := e.pluginRec("vol-x", "xname"); r.Path = ext; return e.store.Store.PutHostVolume(r) }())
	m = e.manager()

	// A directory under the managed directory that no record owns, such as
	// one left behind by an earlier volume.
	stray := filepath.Join(e.volumes, "vol-stray")
	must.NoError(t, os.Mkdir(stray, 0o700))

	link := filepath.Join(t.TempDir(), "link")
	must.NoError(t, os.Symlink(volB, link))

	cases := map[string]string{
		"managed directory":         e.volumes,
		"another volume directory":  volB,
		"inside another volume":     filepath.Join(volB, "sub"),
		"symlink to another volume": link,
		"inside an external volume": ext,
		"unowned managed directory": stray,
	}
	// A case-insensitive file system reaches vol-b under another spelling.
	if fi, err := os.Stat(filepath.Join(e.volumes, "VOL-B")); err == nil && fi.IsDir() {
		cases["other case of another volume"] = filepath.Join(e.volumes, "VOL-B")
	}
	for name, p := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := m.AddRegistered(ctx5(t), e.regReq("vol-a", "aname", p))
			asOpError(t, err, "register", ReasonInvalidPath)
			must.Nil(t, e.stored("vol-a"))
		})
	}

	t.Run("unrelated path is accepted", func(t *testing.T) {
		_, err := m.AddRegistered(ctx5(t), e.regReq("vol-ok", "okname", t.TempDir()))
		must.NoError(t, err)
	})
}

// A registration stored by an earlier version may already lie inside another
// volume. Deleting that volume, or creating a built-in volume over it, is
// refused and the registered data is kept.
func TestManager_RegisteredInsideVolumeBlocksDelete(t *testing.T) {
	keep := func(t *testing.T, dir string) {
		t.Helper()
		must.NoError(t, os.MkdirAll(dir, 0o700))
		must.NoError(t, os.WriteFile(filepath.Join(dir, "marker"), []byte("keep"), 0o600))
	}
	kept := func(t *testing.T, dir string) {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(dir, "marker"))
		must.NoError(t, err)
		must.Eq(t, "keep", string(b))
	}

	t.Run("plugin delete", func(t *testing.T) {
		e := newMgrEnv(t)
		e.installPlugin()
		m := e.manager()
		_, err := m.Create(ctx5(t), "plug", e.req("vol-b", "bname"))
		must.NoError(t, err)
		inner := filepath.Join(e.volumes, "vol-b", "data")
		keep(t, inner)
		e.seed(e.registeredRec("vol-a", "aname", inner))
		m = e.manager()
		deletes := e.lines("deletes")

		err = m.Delete(ctx5(t), delReq("vol-b"))
		asOpError(t, err, OperationDelete, ReasonInvalidPath)
		kept(t, inner)
		must.Eq(t, deletes, e.lines("deletes"))
		must.NotNil(t, e.stored("vol-b"))
		must.False(t, m.tombstoned("vol-b"))
	})

	if !BuiltinSupported() {
		return
	}

	t.Run("built-in delete", func(t *testing.T) {
		e := newMgrEnv(t)
		m := e.manager()
		req := e.req("vol-b", "bname")
		req.Parameters = nil
		_, err := m.Create(ctx5(t), BuiltinMkdirID, req)
		must.NoError(t, err)
		inner := filepath.Join(e.volumes, "vol-b")
		keep(t, inner)
		e.seed(e.registeredRec("vol-a", "aname", inner))
		m = e.manager()

		err = m.Delete(ctx5(t), delReq("vol-b"))
		asOpError(t, err, OperationDelete, ReasonInvalidPath)
		kept(t, inner)
		must.NotNil(t, e.stored("vol-b"))
	})

	t.Run("built-in create", func(t *testing.T) {
		e := newMgrEnv(t)
		inner := filepath.Join(e.volumes, "vol-b")
		keep(t, inner)
		e.seed(e.registeredRec("vol-a", "aname", inner))
		m := e.manager()

		req := e.req("vol-b", "bname")
		req.Parameters = nil
		_, err := m.Create(ctx5(t), BuiltinMkdirID, req)
		asOpError(t, err, OperationCreate, ReasonInvalidPath)
		must.Nil(t, e.stored("vol-b"))
		kept(t, inner)
	})
}

// within compares directories by identity and names the entry that holds
// the path.
func TestWithin(t *testing.T) {
	root := t.TempDir()
	a := filepath.Join(root, "a")
	must.NoError(t, os.MkdirAll(filepath.Join(a, "x", "y"), 0o700))
	outside := t.TempDir()

	child, ok := within(root, root)
	must.True(t, ok)
	must.Eq(t, "", child)

	child, ok = within(root, filepath.Join(a, "x", "y"))
	must.True(t, ok)
	must.True(t, sameFile(child, a))

	_, ok = within(root, outside)
	must.False(t, ok)
	_, ok = within(filepath.Join(root, "missing"), a)
	must.False(t, ok)
	_, ok = within(root, filepath.Join(root, "missing"))
	must.False(t, ok)
	// A sibling sharing a name prefix is not inside.
	must.NoError(t, os.Mkdir(root+"-sibling", 0o700))
	t.Cleanup(func() { _ = os.Remove(root + "-sibling") })
	_, ok = within(root, root+"-sibling")
	must.False(t, ok)
}
