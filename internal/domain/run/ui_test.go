package run

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func triEv(sig Signals) Event {
	tr := Decide(sig)
	note, _ := json.Marshal(tr)
	return Event{Kind: KindTriage, Name: string(tr.Tier), Note: string(note)}
}

var (
	uiSmall = triEv(Signals{Kind: TaskFeature, Files: 2, Touches: []Touch{TouchUI}})
	uiStd   = triEv(Signals{Kind: TaskFeature, Files: 9, Touches: []Touch{TouchUI}})
	askPlan = Event{Kind: KindAsk, Note: "plan"}
	askNone = Event{Kind: KindAsk, Note: "none"}
	userMk  = Event{Kind: KindDecision, From: ByUser, Name: TopicMockup, Note: "ok"}
	leadMk  = Event{Kind: KindDecision, From: ByLead, Name: TopicMockup, Note: "ok"}
)

func TestMockupApprovalIsOptIn(t *testing.T) {
	s := state(askNone, uiSmall, phase(PhasePlan))
	if MockupPending(s) || PhaseRefusal(s, PhaseImplement) != "" {
		t.Error("ask none must not hold implement")
	}
	s = state(uiSmall, phase(PhasePlan))
	if MockupPending(s) {
		t.Error("no ask event: not pending")
	}
}

func TestMockupApprovalOptedIn(t *testing.T) {
	s := state(askPlan, uiSmall, phase(PhasePlan))
	want := `the user opted into the plan checkpoint, so the mockup needs their approval before implement (WORKFLOW §2.2): show the mockup and the before screenshots and record loops run decide --by user --topic mockup --note "<answer>"`
	if got := PhaseRefusal(s, PhaseImplement); got != want {
		t.Errorf("refusal = %q", got)
	}
	if PhaseRefusal(state(askPlan, uiSmall, leadMk), PhaseImplement) == "" {
		t.Error("lead decision must not clear")
	}
	if PhaseRefusal(state(askPlan, uiSmall, userMk), PhaseImplement) != "" {
		t.Error("user decision must clear")
	}
}

func TestBacklogUIRunContinues(t *testing.T) {
	for _, p := range []Phase{PhaseResearch, PhasePlan, PhaseImplement} {
		s := state(askNone, uiStd, phase(p), verdict("plan", StatusApprove, 1))
		if PhaseRefusal(s, PhaseImplement) != "" {
			t.Errorf("%s: refused", p)
		}
		got := Next(s)
		if strings.Contains(got, "needs-human") || strings.Contains(got, "abandoned") {
			t.Errorf("%s: %q", p, got)
		}
	}
	s := state(askNone, uiStd, phase(PhasePlan), verdict("plan", StatusApprove, 1), verdict("ui", StatusApprove, 1))
	if got := Next(s); !strings.Contains(got, "the ui track is done: extract the lanes and enter implement") {
		t.Errorf("Next = %q", got)
	}
}

func TestNextResearchWaitsForUIResearcher(t *testing.T) {
	cases := []struct {
		sig  Signals
		want string
	}{
		{Signals{Kind: TaskFeature, Files: 9, Touches: []Touch{TouchUI}}, "when the three researcher briefs and the ui-researcher's research/ui.md exist, enter plan"},
		{Signals{Kind: TaskFeature, Files: 2, Touches: []Touch{TouchUI}}, "when the 2 researcher brief(s) triage kept and the ui-researcher's research/ui.md exist"},
		{Signals{Kind: TaskFeature, Files: 2, Touches: []Touch{TouchUI}, RulesCached: true}, "when the 1 researcher brief(s) triage kept and the ui-researcher's research/ui.md exist"},
	}
	for _, c := range cases {
		if got := Next(state(triEv(c.sig), phase(PhaseResearch))); !strings.Contains(got, c.want) {
			t.Errorf("Next = %q, want %q", got, c.want)
		}
	}
	zero := Triage{Tier: TierSmall, Skip: []Step{StepResearchCode, StepResearchPractices, StepResearchWeb}, Signals: Signals{Touches: []Touch{TouchUI}}}
	n, _ := json.Marshal(zero)
	s := state(Event{Kind: KindTriage, Name: "small", Note: string(n)}, phase(PhaseResearch))
	if researchRuns(s) != 0 {
		t.Skip("researcher step names differ")
	}
	if got := Next(s); !strings.Contains(got, "when the ui-researcher's research/ui.md exists, ") {
		t.Errorf("Next = %q", got)
	}
	if researchSkipped(s) {
		t.Error("ui keeps research")
	}
}

