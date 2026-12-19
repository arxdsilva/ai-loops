package run

import (
	"fmt"
	"math/rand/v2"
	"strings"
	"testing"
)

// walk replays a run step by step: every step is asked of the same rule that
// the binary asks before it records the step, so a path that dead-ends or
// opens too early shows here ("Paths walked" of the plan).
type walk struct {
	t   *testing.T
	evs []Event
	f   AdvisoryFacts
}

func newWalk(t *testing.T, evs ...Event) *walk { return &walk{t: t, evs: evs} }

func (w *walk) state() State { return state(w.evs...) }

func (w *walk) rows(rows ...string) {
	w.t.Helper()
	w.f.Map = theMap(w.t, rows...)
	w.f.MapSHA = strings.Join(rows, ",")
}

func (w *walk) enter(p Phase) {
	w.t.Helper()
	wantAllowed(w.t, "enter "+string(p), AdvisoryEnter(w.state(), p, w.f))
	w.evs = append(w.evs, phase(p))
}

func (w *walk) notEnter(p Phase, want ...string) {
	w.t.Helper()
	wantRefused(w.t, "enter "+string(p), AdvisoryEnter(w.state(), p, w.f), want...)
}

func (w *walk) approve() {
	w.t.Helper()
	wantAllowed(w.t, "approve", AdvisoryPlan(w.state(), w.f))
	w.evs = append(w.evs, approve)
}

func (w *walk) edit() { w.evs = append(w.evs, sourceEdit) }

func (w *walk) attack(round int, findings ...string) {
	evs := attacked(round, findings...)
	evs[0].Note = "map:" + w.f.MapSHA
	w.evs = append(w.evs, evs...)
}

func (w *walk) next(want string) {
	w.t.Helper()
	if got := Next(w.state()); !strings.Contains(got, want) {
		w.t.Errorf("Next = %q, want %q in it", got, want)
	}
}

func (w *walk) done() {
	w.t.Helper()
	wantAllowed(w.t, "end done", AdvisoryEnd(w.state(), w.f))
}

func (w *walk) notDone(want ...string) {
	w.t.Helper()
	wantRefused(w.t, "end done", AdvisoryEnd(w.state(), w.f), want...)
}

// toQA is the way every fix run starts.
func toQA(w *walk) {
	w.t.Helper()
	w.enter(PhaseResearch)
	w.enter(PhasePlan)
	w.rows("S1 fix", "S4 fix", "S5 safe")
	w.approve()
	w.enter(PhaseImplement)
	w.edit()
	w.notDone("S1: not fixed yet", "S4: not fixed yet", "no attack")
	w.rows("S1 fixed", "S4 fixed", "S5 safe")
	w.enter(PhaseQA)
	w.notDone("no attack")
}

func TestPath_CleanRun(t *testing.T) {
	w := newWalk(t, fixTriage)
	toQA(w)
	w.attack(1)
	w.enter(PhaseProduct)
	w.enter(PhaseReflect)
	w.done()
}

func TestPath_AttackFailedThenFixed(t *testing.T) {
	w := newWalk(t, fixTriage)
	toQA(w)
	w.attack(1, "S4")
	w.next("loops run phase plan")
	w.notEnter(PhaseImplement, "attack r1 failed")
	w.notEnter(PhaseProduct, "attack r1 failed")
	w.notDone("attack r1 failed")

	w.enter(PhasePlan)
	wantRefused(t, "approval with S4 as it was", AdvisoryPlan(w.state(), w.f), "S4: ")
	w.rows("S1 fixed", "S4 fix", "S5 safe")
	w.approve()
	w.enter(PhaseImplement)
	w.edit()
	w.rows("S1 fixed", "S4 fixed", "S5 safe")
	w.enter(PhaseQA)
	w.notDone("stale")
	w.next("round 2")
	w.attack(2)
	w.enter(PhaseProduct)
	w.done()

	w.rows("S1 fixed", "S4 safe", "S5 safe")
	w.notDone("the map changed after attack r2")
}

