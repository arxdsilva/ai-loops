package run

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/arxdsilva/ai-loops/internal/domain/surface"
)

// NoteAdvisory is the name of the note event that marks a run as an advisory
// run: Target is the advisory's GHSA id, or "" in a lane, which must not know
// it.
const NoteAdvisory = "advisory"

// ResidualTopic starts the topic of a decision on a residual row
// ("residual:S2").
const ResidualTopic = "residual:"

const reviewEdited = "a review run must not change code, and this one changed source: end it with `loops run end --outcome abandoned` and review again from a clean checkout"

// AdvisoryFacts is what the advisory rules need beside the run's events.
type AdvisoryFacts struct {
	Map          surface.Map
	MapErr       error             // missing or unreadable: refuses
	MapSHA       string            // of the surface.md just read
	MissingTests map[string]string // row id -> why
	Accepted     map[string]bool   // rows the supervisor's state accepts
	TrustUser    bool              // count `by user` decisions: direct runs only
}

// The rules below return every reason at once, on one line, rows first and
// in map order. Each reason names its row and the next step. In doubt they
// refuse; in a run without the advisory signal they say nothing.

// AdvisoryPlan is why the plan of an advisory run may not be approved ("" =
// it may).
func AdvisoryPlan(s State, f AdvisoryFacts) string {
	switch {
	case !s.Advisory:
		return ""
	case s.Review:
		return "a review run has no plan to approve: go on with `loops run phase qa` and the attack"
	}
	return join(mapReasons(f, func() []string { return planRows(f.Map, attacksOf(s), true) }))
}

// AdvisoryEnter is why an advisory run may not enter phase to ("" = it may).
// Research and plan are always open, so a refused run can go back.
func AdvisoryEnter(s State, to Phase, f AdvisoryFacts) string {
	if !s.Advisory || to.Index() < PhaseImplement.Index() {
		return ""
	}
	if s.Review {
		if to == PhaseImplement {
			return "a review run changes nothing, so it has no implement phase: go on with `loops run phase qa` and the attack"
		}
		return join(mapReasons(f, func() []string { return problems(f.Map.Check(surface.StageReview)) }))
	}
	l := attacksOf(s)
	return join(approvalReasons(l), mapReasons(f, func() []string { return planRows(f.Map, l, false) }))
}

// approvalReasons refuses to implement, go further or end on a plan nobody
// approved: the first one, or the one that answers a failed attack.
func approvalReasons(l attackLog) []string {
	if l.failed || l.approved {
		return replanReasons(l)
	}
	return []string{fmt.Sprintf("the plan is not approved: in the plan phase (`loops run phase plan`), have the plan-reviewer review it and record `loops run verdict --name plan --status APPROVE`, or CHANGES (after %d rounds rule on the open items yourself and go on)", MaxPlanRounds)}
}

// AdvisoryEnd is why an advisory run may not end done ("" = it may). `run
// end`, the supervisor's judge and accept all ask it.
func AdvisoryEnd(s State, f AdvisoryFacts) string {
	if !s.Advisory {
		return ""
	}
	l := attacksOf(s)
	rows := mapReasons(f, func() []string { return endRows(s, f, l) })
	if s.Review {
		return join(rows, reviewReasons(s, l))
	}
	return join(rows, attackReasons(s, f, l))
}

func join(parts ...[]string) string { return strings.Join(slices.Concat(parts...), "; ") }

func problems(ps []surface.Problem) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.String()
	}
	return out
}

// mapReasons is rows, or why there is no map to take them from.
func mapReasons(f AdvisoryFacts, rows func() []string) []string {
	if f.MapErr == nil {
		return rows()
	}
	return []string{"surface.md: " + strings.ReplaceAll(f.MapErr.Error(), "\n", "; ") + " (write or correct it until `loops surface check` passes)"}
}

// replanReasons refuses to go on after a failed attack that no replan
// followed.
func replanReasons(l attackLog) []string {
	if l.replanHolds() {
		return nil
	}
	return []string{fmt.Sprintf("attack r%d failed and no approved replan followed it: go back with `loops run phase plan`, have the new plan approved, then attack again as round %d with a fresh bypass-tester", l.failedRound, l.nextRound())}
}

// planRows refuses what may not go on to implement: an undecided row, and a
// finding of the attack that the map does not answer. At approval a bypassed
// row must be fix or residual; later it may be fixed, because only the next
// VERIFIED round closes the finding.
func planRows(m surface.Map, l attackLog, approval bool) []string {
	by := byRow(m.Check(surface.StagePlan))
	out := by[""]
	for _, r := range m.Rows {
		out = append(out, by[r.ID]...)
		bypass, _ := l.openOn(r.ID)
		switch {
		case !bypass:
		case r.State == surface.StateSafe:
			out = append(out, r.ID+": the attack bypassed it, so it is not safe: set it to fix or residual")
		case r.State == surface.StateFixed && approval:
			out = append(out, r.ID+": the attack bypassed it: set it to fix with a test for the bypass, or to residual")
		}
	}
	var open []string
	for _, f := range l.open {
		open = append(open, f.row)
	}
	return append(out, lacking(m, open)...)
}

// lacking names the rows of an attack that the map does not hold.
func lacking(m surface.Map, rows []string) []string {
	var out []string
	for i, id := range rows {
		if _, ok := m.Row(id); !ok && !slices.Contains(rows[:i], id) {
			out = append(out, id+": an attack named it and the map lacks it: add the row with a decision, and the pass that found it")
		}
	}
	return out
}

