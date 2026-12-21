package run

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/arxdsilva/ai-loops/internal/domain/cleantext"
)

// briefDecisions is how many recent decisions Brief shows.
const briefDecisions = 5

// The memory-store decision (WORKFLOW §7): the lead records it with
// `loops run decide --topic memory-store --note "files: <why>"`.
const (
	MemoryStoreTopic = "memory-store"
	MemoryStoreFiles = "files"
)

// Who made a decision (Event.From for KindDecision).
const (
	ByLead = "lead"
	ByUser = "user"
)

// DecisionInfo is one recorded decision (KindDecision).
type DecisionInfo struct {
	Phase Phase     `json:"phase,omitempty"`
	By    string    `json:"by,omitempty"` // ByLead or ByUser
	Topic string    `json:"topic,omitempty"`
	Note  string    `json:"note"`
	Ref   string    `json:"ref,omitempty"`
	At    time.Time `json:"at"`
}

// askAliases maps the extra checkpoint names to phases. "approve" keeps the
// old --approve meaning (the plan); "pr" is the push and PR in product.
var askAliases = map[string]Phase{"approve": PhasePlan, "approval": PhasePlan, "pr": PhaseProduct}

// ParseAsk parses a checkpoint list (WORKFLOW §2.7): phase names, the
// aliases approve/approval (plan) and pr (product), "all", or "none". Items
// are separated by commas or spaces and case is ignored. The result is in
// workflow order without duplicates; an empty list or "none" yields nil.
// Unknown items are reported in the error and left out of the result.
func ParseAsk(s string) ([]Phase, error) {
	set := map[Phase]bool{}
	var unknown []string
	for _, f := range strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return r == ',' || r == ' ' || r == '\t' }) {
		switch {
		case f == "none":
		case f == "all":
			for _, p := range Phases {
				set[p] = true
			}
		case Phase(f).Index() >= 0:
			set[Phase(f)] = true
		case askAliases[f] != "":
			set[askAliases[f]] = true
		default:
			unknown = append(unknown, f)
		}
	}
	var out []Phase
	for _, p := range Phases {
		if set[p] {
			out = append(out, p)
		}
	}
	if len(unknown) > 0 {
		return out, fmt.Errorf("unknown checkpoint %s (want phase names %v, approve, pr, all or none)", strings.Join(unknown, ", "), Phases)
	}
	return out, nil
}

// FormatAsk renders a checkpoint list for an ask event and for people: the
// phases joined by commas, or "none".
func FormatAsk(ps []Phase) string {
	if len(ps) == 0 {
		return "none"
	}
	ss := make([]string, len(ps))
	for i, p := range ps {
		ss[i] = string(p)
	}
	return strings.Join(ss, ",")
}

// MockupPending reports whether the run must still show its mockup to the
// user: the triage kept the mockup step (touch ui), the user opted into the
// plan checkpoint and no decision by the user on the topic mockup is recorded. The lead's own decision never counts.
func MockupPending(s State) bool {
	if Skips(s, StepMockup) || !Asks(s, PhasePlan) {
		return false
	}
	for _, d := range s.Decisions {
		if d.By == ByUser && d.Topic == TopicMockup {
			return false
		}
	}
	return true
}

// Asks reports whether the lead stops for the user at phase p.
func Asks(s State, p Phase) bool { return slices.Contains(s.Ask, p) }

// OpenFailures returns, per verdict name, the latest verdict when it is
// FAILED or CHANGES: the work the run still owes. Order is first-seen.
func OpenFailures(s State) []VerdictInfo {
	latest := map[string]VerdictInfo{}
	var order []string
	for _, v := range s.Verdicts {
		if _, ok := latest[v.Name]; !ok {
			order = append(order, v.Name)
		}
		latest[v.Name] = v
	}
	var out []VerdictInfo
	for _, n := range order {
		if n == VerdictUI {
			continue
		}
		if v := latest[n]; v.Status == StatusFailed || v.Status == StatusChanges {
			out = append(out, v)
		}
	}
	return out
}