// The attacker of round 1 is resumed for round 2. It is not a fresh one, with
// or without a new start event, so a fresh attacker is the way forward, and
// the run is never locked.
func TestPath_AttackerResumedAfterAFailedRound(t *testing.T) {
	start := func(agent string) Event {
		return Event{Kind: KindAgentStart, Agent: agent, Role: "bypass-tester"}
	}
	for name, resumed := range map[string][]Event{"without a start event": nil, "with a start event": {start("a")}} {
		t.Run(name, func(t *testing.T) {
			w := newWalk(t, fixTriage)
			toQA(w)
			w.evs = append(w.evs, start("a"))
			w.attack(1, "S4")
			w.enter(PhasePlan)
			w.rows("S1 fixed", "S4 fix", "S5 safe")
			w.approve()
			w.enter(PhaseImplement)
			w.edit()
			w.rows("S1 fixed", "S4 fixed", "S5 safe")
			w.enter(PhaseQA)
			w.evs = append(w.evs, resumed...)
			w.attack(2)
			w.evs = append(w.evs, Event{Kind: KindAgentStop, Agent: "a"})
			w.notDone("attack r2 is stale", "start a fresh bypass-tester", "do not resume", "record its start or label it", "round 3")
			w.next("round 3")
			w.evs = append(w.evs, start("b"))
			w.attack(3)
			w.evs = append(w.evs, Event{Kind: KindAgentStop, Agent: "b"})
			w.enter(PhaseProduct)
			w.done()
		})
	}
}

func TestPath_LabelOnlyPlatformIsNotLocked(t *testing.T) {
	label := Event{Kind: KindLabel, Agent: "qa-attack", Name: "qa-attack", Role: "bypass-tester"}
	evs := events(approve, phase(PhaseQA), label, attacked(1), sourceEdit)
	for round := 2; round <= 6; round++ {
		evs = append(evs, label)
		evs = append(evs, attacked(round)...)
	}
	wantAllowed(t, "end after five more attackers", AdvisoryEnd(advisory(evs), facts(t, "S1 fixed")))
}

func TestPath_GenericAgentTypeIsNotLocked(t *testing.T) {
	evs := events(approve, phase(PhaseQA), Event{Kind: KindAgentStart, Agent: "x", Role: "general-purpose"},
		Event{Kind: KindLabel, Agent: "x", Name: "qa-attack", Role: "bypass-tester"}, attacked(1))
	wantAllowed(t, "end", AdvisoryEnd(advisory(evs), facts(t, "S1 fixed")))
}