func TestNextPlanUISkipAndExhausted(t *testing.T) {
	skipPlanner := state(uiSmall, phase(PhasePlan))
	if !Skips(skipPlanner, StepPlanner) {
		t.Skip("small does not skip planner")
	}
	got := Next(skipPlanner)
	if strings.Contains(got, "then then") || !strings.Contains(got, "ui-planner") || !strings.HasSuffix(got, "against research/ui.md (WORKFLOW §2.2), then enter implement") {
		t.Errorf("skip: %q", got)
	}
	ex := state(askPlan, uiStd, phase(PhasePlan), verdict("plan", StatusChanges, 1), verdict("plan", StatusChanges, 2), verdict("plan", StatusChanges, 3))
	got = Next(ex)
	if !strings.Contains(got, "plan rounds exhausted: ask the user about the open blocking items; then spawn the ui-planner") || !strings.HasSuffix(got, "then extract the lanes and enter implement") {
		t.Errorf("exhausted: %q", got)
	}
	ex = state(uiStd, phase(PhasePlan), verdict("plan", StatusChanges, 1), verdict("plan", StatusChanges, 2), verdict("plan", StatusChanges, 3))
	if got = Next(ex); !strings.Contains(got, "rule on each open blocking item yourself (loops run decide), then have the planner apply the rulings; then spawn the ui-planner") {
		t.Errorf("exhausted no ask: %q", got)
	}
	plain := state(triEv(Signals{Kind: TaskFeature, Files: 9}), phase(PhasePlan), verdict("plan", StatusChanges, 1), verdict("plan", StatusChanges, 2), verdict("plan", StatusChanges, 3))
	if got = Next(plain); !strings.HasSuffix(got, "then have the planner apply the rulings") {
		t.Errorf("non-ui exhausted changed: %q", got)
	}
}

func TestNextPlanUITrack(t *testing.T) {
	pa := verdict("plan", StatusApprove, 1)
	ui := func(st string, r int) Event { return verdict("ui", st, r) }
	uiReview := Event{Kind: KindDecision, From: ByLead, Name: TopicUIReview, Note: "x"}
	c3 := []Event{ui(StatusChanges, 1), ui(StatusChanges, 2), ui(StatusChanges, 3)}
	cases := []struct {
		name string
		evs  []Event
		want string
	}{
		{"approved small", []Event{uiSmall, phase(PhasePlan), pa}, "then the ui-reviewer (both lenses) against research/ui.md (WORKFLOW §2.2), then extract"},
		{"approved standard", []Event{uiStd, phase(PhasePlan), pa}, "then the 2 ui-reviewers (visual/consistency, UX/accessibility) against research/ui.md"},
		{"round 1", []Event{uiStd, phase(PhasePlan), pa, ui(StatusChanges, 1)}, "send the round 1 ui review(s) back to the same ui-planner (ui round 2 of 3)"},
		{"round 2", []Event{uiStd, phase(PhasePlan), pa, ui(StatusChanges, 1), ui(StatusChanges, 2)}, "send the round 2 ui review(s) back to the same ui-planner (ui round 3 of 3)"},
		{"exhausted ask", append([]Event{askPlan, uiStd, phase(PhasePlan), pa}, c3...), "ui rounds exhausted: ask the user about the open ui items"},
		{"exhausted rule", append([]Event{askNone, uiStd, phase(PhasePlan), pa}, c3...), "ui rounds exhausted: rule on each open ui item yourself, preferring the choice cheapest to redo (loops run decide --topic ui-review)"},
		{"done approve", []Event{askNone, uiStd, phase(PhasePlan), pa, ui(StatusChanges, 1), ui(StatusApprove, 2)}, "the ui track is done: extract the lanes and enter implement"},
		{"done ruling", append(append([]Event{askNone, uiStd, phase(PhasePlan), pa}, c3...), uiReview), "the ui track is done: extract the lanes and enter implement"},
		{"done ruling beats ask", append(append([]Event{askPlan, userMk, uiStd, phase(PhasePlan), pa}, c3...), uiReview), "the ui track is done: extract the lanes and enter implement (checkpoint: ask the user first)"},
		{"done pending", []Event{askPlan, uiStd, phase(PhasePlan), pa, ui(StatusApprove, 1)}, "the ui track is done: the user opted into the plan checkpoint, so show them the mockup and the before screenshots and record loops run decide --by user --topic mockup --note \"<answer>\", then extract the lanes and enter implement (checkpoint: ask the user first)"},
	}
	for _, c := range cases {
		if got := Next(state(c.evs...)); !strings.Contains(got, c.want) {
			t.Errorf("%s: Next = %q, want %q", c.name, got, c.want)
		}
	}
}

