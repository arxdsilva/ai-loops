package lanefs

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"

	"github.com/arxdsilva/ai-loops/internal/adapters/outbound/advisoryfs"
	"github.com/arxdsilva/ai-loops/internal/adapters/outbound/runstore"
	appbacklog "github.com/arxdsilva/ai-loops/internal/application/backlog"
	"github.com/arxdsilva/ai-loops/internal/domain/backlog"
	"github.com/arxdsilva/ai-loops/internal/domain/run"
	"github.com/arxdsilva/ai-loops/internal/platform/loopsdir"
	"github.com/arxdsilva/ai-loops/internal/platform/saferead"
)

// Size caps, each far above what a run writes: 1,900 events take 0.5 MB, their
// status.json 55 KB, and GitHub takes a pull request body of 64 KB.
const (
	maxEvents  = 64 << 20
	maxStatus  = 8 << 20
	maxRef     = 8 << 20
	maxPRBody  = 1 << 20
	maxSurface = 1 << 20
	maxRuns    = 10000
)

const runsDir = loopsdir.Name + "/runs"

// Private reads a private lane's clone (specs/BACKLOG-ADVISORY.md §7). The
// lane owns every file in it, so each read goes through saferead: no link is
// followed, no pipe is waited for, and no size is trusted.
type Private struct{}

// laneErr marks a refused file as the lane's doing. A missing one is no error,
// and any other error may pass, so it stays as it is.
func laneErr(err error) error {
	switch {
	case errors.Is(err, saferead.ErrRefused):
		return fmt.Errorf("%w: %w", appbacklog.ErrLaneFile, err)
	case errors.Is(err, fs.ErrNotExist):
		return nil
	}
	return err
}

// Latest returns the clone's newest run, its events, its pr.md and its
// surface.md. It also checks the other files the supervisor reads once the lane
// has ended, out.md and the findings' details. With an error it returns what
// could be read. A refused surface.md is no error: the judge reads SurfaceErr.
func (Private) Latest(worktree string) (backlog.LaneRun, error) {
	if worktree == "" {
		return backlog.LaneRun{}, nil
	}
	_, outErr := advisoryfs.ReadLaneOut(worktree)
	id, err := newestRun(worktree)
	if err = laneErr(err); err != nil || id == "" {
		return backlog.LaneRun{}, errors.Join(err, laneErr(outErr))
	}
	dir := path.Join(runsDir, id)
	lane := backlog.LaneRun{Dir: filepath.Join(worktree, filepath.FromSlash(dir))}
	events, evErr := saferead.File(worktree, path.Join(dir, "events.jsonl"), maxEvents)
	if evErr == nil {
		lane.Events = runstore.ReadEvents(bytes.NewReader(events))
	}
	pr, prErr := saferead.File(worktree, path.Join(dir, "pr.md"), maxPRBody)
	lane.PRBody = string(pr)
	surface, surfErr := saferead.File(worktree, path.Join(dir, "surface.md"), maxSurface)
	lane.Surface = string(surface)
	if errors.Is(surfErr, saferead.ErrRefused) {
		lane.SurfaceErr, surfErr = backlog.CleanLine(surfErr.Error()), nil
	}
	errs := []error{laneErr(evErr), laneErr(prErr), laneErr(outErr), laneErr(surfErr)}
	for _, f := range lane.Findings() {
		if rel := filepath.FromSlash(f.Ref); f.Ref != "" && filepath.IsLocal(rel) {
			_, err := saferead.File(worktree, path.Join(dir, filepath.ToSlash(rel)), maxRef)
			errs = append(errs, laneErr(err))
		}
	}
	return lane, errors.Join(errs...)
}

// newestRun is the greatest name in the clone's runs directory ("" = none).
// Anything but a directory or a link is no run; a link is refused when it is
// opened, not skipped, so that it cannot hide what the lane ran last.
func newestRun(worktree string) (string, error) {
	entries, err := saferead.Dir(worktree, runsDir, maxRuns)
	newest := ""
	for _, e := range entries {
		if e.IsDir() || e.Type()&fs.ModeSymlink != 0 {
			newest = e.Name()
		}
	}
	return newest, err
}

// Phase is the phase of the clone's active run ("" = none).
func (p Private) Phase(worktree string) string {
	s, _ := p.Run(worktree)
	return string(s.Phase)
}

// Run is the state of the clone's active run (false = no run, or a status.json
// that is refused or unreadable).
func (Private) Run(worktree string) (run.State, bool) {
	if worktree == "" {
		return run.State{}, false
	}
	b, err := saferead.File(worktree, loopsdir.Name+"/status.json", maxStatus)
	if err != nil {
		return run.State{}, false
	}
	var doc run.StatusDoc
	if json.Unmarshal(b, &doc) != nil || !doc.Active || doc.State == nil {
		return run.State{}, false
	}
	return *doc.State, true
}

// ReadRef returns a file inside runDir, which is one of a clone's runs: the
// whole way from the clone is checked.
func (Private) ReadRef(runDir, rel string) (string, bool) {
	runs := filepath.Dir(runDir)
	loops := filepath.Dir(runs)
	if filepath.Base(runs) != "runs" || filepath.Base(loops) != loopsdir.Name || !filepath.IsLocal(filepath.FromSlash(rel)) {
		return "", false
	}
	b, err := saferead.File(filepath.Dir(loops), path.Join(runsDir, filepath.Base(runDir), filepath.ToSlash(rel)), maxRef)
	return string(b), err == nil
}