// byRow groups problems by their row; "" holds those about the whole map.
func byRow(ps []surface.Problem) map[string][]string {
	out := map[string][]string{}
	for _, p := range ps {
		out[p.Row] = append(out[p.Row], p.String())
	}
	return out
}

// endRows refuses each row that is not finished: undecided, without its test,
// a residual no human decided, or left out after an attack named it.
func endRows(s State, f AdvisoryFacts, l attackLog) []string {
	st := surface.StageEnd
	if s.Review {
		st = surface.StageReview
	}
	by := byRow(f.Map.Check(st))
	out := by[""]
	for _, r := range f.Map.Rows {
		out = append(out, by[r.ID]...)
		if why, ok := f.MissingTests[r.ID]; ok {
			out = append(out, missingTest(r.ID, why))
		}
		if r.State == surface.StateResidual && !f.Accepted[r.ID] && !(f.TrustUser && slices.Contains(s.UserResiduals, r.ID)) {
			out = append(out, undecided(r.ID, s.Review, f.TrustUser))
		}
		if bypass, missing := l.openOn(r.ID); s.Review && (bypass || missing) && r.State != surface.StateOpen {
			out = append(out, r.ID+": the attack found it broken: set it to open, the report lists it")
		}
	}
	for _, id := range slices.Sorted(maps.Keys(f.MissingTests)) {
		if _, ok := f.Map.Row(id); !ok {
			out = append(out, missingTest(id, f.MissingTests[id]))
		}
	}
	return append(out, lacking(f.Map, l.named)...)
}

func missingTest(row, why string) string {
	return row + ": " + why + ": add the test, or correct the row's evidence"
}

// undecided says who may decide a residual row and how.
func undecided(row string, review, direct bool) string {
	switch {
	case review:
		return row + ": a review run accepts no residual: set it to open, the report lists it"
	case direct:
		return fmt.Sprintf("%s: a residual the user has not decided: ask, then `loops run decide --topic %s%s --by user --note \"<why>\"`, or fix it", row, ResidualTopic, row)
	}
	return fmt.Sprintf("%s: a residual the human has not accepted: hand over, they answer with `loops backlog --source advisories finish adv-<n> --accept %s --note \"<why>\"`, or fix it", row, row)
}

// attackReasons refuses a fix whose plan nobody approved, or that no attack
// verified as it is now.
func attackReasons(s State, f AdvisoryFacts, l attackLog) []string {
	a := s.Attack
	out := approvalReasons(l)
	if a.Status == "" {
		return append(out, noAttack())
	}
	if a.Status != StatusVerified && len(out) == 0 {
		out = append(out, fmt.Sprintf("attack r%d is %s, not VERIFIED: attack again as round %d with a fresh bypass-tester", a.Round, a.Status, l.nextRound()))
	}
	if a.Stale {
		out = append(out, staleText(s, l))
	}
	if f.MapSHA == "" || a.MapSHA != f.MapSHA {
		out = append(out, fmt.Sprintf("the map changed after attack r%d: attack again as round %d with a fresh bypass-tester", a.Round, l.nextRound()))
	}
	return out
}

// reviewReasons refuses a review run that changed something, or that no
// attack finished. A FAILED attack is a result here: its rows are the report.
func reviewReasons(s State, l attackLog) []string {
	var out []string
	if editedSource(s) {
		out = append(out, reviewEdited)
	}
	a := s.Attack
	switch {
	case a.Status == "":
		return append(out, noAttack())
	case a.Stale:
		out = append(out, staleText(s, l))
	}
	switch {
	case a.Status == StatusVerified:
	case a.Status != StatusFailed:
		out = append(out, fmt.Sprintf("attack r%d is %s, neither VERIFIED nor FAILED: attack again as round %d with a fresh bypass-tester", a.Round, a.Status, l.nextRound()))
	case len(l.open) == 0:
		out = append(out, fmt.Sprintf("attack r%d failed but names no row: attack again as round %d with a fresh bypass-tester", a.Round, l.nextRound()))
	}
	return out
}

func noAttack() string {
	return "no attack on record: have a fresh bypass-tester write " + attackFile(1) + ", then record it with `loops run ingest <run dir>/" + attackFile(1) + "`"
}

// editedSource reports whether the run ever edited a source file, checked by
// a gate or not.
func editedSource(s State) bool {
	return s.SourceDirty || s.GoDirty || !s.LastSourceChange.IsZero() || !s.LastGoChange.IsZero()
}

// KeepAdvisory refuses a triage that would let an advisory run skip a step it
// must keep, run short, or become a review run late.
func KeepAdvisory(s State, sig Signals, skip []Step, short bool) error {
	if !s.Advisory && !sig.Advisory {
		if sig.Review {
			return errors.New("--review is for advisory runs only: pass --advisory too")
		}
		return nil
	}
	if short {
		return errors.New("an advisory run keeps every check that guards the fix: drop --short")
	}
	var kept []Step
	for _, st := range keptSteps(sig.Review) {
		if slices.Contains(skip, st) {
			kept = append(kept, st)
		}
	}
	if len(kept) > 0 {
		return fmt.Errorf("an advisory run always runs %s: drop it from --skip", JoinSteps(kept))
	}
	if sig.Review && !s.Review && (s.Triage.Tier != "" || s.Phase.Index() > PhaseIntake.Index()) {
		return errors.New("this run began as a fix, so it cannot become a review run: drop --review, or start a new run and triage it with --advisory --review first")
	}
	return nil
}
