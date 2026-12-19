package backlog

import (
	"context"
	"strings"
	"testing"

	"github.com/arxdsilva/ai-loops/internal/domain/backlog"
)

// A dependency that a check relies on and nobody wired must fail the check,
// not skip it or panic.
func TestNewAdvisory_MissingDependencyIsAnError(t *testing.T) {
	svc := NewAdvisory(AdvisoryDeps{})
	ctx := context.Background()
	_, pulls := svc.pulls.OpenPulls(ctx, backlog.Fork{})
	_, ok, file := svc.commits.FileAt(ctx, "/c", "sha", "a_test.go")
	has, commit := svc.commits.Has(ctx, "/c", "sha")
	note := svc.notes.PutReview("/c", "x")
	dir, place := svc.direct.Place("/c", "x")
	sha, base := svc.direct.Base(ctx, "/c", "x")
	if dir != "" || sha != "" {
		t.Fatalf("a missing dependency answered: dir %q, base %q", dir, sha)
	}
	if ok || has {
		t.Fatalf("a missing dependency said yes: file %v, commit %v", ok, has)
	}
	for name, err := range map[string]error{"Pulls": pulls, "Commits": file, "Commits ": commit, "Notes": note, "Direct": place, "Direct ": base} {
		if err == nil || !strings.Contains(err.Error(), strings.TrimSpace(name)) {
			t.Errorf("%s: error = %v", name, err)
		}
	}
}

// Init either saves the setting or says that it did not.
func TestInit_RunReporterCodeIsNeverDropped(t *testing.T) {
	r := newAdvRig(t)
	yes := true
	set, err := r.svc.Init(context.Background(), AdvisoryInit{Settings: backlog.Settings{Human: "hum"}, RunReporterCode: &yes})
	if err == nil && (set.Advisories == nil || !set.Advisories.RunReporterCode) {
		t.Fatal("a setting that was not saved was accepted")
	}
}