// Running returns the lanes still running.
func Running(s State) []Lane {
	var out []Lane
	for _, l := range s.Lanes {
		if l.Running {
			out = append(out, l)
		}
	}
	return out
}

// Next is the lead's next step for the state, in one line (WORKFLOW §2.7).
// It is a reminder derived from the events, not a decision: the lead still
// reads the phase's outputs before acting.
func Next(s State) string {
	if s.Ended {
		return "the run has ended (" + s.Outcome + "); start a new one for new work"
	}
	if n := len(Running(s)); n > 0 {
		return fmt.Sprintf("wait for the %d running agent(s), then act on their reports", n)
	}
	if s.Advisory {
		return nextAdvisory(s)
	}
	return nextPhase(s, OpenFailures(s))
}

// nextPhase is the next step of the phase the run is in.
func nextPhase(s State, open []VerdictInfo) string {
	switch s.Phase {
	case "", PhaseIntake:
		return nextIntake(s)
	case PhaseResearch:
		return nextResearch(s)
	case PhasePlan:
		return nextPlan(s)
	case PhaseImplement:
		if len(s.Triage.Skip) > 0 && !s.Triage.Recheck {
			return "every lane has reported: recheck the triage against the real diff (loops run triage --recheck --files N), then enter qa" + gateSuffix(s, PhaseImplement)
		}
		return "every lane has reported: enter qa and verify each report" + gateSuffix(s, PhaseImplement)
	case PhaseQA:
		return nextQA(s, open)
	case PhaseProduct:
		return nextProduct(s, open)
	case PhaseReflect:
		if reflectFirst(s) && !visited(s, PhaseProduct) {
			return "when reflection.md and the memory pages are written: enter product (the PR commit carries the pages)" + gateSuffix(s, PhaseReflect)
		}
		if Skips(s, StepReflect) && minimal(s.Triage) {
			return runLabel(s.Triage) + " run: no reflection.md; put the outcome, decisions and overrides in your summary (post overrides.md if an override was recorded), then loops run end --outcome done" + gateSuffix(s, PhaseReflect)
		}
		if Skips(s, StepReflect) {
			return "triage skipped the reflector: write a short reflection.md yourself (outcome, triage, decisions, overrides), then loops run end --outcome done" + gateSuffix(s, PhaseReflect)
		}
		return "when reflection.md is written: loops run end --outcome done" + gateSuffix(s, PhaseReflect)
	}
	return "continue the phase"
}

func nextIntake(s State) string {
	charter := "write charter.md"
	if minimal(s.Triage) && !s.Advisory {
		charter = "write a short charter.md (the goal and the ACs only)"
	}
	switch {
	case s.Triage.Tier == "":
		return "triage the request (loops run triage), write charter.md, record the checkpoints (loops run ask), then enter research"
	case researchSkipped(s) && !Skips(s, StepResearchHardware):
		return charter + ", record the checkpoints (loops run ask), run loops lang detect --write and loops hw --write, then enter plan: triage skipped the researchers"
	case researchSkipped(s):
		return charter + ", record the checkpoints (loops run ask), run loops lang detect --write, then enter plan: triage skipped research"
	}
	return charter + ", record the checkpoints (loops run ask), then enter research"
}

// nextResearch names the research outputs to wait for, the lead's own
// loops hw --write, and the research-backed clarify when the user asked.
func nextResearch(s State) string {
	n := researchRuns(s)
	out := "when the three researcher briefs exist"
	if n < len(researchAgents) {
		out = fmt.Sprintf("when the %d researcher brief(s) triage kept exist", n)
	}
	if !Skips(s, StepMockup) {
		switch {
		case n == len(researchAgents):
			out = "when the three researcher briefs and the ui-researcher's research/ui.md exist"
		case n > 0:
			out = fmt.Sprintf("when the %d researcher brief(s) triage kept and the ui-researcher's research/ui.md exist", n)
		default:
			out = "when the ui-researcher's research/ui.md exists"
		}
	}
	if !Skips(s, StepResearchHardware) {
		out = "run loops hw --write yourself; " + out
	}
	if s.Triage.Signals.ClarifyResearch {
		return out + ", clarify again with the briefs (loops:clarify, research session) and update the charter, then enter plan" + gateSuffix(s, PhaseResearch)
	}
	return out + ", enter plan" + gateSuffix(s, PhaseResearch)
}

