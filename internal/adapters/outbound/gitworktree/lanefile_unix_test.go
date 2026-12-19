//go:build unix

package gitworktree

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/arxdsilva/ai-loops/internal/platform/loopsdir"
)

// A lane may leave anything at .loops/config.json. Remove never waits on it
// or follows it, and keeps a clone whose file is not plainly loops init's own.
func TestRemoveReadsLaneConfigSafely(t *testing.T) {
	for name, plant := range map[string]func(t *testing.T, at string) error{
		"a link to a pipe": func(t *testing.T, at string) error {
			p := filepath.Join(t.TempDir(), "pipe")
			if err := syscall.Mkfifo(p, 0o600); err != nil {
				return err
			}
			return os.Symlink(p, at)
		},
		"a link to loops init's own text": func(t *testing.T, at string) error {
			p := filepath.Join(t.TempDir(), "config.json")
			write(t, p, loopsdir.InitConfig)
			return os.Symlink(p, at)
		},
	} {
		t.Run(name, func(t *testing.T) {
			l := newLane(t)
			at := filepath.Join(l.dir, initConfigPath)
			if err := os.MkdirAll(filepath.Dir(at), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := plant(t, at); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- l.remove() }()
			select {
			case err := <-done:
				if err == nil || !strings.Contains(err.Error(), initConfigPath) || !exists(l.dir) {
					t.Fatalf("the clone must be kept, naming the file: %v", err)
				}
			case <-time.After(20 * time.Second):
				t.Fatal("Remove waits on a file the lane left")
			}
		})
	}
}
