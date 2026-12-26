// SPDX-License-Identifier: MPL-2.0

package allocdir

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

var errChangedWhileOpened = errors.New("file changed while it was opened")

// location is an entry of the alloc dir, held through a handle on the
// directory that contains it so that no later change to the path can redirect
// an operation on it.
type location struct {
	dir  *os.Root
	name string
	info os.FileInfo
}

func (l *location) Close() error { return l.dir.Close() }

// open opens the entry, refusing to return anything but the file that was
// examined.
func (l *location) open() (*os.File, error) {
	f, err := l.dir.Open(l.name)
	if err != nil {
		return nil, err
	}
	if err := sameFile(f, l.info); err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}

// guardedDir is a secrets or private directory identified by the file system
// rather than by its spelling.
type guardedDir struct {
	info os.FileInfo
	kind string
}

// locate finds the requested path rel in the alloc dir.
//
// A task can swap any directory or file it owns for a symlink at any moment,
// so checking a path and then using it is not enough. Symlinks are resolved
// once, and the result is then walked from a handle on the alloc dir one
// component at a time: a link that appears during the walk is refused, and each
// directory passed through is compared by identity with the guarded ones, which
// also covers names that the file system treats as equal and the path
// comparison does not.
func (d *AllocDir) locate(rel string) (*location, error) {
	p := filepath.Join(d.AllocDir, rel)
	resolved, err := d.checkProtected(rel, p)
	if err != nil {
		return nil, err
	}
	base, err := resolveExisting(d.AllocDir)
	if err != nil {
		return nil, err
	}
	sub, err := filepath.Rel(base, resolved)
	if err != nil || !filepath.IsLocal(sub) {
		return nil, fmt.Errorf("Path escapes the alloc directory")
	}

	guarded, err := d.guardedDirs()
	if err != nil {
		return nil, err
	}
	refuse := func(info os.FileInfo) error {
		for _, g := range guarded {
			if os.SameFile(info, g.info) {
				return fmt.Errorf("Reading %s file prohibited: %s", g.kind, rel)
			}
		}
		return nil
	}

	dir, err := os.OpenRoot(base)
	if err != nil {
		return nil, err
	}
	parts := strings.Split(sub, string(filepath.Separator))
	for i, name := range parts {
		info, err := dir.Lstat(name)
		switch {
		case err != nil:
		case info.Mode()&os.ModeSymlink != 0:
			// Only a dangling link, or one created since the path was
			// resolved, can be met here.
			err = &fs.PathError{Op: "open", Path: rel, Err: fs.ErrNotExist}
		default:
			err = refuse(info)
		}
		if err != nil {
			_ = dir.Close()
			return nil, err
		}
		if i == len(parts)-1 {
			return &location{dir: dir, name: name, info: info}, nil
		}

		next, err := openSubdir(dir, name, info)
		_ = dir.Close()
		if err != nil {
			return nil, err
		}
		dir = next
	}
	panic("unreachable: strings.Split returns at least one element")
}

// openSubdir opens the directory name in dir, which info describes.
func openSubdir(dir *os.Root, name string, info os.FileInfo) (*os.Root, error) {
	if !info.IsDir() {
		return nil, &fs.PathError{Op: "open", Path: name, Err: syscall.ENOTDIR}
	}
	sub, err := dir.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	opened, err := sub.Stat(".")
	if err == nil && !os.SameFile(info, opened) {
		err = errChangedWhileOpened
	}
	if err != nil {
		_ = sub.Close()
		return nil, err
	}
	return sub, nil
}

// guardedDirs returns the secrets and private directories that exist.
func (d *AllocDir) guardedDirs() ([]guardedDir, error) {
	d.mu.RLock()
	defer d.mu.RUnlock()

	var guarded []guardedDir
	for _, task := range d.TaskDirs {
		for _, g := range []struct{ dir, kind string }{
			{task.SecretsDir, "secret"},
			{task.PrivateDir, "private"},
		} {
			info, err := os.Stat(g.dir)
			if errors.Is(err, fs.ErrNotExist) {
				continue
			} else if err != nil {
				return nil, err
			}
			guarded = append(guarded, guardedDir{info: info, kind: g.kind})
		}
	}
	return guarded, nil
}

// readDir lists the directory at l. The entries are examined through a handle
// on that directory, not by joining their names to its path.
func (l *location) readDir() ([]os.FileInfo, error) {
	dir, err := openSubdir(l.dir, l.name, l.info)
	if err != nil {
		return nil, err
	}
	defer dir.Close()

	f, err := dir.Open(".")
	if err != nil {
		return nil, err
	}
	defer f.Close()
	names, err := f.Readdirnames(-1)
	if err != nil {
		return nil, err
	}
	slices.Sort(names)

	infos := make([]os.FileInfo, 0, len(names))
	for _, name := range names {
		info, err := dir.Lstat(name)
		if errors.Is(err, fs.ErrNotExist) {
			// Removed since it was listed.
			continue
		} else if err != nil {
			return nil, err
		}
		infos = append(infos, info)
	}
	return infos, nil
}

// checkWatchable applies the protected directory rules to a path that is about
// to be watched, which may not exist yet.
func (d *AllocDir) checkWatchable(rel string) error {
	loc, err := d.locate(rel)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	return loc.Close()
}

// sameFile returns an error unless the open file f is the one info describes.
func sameFile(f *os.File, info os.FileInfo) error {
	opened, err := f.Stat()
	if err != nil {
		return err
	}
	if !os.SameFile(opened, info) {
		return errChangedWhileOpened
	}
	return nil
}
