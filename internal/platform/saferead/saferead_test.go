//go:build unix

package saferead

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// within fails instead of hanging when fn blocks on the FIFO at path. The
// writer it opens then lets fn end.
func within(t *testing.T, fifo string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); fn() }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		if f, err := os.OpenFile(fifo, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			_ = f.Close()
		}
		t.Fatal("the read blocked")
	}
}

func put(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func link(t *testing.T, to, from string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(from), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(to, from); err != nil {
		t.Fatal(err)
	}
}

func TestFile(t *testing.T) {
	dir := t.TempDir()
	put(t, filepath.Join(dir, "a", "b", "f"), "12345")
	put(t, filepath.Join(dir, "empty"), "")
	for _, limit := range []int64{5, 6} {
		if b, err := File(dir, "a/b/f", limit); err != nil || string(b) != "12345" {
			t.Fatalf("limit %d: %q, %v", limit, b, err)
		}
	}
	if b, err := File(dir, "empty", 1); err != nil || len(b) != 0 {
		t.Fatalf("empty: %q, %v", b, err)
	}
	for _, rel := range []string{"a/b/none", "a/none/f", "none"} {
		if _, err := File(dir, rel, 5); !errors.Is(err, fs.ErrNotExist) || errors.Is(err, ErrRefused) {
			t.Errorf("missing %s: %v", rel, err)
		}
	}
	if _, err := File(filepath.Join(dir, "gone"), "f", 5); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing directory: %v", err)
	}
}

func TestFileRefuses(t *testing.T) {
	outside := t.TempDir()
	put(t, filepath.Join(outside, "key"), "secret")
	for name, tc := range map[string]struct {
		rel  string
		make func(dir string)
		text string
	}{
		"a fifo":              {"d/f", func(d string) { put(t, filepath.Join(d, "d", "x"), ""); mkfifo(t, filepath.Join(d, "d", "f")) }, "not a regular file"},
		"a directory":         {"d/f", func(d string) { put(t, filepath.Join(d, "d", "f", "x"), "") }, "not a regular file"},
		"a link to outside":   {"d/f", func(d string) { link(t, filepath.Join(outside, "key"), filepath.Join(d, "d", "f")) }, "symbolic link"},
		"a link inside":       {"d/f", func(d string) { put(t, filepath.Join(d, "d", "x"), "x"); link(t, "x", filepath.Join(d, "d", "f")) }, "symbolic link"},
		"a dangling link":     {"d/f", func(d string) { link(t, "none", filepath.Join(d, "d", "f")) }, "symbolic link"},
		"a linked directory":  {"d/e/key", func(d string) { link(t, outside, filepath.Join(d, "d", "e")) }, "symbolic link"},
		"a linked first part": {"d/key", func(d string) { link(t, outside, filepath.Join(d, "d")) }, "symbolic link"},
		"an inner linked dir": {"d/key", func(d string) { put(t, filepath.Join(d, "e", "key"), "x"); link(t, "e", filepath.Join(d, "d")) }, "symbolic link"},
		"a file as directory": {"d/f", func(d string) { put(t, filepath.Join(d, "d"), "x") }, "not a directory"},
		"over the cap":        {"d/f", func(d string) { put(t, filepath.Join(d, "d", "f"), "1234567") }, "6 byte cap"},
		"a path going up":     {"../key", func(string) {}, "leaves"},
		"an absolute path":    {filepath.Join(outside, "key"), func(string) {}, "leaves"},
		"unreadable": {"d/f", func(d string) {
			put(t, filepath.Join(d, "d", "f"), "x")
			if err := os.Chmod(filepath.Join(d, "d", "f"), 0); err != nil {
				t.Fatal(err)
			}
		}, "permission"},
	} {
		t.Run(name, func(t *testing.T) {
			if name == "unreadable" && os.Getuid() == 0 {
				t.Skip("root reads everything")
			}
			dir := t.TempDir()
			tc.make(dir)
			within(t, filepath.Join(dir, "d", "f"), func() {
				b, err := File(dir, tc.rel, 6)
				if !errors.Is(err, ErrRefused) || len(b) != 0 || !strings.Contains(err.Error(), tc.text) || !strings.Contains(err.Error(), tc.rel) {
					t.Errorf("File = %q, %v", b, err)
				}
			})
		})
	}
	t.Run("the directory itself is a link", func(t *testing.T) {
		at := filepath.Join(t.TempDir(), "l")
		link(t, outside, at)
		if b, err := File(at, "key", 6); !errors.Is(err, ErrRefused) || len(b) != 0 {
			t.Fatalf("File = %q, %v", b, err)
		}
	})
}

func mkfifo(t *testing.T, p string) {
	t.Helper()
	if err := syscall.Mkfifo(p, 0o600); err != nil {
		t.Fatal(err)
	}
}

// A file that others replace meanwhile, as the hooks replace status.json, is
// read whole. One that is also swapped for a link is never followed.
func TestFileReplacedMeanwhile(t *testing.T) {
	outside := filepath.Join(t.TempDir(), "key")
	put(t, outside, "secret")
	for name, links := range map[string]bool{"by files": false, "by links too": true} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			at := filepath.Join(dir, "f")
			put(t, at, "old")
			stop, stopped := make(chan struct{}), make(chan struct{})
			go func() {
				defer close(stopped)
				for i := 0; ; i++ {
					select {
					case <-stop:
						return
					default:
					}
					tmp := filepath.Join(dir, "tmp")
					if links && i%2 == 0 {
						_ = os.Symlink(outside, tmp)
					} else {
						_ = os.WriteFile(tmp, []byte("new"), 0o600)
					}
					_ = os.Rename(tmp, at)
				}
			}()
			for range 1000 {
				b, err := File(dir, "f", 10)
				if s := string(b); err == nil && s != "old" && s != "new" || err != nil && !(links && errors.Is(err, ErrRefused)) {
					t.Errorf("File = %q, %v", b, err)
					break
				}
			}
			close(stop)
			<-stopped
		})
	}
}

func TestDir(t *testing.T) {
	dir := t.TempDir()
	for _, n := range []string{"b", "a", "c"} {
		put(t, filepath.Join(dir, "runs", n, "x"), "")
	}
	got, err := Dir(dir, "runs", 3)
	if err != nil || len(got) != 3 || got[0].Name() != "a" || got[2].Name() != "c" || !got[0].IsDir() {
		t.Fatalf("Dir = %v, %v", got, err)
	}
	if got, err := Dir(dir, "runs", 2); !errors.Is(err, ErrRefused) || len(got) != 0 || !strings.Contains(err.Error(), "2") {
		t.Fatalf("over the cap: %v, %v", got, err)
	}
	if _, err := Dir(dir, "none/runs", 3); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing: %v", err)
	}
	link(t, filepath.Join(dir, "runs"), filepath.Join(dir, "other", "runs"))
	put(t, filepath.Join(dir, "file"), "")
	mkfifo(t, filepath.Join(dir, "fifo"))
	for _, rel := range []string{"other/runs", "file", "fifo", "../x"} {
		within(t, filepath.Join(dir, "fifo"), func() {
			if got, err := Dir(dir, rel, 3); !errors.Is(err, ErrRefused) || len(got) != 0 {
				t.Errorf("%s: %v, %v", rel, got, err)
			}
		})
	}
}
