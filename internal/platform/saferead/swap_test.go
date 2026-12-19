//go:build unix

package saferead

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// swapped opens the file f below a directory, and runs swap between the look
// at the name and the open: open asks want about what it saw right before it
// opens.
func swapped(t *testing.T, swap func(at string)) (string, error) {
	t.Helper()
	dir := t.TempDir()
	at := filepath.Join(dir, "f")
	put(t, at, "mine")
	put(t, filepath.Join(dir, "other"), "other")
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	var text string
	within(t, at, func() {
		looks := 0
		var f *os.File
		f, err = open(root, "f", "f", "regular file", func(m fs.FileMode) bool {
			ok := m.IsRegular()
			if looks++; looks == 1 {
				if err := os.Remove(at); err != nil {
					t.Error(err)
				}
				swap(at)
			}
			return ok
		})
		if err != nil {
			return
		}
		defer f.Close()
		b, rerr := io.ReadAll(f)
		text, err = string(b), rerr
	})
	return text, err
}

func TestSwapBetweenLookAndOpen(t *testing.T) {
	// A pipe would make an ordinary open wait for a writer.
	if s, err := swapped(t, func(at string) { mkfifo(t, at) }); !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "not a regular file") {
		t.Errorf("a pipe: %q, %v", s, err)
	}
	// os.Root follows a link that stays inside it.
	if s, err := swapped(t, func(at string) { link(t, "other", at) }); !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "symbolic link") {
		t.Errorf("a link inside: %q, %v", s, err)
	}
	// One more regular file, as the hooks write, is read from the start again.
	if s, err := swapped(t, func(at string) { put(t, at, "new") }); err != nil || s != "new" {
		t.Errorf("a new file: %q, %v", s, err)
	}
}

// enter has no point between its look and its open to act at, so a directory
// and a link take turns under the name while it is entered, a bounded number
// of times. The name is deep: both calls walk it from the top, which leaves
// time for a turn between the look's end and the open's. Whatever is entered
// must be the directory, never where the link leads.
func TestSwapBetweenLookAndEnter(t *testing.T) {
	dir := t.TempDir()
	deep := strings.Repeat("n"+string(filepath.Separator), 150)
	in := filepath.Join(dir, deep)
	put(t, filepath.Join(in, "d", "mine"), "")
	put(t, filepath.Join(in, "other", "theirs"), "")
	at, away, ln := filepath.Join(in, "d"), filepath.Join(in, "away"), filepath.Join(in, "ln")
	link(t, "other", ln)
	stop, stopped := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(stopped)
		for {
			select {
			case <-stop:
				return
			default:
			}
			for _, mv := range [][2]string{{at, away}, {ln, at}, {at, ln}, {away, at}} {
				if err := os.Rename(mv[0], mv[1]); err != nil {
					t.Error(err)
					return
				}
			}
		}
	}()
	defer func() { close(stop); <-stopped }()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	entered := 0
	for end, i := time.Now().Add(20*time.Second), 0; i < enterTries && time.Now().Before(end); i++ {
		sub, err := enter(root, deep+"d", "d")
		if err != nil {
			continue // the link, or nothing, was there
		}
		entered++
		_, theirs := sub.Lstat("theirs")
		_ = sub.Close()
		if theirs == nil {
			t.Fatalf("try %d entered the link's target", i)
		}
	}
	if entered == 0 {
		t.Fatal("the directory was never entered, so this proves nothing")
	}
}

// enterTries is many times what an enter without the comparison needs to be
// caught.
const enterTries = 300
