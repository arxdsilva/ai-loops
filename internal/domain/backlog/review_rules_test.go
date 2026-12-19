package backlog

import (
	"strings"
	"testing"
)

func TestSettingsKeepTheReporterCodeChoice(t *testing.T) {
	for _, allowed := range []bool{true, false} {
		got, err := AdvisorySettings{RunReporterCode: allowed}.Normalize()
		if err != nil || got.RunReporterCode != allowed {
			t.Errorf("Normalize with %v = %v, %v", allowed, got.RunReporterCode, err)
		}
	}
}

// The reporter's code runs in a copy, never in the clone the review reads.
func TestReviewNoteRunsCodeInACopyOnly(t *testing.T) {
	note := ReviewNote(nil, true)
	if !strings.Contains(note, "git archive") || strings.Contains(note, "in this clone") {
		t.Errorf("the note does not keep the code out of the clone:\n%s", note)
	}
	if strings.Contains(ReviewNote(nil, false), "git archive") {
		t.Error("the note says how to run code that may not be run")
	}
}

// A review lane that changed code says so even when it recorded no run.
func TestReviewWithoutARunStillNamesChangedCode(t *testing.T) {
	const base, moved = "1111111111111111111111111111111111111111", "2222222222222222222222222222222222222222"
	o := LaneRun{}.AdvisoryOutcome(JudgeInput{Review: true, Base: base, Work: BranchWork{Head: moved, Commits: []Commit{{}}}})
	if !o.NeedsHuman || !strings.Contains(o.Reason, "changed code in a review run") {
		t.Errorf("moved head: %+v", o)
	}
	o = LaneRun{}.AdvisoryOutcome(JudgeInput{Review: true, Base: base, Work: BranchWork{Head: base}})
	if !strings.Contains(o.Reason, "no loops run started") {
		t.Errorf("untouched clone: %+v", o)
	}
}