// Platforms record agents in different ways. In each of them a new attacker
// reaches done after any history: at once, or in the second round when an
// attacker that never reported started before the last change.
func TestPath_ANewAttackerReachesDoneInEveryRecordingStyle(t *testing.T) {
	const tester, other = "bypass-tester", "qa-verifier"
	start := func(agent, role string) Event { return Event{Kind: KindAgentStart, Agent: agent, Role: role} }
	stop := func(agent, role string) Event { return Event{Kind: KindAgentStop, Agent: agent, Role: role} }
	label := func(agent, role string) Event {
		return Event{Kind: KindLabel, Agent: agent, Name: "x", Role: role}
	}
	// Each style gives an agent's events before and after its file is ingested.
	styles := map[string]func(id, role string) (before, after []Event){
		"starts with roles": func(id, role string) (before, after []Event) { return events(start(id, role)), events(stop(id, role)) },
		"generic starts, labels before": func(id, role string) (before, after []Event) {
			return events(start(id, "general-purpose"), label(id, role)), nil
		},
		"generic starts, labels after": func(id, role string) (before, after []Event) {
			return events(start(id, "general-purpose")), events(label(id, role))
		},
		"labels with one id":               func(_, role string) (before, after []Event) { return events(label("qa-"+role, role)), nil },
		"labels with new ids":              func(id, role string) (before, after []Event) { return events(label(id, role)), nil },
		"stops only":                       func(id, role string) (before, after []Event) { return events(stop(id, role)), nil },
		"starts without roles":             func(id, _ string) (before, after []Event) { return events(start(id, "")), events(stop(id, "")) },
		"starts without roles, one id":     func(_, _ string) (before, after []Event) { return events(start("solo", "")), nil },
		"starts without roles, and labels": func(id, role string) (before, after []Event) { return events(start(id, ""), label(id, role)), nil },
		"starts without ids":               func(_, role string) (before, after []Event) { return events(start("", role)), nil },
		"none":                             func(_, _ string) (before, after []Event) { return nil, nil },
		"only the attacker lacks a start": func(id, role string) (before, after []Event) {
			if role == tester {
				return events(label(id, role)), nil
			}
			return events(start(id, role)), nil
		},
	}
	f := facts(t, "S1 fixed")
	for name, style := range styles {
		t.Run(name, func(t *testing.T) {
			rng := rand.New(rand.NewPCG(1, 2))
			for range 400 {
				ids := 0
				agent := func(role string) (before, after []Event) {
					ids++
					return style(fmt.Sprintf("id%d", ids), role)
				}
				var evs []Event
				pending := false // an attacker started and has not reported
				for range rng.IntN(12) {
					switch rng.IntN(8) {
					case 0:
						before, _ := agent(tester)
						evs, pending = append(evs, before...), true
					case 1, 2:
						before, after := agent(tester)
						file := attacked(attacksOf(advisory(evs)).nextRound(), [][]string{nil, {"S1"}}[rng.IntN(2)]...)
						evs, pending = append(evs, events(before, file, after)...), false
					case 3:
						before, after := agent(other)
						evs = append(evs, events(before, after)...)
					case 4:
						evs = append(evs, sourceEdit)
					case 5:
						evs = append(evs, Event{Kind: KindStep, Name: "Edit", Target: ".loops/runs/r/surface.md"})
					case 6:
						evs = append(evs, phase([]Phase{PhasePlan, PhaseImplement, PhaseQA}[rng.IntN(3)]))
					case 7:
						evs = append(evs, []Event{approve, changes}[rng.IntN(2)])
					}
				}
				evs = append(evs, approve)
				var got string
				for round := range 2 {
					before, after := agent(tester)
					evs = append(evs, events(before, attacked(attacksOf(advisory(evs)).nextRound()), after)...)
					if got = AdvisoryEnd(advisory(evs), f); got == "" || round == 0 && !pending {
						break
					}
				}
				if got != "" {
					t.Fatalf("locked: %s\nafter %+v", got, evs)
				}
			}
		})
	}
}

func TestPath_EditDuringAnAttackNeedsAFreshAttacker(t *testing.T) {
	start := func(agent string) Event {
		return Event{Kind: KindAgentStart, Agent: agent, Role: "bypass-tester"}
	}
	stop := func(agent string) Event { return Event{Kind: KindAgentStop, Agent: agent} }
	w := newWalk(t, fixTriage)
	toQA(w)
	w.evs = append(w.evs, start("a"))
	w.edit()
	w.attack(1)
	w.evs = append(w.evs, stop("a"))
	w.notDone("attack r1 is stale", "fresh bypass-tester")
	w.next("attack r1 is stale")
	w.evs = append(w.evs, start("b"))
	w.attack(2)
	w.evs = append(w.evs, stop("b"))
	w.enter(PhaseProduct)
	w.done()
}

func TestPath_TwoRoundsFailOnDifferentRows(t *testing.T) {
	w := newWalk(t, fixTriage)
	toQA(w)
	w.attack(1, "S4")
	w.enter(PhasePlan)
	w.rows("S1 fixed", "S4 fix", "S5 safe")
	w.approve()
	w.enter(PhaseImplement)
	w.rows("S1 fixed", "S4 fixed", "S5 safe")
	w.enter(PhaseQA)
	w.attack(2, "S5")
	w.enter(PhasePlan)
	w.rows("S1 fixed", "S4 fixed", "S5 fix")
	wantRefused(t, "approval with S4 fixed", AdvisoryPlan(w.state(), w.f), "S4: ")
	w.rows("S1 fixed", "S4 fix", "S5 fix")
	w.approve()
	w.enter(PhaseImplement)
	w.rows("S1 fixed", "S4 fixed", "S5 fixed")
	w.enter(PhaseQA)
	w.attack(3)
	w.enter(PhaseProduct)
	w.done()
}