// PhaseRefusal is why `loops run phase to` must not be recorded, or "". A run
// leaves intake only once it is triaged (WORKFLOW §2.8), so no run silently
// pays for the full workflow; runs already past intake are never refused.
func PhaseRefusal(s State, to Phase) string {
	if to == PhaseImplement && MockupPending(s) {
		return "the user opted into the plan checkpoint, so the mockup needs their approval before implement (WORKFLOW §2.2): show the mockup and the before screenshots and record loops run decide --by user --topic mockup --note \"<answer>\""
	}
	if s.Triage.Tier != "" || to.Index() <= PhaseIntake.Index() || s.Phase.Index() > PhaseIntake.Index() {
		return ""
	}
	return "the run is not triaged: run loops run triage --kind <docs|typo|config|test|bugfix|feature|refactor|upgrade> --files <estimate> [--touches …] [--unclear] (or --full) first (WORKFLOW §2.8)"
}

func nextProduct(s State, open []VerdictInfo) string {
	if len(open) > 0 {
		return fmt.Sprintf("%s is %s: send its proof to the owning lane (product round %d of %d)", open[0].Name, open[0].Status, ProductRounds(s)+1, MaxProductRounds)
	}
	if s.PR != "" && reflectFirst(s) && visited(s, PhaseReflect) {
		return "the PR is open and reflect ran: loops run end --outcome done" + gateSuffix(s, PhaseProduct)
	}
	if s.PR != "" {
		return "the PR is open: enter reflect" + gateSuffix(s, PhaseProduct)
	}
	if Skips(s, StepProductProof) && UIProofsRequired(s) {
		return "triage skipped the manual proof: take the after screenshots (proofs/ui/, skills/design), write pr.md mapping each AC to its test or gate evidence with the mockup and the before/after pairs, run loops run ui-check, then branch, commit, push and open the PR yourself" + gateSuffix(s, PhaseProduct)
	}
	if Skips(s, StepProductProof) {
		return "triage skipped the manual proof: write pr.md mapping each AC to its test or gate evidence, then branch, commit, push and open the PR yourself" + gateSuffix(s, PhaseProduct)
	}
	return "have the product-reviewer prove every AC, then open the PR" + gateSuffix(s, PhaseProduct)
}

func mockupNote(s State) string {
	if Skips(s, StepMockup) {
		return ""
	}
	r := "the ui-reviewer (both lenses)"
	if UIReviewers(s) == 2 {
		r = "the 2 ui-reviewers (visual/consistency, UX/accessibility)"
	}
	return "spawn the ui-planner (loops:design: research/design.md, the mockup, the before screenshots), then " + r + " against research/ui.md (WORKFLOW §2.2), then "
}

// latestStatus is the status of the latest verdict named name, "" when none.
func latestStatus(s State, name string) string {
	last := ""
	for _, v := range s.Verdicts {
		if v.Name == name {
			last = v.Status
		}
	}
	return last
}

// hasDecision reports whether a decision on topic is recorded.
func hasDecision(s State, topic string) bool {
	for _, d := range s.Decisions {
		if d.Topic == topic {
			return true
		}
	}
	return false
}

// exhaustedText is the step once review rounds ran out: ask the user when the
// plan checkpoint is on, else rule yourself.
func exhaustedText(s State, ask, rule string) string {
	if Asks(s, PhasePlan) {
		return ask
	}
	return rule
}

