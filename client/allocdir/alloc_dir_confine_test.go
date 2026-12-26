// SPDX-License-Identifier: MPL-2.0

package allocdir

import (
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/open-wander/wander/ci"
	"github.com/open-wander/wander/helper/testlog"
	"github.com/shoenig/test/must"
)

func newConfineTestDir(t *testing.T) (*AllocDir, *TaskDir) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("creating symlinks needs extra privileges on Windows")
	}
	d := NewAllocDir(testlog.HCLogger(t), t.TempDir(), "test")
	must.NoError(t, d.Build())
	t.Cleanup(func() { _ = d.Destroy() })
	td := d.NewTaskDir(t1.Name)
	must.NoError(t, td.Build(false, nil))
	return d, td
}

// A task can replace a path with a symlink while the client is reading it, so
// no amount of switching may make a call return anything from outside.
func TestAllocDir_SymlinkSwapStaysInside(t *testing.T) {
	ci.Parallel(t)

	const inside, outside = "in", "outside-content"

	// flip atomically switches name between two prepared entries.
	flip := func(t *testing.T, name, a, b string) (stop func()) {
		done := make(chan struct{})
		finished := make(chan struct{})
		go func() {
			defer close(finished)
			tmp := name + ".tmp"
			for i := 0; ; i++ {
				select {
				case <-done:
					return
				default:
				}
				target := a
				if i%2 == 0 {
					target = b
				}
				_ = os.Symlink(target, tmp)
				_ = os.Rename(tmp, name)
			}
		}()
		return func() { close(done); <-finished }
	}

	d, td := newConfineTestDir(t)

	host := t.TempDir()
	must.NoError(t, os.WriteFile(filepath.Join(host, "file"), []byte(outside), 0o600))
	must.NoError(t, os.WriteFile(filepath.Join(host, "host-only"), []byte(outside), 0o600))

	realDir := filepath.Join(td.LocalDir, "real")
	must.NoError(t, os.Mkdir(realDir, 0o700))
	must.NoError(t, os.WriteFile(filepath.Join(realDir, "file"), []byte(inside), 0o600))

	name := filepath.Join(td.LocalDir, "x")
	must.NoError(t, os.Symlink("real", name))
	stop := flip(t, name, "real", host)
	defer stop()

	dir := filepath.Join(t1.Name, TaskLocal, "x")
	file := filepath.Join(dir, "file")

	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if r, err := d.ReadAt(file, 0); err == nil {
			b, err := io.ReadAll(r)
			must.NoError(t, err)
			must.NoError(t, r.Close())
			must.Eq(t, inside, string(b), must.Sprint("ReadAt left the alloc dir"))
		}
		if info, err := d.Stat(file); err == nil {
			must.Eq(t, int64(len(inside)), info.Size, must.Sprint("Stat left the alloc dir"))
		}
		if files, err := d.List(dir); err == nil {
			for _, f := range files {
				must.NotEq(t, "host-only", f.Name, must.Sprint("List left the alloc dir"))
			}
		}
	}
}

// Links a task makes within the alloc dir keep working, including absolute
// ones, which tasks without filesystem isolation create from host paths.
func TestAllocDir_SymlinksWithinAllocDir(t *testing.T) {
	ci.Parallel(t)
	d, td := newConfineTestDir(t)

	must.NoError(t, os.Mkdir(filepath.Join(td.LocalDir, "real"), 0o700))
	must.NoError(t, os.WriteFile(filepath.Join(td.LocalDir, "real", "file"), []byte("in"), 0o600))
	must.NoError(t, os.Symlink(filepath.Join(td.LocalDir, "real"), filepath.Join(td.LocalDir, "abs")))
	must.NoError(t, os.Symlink(filepath.Join("..", "..", SharedAllocName), filepath.Join(td.LocalDir, "up")))
	must.NoError(t, os.Symlink("nowhere", filepath.Join(td.LocalDir, "dangling")))

	for _, dir := range []string{"real", "abs"} {
		t.Run(dir, func(t *testing.T) {
			path := filepath.Join(t1.Name, TaskLocal, dir, "file")

			r, err := d.ReadAt(path, 1)
			must.NoError(t, err)
			b, err := io.ReadAll(r)
			must.NoError(t, err)
			must.NoError(t, r.Close())
			must.Eq(t, "n", string(b))

			info, err := d.Stat(path)
			must.NoError(t, err)
			must.Eq(t, "file", info.Name)
			must.Eq(t, "text/plain; charset=utf-8", info.ContentType)

			files, err := d.List(filepath.Dir(path))
			must.NoError(t, err)
			must.Len(t, 1, files)
		})
	}

	// A link is reported under the name it was asked for.
	info, err := d.Stat(filepath.Join(t1.Name, TaskLocal, "abs"))
	must.NoError(t, err)
	must.Eq(t, "abs", info.Name)
	must.True(t, info.IsDir)

	_, err = d.List(filepath.Join(t1.Name, TaskLocal, "up"))
	must.NoError(t, err)

	root, err := d.List("/")
	must.NoError(t, err)
	must.SliceNotEmpty(t, root)

	_, err = d.Stat(filepath.Join(t1.Name, TaskLocal, "dangling"))
	must.ErrorIs(t, err, os.ErrNotExist)
}

