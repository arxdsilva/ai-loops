package backlog

import (
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/arxdsilva/ai-loops/internal/domain/qafile"
	"github.com/arxdsilva/ai-loops/internal/domain/run"
	"github.com/arxdsilva/ai-loops/internal/domain/surface"
)

// NeedsHumanTopic is the decision topic a lane records when the ticket
// cannot be worked without a human (BACKLOG §4).
const NeedsHumanTopic = "needs-human"

const reviewClaim = "the run's events claim a review run that the supervisor's state does not know: a contradiction, so the human decides"

// LaneRun is what a lane left in its worktree: its newest loops run.
type LaneRun struct {
	Dir    string      // the run directory ("" = no run started)
	Events []run.Event // its events.jsonl
	PRBody string      // its pr.md ("" = none)
	// Surface is its surface.md ("" = none), and SurfaceErr why that file was
	// refused ("" = it was not). Only advisory mode reads them.
	Surface, SurfaceErr string
}

// Outcome reads how the lane ended (BACKLOG §3 step 4). agentErr is the
// agent process's failure ("" when it exited cleanly).
func (l LaneRun) Outcome(agentErr string) Outcome {
	o := Outcome{RunDir: l.Dir}
	if l.Dir == "" || len(l.Events) == 0 {
		o.Reason = join("no loops run started", agentErr)
		return o
	}
	st := run.Fold(l.Events)
	o.Opened = st.PR
	switch {
	case !st.Ended:
		o.Reason = join("the agent stopped before ending its run (phase "+string(st.Phase)+")", agentErr)
	case st.Outcome == "done" && st.PR != "":
		o.PR = st.PR
	case st.Outcome == "done":
		o.Reason = "the run ended done without opening a PR"
	default:
		o.Reason = "the run ended " + st.Outcome
	}
	if o.PR == "" && len(st.Decisions) > 0 {
		d := st.Decisions[len(st.Decisions)-1]
		o.Reason += "; last decision: " + d.Topic + ": " + d.Note
		o.NeedsHuman = d.Topic == NeedsHumanTopic
	}
	return o
}

func join(a, b string) string {
	if b == "" {
		return a
	}
	return a + " (" + b + ")"
}

// LaneFinding is one finding a lane recorded (BACKLOG §5).
type LaneFinding struct {
	Title string
	Ref   string // a file in the run directory with details ("" = none)
}

// Findings returns the lane's findings: every note event named "finding",
// then each Open follow-ups item of pr.md, without repeats.
func (l LaneRun) Findings() []LaneFinding {
	var out []LaneFinding
	seen := map[string]bool{}
	add := func(title, ref string) {
		key := FindingKey(title)
		if key == "" || seen[key] {
			return
		}
		seen[key] = true
		out = append(out, LaneFinding{Title: strings.TrimSpace(title), Ref: ref})
	}
	for _, e := range l.Events {
		if e.Kind == run.KindNote && e.Name == "finding" {
			add(e.Note, e.Ref)
		}
	}
	for _, f := range FollowUps(l.PRBody) {
		add(f, "")
	}
	return out
}

// FollowUps returns the bullet items under a "## Open follow-ups" heading,
// skipping "none". Continuation lines are dropped: the title is the item's
// first line. The section ends at the next heading or at an HTML block (the
// PR template's `<details>` proofs follow it), and fenced code is skipped,
// so bullets in proof output are never taken for follow-ups.
func FollowUps(md string) []string {
	var out []string
	in, fenced := false, false
	for line := range strings.SplitSeq(md, "\n") {
		t := strings.TrimSpace(line)
		if strings.HasPrefix(t, "```") || strings.HasPrefix(t, "~~~") {
			fenced = !fenced
			continue
		}
		if fenced {
			continue
		}
		if strings.HasPrefix(t, "<") {
			in = false
			continue
		}
		if strings.HasPrefix(t, "#") {
			in = strings.EqualFold(strings.TrimSpace(strings.TrimLeft(t, "#")), "Open follow-ups")
			continue
		}
		if !in || line != strings.TrimLeft(line, " \t") {
			continue
		}
		item, ok := strings.CutPrefix(t, "- ")
		if !ok {
			item, ok = strings.CutPrefix(t, "* ")
		}
		item = strings.TrimSpace(item)
		if !ok || item == "" || strings.EqualFold(strings.Trim(item, "\"'`."), "none") {
			continue
		}
		out = append(out, item)
	}
	return out
}

