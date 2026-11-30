// Package rulestore implements rulescache.Files on a project tree and
// rulescache.Store on a cache directory.
package rulestore

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// Tree reads files below Root.
type Tree struct{ Root string }

// ReadFile reads a slash path relative to the root.
func (t Tree) ReadFile(rel string) ([]byte, error) {
	return os.ReadFile(filepath.Join(t.Root, filepath.FromSlash(rel)))
}

// Glob expands a slash pattern relative to the root into regular files.
func (t Tree) Glob(pattern string) ([]string, error) {
	m, err := filepath.Glob(filepath.Join(t.Root, filepath.FromSlash(pattern)))
	if err != nil {
		return nil, err
	}
	var out []string
	for _, p := range m {
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
			out = append(out, t.rel(p))
		}
	}
	return out, nil
}

func (t Tree) rel(p string) string {
	r, err := filepath.Rel(t.Root, p)
	if err != nil {
		return filepath.ToSlash(p)
	}
	return filepath.ToSlash(r)
}

// Dir stores one file per key in a directory, resolved on first use (the
// main checkout's .loops/cache/rules, shared by every worktree).
type Dir struct{ Path func() string }

// Get reads the entry for key.
func (d Dir) Get(key string) ([]byte, bool, error) {
	b, err := os.ReadFile(d.file(key))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, nil
	}
	return b, err == nil, err
}

// Put writes the entry for key atomically, keeping an existing one.
func (d Dir) Put(key string, data []byte) error {
	dst := d.file(key)
	if _, err := os.Stat(dst); err == nil {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(dst), ".rules-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), dst)
}

func (d Dir) file(key string) string {
	return filepath.Join(d.Path(), filepath.Base(key)+".md")
}