// Sockets and named pipes cannot be opened for sniffing but can be described.
func TestAllocDir_StatSocket(t *testing.T) {
	ci.Parallel(t)
	if runtime.GOOS == "windows" {
		t.Skip("unix sockets")
	}

	// A socket path has a short length limit, so the usual temp dir is too deep.
	base, err := os.MkdirTemp("/tmp", "ad")
	must.NoError(t, err)
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	d := NewAllocDir(testlog.HCLogger(t), base, "a")
	must.NoError(t, d.Build())

	l, err := net.Listen("unix", filepath.Join(d.SharedDir, "s"))
	must.NoError(t, err)
	t.Cleanup(func() { _ = l.Close() })

	info, err := d.Stat(filepath.Join(SharedAllocName, "s"))
	must.NoError(t, err)
	must.Eq(t, "application/octet-stream", info.ContentType)
}

// Some file systems treat other spellings of a name as the same directory, and
// the guard must follow the file system rather than compare strings.
func TestAllocDir_ProtectedDirOtherSpelling(t *testing.T) {
	ci.Parallel(t)
	d, td := newConfineTestDir(t)
	must.NoError(t, os.WriteFile(filepath.Join(td.SecretsDir, "token"), []byte("secret"), 0o600))

	for _, spelling := range []string{"\u017fecrets", "secret\u017f", "SECRETS"} {
		t.Run(spelling, func(t *testing.T) {
			if _, err := os.Stat(filepath.Join(td.Dir, spelling)); err != nil {
				t.Skip("the file system treats this as a different name")
			}
			dir := filepath.Join(t1.Name, spelling)
			file := filepath.Join(dir, "token")

			_, err := d.ReadAt(file, 0)
			must.ErrorContains(t, err, "Reading secret file prohibited")
			_, err = d.Stat(file)
			must.ErrorContains(t, err, "Reading secret file prohibited")
			_, err = d.List(dir)
			must.ErrorContains(t, err, "Reading secret file prohibited")
			_, err = d.ChangeEvents(t.Context(), file, 0)
			must.ErrorContains(t, err, "Reading secret file prohibited")
			_, err = d.BlockUntilExists(t.Context(), filepath.Join(dir, "later"))
			must.ErrorContains(t, err, "Reading secret file prohibited")
		})
	}
}

// The link stays inside the alloc dir, so only comparing what was opened with
// what was examined keeps it out of the protected directory.
func TestAllocDir_SwapBetweenExaminationAndOpen(t *testing.T) {
	ci.Parallel(t)

	// swap moves the examined entry aside and puts a link in its place.
	swap := func(t *testing.T, path, target string) {
		must.NoError(t, os.Rename(path, path+".aside"))
		must.NoError(t, os.Symlink(target, path))
	}

	t.Run("directory", func(t *testing.T) {
		d, td := newConfineTestDir(t)
		must.NoError(t, os.WriteFile(filepath.Join(td.SecretsDir, "token"), []byte("secret"), 0o600))
		x := filepath.Join(td.Dir, "x")
		must.NoError(t, os.Mkdir(x, 0o700))

		loc, err := d.locate(filepath.Join(t1.Name, "x"))
		must.NoError(t, err)
		t.Cleanup(func() { _ = loc.Close() })
		swap(t, x, TaskSecrets)

		files, err := loc.readDir()
		must.ErrorIs(t, err, errChangedWhileOpened)
		must.SliceEmpty(t, files)
	})

	t.Run("file", func(t *testing.T) {
		d, td := newConfineTestDir(t)
		must.NoError(t, os.WriteFile(filepath.Join(td.SecretsDir, "token"), []byte("secret"), 0o600))
		x := filepath.Join(td.Dir, "x")
		must.NoError(t, os.WriteFile(x, []byte("plain"), 0o600))

		loc, err := d.locate(filepath.Join(t1.Name, "x"))
		must.NoError(t, err)
		t.Cleanup(func() { _ = loc.Close() })
		swap(t, x, filepath.Join(TaskSecrets, "token"))

		f, err := loc.open()
		must.ErrorIs(t, err, errChangedWhileOpened)
		must.Nil(t, f)
	})
}