func TestPath_ExhaustedPlanRoundsAreAReplan(t *testing.T) {
	w := newWalk(t, fixTriage)
	toQA(w)
	w.attack(1, "S4")
	w.enter(PhasePlan)
	w.rows("S1 fixed", "S4 fix", "S5 safe")
	w.evs = append(w.evs, changes, changes)
	w.notEnter(PhaseImplement, "attack r1 failed")
	w.evs = append(w.evs, changes)
	w.next("enter implement")
	w.enter(PhaseImplement)
	w.rows("S1 fixed", "S4 fixed", "S5 safe")
	w.enter(PhaseQA)
	w.attack(2)
	w.enter(PhaseProduct)
	w.done()
}

func TestPath_ResidualInALaneIsAcceptedRowByRow(t *testing.T) {
	w := newWalk(t, fixTriage)
	toQA(w)
	w.rows("S1 fixed", "S4 residual", "S5 residual")
	w.attack(1)
	w.notDone("S4: ", "S5: ")
	w.f.Accepted = map[string]bool{"S4": true}
	w.notDone("S5: ")
	w.f.Accepted["S5"] = true
	w.done()
}

func TestPath_ResidualInADirectRunIsDecidedByTheUser(t *testing.T) {
	w := newWalk(t, Event{Kind: KindNote, Name: NoteAdvisory, Target: ghsa}, fixTriage)
	w.f.TrustUser = true
	toQA(w)
	w.rows("S1 fixed", "S4 residual", "S5 safe")
	w.attack(1)
	w.notDone("--topic residual:S4 --by user")
	w.evs = append(w.evs, userDecision("S4"))
	w.done()
}

func TestPath_ReviewRun(t *testing.T) {
	w := newWalk(t, reviewTriage, phase(PhaseIntake))
	w.enter(PhaseResearch)
	w.next("enter qa")
	w.rows("S1 open", "S2 safe")
	w.notEnter(PhaseImplement, "a review run changes nothing")
	w.enter(PhaseQA)
	w.next("round 1")
	w.notDone("no attack")
	w.attack(1, "S2", "+S9")
	w.notDone("S2: ", "S9: ")
	w.next("S9")
	w.rows("S1 open", "S2 open", "S9 open")
	w.done()
}

// A QA failure that is not the attack's goes back to its author; the attack
// only has to run again.
func TestPath_FixAfterAVerifiedAttackNeedsANewRoundOnly(t *testing.T) {
	w := newWalk(t, fixTriage)
	toQA(w)
	w.attack(1)
	w.evs = append(w.evs, verdict("W1:C1", StatusFailed, 1))
	w.next("send W1:C1 back to its author")
	w.enter(PhaseImplement)
	w.edit()
	w.evs = append(w.evs, verdict("W1:C1", StatusVerified, 2))
	w.enter(PhaseQA)
	w.notDone("attack r1 is stale")
	w.attack(2)
	w.done()
}

