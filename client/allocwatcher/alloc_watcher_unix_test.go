// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

//go:build !windows

package allocwatcher

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/open-wander/wander/ci"
	ctestutil "github.com/open-wander/wander/client/testutil"
	"github.com/open-wander/wander/helper/testlog"
	"github.com/shoenig/test/must"
)

// TestPrevAlloc_StreamAllocDir_Ok asserts that streaming a tar to an alloc dir
// works.
func TestPrevAlloc_StreamAllocDir_Ok(t *testing.T) {
	ci.Parallel(t)
	ctestutil.RequireRoot(t)

	dir := t.TempDir()

	// Create foo/
	fooDir := filepath.Join(dir, "foo")
	if err := os.Mkdir(fooDir, 0777); err != nil {
		t.Fatalf("err: %v", err)
	}

	// Change ownership of foo/ to test #3702 (any non-root user is fine)
	const uid, gid = 1, 1
	if err := os.Chown(fooDir, uid, gid); err != nil {
		t.Fatalf("err : %v", err)
	}

	dirInfo, err := os.Stat(fooDir)
	if err != nil {
		t.Fatalf("err: %v", err)
	}

	// Create foo/bar
	f, err := os.Create(filepath.Join(fooDir, "bar"))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if _, err := f.WriteString("123"); err != nil {
		t.Fatalf("err: %v", err)
	}
	if err := f.Chmod(0644); err != nil {
		t.Fatalf("err: %v", err)
	}
	fInfo, err := f.Stat()
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	f.Close()

	// Create foo/baz -> bar symlink
	if err := os.Symlink("bar", filepath.Join(dir, "foo", "baz")); err != nil {
		t.Fatalf("err: %v", err)
	}
	linkInfo, err := os.Lstat(filepath.Join(dir, "foo", "baz"))
	if err != nil {
		t.Fatalf("err: %v", err)
	}

	buf := new(bytes.Buffer)
	tw := tar.NewWriter(buf)

	walkFn := func(path string, fileInfo os.FileInfo, err error) error {
		// filepath.Walk passes in an error
		if err != nil {
			return fmt.Errorf("error from filepath.Walk(): %s", err)
		}
		// Include the path of the file name relative to the alloc dir
		// so that we can put the files in the right directories
		link := ""
		if fileInfo.Mode()&os.ModeSymlink != 0 {
			target, err := os.Readlink(path)
			if err != nil {
				return fmt.Errorf("error reading symlink: %v", err)
			}
			link = target
		}
		hdr, err := tar.FileInfoHeader(fileInfo, link)
		if err != nil {
			return fmt.Errorf("error creating file header: %v", err)
		}
		hdr.Name = fileInfo.Name()
		tw.WriteHeader(hdr)

		// If it's a directory or symlink we just write the header into the tar
		if fileInfo.IsDir() || (fileInfo.Mode()&os.ModeSymlink != 0) {
			return nil
		}

		// Write the file into the archive
		file, err := os.Open(path)
		if err != nil {
			return err
		}
		defer file.Close()

		if _, err := io.Copy(tw, file); err != nil {
			return err
		}

		return nil
	}

	if err := filepath.Walk(dir, walkFn); err != nil {
		t.Fatalf("err: %v", err)
	}
	tw.Close()

	dir1 := t.TempDir()

	rc := io.NopCloser(buf)
	prevAlloc := &remotePrevAlloc{logger: testlog.HCLogger(t)}
	if err := prevAlloc.streamAllocDir(context.Background(), rc, dir1); err != nil {
		t.Fatalf("err: %v", err)
	}

	// Ensure foo is present
	fi, err := os.Stat(filepath.Join(dir1, "foo"))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if fi.Mode() != dirInfo.Mode() {
		t.Fatalf("mode: %v", fi.Mode())
	}
	stat := fi.Sys().(*syscall.Stat_t)
	if stat.Uid != uid || stat.Gid != gid {
		t.Fatalf("foo/ has incorrect ownership: expected %d:%d found %d:%d",
			uid, gid, stat.Uid, stat.Gid)
	}

	fi1, err := os.Stat(filepath.Join(dir1, "bar"))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if fi1.Mode() != fInfo.Mode() {
		t.Fatalf("mode: %v", fi1.Mode())
	}

	fi2, err := os.Lstat(filepath.Join(dir1, "baz"))
	if err != nil {
		t.Fatalf("err: %v", err)
	}
	if fi2.Mode() != linkInfo.Mode() {
		t.Fatalf("mode: %v", fi2.Mode())
	}
}

