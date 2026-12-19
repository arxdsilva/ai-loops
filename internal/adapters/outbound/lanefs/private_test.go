//go:build unix

package lanefs

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	appbacklog "github.com/arxdsilva/ai-loops/internal/application/backlog"
	"github.com/arxdsilva/ai-loops/internal/domain/run"
)

const runID = "20260202-new"

// clone is a lane's clone whose run ended done, and the run's directory.
func clone(t *testing.T) (wt, dir string) {
	t.Helper()
	wt = t.TempDir()
	dir = filepath.Join(wt, ".loops", "runs", runID)
	write(t, filepath.Join(wt, ".loops", "runs", "20260101-old", "events.jsonl"), `{"kind":"run"}`+"\n")
	write(t, filepath.Join(dir, "events.jsonl"), `{"kind":"run","run":"x"}`+"\n"+
		`{"kind":"note","name":"finding","note":"a leak","ref":"leak.md"}`+"\n"+`{"kind":"end","status":"done"}`+"\n")
	write(t, filepath.Join(dir, "pr.md"), "body\n")
	write(t, filepath.Join(dir, "leak.md"), "details\n")
	write(t, filepath.Join(wt, ".loops", "advisory", "out.md"), "## Tests\nT\n")
	write(t, filepath.Join(wt, ".loops", "status.json"), `{"active":true,"state":{"phase":"qa"}}`)
	return wt, dir
}

// within fails, instead of hanging, when fn blocks on the FIFO at path.
func within(t *testing.T, fifo string, fn func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); fn() }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		if f, err := os.OpenFile(fifo, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			_ = f.Close()
		}
		t.Fatal("the read blocked")
	}
}

// replace puts a FIFO, a link or an oversized file where path is.
func replace(t *testing.T, kind, path string) {
	t.Helper()
	if err := os.RemoveAll(path); err != nil {
		t.Fatal(err)
	}
	var err error
	switch kind {
	case "fifo":
		err = syscall.Mkfifo(path, 0o600)
	case "link":
		key := filepath.Join(t.TempDir(), "id_ed25519")
		write(t, key, "SECRET\n")
		err = os.Symlink(key, path)
	case "oversized":
		// A sparse file: its size counts, and it takes no disk.
		write(t, path, "{}")
		err = os.Truncate(path, maxEvents+1)
	}
	if err != nil {
		t.Fatal(err)
	}
}

func TestPrivateReadsAsLanes(t *testing.T) {
	var p Private
	wt, dir := clone(t)
	got, err := p.Latest(wt)
	want, _ := Lanes{}.Latest(wt)
	if err != nil || got.Dir != dir || len(got.Events) != len(want.Events) || got.PRBody != "body\n" {
		t.Fatalf("Latest = %+v, %v", got, err)
	}
	if s, ok := p.Run(wt); !ok || s.Phase != run.PhaseQA || p.Phase(wt) != "qa" {
		t.Fatalf("Run = %+v, %v; Phase = %q", s, ok, p.Phase(wt))
	}
	if s, ok := p.ReadRef(dir, "leak.md"); !ok || s != "details\n" {
		t.Fatalf("ReadRef = %q, %v", s, ok)
	}
	for _, rel := range []string{"../" + runID + "/leak.md", "none.md", filepath.Join(dir, "leak.md")} {
		if s, ok := p.ReadRef(dir, rel); ok || s != "" {
			t.Errorf("ReadRef %s = %q, %v", rel, s, ok)
		}
	}
	if s, ok := p.ReadRef(wt, "leak.md"); ok || s != "" {
		t.Errorf("ReadRef outside a run = %q, %v", s, ok)
	}
	for _, f := range []string{"pr.md", "leak.md", "events.jsonl"} {
		if err := os.Remove(filepath.Join(dir, f)); err != nil {
			t.Fatal(err)
		}
		if _, err := p.Latest(wt); err != nil {
			t.Errorf("without %s: %v", f, err)
		}
	}
	for _, empty := range []string{"", t.TempDir(), filepath.Join(t.TempDir(), "gone")} {
		if lane, err := p.Latest(empty); err != nil || lane.Dir != "" {
			t.Errorf("no run in %q = %+v, %v", empty, lane, err)
		}
		if _, ok := p.Run(empty); ok || p.Phase(empty) != "" {
			t.Errorf("%q has a live run", empty)
		}
	}
	write(t, filepath.Join(wt, ".loops", "status.json"), `{"active":false}`)
	if _, ok := p.Run(wt); ok {
		t.Error("an inactive run is live")
	}
}

// Whatever a lane puts where the supervisor reads, the read ends, says why it
// was refused, and returns nothing from outside the clone.
func TestPrivateRefuses(t *testing.T) {
	for _, file := range []string{"events.jsonl", "pr.md", "leak.md", "out.md"} {
		for _, kind := range []string{"fifo", "link", "oversized"} {
			t.Run(file+" "+kind, func(t *testing.T) {
				wt, dir := clone(t)
				at := filepath.Join(dir, file)
				if file == "out.md" {
					at = filepath.Join(wt, ".loops", "advisory", file)
				}
				replace(t, kind, at)
				within(t, at, func() {
					lane, err := Private{}.Latest(wt)
					if !errors.Is(err, appbacklog.ErrLaneFile) || !strings.Contains(err.Error(), file) {
						t.Errorf("err = %v", err)
					}
					if lane.Dir != dir || strings.Contains(lane.PRBody, "SECRET") {
						t.Errorf("lane = %+v", lane)
					}
					if file != "pr.md" && lane.PRBody != "body\n" {
						t.Errorf("the pull request body is lost: %+v", lane)
					}
					if file != "events.jsonl" && len(lane.Events) != 3 {
						t.Errorf("the events are lost: %+v", lane)
					}
					if s, ok := (Private{}).ReadRef(dir, "leak.md"); file == "leak.md" && (ok || s != "") {
						t.Errorf("ReadRef = %q, %v", s, ok)
					}
				})
			})
		}
	}
}

