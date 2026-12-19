//go:build unix

package lanefs

import (
	"path/filepath"
	"syscall"
	"testing"
)

// No worktree is no lane, not the lane of the working directory.
func TestPrivateNoWorktree(t *testing.T) {
	wt, _ := clone(t)
	t.Chdir(wt)
	if lane, err := (Private{}).Latest(""); err != nil || lane.Dir != "" || len(lane.Events) != 0 || lane.PRBody != "" {
		t.Errorf("Latest = %+v, %v", lane, err)
	}
	if s, ok := (Private{}).Run(""); ok || (Private{}).Phase("") != "" {
		t.Errorf("Run = %+v", s)
	}
}

// ReadRef builds its path anew, so a directory of another shape must not be
// taken for the run of the same name.
func TestPrivateReadRefShape(t *testing.T) {
	wt, dir := clone(t)
	if s, ok := (Private{}).ReadRef(dir, "leak.md"); !ok || s != "details\n" {
		t.Fatalf("control: %q, %v", s, ok)
	}
	for _, at := range []string{filepath.Join(wt, ".loops", "elsewhere", runID), filepath.Join(wt, "elsewhere", "runs", runID)} {
		if s, ok := (Private{}).ReadRef(at, "leak.md"); ok || s != "" {
			t.Errorf("ReadRef(%s) = %q, %v", at, s, ok)
		}
	}
	for _, rel := range []string{"", "../" + runID + "/leak.md"} {
		if s, ok := (Private{}).ReadRef(dir, rel); ok || s != "" {
			t.Errorf("ReadRef %q = %q, %v", rel, s, ok)
		}
	}
}

// A state counts only when all of status.json is understood and says the run
// is active.
func TestPrivateRunNeedsAnActiveState(t *testing.T) {
	wt, _ := clone(t)
	for _, doc := range []string{
		`{"active":false,"state":{"phase":"qa"}}`,
		`{"state":{"phase":"qa"}}`,
		`{"active":true}`,
		`{"active":true,"state":{"phase":"qa","steps":"many"}}`,
	} {
		write(t, filepath.Join(wt, ".loops", "status.json"), doc)
		if s, ok := (Private{}).Run(wt); ok || s.Phase != "" {
			t.Errorf("%s: Run = %+v", doc, s)
		}
	}
}

// A finding's ref that leads out of the run is not read, not even to check it.
func TestPrivateRefOutsideTheRun(t *testing.T) {
	wt, dir := clone(t)
	at := filepath.Join(wt, ".loops", "runs", "pipe")
	if err := syscall.Mkfifo(at, 0o600); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(dir, "events.jsonl"), `{"kind":"run","run":"x"}`+"\n"+
		`{"kind":"note","name":"finding","note":"a","ref":"../pipe"}`+"\n"+`{"kind":"note","name":"finding","note":"b"}`+"\n")
	within(t, at, func() {
		if lane, err := (Private{}).Latest(wt); err != nil || len(lane.Findings()) != 2 {
			t.Errorf("Latest = %+v, %v", lane, err)
		}
	})
}
