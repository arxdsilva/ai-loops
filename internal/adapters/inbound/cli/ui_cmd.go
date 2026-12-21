package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"sort"
	"strings"

	"github.com/arxdsilva/ai-loops/internal/application/tracker"
	"github.com/arxdsilva/ai-loops/internal/domain/run"
)

// uiFileRoots are the run-dir folders that hold the ui proofs.
var uiFileRoots = [...]string{"mockups", "proofs/ui"}

// uiGap lists the ui proofs missing from the run dir and pr.md. It is nil
// when the run needs none: no ui, an advisory run, or the user's waiver.
func (a *App) uiGap(ctx context.Context, st run.State) ([]string, error) {
	if !run.UIProofsRequired(st) {
		return nil, nil
	}
	dir, err := a.Tracker.Dir(ctx, "")
	if err != nil {
		return nil, err
	}
	fsys := os.DirFS(dir)
	var files []string
	for _, root := range uiFileRoots {
		_ = fs.WalkDir(fsys, root, func(p string, d fs.DirEntry, err error) error {
			if err != nil || !d.Type().IsRegular() {
				return nil
			}
			if info, err := d.Info(); err != nil || info.Size() == 0 {
				return nil
			}
			files = append(files, p)
			return nil
		})
	}
	sort.Strings(files)
	body, _ := fs.ReadFile(fsys, "pr.md")
	return run.UIProofGap(files, string(body)), nil
}

// uiRefuse prints the refusal of `loops <cmd>` for a ui gap or error and records the
// ui-gate note; it returns 1.
func (a *App) uiRefuse(ctx context.Context, cmd, reason string) int {
	_ = a.Tracker.Record(ctx, run.Event{Kind: run.KindNote, Name: "ui-gate", Note: "refused: " + reason})
	fmt.Fprintf(a.Err, "loops %s: refusing: %s\n", cmd, scrub(reason))
	return 1
}

// runUICheck implements `loops run ui-check`.
func (a *App) runUICheck(ctx context.Context, args []string) int {
	fs := a.newFlagSet("run ui-check")
	pos, err := parseFlagsAnywhere(fs, args)
	if err != nil {
		return 2
	}
	if len(pos) > 0 {
		return a.usageErr("usage: loops run ui-check")
	}
	st, err := a.Tracker.State(ctx, "")
	if err != nil {
		return a.fail("run ui-check", err)
	}
	if run.Skips(st, run.StepMockup) {
		fmt.Fprintln(a.Out, "no ui: nothing to check")
		return 0
	}
	if st.Advisory {
		fmt.Fprintln(a.Out, "advisory run: exempt")
		return 0
	}
	if note, ok := uiWaiver(st); ok {
		fmt.Fprintf(a.Out, "waived by the user: %s\n", scrub(note))
		return 0
	}
	gap, err := a.uiGap(ctx, st)
	if err != nil {
		return a.fail("run ui-check", err)
	}
	if len(gap) == 0 {
		fmt.Fprintln(a.Out, "ui proofs complete")
		return 0
	}
	for _, g := range gap {
		fmt.Fprintf(a.Out, "missing: %s\n", scrub(g))
	}
	return 1
}

// uiWaiver returns the user's ui-proofs waiver note, if one is recorded.
func uiWaiver(st run.State) (string, bool) {
	for _, d := range st.Decisions {
		if d.By == run.ByUser && d.Topic == run.TopicUIProofs {
			return d.Note, true
		}
	}
	return "", false
}

// uiGapReason returns the refusal reason for the run's ui gap, "" when there
// is none. A State or Dir error fails closed, except for no active run, which
// the caller's own command reports.
func (a *App) uiGapReason(ctx context.Context) string {
	st, err := a.Tracker.State(ctx, "")
	if errors.Is(err, tracker.ErrNoActiveRun) {
		return ""
	}
	if err != nil {
		return "ui proofs: " + err.Error()
	}
	return a.uiReasonFor(ctx, st)
}

// uiReasonFor is uiGapReason for a state already loaded.
func (a *App) uiReasonFor(ctx context.Context, st run.State) string {
	gap, err := a.uiGap(ctx, st)
	if err != nil {
		return "ui proofs: " + err.Error()
	}
	if len(gap) == 0 {
		return ""
	}
	return "ui proofs missing: " + strings.Join(gap, "; ")
}

// uiPRGate refuses `run event --kind pr` while ui proofs are missing.
func (a *App) uiPRGate(ctx context.Context) int {
	if reason := a.uiGapReason(ctx); reason != "" {
		return a.uiRefuse(ctx, "run event", reason)
	}
	return 0
}
