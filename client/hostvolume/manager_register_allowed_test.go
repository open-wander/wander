// SPDX-License-Identifier: MPL-2.0

//go:build !windows

package hostvolume

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/shoenig/test/must"
)

func TestManager_AddRegisteredAllowedPaths(t *testing.T) {
	allowed := t.TempDir()
	other := t.TempDir()
	inside := filepath.Join(allowed, "data")
	sibling := allowed + "-sibling"
	link := filepath.Join(allowed, "link")
	must.NoError(t, os.Mkdir(inside, 0o700))
	must.NoError(t, os.Mkdir(sibling, 0o700))
	t.Cleanup(func() { _ = os.RemoveAll(sibling) })
	must.NoError(t, os.Symlink(other, link))

	cases := []struct {
		name    string
		allowed []string
		path    string
		refused bool
	}{
		{name: "unset accepts any path", path: other},
		{name: "the listed directory", allowed: []string{allowed}, path: allowed},
		{name: "below a listed directory", allowed: []string{"/nowhere", allowed}, path: inside},
		{name: "outside", allowed: []string{allowed}, path: other, refused: true},
		{name: "sibling sharing the prefix", allowed: []string{allowed}, path: sibling, refused: true},
		{name: "link leading outside", allowed: []string{allowed}, path: link, refused: true},
		{name: "listed directory missing", allowed: []string{"/nowhere"}, path: inside, refused: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			e := newMgrEnv(t)
			m := e.manager(func(c *ManagerConfig) { c.RegisterAllowedPaths = tc.allowed })
			_, err := m.AddRegistered(ctx5(t), e.regReq("vol-a", "aname", tc.path))
			if tc.refused {
				asOpError(t, err, "register", ReasonInvalidPath)
				must.Nil(t, e.stored("vol-a"))
				return
			}
			must.NoError(t, err)
		})
	}
}
