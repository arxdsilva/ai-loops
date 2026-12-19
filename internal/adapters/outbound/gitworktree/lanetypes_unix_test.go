//go:build unix

package gitworktree

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// The one socket a .git may have is git's own file-system monitor's.
func TestCheckTypesSockets(t *testing.T) {
	socket := func(t *testing.T, name string) {
		l, err := net.Listen("unix", name) // relative: a socket's path is short
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { l.Close() })
	}
	fifo := func(t *testing.T, name string) {
		if err := syscall.Mkfifo(name, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	const monitor = "fsmonitor--daemon.ipc"
	for name, tc := range map[string]struct {
		put func(*testing.T, string)
		at  string
		ok  bool
	}{
		"the monitor's":                {socket, monitor, true},
		"another one":                  {socket, "s", false},
		"the monitor's name elsewhere": {socket, "info/" + monitor, false},
		"a pipe by that name":          {fifo, monitor, false},
		"a pipe":                       {fifo, "info/p", false},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			t.Chdir(dir)
			if err := os.Mkdir("info", 0o700); err != nil {
				t.Fatal(err)
			}
			tc.put(t, filepath.FromSlash(tc.at))
			err := checkTypes(dir)
			if (err == nil) != tc.ok || err != nil && !strings.Contains(err.Error(), tc.at) {
				t.Fatalf("checkTypes = %v, want ok = %v", err, tc.ok)
			}
		})
	}
}