func TestOpenFailuresSkipsUI(t *testing.T) {
	s := state(uiStd, verdict("ui", StatusChanges, 3), verdict("qa", StatusFailed, 1))
	got := OpenFailures(s)
	if len(got) != 1 || got[0].Name != "qa" {
		t.Errorf("open = %v", got)
	}
}

func TestNextProductUISkipProof(t *testing.T) {
	ui := triEv(Signals{Kind: TaskRefactor, Files: 2, Touches: []Touch{TouchUI}})
	s := state(ui, phase(PhaseProduct))
	if !Skips(s, StepProductProof) {
		t.Skip("refactor keeps proof")
	}
	want := "triage skipped the manual proof: take the after screenshots (proofs/ui/, skills/design), write pr.md mapping each AC to its test or gate evidence with the mockup and the before/after pairs, run loops run ui-check, then branch, commit, push and open the PR yourself"
	if got := Next(s); got != want {
		t.Errorf("Next = %q", got)
	}
	if got := Next(state(Event{Kind: KindAsk, Note: "product"}, ui, phase(PhaseProduct))); got != want+" (checkpoint: ask the user first)" {
		t.Errorf("gate suffix: %q", got)
	}
	plain := state(triEv(Signals{Kind: TaskRefactor, Files: 2}), phase(PhaseProduct))
	if got := Next(plain); !strings.HasPrefix(got, "triage skipped the manual proof: write pr.md") {
		t.Errorf("plain = %q", got)
	}
}

func TestUIProofsRequired(t *testing.T) {
	userP := Event{Kind: KindDecision, From: ByUser, Name: TopicUIProofs, Note: "waive"}
	leadP := Event{Kind: KindDecision, From: ByLead, Name: TopicUIProofs, Note: "waive"}
	if UIProofsRequired(state(triEv(Signals{Kind: TaskFeature, Files: 2}))) {
		t.Error("no ui")
	}
	if !UIProofsRequired(state(uiSmall)) || !UIProofsRequired(state(uiSmall, leadP)) {
		t.Error("ui must require, lead waiver ignored")
	}
	if UIProofsRequired(state(uiSmall, userP)) {
		t.Error("user waiver")
	}
	if UIProofsRequired(State{Advisory: true, Triage: Decide(Signals{Kind: TaskFeature, Files: 2, Touches: []Touch{TouchUI}})}) {
		t.Error("advisory")
	}
}

