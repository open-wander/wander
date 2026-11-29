// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package hostvolume

import (
	"sync"
	"testing"

	"github.com/shoenig/test/must"
)

// A repeat of a delete, as a new leader sends it after a lost reply, succeeds
// and does not run the plugin again.
func TestManager_DeleteRepeatRunsPluginOnce(t *testing.T) {
	e := newMgrEnv(t)
	e.installPlugin()
	m := e.manager()
	_, err := m.Create(ctx5(t), "plug", e.req("vol-a", "data"))
	must.NoError(t, err)

	must.NoError(t, m.Delete(ctx5(t), delReq("vol-a")))
	must.Eq(t, 1, e.lines("deletes"))
	must.NotNil(t, e.tombstone("vol-a"))

	for range 3 {
		must.NoError(t, m.Delete(ctx5(t), delReq("vol-a")))
	}
	must.Eq(t, 1, e.lines("deletes"), must.Sprint("the plugin ran again"))

	// The answer survives a client restart.
	m2 := e.manager()
	must.NoError(t, m2.Delete(ctx5(t), delReq("vol-a")))
	must.Eq(t, 1, e.lines("deletes"))
}

// Deletes that reach the client together, from two leaders or a retry racing
// its original, run the plugin once and all succeed.
func TestManager_ConcurrentDeletesRunPluginOnce(t *testing.T) {
	e := newMgrEnv(t)
	e.installPlugin()
	m := e.manager()
	_, err := m.Create(ctx5(t), "plug", e.req("vol-a", "data"))
	must.NoError(t, err)

	const callers = 8
	start := make(chan struct{})
	errs := make([]error, callers)
	var wg sync.WaitGroup
	for i := range callers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			errs[i] = m.Delete(ctx5(t), delReq("vol-a"))
		}()
	}
	close(start)
	wg.Wait()

	for _, err := range errs {
		must.NoError(t, err)
	}
	must.Eq(t, 1, e.lines("deletes"), must.Sprint("the plugin ran more than once"))
	must.Nil(t, e.stored("vol-a"))
	must.NotNil(t, e.tombstone("vol-a"))
}

// A delete the plugin did not finish is run again by the retry, because the
// record is kept until the plugin succeeds. Exactly-once is not possible across
// a client crash between the plugin and the removal of the record, so the
// plugin delete must be idempotent. After success a further repeat runs nothing.
func TestManager_DeleteRetryAfterPluginFailure(t *testing.T) {
	e := newMgrEnv(t)
	e.installPlugin()
	m := e.manager()
	_, err := m.Create(ctx5(t), "plug", e.req("vol-a", "data"))
	must.NoError(t, err)

	e.flag("faildelete", true)
	must.Error(t, m.Delete(ctx5(t), delReq("vol-a")))
	must.NotNil(t, e.stored("vol-a"), must.Sprint("the record stays until the plugin succeeds"))
	must.Eq(t, 1, e.lines("deletes"))

	e.flag("faildelete", false)
	must.NoError(t, m.Delete(ctx5(t), delReq("vol-a")))
	must.Eq(t, 2, e.lines("deletes"))
	must.Nil(t, e.stored("vol-a"))

	must.NoError(t, m.Delete(ctx5(t), delReq("vol-a")))
	must.Eq(t, 2, e.lines("deletes"))
}
