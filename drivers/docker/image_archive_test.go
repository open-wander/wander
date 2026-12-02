// Copyright (c) Open Wander contributors.
// SPDX-License-Identifier: MPL-2.0

package docker

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/open-wander/wander/ci"
	"github.com/shoenig/test/must"
)

func TestOpenImageArchive(t *testing.T) {
	ci.Parallel(t)

	outside := t.TempDir()
	must.NoError(t, os.WriteFile(filepath.Join(outside, "secret"), []byte("outside"), 0o600))

	local := t.TempDir()
	must.NoError(t, os.WriteFile(filepath.Join(local, "image.tar"), []byte("image"), 0o600))
	must.NoError(t, os.MkdirAll(filepath.Join(local, "images"), 0o700))
	must.NoError(t, os.WriteFile(filepath.Join(local, "images", "nested.tar"), []byte("nested"), 0o600))

	read := func(t *testing.T, name string) (string, error) {
		f, err := openImageArchive(local, name)
		if err != nil {
			return "", err
		}
		defer f.Close()
		b, err := io.ReadAll(f)
		must.NoError(t, err)
		return string(b), nil
	}

	t.Run("archive in local", func(t *testing.T) {
		got, err := read(t, "image.tar")
		must.NoError(t, err)
		must.Eq(t, "image", got)
	})

	t.Run("archive in a subdirectory of local", func(t *testing.T) {
		got, err := read(t, "images/nested.tar")
		must.NoError(t, err)
		must.Eq(t, "nested", got)
	})

	t.Run("relative path out of local", func(t *testing.T) {
		rel, err := filepath.Rel(local, filepath.Join(outside, "secret"))
		must.NoError(t, err)
		_, err = read(t, rel)
		must.Error(t, err)
	})

	t.Run("absolute path", func(t *testing.T) {
		_, err := read(t, filepath.Join(outside, "secret"))
		must.Error(t, err)
	})

	t.Run("symlink out of local", func(t *testing.T) {
		if runtime.GOOS == "windows" {
			t.Skip("symlinks need extra privileges on Windows")
		}
		must.NoError(t, os.Symlink(filepath.Join(outside, "secret"), filepath.Join(local, "link.tar")))
		_, err := read(t, "link.tar")
		must.Error(t, err)
	})
}
