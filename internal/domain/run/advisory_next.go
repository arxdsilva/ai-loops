package run

import (
	"fmt"
	"slices"
	"strings"
)

const mapStep = "surface.md holds the guarantee, the root cause, every place as a row with a decision, and search passes until one adds none (loops surface check)"

// nextAdvisory is Next for an advisory run: the same steps, with the map at
// plan, the attack after the lane verifiers, and a failed attack that goes
// back to plan.
func nextAdvisory(s State) string {
	l := attacksOf(s)
	if s.Review {
		return nextReview(s, l)
	}
	if s.Phase == PhasePlan {
		return nextAdvisoryPlan(s, l)
	}
	early := s.Phase.Index() < PhasePlan.Index()
	if !early && !l.replanHolds() {
		if text := handOver(s, l); text != "" {
			return text
		}
		return fmt.Sprintf("%s: go back to plan (loops run phase plan), not to the author: the map and the plan answer it first", failedText(l))
	}
	if !early && l.lastPlan != nil && !l.approved {
		return fmt.Sprintf("the plan is not approved: its newest review says CHANGES (plan-review.r%d.md): go back to plan (loops run phase plan) and have the plan approved before anything else", l.planFile())
	}
	open := slices.DeleteFunc(OpenFailures(s), func(v VerdictInfo) bool { return v.Name == verdictPlan || isAttackVerdict(v.Name) })
	base := nextPhase(s, open)
	switch {
	case early:
		return base
	case s.Phase == PhaseImplement:
		return "set each finished row to fixed, with its test, in surface.md; " + base
	case attackStands(s, l):
		return base
	case s.Phase == PhaseQA && len(open) == 0 && GateGreen(s):
		return "the gate is green: " + attackStep(s, l)
	case s.Phase == PhaseQA:
		return base + "; once every lane is VERIFIED, " + attackStep(s, l)
	case len(open) > 0:
		return base + "; then " + attackStep(s, l)
	}
	return "before anything else, " + attackStep(s, l)
}

// attackStep asks for the attack the run lacks.
func attackStep(s State, l attackLog) string {
	if s.Attack.Status != "" && s.Attack.Stale {
		return staleText(s, l)
	}
	return fmt.Sprintf("have a fresh bypass-tester attack it as round %d (%s) and ingest the file", l.nextRound(), attackFile(l.nextRound()))
}

func failedText(l attackLog) string {
	if len(l.open) == 0 {
		return fmt.Sprintf("attack r%d failed", l.failedRound)
	}
	return fmt.Sprintf("attack r%d failed on %s", l.failedRound, l.openText())
}

// handOver is the step when the same row failed too many rounds and the user
// has not ruled on it since, or "". A lane does not know its advisory's id.
func handOver(s State, l attackLog) string {
	for _, f := range l.open {
		n := len(l.fails[f.row])
		if n < maxRowFailures || slices.Contains(s.UserResiduals, f.row) {
			continue
		}
		if s.AdvisoryID == "" {
			return fmt.Sprintf("%s failed %d attack rounds: hand over: loops run decide --topic needs-human --note \"%s: <what still breaks it>\", then loops run end --outcome abandoned", f.row, n, f.row)
		}
		return fmt.Sprintf("%s failed %d attack rounds: ask the user: another plan, or accept what remains (loops run decide --topic %s%s --by user --note \"<why>\")", f.row, n, ResidualTopic, f.row)
	}
	return ""
}

func nextAdvisoryPlan(s State, l attackLog) string {
	if !l.replanHolds() {
		if text := handOver(s, l); text != "" {
			return text
		}
	}
	if l.lastPlan == nil {
		if l.failed {
			return failedText(l) + ": put a bypass in surface.md as fix or residual and a missing row with any decision, search again until a pass adds none (loops surface check), then spawn the planner, then the plan-reviewer"
		}
		return "check that " + mapStep + ", then spawn the planner, then the plan-reviewer"
	}
	switch {
	case l.lastPlan.Status == StatusApprove:
		return "the plan is approved: extract the lanes and enter implement" + gateSuffix(s, PhasePlan)
	case l.planRounds >= MaxPlanRounds && Asks(s, PhasePlan):
		return "plan rounds exhausted: ask the user about the open blocking items"
	case l.planRounds >= MaxPlanRounds:
		return "plan rounds exhausted: rule on each open blocking item yourself (loops run decide), have the planner apply the rulings, check the map (loops surface check), then enter implement"
	}
	return fmt.Sprintf("send plan-review.r%d.md back to the same planner (round %d of %d) and keep surface.md in step (loops surface check)", l.planFile(), l.planRounds+1, MaxPlanRounds)
}

// nextReview is the short path of a review run: research, map, attack,
// report, end.
func nextReview(s State, l attackLog) string {
	if editedSource(s) {
		return reviewEdited
	}
	switch s.Phase {
	case "", PhaseIntake:
		return nextIntake(s)
	case PhaseResearch:
		return "when the research briefs exist, write surface.md: every place as a row, open or safe, and search passes until one adds none (loops surface check); then enter qa: a review run has no plan and no implement phase" + gateSuffix(s, PhaseResearch)
	case PhasePlan, PhaseImplement:
		return "a review run has no plan and no implement phase: check the map (loops surface check), then enter qa"
	}
	const end = "write the report, then loops run end --outcome done"
	switch {
	case s.Attack.Status == "" || s.Attack.Stale:
		return strings.Replace(attackStep(s, l), "attack it", "attack the pull request", 1)
	case s.Attack.Status == StatusVerified:
		return "the attack found nothing more: " + end
	}
	return failedText(l) + ": set each of these rows to open in surface.md, record the attack and one more search as passes (loops surface check), " + end
}
