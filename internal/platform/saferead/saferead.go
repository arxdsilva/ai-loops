// Package saferead reads files in a directory someone else controls, such as
// a lane's clone (specs/BACKLOG-ADVISORY.md §7). It follows no symbolic link
// at or below that directory, takes nothing but regular files, never waits for
// a writer, reads through the handle it checked, and stops at a size cap.
package saferead

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

// swaps is how often a name may be replaced while it is being opened (the
// hooks replace status.json) before it is refused.
const swaps = 20

var (
	// ErrRefused means the file is there but is not safe to read. Reading it
	// again does not help. A missing one is fs.ErrNotExist instead.
	ErrRefused = errors.New("refused")

	errSwapped = errors.New("it is replaced faster than it can be opened")
)

func refuse(rel, format string, args ...any) error {
	return fmt.Errorf("%s: %w: %s", rel, ErrRefused, fmt.Sprintf(format, args...))
}

// classify says what an error of the system means for rel: a file that may not
// be read stays so, while any other error may pass.
func classify(rel string, err error) error {
	if errors.Is(err, fs.ErrPermission) {
		return refuse(rel, "%v", err)
	}
	return fmt.Errorf("%s: %w", rel, err)
}

// File reads the regular file rel below dir, at most limit bytes of it: a
// longer one is refused, never cut.
func File(dir, rel string, limit int64) ([]byte, error) {
	parent, name, err := walk(dir, rel)
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	f, err := open(parent, name, rel, "regular file", fs.FileMode.IsRegular)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	switch {
	case err != nil:
		return nil, classify(rel, err)
	case int64(len(b)) > limit:
		return nil, refuse(rel, "it is larger than the %d byte cap", limit)
	}
	return b, nil
}

// Dir lists the directory rel below dir by name. One with more than limit
// entries is refused.
func Dir(dir, rel string, limit int) ([]fs.DirEntry, error) {
	parent, name, err := walk(dir, rel)
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	f, err := open(parent, name, rel, "directory", fs.FileMode.IsDir)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	entries, err := f.ReadDir(limit + 1)
	switch {
	case err != nil && !errors.Is(err, io.EOF):
		return nil, classify(rel, err)
	case len(entries) > limit:
		return nil, refuse(rel, "it has more than %d entries", limit)
	}
	slices.SortFunc(entries, func(a, b fs.DirEntry) int { return strings.Compare(a.Name(), b.Name()) })
	return entries, nil
}

// walk opens the directory that holds rel, one component at a time, and
// returns it with rel's last name.
func walk(dir, rel string) (*os.Root, string, error) {
	local := filepath.FromSlash(rel)
	if !filepath.IsLocal(local) || filepath.Clean(local) == "." {
		return nil, "", refuse(rel, "the path leaves its directory")
	}
	top, err := os.OpenRoot(filepath.Dir(filepath.Clean(dir)))
	if err != nil {
		return nil, "", classify(dir, err)
	}
	parts := append([]string{filepath.Base(filepath.Clean(dir))}, strings.Split(filepath.Clean(local), string(filepath.Separator))...)
	for _, p := range parts[:len(parts)-1] {
		next, err := enter(top, p, rel)
		_ = top.Close()
		if err != nil {
			return nil, "", err
		}
		top = next
	}
	return top, parts[len(parts)-1], nil
}

// enter opens the directory name in parent as a root of its own. os.Root
// follows a link that stays inside it, so what was opened is compared with the
// name itself.
func enter(parent *os.Root, name, rel string) (*os.Root, error) {
	var root *os.Root
	err := settled(func() (swapped bool, err error) {
		named, err := look(parent, name, rel, "directory", fs.FileMode.IsDir)
		if err != nil {
			return false, err
		}
		if root, err = parent.OpenRoot(name); err != nil {
			return true, classify(rel, err)
		}
		got, err := root.Stat(".")
		if err == nil && os.SameFile(named, got) {
			return false, nil
		}
		_ = root.Close()
		return true, refuse(rel, "%v", errSwapped)
	})
	return root, err
}

// open opens name in parent when it is of the wanted kind. O_NONBLOCK keeps a
// FIFO put there after the look from blocking the open.
func open(parent *os.Root, name, rel, kind string, want func(fs.FileMode) bool) (*os.File, error) {
	var f *os.File
	err := settled(func() (swapped bool, err error) {
		named, err := look(parent, name, rel, kind, want)
		if err != nil {
			return false, err
		}
		if f, err = parent.OpenFile(name, os.O_RDONLY|syscall.O_NONBLOCK, 0); err != nil {
			return true, classify(rel, err)
		}
		got, err := f.Stat()
		if err == nil && want(got.Mode()) && os.SameFile(named, got) {
			return false, nil
		}
		_ = f.Close()
		return true, refuse(rel, "%v", errSwapped)
	})
	return f, err
}

// look reads what name is, without following it.
func look(parent *os.Root, name, rel, kind string, want func(fs.FileMode) bool) (fs.FileInfo, error) {
	fi, err := parent.Lstat(name)
	switch {
	case err != nil:
		return nil, classify(rel, err)
	case fi.Mode()&fs.ModeSymlink != 0:
		return nil, refuse(rel, "%s is a symbolic link", name)
	case !want(fi.Mode()):
		return nil, refuse(rel, "%s is not a %s", name, kind)
	}
	return fi, nil
}

// settled tries again while the name changes between the look and the open.
func settled(try func() (swapped bool, err error)) error {
	var err error
	for range swaps {
		var swapped bool
		if swapped, err = try(); !swapped {
			return err
		}
	}
	return err
}