// nextUI is the lead's next step once the ui reviews have started.
func nextUI(s State) string {
	n := UIRounds(s)
	done := latestStatus(s, VerdictUI) == StatusApprove
	if !done && n >= MaxPlanRounds {
		if !hasDecision(s, TopicUIReview) {
			return exhaustedText(s,
				"ui rounds exhausted: ask the user about the open ui items",
				"ui rounds exhausted: rule on each open ui item yourself, preferring the choice cheapest to redo (loops run decide --topic ui-review)")
		}
		done = true
	}
	if !done {
		return fmt.Sprintf("send the round %d ui review(s) back to the same ui-planner (ui round %d of %d)", n, n+1, MaxPlanRounds)
	}
	if MockupPending(s) {
		return "the ui track is done: the user opted into the plan checkpoint, so show them the mockup and the before screenshots and record loops run decide --by user --topic mockup --note \"<answer>\", then extract the lanes and enter implement" + gateSuffix(s, PhasePlan)
	}
	return "the ui track is done: extract the lanes and enter implement" + gateSuffix(s, PhasePlan)
}

// planExhausted is the step once the plan rounds ran out.
func planExhausted(s State) string {
	out := exhaustedText(s,
		"plan rounds exhausted: ask the user about the open blocking items",
		"plan rounds exhausted: rule on each open blocking item yourself (loops run decide), then have the planner apply the rulings")
	if !Skips(s, StepMockup) {
		out += "; then " + mockupNote(s) + "extract the lanes and enter implement"
	}
	return out
}

func nextPlan(s State) string {
	if !Skips(s, StepMockup) && UIRounds(s) > 0 {
		return nextUI(s)
	}
	last := latestStatus(s, "plan")
	ui := !Skips(s, StepMockup)
	switch {
	case last == StatusApprove:
		return "the plan is approved: " + mockupNote(s) + "extract the lanes and enter implement" + gateSuffix(s, PhasePlan)
	case last == StatusChanges && s.PlanRounds >= MaxPlanRounds:
		return planExhausted(s)
	case last == StatusChanges:
		return fmt.Sprintf("send plan-review.r%d.md back to the same planner (round %d of %d)", s.PlanRounds, s.PlanRounds+1, MaxPlanRounds)
	case Skips(s, StepPlanner):
		out := "triage skipped the planner: write a short plan.v1.md yourself (one lane per AC), run loops plan check on it, " + mockupNote(s)
		if ui {
			return out + "enter implement" + gateSuffix(s, PhasePlan)
		}
		return out + "then enter implement" + gateSuffix(s, PhasePlan)
	case Skips(s, StepPlanReview):
		return "spawn the planner (triage skipped the plan-reviewer); when plan.v1.md passes loops plan check, " + mockupNote(s) + "enter implement" + gateSuffix(s, PhasePlan)
	}
	return "spawn the planner, then the plan-reviewer"
}

func nextQA(s State, open []VerdictInfo) string {
	if len(open) > 0 {
		v := open[0]
		switch {
		case v.Round >= MaxQARounds && Asks(s, PhaseQA):
			return v.Name + " failed " + fmt.Sprint(v.Round) + " rounds: ask the user"
		case v.Round >= MaxQARounds:
			return v.Name + " failed " + fmt.Sprint(v.Round) + " rounds: decide yourself (re-plan the lane, move the claim to Open items, or end the run failed) and record it with loops run decide"
		case v.Round >= EscalateAfter:
			return v.Name + " failed twice: the author states the premise (ENGINEERING §11); relaunch it one model tier up"
		}
		return "send " + v.Name + " back to its author with the QA file (round " + fmt.Sprint(v.Round+1) + ")"
	}
	if g, ok := latestAll(s); ok {
		switch {
		case GateGreen(s):
			if reflectFirst(s) && !visited(s, PhaseReflect) {
				return "the gate is green: enter reflect (file store: the memory pages go in the PR commit)" + gateSuffix(s, PhaseQA)
			}
			if !Skips(s, StepProductProof) {
				return "the gate is green: enter product and resume the product-reviewer with Gate: green and the lanes changed since it started" + gateSuffix(s, PhaseQA)
			}
			return "the gate is green: enter product" + gateSuffix(s, PhaseQA)
		case s.FileChecksOnly:
			return "the full gate failed only per-file checks (coverage, arch), which a scoped gate judges the same way: send the failures in the run's files to their owners (loops run loopback --from gate --to <id>); when they report, re-check with loops gate --pkgs " + ScopeArg(s.Unchecked) + ", never the full gate again"
		case g.OK && len(s.Unchecked) > 0:
			return "the full gate ran (green) and runs once per run: when the fixing lanes report, re-check what changed after it with loops gate --pkgs " + ScopeArg(s.Unchecked) + " (each owner's scope run counts), never the full gate again"
		case !g.OK && redUnchanged(s):
			return "the full gate is red: send each failure to its owning lane (loops run loopback --from gate --to <id>); when the fixes are re-verified, run loops gate once more (never on an unchanged tree)"
		}
	}
	return qaTail(s)
}