// buildTestTar returns a tar stream holding the given headers. Regular files
// get the content "pwned".
func buildTestTar(t *testing.T, hdrs ...tar.Header) io.ReadCloser {
	t.Helper()
	buf := new(bytes.Buffer)
	tw := tar.NewWriter(buf)
	for i := range hdrs {
		hdr := hdrs[i]
		body := ""
		if hdr.Typeflag == tar.TypeReg {
			body = "pwned"
			hdr.Size = int64(len(body))
		}
		if err := tw.WriteHeader(&hdr); err != nil {
			t.Fatalf("error writing header %q: %v", hdr.Name, err)
		}
		if body != "" {
			if _, err := tw.Write([]byte(body)); err != nil {
				t.Fatalf("error writing body %q: %v", hdr.Name, err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatalf("error closing tar: %v", err)
	}
	return io.NopCloser(buf)
}

func entries(t *testing.T, dir string) []string {
	t.Helper()
	des, err := os.ReadDir(dir)
	must.NoError(t, err)
	names := make([]string, 0, len(des))
	for _, de := range des {
		names = append(names, de.Name())
	}
	return names
}

// TestPrevAlloc_StreamAllocDir_PathEscape asserts that a snapshot sent by
// another client node cannot write outside of the destination directory,
// neither through names that leave it nor through a symlink that points out of
// it.
func TestPrevAlloc_StreamAllocDir_PathEscape(t *testing.T) {
	ci.Parallel(t)

	cases := []struct {
		name string
		// hdrs builds the tar entries; outside is a directory next to dest.
		hdrs func(outside string) []tar.Header
		// escaped is the path that must not exist after streaming.
		escaped func(outside, parent string) string
	}{
		{
			name: "parent traversal file",
			hdrs: func(outside string) []tar.Header {
				return []tar.Header{{Name: "../escape", Mode: 0o644, Typeflag: tar.TypeReg}}
			},
			escaped: func(outside, parent string) string { return filepath.Join(parent, "escape") },
		},
		{
			name: "nested parent traversal file",
			hdrs: func(outside string) []tar.Header {
				return []tar.Header{{Name: "a/../../escape", Mode: 0o644, Typeflag: tar.TypeReg}}
			},
			escaped: func(outside, parent string) string { return filepath.Join(parent, "escape") },
		},
		{
			name: "absolute file",
			hdrs: func(outside string) []tar.Header {
				return []tar.Header{{Name: filepath.Join(outside, "abs"), Mode: 0o644, Typeflag: tar.TypeReg}}
			},
			escaped: func(outside, parent string) string { return filepath.Join(outside, "abs") },
		},
		{
			name: "parent traversal directory",
			hdrs: func(outside string) []tar.Header {
				return []tar.Header{{Name: "../escapedir/", Mode: 0o755, Typeflag: tar.TypeDir}}
			},
			escaped: func(outside, parent string) string { return filepath.Join(parent, "escapedir") },
		},
		{
			name: "parent traversal symlink",
			hdrs: func(outside string) []tar.Header {
				return []tar.Header{{Name: "../escapelink", Linkname: "x", Typeflag: tar.TypeSymlink}}
			},
			escaped: func(outside, parent string) string { return filepath.Join(parent, "escapelink") },
		},
		{
			name: "write through symlink to outside directory",
			hdrs: func(outside string) []tar.Header {
				return []tar.Header{
					{Name: "x", Linkname: outside, Typeflag: tar.TypeSymlink},
					{Name: "x/pwn", Mode: 0o644, Typeflag: tar.TypeReg},
				}
			},
			escaped: func(outside, parent string) string { return filepath.Join(outside, "pwn") },
		},
		{
			name: "mkdir through symlink to outside directory",
			hdrs: func(outside string) []tar.Header {
				return []tar.Header{
					{Name: "x", Linkname: outside, Typeflag: tar.TypeSymlink},
					{Name: "x/sub/", Mode: 0o755, Typeflag: tar.TypeDir},
				}
			},
			escaped: func(outside, parent string) string { return filepath.Join(outside, "sub") },
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ci.Parallel(t)

			parent := t.TempDir()
			dest := filepath.Join(parent, "dest")
			outside := filepath.Join(parent, "outside")
			must.NoError(t, os.Mkdir(dest, 0o755))
			must.NoError(t, os.Mkdir(outside, 0o755))

			prevAlloc := &remotePrevAlloc{
				logger:      testlog.HCLogger(t),
				allocID:     "123",
				prevAllocID: "abc",
				migrate:     true,
			}
			rc := buildTestTar(t, tc.hdrs(outside)...)
			err := prevAlloc.streamAllocDir(context.Background(), rc, dest)
			must.Error(t, err)

			_, statErr := os.Lstat(tc.escaped(outside, parent))
			must.True(t, errors.Is(statErr, fs.ErrNotExist), must.Sprintf("escaped path exists: %v", statErr))
			must.SliceEmpty(t, entries(t, outside))
			// Only the dest and outside directories may exist next to each other.
			must.SliceContainsAll(t, []string{"dest", "outside"}, entries(t, parent))
			must.Len(t, 2, entries(t, parent))
		})
	}
}

// TestPrevAlloc_StreamAllocDir_Modes asserts that only the permission bits of
// the snapshot are applied and that symlinks with targets outside of the
// destination are still restored (they are never followed for writes).
func TestPrevAlloc_StreamAllocDir_Modes(t *testing.T) {
	ci.Parallel(t)

	dest := t.TempDir()
	prevAlloc := &remotePrevAlloc{
		logger:      testlog.HCLogger(t),
		allocID:     "123",
		prevAllocID: "abc",
		migrate:     true,
	}
	rc := buildTestTar(t,
		tar.Header{Name: "dir/", Mode: 0o755, Typeflag: tar.TypeDir},
		tar.Header{Name: "dir/file", Mode: 0o4755, Typeflag: tar.TypeReg},
		tar.Header{Name: "dir/abs", Linkname: "/etc/hosts", Typeflag: tar.TypeSymlink},
	)
	must.NoError(t, prevAlloc.streamAllocDir(context.Background(), rc, dest))

	fi, err := os.Stat(filepath.Join(dest, "dir", "file"))
	must.NoError(t, err)
	must.Eq(t, os.FileMode(0o755), fi.Mode())

	target, err := os.Readlink(filepath.Join(dest, "dir", "abs"))
	must.NoError(t, err)
	must.Eq(t, "/etc/hosts", target)
}
