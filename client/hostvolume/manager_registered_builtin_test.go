// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package hostvolume

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/shoenig/test/must"

	hvstate "github.com/open-wander/wander/client/hostvolume/state"
)

// A registered volume is external storage even when its path sits inside the
// managed root under the name the built-in plugin would use for the same
// volume ID. Delete, Deregister and a built-in create must leave the
// directory and its contents alone.
func TestManager_RegisteredUnderManagedRootIsNeverRemoved(t *testing.T) {
	if !BuiltinSupported() {
		t.Skip("built-in plugin is not supported here")
	}

	setup := func(t *testing.T) (*mgrEnv, *Manager, string) {
		e := newMgrEnv(t)
		dir := filepath.Join(e.volumes, "vol-r")
		must.NoError(t, os.Mkdir(dir, 0o700))
		must.NoError(t, os.WriteFile(filepath.Join(dir, "marker"), []byte("keep"), 0o600))
		m := e.manager()
		_, err := m.AddRegistered(ctx5(t), e.regReq("vol-r", "reg", dir))
		must.NoError(t, err)
		return e, m, dir
	}
	kept := func(t *testing.T, dir string) {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(dir, "marker"))
		must.NoError(t, err)
		must.Eq(t, "keep", string(b))
	}

	t.Run("delete is refused", func(t *testing.T) {
		e, m, dir := setup(t)
		err := m.Delete(ctx5(t), delReq("vol-r"))
		must.True(t, errors.Is(err, ErrRegisteredVolume))
		kept(t, dir)
		must.Eq(t, hvstate.KindRegistered, e.stored("vol-r").Kind)
	})

	t.Run("deregister drops the record only", func(t *testing.T) {
		e, m, dir := setup(t)
		must.NoError(t, m.Deregister(ctx5(t), delReq("vol-r")))
		must.Nil(t, e.stored("vol-r"))
		kept(t, dir)
	})

	t.Run("built-in create over it is rejected", func(t *testing.T) {
		e, m, dir := setup(t)
		req := e.req("vol-r", "reg")
		req.Parameters = nil
		_, err := m.Create(ctx5(t), BuiltinMkdirID, req)
		asOpError(t, err, OperationCreate, ReasonInvalidInput)
		kept(t, dir)
		must.Eq(t, hvstate.KindRegistered, e.stored("vol-r").Kind)
	})
}

// A registered volume takes the same per-volume lock as a plugin volume: an
// operation on its ID waits while another holder has the lock, and changes
// nothing until the lock is released.
func TestManager_RegisteredVolumeUsesVolumeLock(t *testing.T) {
	ops := map[string]func(m *Manager, e *mgrEnv, dir string) error{
		"delete": func(m *Manager, _ *mgrEnv, _ string) error {
			return m.Delete(ctx5(t), delReq("vol-r"))
		},
		"deregister": func(m *Manager, _ *mgrEnv, _ string) error {
			return m.Deregister(ctx5(t), delReq("vol-r"))
		},
		"register again": func(m *Manager, e *mgrEnv, dir string) error {
			_, err := m.AddRegistered(ctx5(t), e.regReq("vol-r", "reg", dir))
			return err
		},
		"plugin create": func(m *Manager, e *mgrEnv, _ string) error {
			_, err := m.Create(ctx5(t), "plug", e.req("vol-r", "reg"))
			return err
		},
	}
	for name, run := range ops {
		t.Run(name, func(t *testing.T) {
			e := newMgrEnv(t)
			e.installPlugin()
			dir := t.TempDir()
			m := e.manager()
			_, err := m.AddRegistered(ctx5(t), e.regReq("vol-r", "reg", dir))
			must.NoError(t, err)

			must.NoError(t, m.locks.acquire(ctx5(t), "vol-r"))
			done := make(chan error, 1)
			go func(run func(*Manager, *mgrEnv, string) error) { done <- run(m, e, dir) }(run)
			eventually(t, func() bool { return m.locks.refs("vol-r") == 2 }, 5*time.Second)
			select {
			case err := <-done:
				t.Fatalf("operation finished while the volume lock was held: %v", err)
			case <-time.After(50 * time.Millisecond):
			}
			must.Eq(t, hvstate.KindRegistered, e.stored("vol-r").Kind)

			m.locks.release("vol-r")
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Fatal("operation did not finish after the lock was released")
			}
			must.Eq(t, 0, e.lines("creates"))
			must.Eq(t, 0, e.lines("deletes"))
		})
	}
}