// qaTail is the QA tail (WORKFLOW §2.4): the full gate, the quality pass and
// the security pass start together when the last lane reports, and product
// proofs start once every lane is VERIFIED.
func qaTail(s State) string {
	prefix := "when the last lane reports, "
	if Skips(s, StepQAVerify) {
		prefix = "triage skipped the verifiers: "
	}
	todo := []string{"loops gate in the background"}
	if !Skips(s, StepQuality) {
		todo = append(todo, "the quality pass")
	}
	if !Skips(s, StepSecurity) {
		todo = append(todo, "the security pass")
	}
	text := prefix + "run loops gate"
	if len(todo) > 1 {
		text = prefix + "start together " + strings.Join(todo, ", ")
	}
	if !Skips(s, StepProductProof) {
		text += "; once every lane is VERIFIED, spawn the product-reviewer with Gate: pending (stay in qa)"
	}
	return text
}

// reflectFirst reports whether the latest memory-store decision picked the
// file store, which runs reflect before product. A skipped reflector writes
// no pages, so the run keeps the default order.
func reflectFirst(s State) bool {
	if Skips(s, StepReflect) {
		return false
	}
	for i := len(s.Decisions) - 1; i >= 0; i-- {
		d := s.Decisions[i]
		if d.Topic != MemoryStoreTopic {
			continue
		}
		f := strings.Fields(d.Note)
		return len(f) > 0 && strings.TrimRight(f[0], ":,") == MemoryStoreFiles
	}
	return false
}

// visited reports whether the run has entered phase p.
func visited(s State, p Phase) bool {
	for _, e := range s.PhaseLog {
		if e.Phase == p {
			return true
		}
	}
	return false
}

// ProductRounds is the number of product rounds that sent work back: the
// distinct rounds among product-phase loop-backs, so a loop-back recorded
// twice, or one round failing several lanes, counts once.
func ProductRounds(s State) int {
	rounds := map[int]bool{}
	for _, lb := range s.LoopBacks {
		if lb.Phase == PhaseProduct {
			rounds[lb.Round] = true
		}
	}
	return len(rounds)
}

// HasLoopBack reports whether evs already hold a loop-back with this from,
// to, phase and round. The note is not compared (WORKFLOW §5).
func HasLoopBack(evs []Event, from, to string, p Phase, round int) bool {
	for _, e := range evs {
		if e.Kind == KindLoopBack && e.From == from && e.To == to && e.Phase == p && e.Round == round {
			return true
		}
	}
	return false
}

// gateSuffix is the checkpoint suffix for leaving phase p.
func gateSuffix(s State, p Phase) string {
	if Asks(s, p) {
		return " (checkpoint: ask the user first)"
	}
	return ""
}