// The surface map is the lane's file too. A refused one is no map, and the
// reason is in SurfaceErr: the rest of the run is still judged, so it is not
// ErrLaneFile.
func TestPrivateSurface(t *testing.T) {
	wt, dir := clone(t)
	at := filepath.Join(dir, "surface.md")
	if lane, err := (Private{}).Latest(wt); err != nil || lane.Surface != "" || lane.SurfaceErr != "" {
		t.Errorf("without a map: %+v, %v", lane, err)
	}
	text := "# Surface map\n" + strings.Repeat("x", maxSurface-14)
	write(t, at, text)
	if lane, err := (Private{}).Latest(wt); err != nil || lane.Surface != text || lane.SurfaceErr != "" {
		t.Errorf("a map at the cap: %d bytes, %q, %v", len(lane.Surface), lane.SurfaceErr, err)
	}
	write(t, at, text+"x")
	if lane, err := (Private{}).Latest(wt); err != nil || lane.Surface != "" || !strings.Contains(lane.SurfaceErr, "cap") {
		t.Errorf("a map over the cap: %d bytes, %q, %v", len(lane.Surface), lane.SurfaceErr, err)
	}
	for _, kind := range []string{"fifo", "link", "oversized", "directory"} {
		t.Run(kind, func(t *testing.T) {
			wt, dir := clone(t)
			at := filepath.Join(dir, "surface.md")
			replace(t, kind, at)
			if kind == "directory" {
				if err := os.Mkdir(at, 0o700); err != nil {
					t.Fatal(err)
				}
			}
			within(t, at, func() {
				lane, err := Private{}.Latest(wt)
				if err != nil || lane.Surface != "" || !strings.Contains(lane.SurfaceErr, "surface.md") || strings.Contains(lane.SurfaceErr, "SECRET") {
					t.Errorf("Latest: %q, %q, %v", lane.Surface, lane.SurfaceErr, err)
				}
				if lane.Dir != dir || len(lane.Events) != 3 || lane.PRBody != "body\n" {
					t.Errorf("the rest of the run is lost: %+v", lane)
				}
			})
		})
	}
}

func TestPrivateRefusesLinkedDirectories(t *testing.T) {
	for _, part := range []string{"", "runs", "runs/" + runID, "runs/30000101-newer", "advisory"} {
		t.Run(".loops/"+part, func(t *testing.T) {
			other, _ := clone(t)
			write(t, filepath.Join(other, ".loops", "runs", runID, "pr.md"), "SECRET")
			wt, _ := clone(t)
			at, to := filepath.Join(wt, ".loops", part), filepath.Join(other, ".loops", part)
			if part == "runs/30000101-newer" {
				to = filepath.Join(other, ".loops", "runs", runID)
			}
			if err := os.RemoveAll(at); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(to, at); err != nil {
				t.Fatal(err)
			}
			lane, err := Private{}.Latest(wt)
			if !errors.Is(err, appbacklog.ErrLaneFile) || strings.Contains(lane.PRBody, "SECRET") {
				t.Fatalf("Latest = %+v, %v", lane, err)
			}
			if s, ok := (Private{}).ReadRef(filepath.Join(wt, ".loops", "runs", runID), "pr.md"); ok && s != "body\n" {
				t.Errorf("ReadRef = %q", s)
			}
		})
	}
	// An older run that is a link is not the lane's newest, so it is not read.
	wt, dir := clone(t)
	if err := os.Symlink("/", filepath.Join(wt, ".loops", "runs", "10000101-older")); err != nil {
		t.Fatal(err)
	}
	if lane, err := (Private{}).Latest(wt); err != nil || lane.Dir != dir {
		t.Fatalf("Latest = %+v, %v", lane, err)
	}
}

func TestPrivateStatusIsSafe(t *testing.T) {
	for _, kind := range []string{"fifo", "link", "oversized"} {
		t.Run(kind, func(t *testing.T) {
			wt, _ := clone(t)
			at := filepath.Join(wt, ".loops", "status.json")
			replace(t, kind, at)
			within(t, at, func() {
				if s, ok := (Private{}).Run(wt); ok || (Private{}).Phase(wt) != "" {
					t.Errorf("Run = %+v", s)
				}
			})
		})
	}
	wt, _ := clone(t)
	write(t, filepath.Join(wt, ".loops", "status.json"), "{")
	if _, ok := (Private{}).Run(wt); ok {
		t.Error("half a file is a run")
	}
}

// What is not the lane's doing (here: no file handles left to open) is a plain
// error, so the lane is read again later.
func TestPrivateOtherErrorsAreNotRefusals(t *testing.T) {
	if err := laneErr(errors.New("input/output error")); err == nil || errors.Is(err, appbacklog.ErrLaneFile) {
		t.Fatalf("err = %v", err)
	}
	if laneErr(nil) != nil || laneErr(os.ErrNotExist) != nil {
		t.Fatal("a missing file is not an error")
	}
}