// JudgeInput is what the supervisor knows about an ended lane beside its run.
type JudgeInput struct {
	AgentErr     string // the agent process's failure ("" = it exited cleanly)
	Branch       string
	AttackDoc    string // the attack file the run cites ("" = none)
	Work         BranchWork
	MissingTests map[string]string // row id -> why
	Accepted     map[string]bool   // residual rows accepted for this lane
	Review       bool              // the item's state says this is a review lane
	GateOff      bool              // the supervisor itself runs with LOOPS_GATE=off
	// Base is the commit the lane started from: a review lane whose HEAD is
	// another one has moved it. A review lane with no Base is handed over.
	Base string
	// TestsChecked is true when the supervisor computed MissingTests, so "none
	// missing" differs from "not looked at". A lane judged without it is
	// handed over.
	TestsChecked bool
	// ReviewPulls are the reporter's pull requests the state saved for a
	// review lane; a review lane with none is handed over.
	ReviewPulls []ReviewPull
}

// AdvisoryOutcome reads how a private lane ended (BACKLOG-ADVISORY §3): done
// with a commit on its branch, and every end rule met on the supervisor's own
// reading of the lane's files, is a Branch; a needs-human decision, a pr event
// or any doubt about the advisory rules hands the advisory to the human (a
// private lane has no pull request to open); a run not done, or done without a
// commit, fails. A review lane never ends in a Branch: it ends with the human.
// The lane is not trusted: its own events can say anything, so the advisory and
// review signals come from the supervisor's state, `by user` decisions count
// for nothing, and only the state's acceptances waive a residual.
func (l LaneRun) AdvisoryOutcome(in JudgeInput) Outcome {
	agentErr, branch, work := in.AgentErr, in.Branch, in.Work
	o := Outcome{RunDir: l.Dir}
	if in.Review && in.Base != "" {
		if c := changedCode(in.Base, work); c != "" {
			o.NeedsHuman, o.Reason = true, "the lane changed code in a review run: "+c
			return o
		}
	}
	if l.Dir == "" || len(l.Events) == 0 {
		o.Reason = join("no loops run started", agentErr)
		return o
	}
	if in.Review && in.Base == "" {
		o.NeedsHuman, o.Reason = true, "the review lane's starting commit is unknown, so the supervisor cannot tell whether it moved HEAD"
		return o
	}
	st := run.Fold(l.Events)
	if st.Review && !in.Review {
		o.NeedsHuman, o.Reason = true, reviewClaim
		return o
	}
	var last *run.DecisionInfo
	if n := len(st.Decisions); n > 0 {
		last = &st.Decisions[n-1]
	}
	m, mapErr := l.surfaceMap()
	waived := !in.Review && residualWaived(st, last, m, mapErr, in.Accepted)
	switch {
	case last != nil && last.Topic == NeedsHumanTopic && !waived:
		o.NeedsHuman = true
		acc := in.Accepted
		if in.Review {
			acc = nil // a review accepts nothing
		}
		o.Reason = "needs-human: " + last.Note + residualList(st, last, m, mapErr, acc)
	case st.PR != "":
		o.NeedsHuman = true
		o.Reason = "the run recorded a pr event, but a private lane has no pull request to open"
	case !st.Ended:
		o.Reason = join("the agent stopped before ending its run (phase "+string(st.Phase)+")", agentErr)
	case st.Outcome != run.OutcomeDone && !waived:
		o.Reason = "the run ended " + st.Outcome
	case !in.Review && len(work.Commits) == 0:
		o.Reason = "the run ended done without a commit on the branch"
	default:
		return l.judgeEnd(in, st, m, mapErr, branch, o)
	}
	if last != nil && !o.NeedsHuman {
		o.Reason += "; last decision: " + last.Topic + ": " + last.Note
	}
	return o
}

