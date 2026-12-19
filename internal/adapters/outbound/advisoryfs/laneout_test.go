//go:build unix

package advisoryfs

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/arxdsilva/ai-loops/internal/platform/saferead"
)

// A lane can put anything where its out.md belongs: reading it ends, and says
// that it was refused.
func TestLaneOutRefusesOtherFiles(t *testing.T) {
	f := New(t.TempDir())
	for name, put := range map[string]func(p string) error{
		"a fifo":      func(p string) error { return syscall.Mkfifo(p, 0o600) },
		"a directory": func(p string) error { return os.Mkdir(p, 0o700) },
		"a link": func(p string) error {
			key := filepath.Join(t.TempDir(), "key")
			_ = os.WriteFile(key, []byte("SECRET"), 0o600)
			return os.Symlink(key, p)
		},
		"too large": func(p string) error { return os.WriteFile(p, make([]byte, maxLaneOut+1), 0o600) },
	} {
		t.Run(name, func(t *testing.T) {
			wt := t.TempDir()
			p := filepath.Join(wt, ".loops", "advisory", "out.md")
			if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := put(p); err != nil {
				t.Fatal(err)
			}
			done := make(chan struct{})
			go func() {
				defer close(done)
				if txt, ok := f.LaneOut(wt); ok || txt != "" {
					t.Errorf("LaneOut = %d bytes, %v", len(txt), ok)
				}
				if txt, err := ReadLaneOut(wt); !errors.Is(err, saferead.ErrRefused) || txt != "" {
					t.Errorf("ReadLaneOut = %d bytes, %v", len(txt), err)
				}
			}()
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				if w, err := os.OpenFile(p, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
					_ = w.Close()
				}
				t.Fatal("the read blocked")
			}
		})
	}
	wt := t.TempDir()
	p := filepath.Join(wt, ".loops", "advisory", "out.md")
	_ = os.MkdirAll(filepath.Dir(p), 0o700)
	if err := os.WriteFile(p, make([]byte, maxLaneOut), 0o600); err != nil {
		t.Fatal(err)
	}
	if txt, ok := f.LaneOut(wt); !ok || len(txt) != maxLaneOut {
		t.Fatalf("at the cap: %d bytes, %v", len(txt), ok)
	}
}

// The human reads these files in a terminal.
func TestWrittenFilesAreClean(t *testing.T) {
	f := New(t.TempDir())
	const bad = "\x1b[2J\x1b]52;c;eA==\x07\u009b1m\u202e\r"
	p, err := f.AddFinding(id, "a"+bad+"leak", "one"+bad+"\n\ttwo")
	if err != nil {
		t.Fatal(err)
	}
	if again, err := f.AddFinding(id, "a"+bad+"leak", "other"); err != nil || again != p {
		t.Fatalf("again = %q, %v", again, err)
	}
	out, err := f.PutOut(id, "body", "pr"+bad+"\n\tcode")
	if err != nil {
		t.Fatal(err)
	}
	for _, at := range []string{p, strings.TrimSuffix(out, ".md") + ".pr.md"} {
		b, err := os.ReadFile(at)
		if err != nil || strings.ContainsAny(string(b), "\x1b\x07\u009b\u202e\r") || !strings.Contains(string(b), "\n\t") || strings.Contains(string(b), "other") {
			t.Errorf("%s = %q, %v", at, b, err)
		}
	}
}