func TestNext_AdvisoryRun(t *testing.T) {
	green := Event{Kind: KindGate, Name: GateAll, OK: Bool(true)}
	asks := func(p string) Event { return Event{Kind: KindAsk, Note: p} }
	direct := Event{Kind: KindNote, Name: NoteAdvisory, Target: ghsa}
	trivial := triageEvent(Signals{Kind: TaskTypo, Files: 1, Advisory: true})
	thrice := events(attacked(1, "S4"), approve, attacked(2, "S4", "S5"), approve, attacked(3, "S4"))
	cases := []struct {
		name string
		s    State
		want []string
		not  string
	}{
		{"intake keeps a full charter", state(trivial, phase(PhaseIntake)), []string{"write charter.md", "enter research"}, "short charter"},
		{"research", advisory(phase(PhaseResearch)), []string{"enter plan"}, ""},
		{"plan asks for the map", advisory(phase(PhasePlan)), []string{"surface.md", "passes", "loops surface check", "spawn the planner, then the plan-reviewer"}, ""},
		{"plan changes", advisory(phase(PhasePlan), changes), []string{"plan-review.r1.md back to the same planner (round 2 of 3)"}, ""},
		{"plan approved", advisory(phase(PhasePlan), approve), []string{"the plan is approved", "enter implement"}, ""},
		{"plan approved asks", advisory(asks("plan"), phase(PhasePlan), approve), []string{"enter implement (checkpoint"}, ""},
		{"plan exhausted asks", advisory(asks("plan"), phase(PhasePlan), changes, changes, changes), []string{"ask the user"}, ""},
		{"implement", advisory(phase(PhaseImplement)), []string{"to fixed", "surface.md", "enter qa"}, ""},
		{"qa tail", advisory(phase(PhaseQA)), []string{"loops gate", "once every lane is VERIFIED", "bypass-tester", "qa/attack.r1.md"}, ""},
		{"qa lane failure first", advisory(phase(PhaseQA), verdict("W1:C1", StatusFailed, 1)), []string{"send W1:C1 back to its author"}, ""},
		{"qa green without an attack", advisory(phase(PhaseQA), green), []string{"the gate is green", "qa/attack.r1.md"}, "enter product"},
		{"qa green and attacked", advisory(phase(PhaseQA), green, attacked(1)), []string{"enter product"}, "attack"},
		{"qa attack failed", advisory(phase(PhaseQA), green, attacked(1, "S4", "+S9")), []string{"attack r1 failed", "S4 (bypass)", "S9 (missing row)", "loops run phase plan"}, "back to its author"},
		{"qa attack failed without a row", advisory(phase(PhaseQA), verdict("attack", StatusFailed, 1)), []string{"attack r1 failed: go back to plan"}, ""},
		{"qa attack stale", advisory(phase(PhaseQA), attacked(1), sourceEdit), []string{"attack r1 is stale", "round 2", "qa/attack.r2.md"}, ""},
		{"qa attack stale, gate green again", advisory(phase(PhaseQA), attacked(1), sourceEdit, green), []string{"the gate is green", "attack r1 is stale"}, "enter product"},
		{"qa failure and a stale attack", advisory(phase(PhaseQA), attacked(1), sourceEdit, verdict("W1:C1", StatusFailed, 1)), []string{"send W1:C1", "attack r1 is stale"}, ""},
		{"qa verified without a replan", advisory(phase(PhaseQA), green, attacked(1, "S4"), attacked(2)), []string{"attack r1 failed", "loops run phase plan"}, "enter product"},
		{"plan after a failed attack", advisory(phase(PhasePlan), approve, attacked(1, "S4", "+S9"), phase(PhasePlan)), []string{"attack r1 failed", "S4 (bypass)", "S9 (missing row)", "surface.md", "spawn the planner"}, "plan is approved"},
		{"fresh plan rounds after it", advisory(phase(PhasePlan), changes, changes, approve, attacked(1, "S4"), phase(PhasePlan), verdict("plan", StatusChanges, 4)), []string{"plan-review.r4.md", "round 2 of 3"}, ""},
		{"approved after it", advisory(attacked(1, "S4"), phase(PhasePlan), approve), []string{"the plan is approved"}, ""},
		{"exhausted changes are no open failure in qa", advisory(changes, changes, changes, phase(PhaseQA)), []string{"loops gate"}, "send plan"},
		{"qa with an unapproved plan", advisory(phase(PhasePlan), approve, phase(PhaseQA), verdict("plan", StatusChanges, 2)), []string{"the plan is not approved", "plan-review.r2.md", "loops run phase plan"}, "loops gate"},
		{"qa with an unapproved plan, gate green, attacked", advisory(approve, phase(PhaseQA), green, attacked(1), changes), []string{"the plan is not approved"}, "attack"},
		{"implement with an unapproved plan", advisory(approve, phase(PhaseImplement), changes), []string{"the plan is not approved"}, "enter qa"},
		{"product with an unapproved plan", advisory(approve, phase(PhaseProduct), changes), []string{"the plan is not approved"}, "attack"},
		{"an unapproved plan and a lane failure", advisory(approve, phase(PhaseQA), changes, verdict("W1:C1", StatusFailed, 1)), []string{"the plan is not approved"}, "W1:C1"},
		{"plan changes recorded without a round", advisory(phase(PhasePlan), verdict("plan", StatusChanges, 0)), []string{"plan-review.r1.md"}, ""},
		{"back in research with an unapproved plan", advisory(phase(PhasePlan), changes, phase(PhaseResearch)), []string{"enter plan"}, "not approved"},
		{"approved again", advisory(approve, phase(PhaseQA), changes, approve), []string{"loops gate"}, "not approved"},
		{"the same row three times in a lane", advisory(phase(PhaseQA), thrice), []string{"S4", "3 attack rounds", "needs-human"}, "S5"},
		{"the same row three times in a direct run", advisory(direct, phase(PhasePlan), thrice), []string{"S4", "3 attack rounds", "ask the user", "residual:S4"}, "needs-human"},
		{"the user ruled on it", advisory(direct, phase(PhasePlan), thrice, userDecision("S4")), []string{"spawn the planner"}, "ask the user"},
		{"new rows have no limit", advisory(phase(PhasePlan), attacked(1, "S4"), approve, attacked(2, "S5"), approve, attacked(3, "+S6")), []string{"spawn the planner"}, "attack rounds"},
		{"product", advisory(phase(PhaseQA), attacked(1), phase(PhaseProduct)), []string{"prove every AC"}, "attack"},
		{"product with a stale attack", advisory(attacked(1), sourceEdit, phase(PhaseProduct)), []string{"attack r1 is stale", "round 2"}, "open the PR"},
		{"product with a stale attack and a PR", advisory(attacked(1), sourceEdit, phase(PhaseProduct), Event{Kind: KindPR, Ref: "u"}), []string{"attack r1 is stale"}, ""},
		{"product gap and a stale attack", advisory(attacked(1), sourceEdit, phase(PhaseProduct), verdict("AC-2", StatusFailed, 0)), []string{"AC-2 is FAILED", "attack r1 is stale"}, ""},
		{"reflect with a stale attack", advisory(attacked(1), phase(PhaseReflect), sourceEdit), []string{"attack r1 is stale"}, ""},
		{"reflect", advisory(attacked(1), phase(PhaseReflect)), []string{"loops run end --outcome done"}, "attack"},
		{"ended", advisory(Event{Kind: KindEnd, Status: OutcomeDone}), []string{"has ended"}, ""},
		{"running", advisory(phase(PhaseQA), Event{Kind: KindAgentStart, Agent: "a"}), []string{"wait for the 1 running"}, ""},

		{"review intake", review(phase(PhaseIntake)), []string{"enter research"}, ""},
		{"review research", review(phase(PhaseResearch)), []string{"surface.md", "open", "enter qa"}, "enter plan"},
		{"review in plan", review(phase(PhasePlan)), []string{"enter qa"}, "spawn"},
		{"review qa", review(phase(PhaseQA)), []string{"qa/attack.r1.md"}, "loops gate"},
		{"review attack failed", review(phase(PhaseQA), attacked(1, "S1", "+S9")), []string{"S1 (bypass)", "S9 (missing row)", "open", "report", "--outcome done"}, "phase plan"},
		{"review attack stale", review(phase(PhaseQA), attacked(1), phase(PhasePlan), phase(PhaseQA)), []string{"stale", "round 2"}, ""},
		{"review attack verified", review(phase(PhaseQA), attacked(1)), []string{"report", "--outcome done"}, ""},
		{"review changed source", review(phase(PhaseQA), attacked(1), sourceEdit), []string{"changed source", "--outcome abandoned"}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Next(c.s)
			for _, w := range c.want {
				if !strings.Contains(got, w) {
					t.Errorf("Next = %q, want %q in it", got, w)
				}
			}
			if c.not != "" && strings.Contains(got, c.not) {
				t.Errorf("Next = %q, do not want %q in it", got, c.not)
			}
		})
	}
}