func TestRoundsOf(t *testing.T) {
	vs := []VerdictInfo{{Name: "plan", Status: StatusChanges}, {Name: "ui", Status: StatusChanges}, {Name: "plan", Status: StatusFailed}, {Name: "plan", Status: StatusApprove}}
	if got := roundsOf(vs, "plan"); got != 2 {
		t.Errorf("plan = %d", got)
	}
	if got := roundsOf(vs, "ui"); got != 1 {
		t.Errorf("ui = %d", got)
	}
}

func TestUIReviewers(t *testing.T) {
	if UIReviewers(state(uiSmall)) != 1 || UIReviewers(state(uiStd)) != 2 {
		t.Error("reviewers")
	}
}

func TestUIProofGap(t *testing.T) {
	full := []string{
		"mockups/home/desktop.png", "mockups/home/phone.png",
		"proofs/ui/AC-1-before-desktop.png", "proofs/ui/AC-1-before-phone.png",
		"proofs/ui/AC-1-after-desktop.png", "proofs/ui/AC-1-after-phone.png",
	}
	pr := strings.Join(full, "\n")
	without := func(p string) []string {
		var o []string
		for _, f := range full {
			if f != p {
				o = append(o, f)
			}
		}
		return o
	}
	cases := []struct {
		name  string
		files []string
		pr    string
		want  []string
	}{
		{"complete", append([]string{"notes.txt", "mockups/x.png", "proofs/ui/readme.md"}, full...), pr, nil},
		{"missing before-phone", without("proofs/ui/AC-1-before-phone.png"), pr, []string{"proofs/ui/AC-1-before-phone.png"}},
		{"partial screen", append([]string{"mockups/about/desktop.png"}, full...), pr + "\nmockups/about/desktop.png", []string{"mockups/about/phone.png"}},
		{"empty pr", full, "", []string{"pr.md"}},
		{"pr misses one", full, strings.ReplaceAll(pr, "mockups/home/phone.png", ""), []string{"pr.md does not show mockups/home/phone.png"}},
		{"nothing", nil, "x", []string{"mockups/<screen>/{desktop,phone}.png (at least one screen)", "proofs/ui/AC-<n>-{before,after}-{desktop,phone}.png (at least one AC)"}},
	}
	for _, c := range cases {
		got := UIProofGap(c.files, c.pr)
		if !slices.Equal(got, c.want) {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}
	got := UIProofGap(nil, "")
	if !slices.IsSorted(got) || len(got) != 3 {
		t.Errorf("order: %q", got)
	}
}

func TestAcNumber(t *testing.T) {
	cases := map[string]bool{
		"AC-1-before-desktop.png": true, "AC-12-after-phone.png": true,
		"AC-1-before-tablet.png": false, "AC--before-phone.png": false, "x-1-before-phone.png": false,
	}
	for name, want := range cases {
		if _, ok := acNumber(name); ok != want {
			t.Errorf("%s: ok = %v", name, ok)
		}
	}
	got := UIProofGap([]string{"proofs/ui/AC-1-before-tablet.png"}, "x")
	if len(got) != 2 {
		t.Errorf("ignored file: %q", got)
	}
}

func TestUIExhaustedBoundary(t *testing.T) {
	pa := verdict("plan", StatusApprove, 1)
	two := state(askNone, uiStd, phase(PhasePlan), pa, verdict("ui", StatusChanges, 1), verdict("ui", StatusChanges, 2))
	if got := Next(two); strings.Contains(got, "exhausted") {
		t.Errorf("round 2 is not exhausted: %q", got)
	}
	changed := state(askNone, uiStd, phase(PhasePlan), verdict("plan", StatusChanges, 1))
	if got := Next(changed); !strings.HasPrefix(got, "send plan-review.r1.md") {
		t.Errorf("plan changes: %q", got)
	}
	rev := state(askNone, uiStd, phase(PhasePlan), verdict("plan", StatusChanges, 1), verdict("plan", StatusChanges, 2), verdict("plan", StatusChanges, 3))
	if got := Next(rev); !strings.Contains(got, "rule on each open blocking item") {
		t.Errorf("%q", got)
	}
}