// Brief renders the lead's re-anchor (`loops run brief`, the session-start
// hook): who it is, the scope files, where the run stands, what is owed and
// the next step. dir is the run directory.
func Brief(s State, dir string) string {
	var b strings.Builder
	// Names, notes and refs come from tickets and agents, so each line is
	// cleaned as a whole before it is written.
	line := func(format string, args ...any) {
		b.WriteString(cleantext.Line(fmt.Sprintf(format, args...)) + "\n")
	}
	ticket := ""
	if s.Ticket != "" {
		ticket = ", ticket " + s.Ticket
	}
	line("You are the lead (master agent) of loops run %s: %q%s.", s.ID, s.Title, ticket)
	if dir != "" {
		line("Scope: %s/charter.md (goal, ACs, scope, decisions); plan: the latest %s/plan.v<N>.md.", dir, dir)
	}
	line("Phase: %s%s.", s.Phase, phasePath(s.PhaseLog))
	if len(s.Ask) == 0 {
		line("Checkpoints: none. You decide every phase yourself and record each decision (loops run decide).")
	} else {
		line("Checkpoints: %s. Ask the user there; decide everything else yourself.", FormatAsk(s.Ask))
	}
	if t := s.Triage; t.Tier != "" {
		line("Triage: %s (%s); skipped: %s; loops gate always runs.", t.Label(), t.Signals, JoinSteps(Skipped(s)))
	}
	if r := Running(s); len(r) > 0 {
		names := make([]string, len(r))
		for i, l := range r {
			names[i] = laneName(l)
		}
		line("Running: %s.", strings.Join(names, ", "))
	}
	ver, failed := verdictCounts(s.Verdicts)
	line("Verdicts: %d verified, %d open failures; loop-backs %d.", ver, failed, len(s.LoopBacks))
	for i, v := range OpenFailures(s) {
		if i == 3 {
			line("  …")
			break
		}
		line("  open: %s %s (round %d, %s)", v.Name, v.Status, v.Round, v.Ref)
	}
	for _, g := range s.Gates {
		if g.Name == GateAll {
			state := "red"
			switch {
			case GateGreen(s) && !g.OK:
				state = "green (the full gate's per-file failures re-checked on every edited file)"
			case GateGreen(s):
				state = "green"
			case s.FileChecksOnly:
				state = "red on per-file checks only: re-check with loops gate --pkgs " + ScopeArg(s.Unchecked) + " after the fixes, not the full gate"
			case g.OK && len(s.Unchecked) > 0:
				state = "green, but sources changed since: re-check with loops gate --pkgs " + ScopeArg(s.Unchecked) + ", not the full gate"
			case g.OK:
				state = "green, but sources changed since"
			}
			line("Gate: %s.", state)
		}
	}
	if s.PR != "" {
		line("PR: %s.", s.PR)
	}
	if len(s.Decisions) > 0 {
		line("Decisions (latest last):")
		ds := s.Decisions
		if len(ds) > briefDecisions {
			ds = ds[len(ds)-briefDecisions:]
		}
		for _, d := range ds {
			line("  [%s] %s: %s: %s", d.Phase, d.By, d.Topic, d.Note)
		}
	}
	line("Next: %s.", Next(s))
	return b.String()
}

func phasePath(log []PhaseEntry) string {
	if len(log) < 2 {
		return ""
	}
	ps := make([]string, len(log))
	for i, e := range log {
		ps[i] = string(e.Phase)
	}
	return " (path " + strings.Join(ps, " → ") + ")"
}

func laneName(l Lane) string {
	if l.Label != "" {
		return l.Label
	}
	if l.Role != "" {
		return l.Role
	}
	return l.Agent
}

// verdictCounts counts latest verdicts per name: verified, and open failures.
func verdictCounts(vs []VerdictInfo) (verified, failed int) {
	latest := map[string]string{}
	for _, v := range vs {
		latest[v.Name] = v.Status
	}
	for _, st := range latest {
		switch st {
		case StatusVerified, StatusApprove:
			verified++
		case StatusFailed, StatusChanges:
			failed++
		}
	}
	return verified, failed
}

// runLabel names a minimal run (a trivial or a short one) in the next step.
func runLabel(t Triage) string {
	if t.Short {
		return "short"
	}
	return "trivial"
}