// judgeEnd applies the advisory end rules to a lane that ended as done, or as
// a residual hand-off with every residual row accepted.
func (l LaneRun) judgeEnd(in JudgeInput, st run.State, m surface.Map, mapErr error, branch string, o Outcome) Outcome {
	hand := func(reason string) Outcome {
		o.NeedsHuman, o.Reason = true, CleanLine(reason)
		return o
	}
	switch {
	case l.SurfaceErr != "":
		return hand("surface.md was refused: " + oneLine(l.SurfaceErr, 300))
	case !st.Advisory:
		return hand("the run's events lack the advisory signal, but the supervisor's state says this is an advisory run")
	case !st.Review && in.Review:
		return hand("the supervisor's state says this is a review run, and the run's events do not")
	}
	switch {
	case in.Review && len(in.ReviewPulls) == 0:
		return hand("no reporter pull request is recorded for this review lane")
	case !in.Review && !in.TestsChecked:
		return hand("the tests of the fixed rows were never checked by the supervisor")
	case !in.Review && in.Branch == "":
		return hand("the lane has no branch to publish")
	}
	facts := run.AdvisoryFacts{Map: m, MapErr: mapErr, MapSHA: SurfaceSHA(l.Surface), MissingTests: in.MissingTests, Accepted: in.Accepted}
	var reasons []string
	if r := run.AdvisoryEnd(st, facts); r != "" {
		reasons = append(reasons, r)
	}
	if !in.Review && !in.GateOff {
		if r := run.EndReason(st); r != "" {
			reasons = append(reasons, r)
		}
	}
	if r := attackDocReason(st.Attack, in.AttackDoc); r != "" {
		reasons = append(reasons, r)
	}
	switch {
	case len(reasons) > 0:
		return hand(strings.Join(reasons, "; "))
	case in.Review:
		return hand("review only: the report goes to the human, who merges, improves or closes the pull request")
	}
	o.Branch = branch
	return o
}

// surfaceMap reads the lane's surface.md as the supervisor sees it.
func (l LaneRun) surfaceMap() (surface.Map, error) {
	if l.Surface == "" {
		return surface.Map{}, errors.New("surface.md is missing")
	}
	return surface.Parse(l.Surface)
}

// changedCode says what a review lane changed ("" = nothing).
func changedCode(base string, w BranchWork) string {
	var parts []string
	if n := len(w.Commits); n > 0 {
		parts = append(parts, fmt.Sprintf("%d commit(s) on its branch", n))
	}
	if w.Head != base {
		parts = append(parts, "HEAD is not the base commit")
	}
	if len(w.Dirty) > 0 {
		parts = append(parts, "uncommitted files: "+oneLine(strings.Join(capList(w.Dirty, 4), ", "), 200))
	}
	return strings.Join(parts, "; ")
}

// residualHandOff reports whether the lane ended the way the prompt tells it
// to with a residual: abandoned, its last decision needs-human, the note
// starting "residual:".
func residualHandOff(st run.State, last *run.DecisionInfo) bool {
	return last != nil && last.Topic == NeedsHumanTopic && st.Ended && st.Outcome == run.OutcomeAbandoned &&
		strings.HasPrefix(strings.TrimSpace(last.Note), "residual:")
}

// residualWaived reports whether a residual hand-off is judged as a done run:
// the map has residual rows and the state accepted every one.
func residualWaived(st run.State, last *run.DecisionInfo, m surface.Map, mapErr error, accepted map[string]bool) bool {
	if !residualHandOff(st, last) || mapErr != nil {
		return false
	}
	rows := m.In(surface.StateResidual)
	return len(rows) > 0 && !slices.ContainsFunc(rows, func(r surface.Row) bool { return !accepted[r.ID] })
}

// residualList names the residual rows of a hand-off, with what remains.
func residualList(st run.State, last *run.DecisionInfo, m surface.Map, mapErr error, accepted map[string]bool) string {
	if !residualHandOff(st, last) || mapErr != nil {
		return ""
	}
	var parts []string
	for _, r := range m.In(surface.StateResidual) {
		mark := ""
		if accepted[r.ID] {
			mark = " [accepted]"
		}
		parts = append(parts, r.ID+mark+": "+oneLine(ResidualText(r), 300))
	}
	if len(parts) == 0 {
		return ""
	}
	return "; residual rows: " + strings.Join(parts, "; ")
}

// attackDocReason is why the attack file does not back the attack the run's
// events record ("" = it does): it must read as an attack file with that round
// and verdict.
func attackDocReason(a run.AttackInfo, doc string) string {
	if a.Status == "" {
		return ""
	}
	if strings.TrimSpace(doc) == "" {
		return fmt.Sprintf("the attack file %s that the run cites is missing or empty", oneLine(a.Ref, 100))
	}
	d, err := qafile.Parse(a.Ref, doc)
	switch {
	case err != nil:
		return fmt.Sprintf("the attack file %s does not read: %s", oneLine(a.Ref, 100), oneLine(err.Error(), 200))
	case d.Kind != qafile.KindAttack:
		return fmt.Sprintf("%s is not an attack file", oneLine(a.Ref, 100))
	case d.Round != a.Round || d.Verdict != a.Status:
		return fmt.Sprintf("the attack file says round %d %s, and the run recorded round %d %s", d.Round, d.Verdict, a.Round, a.Status)
	}
	return ""
}
