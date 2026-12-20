package run

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/arxdsilva/ai-loops/internal/domain/surface"
)

const ghsa = "GHSA-aaaa-bbbb-cccc"

func triageEvent(sig Signals) Event {
	tr := Decide(sig)
	note, _ := json.Marshal(tr)
	return Event{Kind: KindTriage, Name: string(tr.Tier), Note: string(note)}
}

var (
	fixTriage    = triageEvent(Signals{Kind: TaskBugfix, Files: 3, Advisory: true})
	reviewTriage = triageEvent(Signals{Kind: TaskBugfix, Files: 3, Advisory: true, Review: true})
	sourceEdit   = Event{Kind: KindStep, Name: "Edit", Target: "a.go"}
	approve      = verdict("plan", StatusApprove, 1)
	changes      = verdict("plan", StatusChanges, 1)
)

// attacked is a round of the attack as `loops run ingest` records it: the
// verdict, then one verdict per finding ("S4" = bypass, "+S9" = missing row).
func attacked(round int, findings ...string) []Event {
	status := StatusVerified
	if len(findings) > 0 {
		status = StatusFailed
	}
	out := []Event{{Kind: KindVerdict, Name: "attack", Status: status, Round: round, Ref: fmt.Sprintf("qa/attack.r%d.md", round), Note: "map:sha"}}
	for _, f := range findings {
		name := "attack:" + f
		if id, ok := strings.CutPrefix(f, "+"); ok {
			name = "attack-row:" + id
		}
		out = append(out, verdict(name, StatusFailed, round))
	}
	return out
}

func userDecision(row string) Event {
	return Event{Kind: KindDecision, From: ByUser, Name: ResidualTopic + row, Note: "accepted"}
}

func advisory(evs ...any) State { return state(append([]Event{fixTriage}, events(evs...)...)...) }
func review(evs ...any) State   { return state(append([]Event{reviewTriage}, events(evs...)...)...) }

func events(parts ...any) []Event {
	var out []Event
	for _, p := range parts {
		switch v := p.(type) {
		case Event:
			out = append(out, v)
		case []Event:
			out = append(out, v...)
		}
	}
	return out
}

// theMap is a well-formed map whose rows are given as "S1 fix".
func theMap(t *testing.T, rows ...string) surface.Map {
	t.Helper()
	var ids []string
	var table strings.Builder
	for _, r := range rows {
		id, st, _ := strings.Cut(r, " ")
		ids = append(ids, id)
		ev := "the reason"
		if st == "fix" || st == "fixed" {
			ev = "a_test.go::Test" + id
		}
		fmt.Fprintf(&table, "| %s | entry | a.go:1 | get | %s | %s |\n", id, st, ev)
	}
	m, err := surface.Parse("Guarantee: g\nRoot cause: c\n## Passes\n| pass | angle | searched | added |\n|---|---|---|---|\n" +
		"| P1 | guarantee | x | " + strings.Join(ids, ", ") + " |\n| P2 | root-cause | x | none |\n| P3 | data | x | none |\n| P4 | entry-points | x | none |\n| P5 | history | x | none |\n" +
		"## Surface\n| id | kind | where | form | state | evidence |\n|---|---|---|---|---|---|\n" + table.String() + "\nExemptions: none - grep\n" +
		"No rows of kind operation: grep\nNo rows of kind input: grep\nNo rows of kind config: grep\nNo rows of kind role: grep\nNo rows of kind adapter: grep\nNo rows of kind extension: grep\nNo rows of kind output: grep\nNo rows of kind pattern: grep\n")
	if err != nil {
		t.Fatal(err)
	}
	return m
}

func facts(t *testing.T, rows ...string) AdvisoryFacts {
	t.Helper()
	return AdvisoryFacts{Map: theMap(t, rows...), MapSHA: "sha"}
}

func wantAllowed(t *testing.T, what, got string) {
	t.Helper()
	if got != "" {
		t.Errorf("%s refused: %s", what, got)
	}
}

func wantRefused(t *testing.T, what, got string, want ...string) {
	t.Helper()
	if got == "" {
		t.Errorf("%s allowed", what)
		return
	}
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("%s: the refusal misses %q: %s", what, w, got)
		}
	}
}

// --- the signal ---

func TestFold_AdvisorySignalIsSticky(t *testing.T) {
	plain := triageEvent(Signals{Kind: TaskDocs, Files: 1})
	note := func(id string) Event { return Event{Kind: KindNote, Name: NoteAdvisory, Target: id} }
	cases := []struct {
		name   string
		s      State
		on     bool
		id     string
		review bool
	}{
		{"no signal", state(plain), false, "", false},
		{"another note", state(Event{Kind: KindNote, Name: "x", Target: ghsa}), false, "", false},
		{"triage", state(fixTriage), true, "", false},
		{"note in a lane", state(note("")), true, "", false},
		{"note with the id", state(note(ghsa)), true, ghsa, false},
		{"a later triage without it", state(fixTriage, plain), true, "", false},
		{"a later note without the id", state(note(ghsa), plain, note("")), true, ghsa, false},
		{"review", state(reviewTriage), true, "", true},
		{"review is the last triage's", state(reviewTriage, fixTriage), true, "", false},
	}
	for _, c := range cases {
		if c.s.Advisory != c.on || c.s.AdvisoryID != c.id || c.s.Review != c.review {
			t.Errorf("%s: advisory=%v id=%q review=%v", c.name, c.s.Advisory, c.s.AdvisoryID, c.s.Review)
		}
	}
}

// --- triage ---

var floor = []Step{StepResearchCode, StepPlanner, StepPlanReview, StepQAVerify, StepSecurity, StepProductProof}

func everySignal(yield func(Signals) bool) {
	for _, k := range append([]TaskKind{"odd"}, TaskKinds[:]...) {
		for _, files := range []int{1, 3, 9} {
			for _, short := range []bool{false, true} {
				if !yield(Signals{Kind: k, Files: files, Short: short, RulesCached: true, Advisory: true}) {
					return
				}
			}
		}
	}
}

func TestAdvisoryTriage_NeverSkipsTheFloor(t *testing.T) {
	for sig := range everySignal {
		plain := sig
		plain.Advisory = false
		decided := Decide(sig)
		for name, tr := range map[string]Triage{
			"Decide":                   decided,
			"Full":                     Full(sig),
			"Adjust":                   Adjust(decided, nil, Steps[:]),
			"Adjust full":              Adjust(Full(sig), nil, Steps[:]),
			"Recheck":                  Recheck(decided, sig, PhaseReflect),
			"Recheck without the flag": Recheck(decided, plain, PhaseReflect),
			"Recheck that adds it":     Recheck(Decide(plain), sig, PhaseReflect),
		} {
			for _, st := range floor {
				if slices.Contains(tr.Skip, st) {
					t.Errorf("%s of %s skips %s", name, sig, st)
				}
			}
			if tr.Short || !tr.Signals.Advisory {
				t.Errorf("%s of %s: short=%v advisory=%v", name, sig, tr.Short, tr.Signals.Advisory)
			}
		}
		if decided.Tier != Decide(plain).Tier {
			t.Errorf("%s: the signal changed the tier", sig)
		}
	}
}

// A run triaged before the signal arrived keeps the floor too.
func TestSkips_LateSignalKeepsTheFloor(t *testing.T) {
	s := state(triageEvent(Signals{Kind: TaskTypo, Files: 1}), Event{Kind: KindNote, Name: NoteAdvisory})
	for _, st := range floor {
		if Skips(s, st) || slices.Contains(Skipped(s), st) {
			t.Errorf("%s is skipped", st)
		}
	}
	if !Skips(s, StepResearchWeb) {
		t.Error("a step outside the floor came back")
	}
}

func TestReviewTriage_SkipsWhatJudgesAChange(t *testing.T) {
	skipped := []Step{StepPlanner, StepPlanReview, StepQAVerify, StepQuality, StepSecurity, StepProductProof}
	for sig := range everySignal {
		sig.Review = true
		without := sig
		without.Advisory, without.Review = false, false
		decided := Decide(sig)
		for name, tr := range map[string]Triage{
			"Decide": decided, "Full": Full(sig),
			"Recheck":                   Recheck(decided, sig, PhaseQA),
			"Recheck without the flags": Recheck(decided, without, PhaseQA),
			"Recheck of full":           Recheck(Full(sig), without, PhaseQA),
		} {
			for _, st := range skipped {
				if !slices.Contains(tr.Skip, st) {
					t.Errorf("%s of %s runs %s", name, sig, st)
				}
			}
			if !tr.Signals.Review || slices.Contains(tr.Skip, StepResearchCode) {
				t.Errorf("%s of %s: review=%v skip=%v", name, sig, tr.Signals.Review, tr.Skip)
			}
			if !slices.IsSortedFunc(tr.Skip, func(a, b Step) int { return slices.Index(Steps[:], a) - slices.Index(Steps[:], b) }) {
				t.Errorf("%s: skip %v is not in workflow order", name, tr.Skip)
			}
		}
		if slices.Contains(Adjust(decided, nil, Steps[:]).Skip, StepResearchCode) {
			t.Errorf("%s: Adjust skips research-code", sig)
		}
	}
}

// A recheck cannot turn a fix run into a review run.
func TestRecheck_TakesReviewFromTheRecordedTriage(t *testing.T) {
	sig := Signals{Kind: TaskBugfix, Files: 3, Advisory: true}
	withReview := sig
	withReview.Review = true
	if got := Recheck(Decide(sig), withReview, PhaseQA); got.Signals.Review || slices.Contains(got.Skip, StepProductProof) {
		t.Errorf("got %+v", got)
	}
}

func TestKeepAdvisory(t *testing.T) {
	on, rev := Signals{Advisory: true}, Signals{Advisory: true, Review: true}
	intake := state(phase(PhaseIntake))
	cases := []struct {
		name  string
		s     State
		sig   Signals
		skip  []Step
		short bool
		want  string // "" = accepted
	}{
		{"an ordinary run", intake, Signals{}, Steps[:], true, ""},
		{"a first triage", intake, on, nil, false, ""},
		{"skip outside the floor", intake, on, []Step{StepQuality, StepReflect}, false, ""},
		{"config short is not refused", intake, Signals{Advisory: true, Short: true}, nil, false, ""},
		{"--short", intake, on, nil, true, "--short"},
		{"--short when only the run knows", state(fixTriage), Signals{}, nil, true, "--short"},
		{"review without advisory", intake, Signals{Review: true}, nil, false, "--advisory"},
		{"first review triage", intake, rev, nil, false, ""},
		{"review before any phase", state(), rev, nil, false, ""},
		{"review after a triage without it", advisory(), rev, nil, false, "new run"},
		{"review past intake", state(phase(PhaseIntake), phase(PhaseResearch)), rev, nil, false, "new run"},
		{"recheck of a review run", review(phase(PhaseIntake), phase(PhaseQA)), rev, nil, false, ""},
		{"review run skips research-code", intake, rev, []Step{StepResearchCode}, false, "research-code"},
		{"review run skips the planner", intake, rev, []Step{StepPlanner}, false, ""},
	}
	for _, st := range floor {
		cases = append(cases, struct {
			name  string
			s     State
			sig   Signals
			skip  []Step
			short bool
			want  string
		}{"--skip " + string(st), intake, on, []Step{StepReflect, st}, false, string(st)})
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := KeepAdvisory(c.s, c.sig, c.skip, c.short)
			if c.want == "" {
				if err != nil {
					t.Errorf("refused: %v", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v, want %q", err, c.want)
			}
		})
	}
}

func TestShortBlock_NamesTheAdvisorySignal(t *testing.T) {
	for _, tier := range []Tier{TierTrivial, TierSmall, TierStandard} {
		if got := ShortBlock(tier, Signals{Advisory: true, Short: true}); !strings.Contains(got, "advisory") {
			t.Errorf("%s: %q", tier, got)
		}
	}
	if ShortOffer(Decide(Signals{Kind: TaskBugfix, Files: 2, Advisory: true})) {
		t.Error("short mode is offered to an advisory run")
	}
	if got := (Signals{Kind: TaskBugfix, Files: 1, Advisory: true, Review: true}).String(); !strings.HasSuffix(got, " advisory review") {
		t.Errorf("String = %q", got)
	}
}

// --- the attack in the fold ---

func TestFold_AttackRecordsTheNewestRound(t *testing.T) {
	s := advisory(attacked(1, "S4"), approve, attacked(2))
	want := AttackInfo{Status: StatusVerified, Ref: "qa/attack.r2.md", MapSHA: "sha", Round: 2, Replanned: true}
	if s.Attack != want {
		t.Errorf("got %+v, want %+v", s.Attack, want)
	}
	if got := advisory(Event{Kind: KindVerdict, Name: "attack", Status: StatusVerified, Round: 1, Note: "no map"}).Attack.MapSHA; got != "" {
		t.Errorf("MapSHA = %q from a note that names none", got)
	}
}

func TestFold_AttackGoesStale(t *testing.T) {
	cases := []struct {
		name  string
		after any
		stale bool
	}{
		{"nothing after it", nil, false},
		{"enter plan", phase(PhasePlan), true},
		{"enter implement", phase(PhaseImplement), true},
		{"enter qa", phase(PhaseQA), false},
		{"enter product", phase(PhaseProduct), false},
		{"enter reflect", phase(PhaseReflect), false},
		{"plan approved", approve, true},
		{"plan changes", changes, true},
		{"another verdict", verdict("W1:C1", StatusVerified, 1), false},
		{"go edit", sourceEdit, true},
		{"edit of another language", Event{Kind: KindStep, Agent: "a", Name: "Write", Target: "web/x.ts"}, true},
		{"edit of a document", Event{Kind: KindStep, Name: "Write", Target: "surface.md"}, false},
		{"read of a source", Event{Kind: KindStep, Name: "Read", Target: "a.go"}, false},
		{"gate", Event{Kind: KindGate, Name: GateAll, OK: Bool(true)}, false},
		{"edit, then a green gate", []Event{sourceEdit, {Kind: KindGate, Name: GateAll, OK: Bool(true)}}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := advisory(approve, phase(PhaseQA), attacked(1), c.after)
			if s.Attack.Stale != c.stale {
				t.Errorf("stale = %v", s.Attack.Stale)
			}
			end := AdvisoryEnd(s, facts(t, "S1 fixed"))
			if !c.stale {
				wantAllowed(t, "end", end)
				return
			}
			wantRefused(t, "end", end, "attack r1 is stale", "round 2")
			wantAllowed(t, "end after a new round", AdvisoryEnd(advisory(approve, phase(PhaseQA), attacked(1), c.after, approve, attacked(2)), facts(t, "S1 fixed")))
		})
	}
	if s := advisory(sourceEdit, phase(PhasePlan), approve); s.Attack != (AttackInfo{}) {
		t.Errorf("an attack without a verdict: %+v", s.Attack)
	}
}

// The attacker judges the tree and the map it started on. No verdict names its
// agent, so where starts are recorded with a role, a round counts only when a
// fresh attacker started after the round before it and nothing changed after
// the first attacker start since then.
func TestFold_ChangeDuringAnAttackMakesItStale(t *testing.T) {
	start := func(agent, role string) Event { return Event{Kind: KindAgentStart, Agent: agent, Role: role} }
	stop := func(agent, role string) Event { return Event{Kind: KindAgentStop, Agent: agent, Role: role} }
	label := func(agent, role string) Event {
		return Event{Kind: KindLabel, Agent: agent, Name: "qa-attack", Role: role}
	}
	write := func(file string) Event { return Event{Kind: KindStep, Name: "Write", Target: file} }
	const tester = "bypass-tester"
	doc, theMapFile := write("docs/surface.md"), write(".loops/runs/r/surface.md")
	cases := []struct {
		name  string
		evs   []Event
		stale bool
	}{
		{"edit before the start", events(sourceEdit, start("a", tester), attacked(1)), false},
		{"edit between start and ingest", events(start("a", tester), sourceEdit, attacked(1)), true},
		{"plan entered between start and ingest", events(start("a", tester), phase(PhasePlan), attacked(1)), true},
		{"a document edited meanwhile", events(start("a", tester), doc, attacked(1)), false},
		{"no start event", events(sourceEdit, attacked(1)), false},
		{"only another role started, then an edit", events(start("v", "qa-verifier"), sourceEdit, attacked(1)), true},
		{"only another role started, nothing changed", events(start("v", "qa-verifier"), attacked(1)), true},
		{"another role started, then a start without a role", events(start("v", "qa-verifier"), start("w", ""), attacked(1)), true},
		{"an attacker's start that names no agent, nothing changed", events(start("", tester), attacked(1)), false},
		{"another role starts after the ingest", events(attacked(1), start("v", "qa-verifier")), true},
		{"starts without a role are not recorded starts", events(start("v", ""), start("w", ""), sourceEdit, attacked(1)), false},
		{"starts without a role, an edit after the ingest", events(start("v", ""), attacked(1), sourceEdit), true},
		{"a label's role is no recorded start", events(start("v", ""), label("v", "qa-verifier"), label("w", "qa-verifier"), attacked(1)), false},
		{"a resumed attacker, then a fresh one", events(start("a", tester), attacked(1), start("a", tester), start("b", tester), attacked(2)), false},
		{"a fresh attacker, then a resumed one", events(start("a", tester), attacked(1), start("b", tester), start("a", tester), attacked(2)), false},
		{"an edit between a resumed attacker and a fresh one", events(start("a", tester), attacked(1), start("a", tester), sourceEdit, start("b", tester), attacked(2)), true},
		{"a fresh attacker started twice in its round", events(start("a", tester), start("a", tester), attacked(1)), false},
		{"an agent of another role started again as the attacker", events(start("v", "qa-verifier"), start("v", tester), attacked(1)), false},
		{"its start is the first one of that id", events(start("v", "qa-verifier"), sourceEdit, start("v", tester), attacked(1)), true},
		{"an agent without a role, resumed as the attacker", events(start("a", ""), attacked(1), start("a", tester), attacked(2)), true},
		{"the older attacker reports after a new start", events(start("a", tester), sourceEdit, start("b", tester), attacked(1)), true},
		{"the older attacker reports last", events(start("a", tester), start("b", tester), attacked(1), sourceEdit, attacked(2)), true},
		{"two attackers at once, nothing changed", events(start("a", tester), start("b", tester), attacked(1)), false},
		{"the second file of two attackers at once", events(start("a", tester), start("b", tester), attacked(1), attacked(2)), true},
		{"a late file of an older round, then the next one", events(start("a", tester), attacked(2), start("b", tester), attacked(1), attacked(3)), true},
		{"a round nobody started, before a first start", events(attacked(1), start("a", tester)), true},
		{"a fresh attacker after the stale result", events(start("a", tester), sourceEdit, attacked(1), start("b", tester), attacked(2)), false},
		{"another lane starts after the edit", events(start("a", tester), sourceEdit, start("v", "qa-verifier"), attacked(1)), true},
		{"a generic start, then the attacker's label", events(start("x", "general-purpose"), label("x", tester), attacked(1)), false},
		{"a generic start and no label", events(start("x", "general-purpose"), attacked(1)), true},
		{"a generic start whose label comes after the ingest", events(start("x", "general-purpose"), attacked(1), label("x", tester)), false},
		{"a generic start, an edit, then the label", events(start("x", "general-purpose"), sourceEdit, label("x", tester), attacked(1)), true},
		{"a generic attacker, labelled again in the next round", events(start("x", "general-purpose"), label("x", tester), attacked(1), label("x", tester), attacked(2)), true},
		{"a late label does not move the start to its round", events(start("x", "general-purpose"), attacked(1), label("x", tester), attacked(2)), true},
		{"an attacker with only a label, others have starts", events(start("v", "qa-verifier"), label("a", tester), attacked(1)), false},
		{"an edit after such a label", events(start("v", "qa-verifier"), label("a", tester), sourceEdit, attacked(1)), true},
		{"such a label repeated in the next round", events(start("v", "qa-verifier"), label("a", tester), attacked(1), label("a", tester), attacked(2)), true},
		{"such a label with a new id in the next round", events(start("v", "qa-verifier"), label("a", tester), attacked(1), label("b", tester), attacked(2)), false},
		{"a label without a role starts nothing", events(start("v", "qa-verifier"), label("a", ""), attacked(1)), true},
		{"a label of another role is no start of its id", events(label("a", "qa-verifier"), attacked(1), start("a", tester), attacked(2)), false},
		{"a start without a role, then the attacker's label", events(start("v", "qa-verifier"), start("a", ""), label("a", tester), attacked(1)), false},
		{"a start without a role, an edit, then the label", events(start("v", "qa-verifier"), start("a", ""), sourceEdit, label("a", tester), attacked(1)), true},
		{"labels alone record no start", events(label("a", tester), sourceEdit, attacked(1)), false},
		{"nor do they with a start without a role", events(start("a", ""), sourceEdit, label("a", tester), attacked(1)), false},
		{"start and label both carry the role", events(start("a", tester), sourceEdit, label("a", tester), attacked(1)), true},
		{"a second label does not start it again", events(start("v", "qa-verifier"), label("a", tester), sourceEdit, label("a", tester), attacked(1)), true},
		{"a label without a role", events(start("a", tester), label("a", ""), sourceEdit, attacked(1)), true},
		{"the plugin's role name", events(start("a", "loops:bypass-tester"), sourceEdit, attacked(1)), true},
		{"a stopped attacker", events(start("a", tester), Event{Kind: KindAgentStop, Agent: "a", Role: tester}, sourceEdit, attacked(1)), true},
		{"a second start of the same attacker is no fresh one", events(start("a", tester), sourceEdit, start("a", tester), attacked(1)), true},
		{"a start after the label is no fresh one", events(label("a", tester), sourceEdit, start("a", tester), attacked(1)), true},
		{"a resumed attacker with a new start", events(start("a", tester), attacked(1), start("a", tester), attacked(2)), true},
		{"a resumed attacker with a new start after the edit", events(start("a", tester), attacked(1), sourceEdit, start("a", tester), attacked(2)), true},
		{"a resumed attacker without a new start", events(start("a", tester), attacked(1), attacked(2)), true},
		{"a label repeated after the round starts nothing", events(start("a", tester), label("a", tester), attacked(1), label("a", tester), attacked(2)), true},
		{"only labels, one id for every attacker", events(label("a", tester), attacked(1), sourceEdit, label("a", tester), attacked(2)), false},
		{"only labels, an edit after the ingest", events(label("a", tester), attacked(1), sourceEdit), true},
		{"only stops", events(stop("a", tester), sourceEdit, attacked(1)), false},
		{"the role comes with the stop", events(start("v", "qa-verifier"), start("a", ""), sourceEdit, stop("a", tester), attacked(1)), true},
		{"the role comes with a stop after the ingest", events(start("v", "qa-verifier"), start("a", ""), sourceEdit, attacked(1), stop("a", tester)), true},
		{"the role comes with the stop, nothing changed", events(start("v", "qa-verifier"), start("a", ""), stop("a", tester), attacked(1)), false},
		{"the role comes with a step", events(start("v", "qa-verifier"), start("a", ""), Event{Kind: KindStep, Agent: "a", Role: tester, Name: "Read", Target: "a.go"}, sourceEdit, attacked(1)), true},
		{"a start that names no agent", events(start("", tester), sourceEdit, attacked(1)), true},
		{"a second start that names no agent is fresh too", events(start("", tester), attacked(1), start("", tester), attacked(2)), false},
		{"another role's start that names no agent", events(start("", tester), attacked(1), start("", "qa-verifier"), attacked(2)), true},
		{"a stop is no start", events(sourceEdit, stop("a", tester), attacked(1)), false},
		{"the map edited before the start", events(theMapFile, start("a", tester), attacked(1)), false},
		{"the map edited between start and ingest", events(start("a", tester), theMapFile, attacked(1)), true},
		{"the map edited with an absolute path", events(start("a", tester), write("/src/.loops/runs/r/surface.md"), attacked(1)), true},
		{"the map edited with backslashes", events(start("a", tester), write(`.loops\runs\r\surface.md`), attacked(1)), true},
		{"the map of another run", events(start("a", tester), write(".loops/runs/other/surface.md"), attacked(1)), false},
		{"the map read meanwhile", events(start("a", tester), Event{Kind: KindStep, Name: "Read", Target: theMapFile.Target}, attacked(1)), false},
		{"the map edited after the ingest is for its hash", events(start("a", tester), attacked(1), theMapFile), false},
		{"the map edited, no start event", events(theMapFile, attacked(1)), false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := advisory(approve, c.evs)
			if s.Attack.Stale != c.stale {
				t.Errorf("stale = %v", s.Attack.Stale)
			}
			got := AdvisoryEnd(s, facts(t, "S1 fixed"))
			if !c.stale {
				wantAllowed(t, "end", got)
				return
			}
			next := attacksOf(s).nextRound()
			wantRefused(t, "end", got, fmt.Sprintf("attack r%d is stale", s.Attack.Round), "start a fresh bypass-tester with a new agent id, one at a time", "do not resume", fmt.Sprintf("round %d", next))
			wantAllowed(t, "end after a fresh attacker", AdvisoryEnd(advisory(approve, c.evs, start("z", tester), attacked(next)), facts(t, "S1 fixed")))
		})
	}
}

// A review run has no plan and no edit, so only the missing start tells that
// nobody new attacked.
func TestFold_ReviewRoundWithoutANewAttackerIsStale(t *testing.T) {
	start := func(agent string) Event {
		return Event{Kind: KindAgentStart, Agent: agent, Role: "bypass-tester"}
	}
	f := facts(t, "S1 open")
	wantRefused(t, "end", AdvisoryEnd(review(start("a"), attacked(1), attacked(2)), f), "attack r2 is stale", "round 3")
	wantAllowed(t, "end after a fresh attacker", AdvisoryEnd(review(start("a"), attacked(1), attacked(2), start("b"), attacked(3)), f))
}

// An attacker that never reported still counts as the first start, so the
// next one may be refused too. The one after that is not.
func TestFold_AnAttackerThatNeverReportedCostsOneRound(t *testing.T) {
	start := func(agent string) Event {
		return Event{Kind: KindAgentStart, Agent: agent, Role: "bypass-tester"}
	}
	evs := events(approve, start("a"), sourceEdit, start("b"), attacked(1))
	wantRefused(t, "end", AdvisoryEnd(advisory(evs), facts(t, "S1 fixed")), "attack r1 is stale", "round 2")
	wantAllowed(t, "end after the next attacker", AdvisoryEnd(advisory(evs, start("c"), attacked(2)), facts(t, "S1 fixed")))
}

// A failure stands whoever reported it: freshness only decides whether a
// VERIFIED counts.
func TestFold_AFailedRoundFailsWithoutAFreshAttacker(t *testing.T) {
	start := func(agent, role string) Event { return Event{Kind: KindAgentStart, Agent: agent, Role: role} }
	for name, evs := range map[string][]Event{
		"nobody attacked":    events(start("v", "qa-verifier"), attacked(1, "S1")),
		"a resumed attacker": events(start("a", "bypass-tester"), attacked(1), start("a", "bypass-tester"), attacked(2, "S1")),
	} {
		s := advisory(approve, evs)
		if s.Attack.Status != StatusFailed {
			t.Errorf("%s: status = %s", name, s.Attack.Status)
		}
		wantRefused(t, name+": end", AdvisoryEnd(s, facts(t, "S1 fixed")), "failed and no approved replan followed it")
		wantRefused(t, name+": implement", AdvisoryEnter(s, PhaseImplement, facts(t, "S1 fix")), "failed and no approved replan followed it")
	}
}

// Times do not decide: events with one time, or in an odd order of times,
// count in the order they were recorded.
func TestFold_AttackStalenessFollowsEventOrderNotTime(t *testing.T) {
	evs := events(fixTriage, attacked(1), sourceEdit)
	for i := range evs {
		evs[i].Time = t0
	}
	evs[len(evs)-1].Time = t0.Add(-1)
	if !Fold(evs).Attack.Stale {
		t.Error("an edit recorded after the attack with an earlier time left it fresh")
	}
}

// An older round, or the same one again, cannot revive a stale or failed
// attack.
func TestFold_AttackVerifiedNeedsAHigherRound(t *testing.T) {
	for name, s := range map[string]State{
		"same round after an edit":  advisory(attacked(2), sourceEdit, attacked(2)),
		"older round after an edit": advisory(attacked(2), sourceEdit, attacked(1)),
		"older round after a fail":  advisory(attacked(2, "S1"), approve, attacked(1)),
	} {
		wantRefused(t, name, AdvisoryEnd(s, facts(t, "S1 fixed")), "round 3")
	}
	if s := advisory(attacked(2), attacked(1, "S1")); s.Attack.Status != StatusFailed {
		t.Errorf("a failure of an older round was dropped: %+v", s.Attack)
	}
}

func TestFold_ReplannedNeedsApproveOrExhaustedRounds(t *testing.T) {
	cases := []struct {
		name string
		s    State
		want bool
	}{
		{"no failure", advisory(approve, attacked(1)), false},
		{"failure only", advisory(approve, attacked(1, "S1")), false},
		{"approve", advisory(attacked(1, "S1"), approve), true},
		{"changes with rounds left", advisory(attacked(1, "S1"), changes, changes), false},
		{"changes, rounds exhausted", advisory(attacked(1, "S1"), changes, changes, changes), true},
		{"rounds before the failure do not count", advisory(changes, changes, attacked(1, "S1"), changes), false},
		{"approve, then changes", advisory(attacked(1, "S1"), approve, changes), false},
		{"approve, changes, approve", advisory(attacked(1, "S1"), approve, changes, approve), true},
		{"a second failure needs its own replan", advisory(attacked(1, "S1"), approve, attacked(2, "S1")), false},
		{"a plan verdict of another kind is no replan", advisory(attacked(1, "S1"), verdict("plan", StatusVerified, 1)), false},
		{"entering plan is no replan", advisory(attacked(1, "S1"), phase(PhasePlan)), false},
	}
	for _, c := range cases {
		if got := c.s.Attack.Replanned; got != c.want {
			t.Errorf("%s: Replanned = %v", c.name, got)
		}
	}
}

func TestFold_PlanRoundsCountFromTheLastFailedAttack(t *testing.T) {
	if got := advisory(changes, approve, attacked(1, "S1")).PlanRounds; got != 0 {
		t.Errorf("after a failed attack: %d rounds", got)
	}
	if got := advisory(changes, approve, attacked(1, "S1"), changes).PlanRounds; got != 1 {
		t.Errorf("first review after it: %d rounds", got)
	}
	if got := advisory(changes, approve, attacked(1)).PlanRounds; got != 2 {
		t.Errorf("a verified attack reset the rounds: %d", got)
	}
}

// --- plan approval ---

func TestAdvisoryPlan(t *testing.T) {
	failed := advisory(attacked(1, "S1", "+S3"))
	cases := []struct {
		name string
		s    State
		f    AdvisoryFacts
		want []string // nil = allowed
	}{
		{"every row decided", advisory(), facts(t, "S1 fix", "S2 safe", "S3 residual", "S4 fixed"), nil},
		{"no map", advisory(), AdvisoryFacts{MapErr: errors.New("no such file")}, []string{"surface.md", "no such file", "loops surface check"}},
		{"nobody read the map", advisory(), AdvisoryFacts{}, []string{"no row"}},
		{"a blank and an open row", advisory(), facts(t, "S1 ", "S2 fix", "S3 open"), []string{"S1: no state", "S3: still open"}},
		{"a bypass back to fix", failed, facts(t, "S1 fix", "S3 safe"), nil},
		{"a bypass made residual", failed, facts(t, "S1 residual", "S3 fix"), nil},
		{"a bypass still fixed", failed, facts(t, "S1 fixed", "S3 fix"), []string{"S1: ", "set it to fix"}},
		{"a bypass called safe", failed, facts(t, "S1 safe", "S3 fix"), []string{"S1: ", "fix or residual"}},
		{"a bypass left out", failed, facts(t, "S2 fix", "S3 fix"), []string{"S1: ", "the map lacks it"}},
		{"a missing row left out", failed, facts(t, "S1 fix"), []string{"S3: ", "the map lacks it"}},
		{"a verified round closes the findings", advisory(attacked(1, "S1"), approve, attacked(2)), facts(t, "S1 fixed"), nil},
		{"one without a replan closes nothing", advisory(attacked(1, "S1"), attacked(2)), facts(t, "S1 safe"), []string{"S1: "}},
		{"a closing verdict of its own closes nothing", advisory(attacked(1, "S1"), verdict("attack:S1", StatusVerified, 1)), facts(t, "S1 safe"), []string{"S1: "}},
		{"an older round closes nothing", advisory(attacked(2, "S1"), approve, attacked(1)), facts(t, "S1 safe"), []string{"S1: "}},
		{"an older failure stays open", advisory(attacked(1, "S1"), approve, attacked(2, "S2")), facts(t, "S1 fixed", "S2 fix"), []string{"S1: "}},
		{"a review run has no plan", review(), facts(t, "S1 open"), []string{"loops run phase qa"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := AdvisoryPlan(c.s, c.f)
			if c.want == nil {
				wantAllowed(t, "plan", got)
				return
			}
			wantRefused(t, "plan", got, c.want...)
			if strings.Contains(got, "\n") {
				t.Errorf("more than one line: %q", got)
			}
		})
	}
}

// --- phase entry ---

func TestAdvisoryEnter(t *testing.T) {
	replanned := advisory(attacked(1, "S1", "+S3"), approve)
	cases := []struct {
		name string
		s    State
		to   Phase
		f    AdvisoryFacts
		want []string
	}{
		{"research needs no map", advisory(), PhaseResearch, AdvisoryFacts{MapErr: errors.New("x")}, nil},
		{"plan needs no map", advisory(attacked(1, "S1")), PhasePlan, AdvisoryFacts{MapErr: errors.New("x")}, nil},
		{"implement", advisory(approve), PhaseImplement, facts(t, "S1 fix"), nil},
		{"implement without a map", advisory(approve), PhaseImplement, AdvisoryFacts{MapErr: errors.New("gone")}, []string{"surface.md", "gone"}},
		{"implement with a blank row", advisory(approve), PhaseImplement, facts(t, "S1 fix", "S2 "), []string{"S2: no state"}},
		{"product with an open row", advisory(approve), PhaseProduct, facts(t, "S1 open"), []string{"S1: still open"}},
		{"implement without a plan verdict", advisory(), PhaseImplement, facts(t, "S1 fix"), []string{"the plan is not approved", "plan-reviewer", "loops run verdict --name plan --status APPROVE"}},
		{"qa without a plan verdict", advisory(), PhaseQA, facts(t, "S1 fixed"), []string{"the plan is not approved"}},
		{"product without a plan verdict", advisory(), PhaseProduct, facts(t, "S1 fixed"), []string{"the plan is not approved"}},
		{"implement with rounds left", advisory(changes, changes), PhaseImplement, facts(t, "S1 fix"), []string{"the plan is not approved"}},
		{"implement after the last round", advisory(changes, changes, changes), PhaseImplement, facts(t, "S1 fix"), nil},
		{"implement after approve, then changes", advisory(approve, changes), PhaseImplement, facts(t, "S1 fix"), []string{"the plan is not approved"}},
		{"implement after approve, changes, approve", advisory(approve, changes, approve), PhaseImplement, facts(t, "S1 fix"), nil},
		{"implement after approve, then changes to the last round", advisory(approve, changes, changes), PhaseImplement, facts(t, "S1 fix"), nil},
		{"implement after approve, then a plan verdict of another kind", advisory(approve, verdict("plan", StatusFailed, 1)), PhaseImplement, facts(t, "S1 fix"), nil},
		{"implement after a replan that got changes", advisory(attacked(1, "S1"), approve, changes), PhaseImplement, facts(t, "S1 fix"), []string{"attack r1 failed"}},
		{"implement after a plan verdict of another kind", advisory(verdict("plan", StatusVerified, 1)), PhaseImplement, facts(t, "S1 fix"), []string{"the plan is not approved"}},
		{"no approval and no map", advisory(), PhaseImplement, AdvisoryFacts{MapErr: errors.New("gone")}, []string{"the plan is not approved", "gone"}},
		{"an approval before the failed attack", advisory(approve, attacked(1, "S1")), PhaseImplement, facts(t, "S1 fix"), []string{"attack r1 failed"}},
		{"implement after a failed attack", advisory(attacked(1, "S1")), PhaseImplement, facts(t, "S1 fix"), []string{"attack r1 failed", "loops run phase plan"}},
		{"implement after changes with rounds left", advisory(attacked(1, "S1"), changes), PhaseImplement, facts(t, "S1 fix"), []string{"attack r1 failed"}},
		{"implement after exhausted rounds", advisory(attacked(1, "S1"), changes, changes, changes), PhaseImplement, facts(t, "S1 fix"), nil},
		{"implement after asking again", advisory(attacked(1, "S1"), attacked(2)), PhaseImplement, facts(t, "S1 fix"), []string{"attack r1 failed"}},
		{"product after a failed attack", advisory(attacked(1, "S1")), PhaseProduct, facts(t, "S1 fixed"), []string{"attack r1 failed"}},
		{"qa with the bypass fixed", replanned, PhaseQA, facts(t, "S1 fixed", "S3 fixed"), nil},
		{"qa with the bypass called safe", replanned, PhaseQA, facts(t, "S1 safe", "S3 fixed"), []string{"S1: "}},
		{"qa with the bypass left out", replanned, PhaseQA, facts(t, "S3 fixed"), []string{"S1: "}},
		{"qa with the missing row left out", replanned, PhaseQA, facts(t, "S1 fixed"), []string{"S3: "}},
		{"review enters qa with open rows", review(), PhaseQA, facts(t, "S1 open", "S2 safe"), nil},
		{"review enters implement", review(), PhaseImplement, facts(t, "S1 open"), []string{"loops run phase qa"}},
		{"review with a fixed row", review(), PhaseQA, facts(t, "S1 fixed"), []string{"S1: a review run changes nothing"}},
		{"review without a map", review(), PhaseQA, AdvisoryFacts{MapErr: errors.New("gone")}, []string{"gone"}},
		{"review after a failed attack", review(attacked(1, "S1")), PhaseProduct, facts(t, "S1 open"), nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := AdvisoryEnter(c.s, c.to, c.f)
			if c.want == nil {
				wantAllowed(t, "enter", got)
				return
			}
			wantRefused(t, "enter", got, c.want...)
		})
	}
}

// --- the end ---

func TestAdvisoryEnd(t *testing.T) {
	done := advisory(approve, phase(PhaseImplement), sourceEdit, phase(PhaseQA), attacked(1))
	with := func(f AdvisoryFacts, edit func(*AdvisoryFacts)) AdvisoryFacts { edit(&f); return f }
	residual := facts(t, "S1 fixed", "S2 residual", "S3 residual")
	trust := with(residual, func(f *AdvisoryFacts) { f.TrustUser = true })
	cases := []struct {
		name string
		s    State
		f    AdvisoryFacts
		want []string
		not  string
	}{
		{"a finished run", done, facts(t, "S1 fixed", "S2 safe"), nil, ""},
		{"no map", done, AdvisoryFacts{MapErr: errors.New("gone"), MapSHA: "sha"}, []string{"surface.md", "gone"}, ""},
		{"nobody read the map", done, AdvisoryFacts{MapSHA: "sha"}, []string{"no row"}, ""},
		{"every bad row in map order", done, facts(t, "S1 fix", "S2 ", "S3 open", "S4 fixed"), []string{"S1: not fixed yet", "; S2: no state", "; S3: still open"}, "S4"},
		{"a test that is not there", done, with(facts(t, "S1 fixed", "S2 fixed"), func(f *AdvisoryFacts) { f.MissingTests = map[string]string{"S2": "no file a_test.go"} }), []string{"S2: no file a_test.go"}, "S1"},
		{"a missing test of an unknown row", done, with(facts(t, "S1 fixed"), func(f *AdvisoryFacts) { f.MissingTests = map[string]string{"S7": "no file", "S6": "no name"} }), []string{"S6: no name", "; S7: no file"}, ""},
		{"residuals nobody accepted", done, residual, []string{"S2: ", "finish adv-<n> --accept S2", "S3: "}, "S1"},
		{"one residual accepted", done, with(residual, func(f *AdvisoryFacts) { f.Accepted = map[string]bool{"S2": true} }), []string{"S3: "}, "S2"},
		{"both accepted", done, with(residual, func(f *AdvisoryFacts) { f.Accepted = map[string]bool{"S2": true, "S3": true} }), nil, ""},
		{"accepted says no", done, with(residual, func(f *AdvisoryFacts) { f.Accepted = map[string]bool{"S2": false, "S3": true} }), []string{"S2: "}, "S3"},
		{"no plan verdict", advisory(attacked(1)), facts(t, "S1 fixed"), []string{"the plan is not approved", "loops run phase plan", "loops run verdict --name plan --status APPROVE"}, ""},
		{"only changes with rounds left", advisory(changes, changes, attacked(1)), facts(t, "S1 fixed"), []string{"the plan is not approved"}, ""},
		{"approve, then changes with rounds left", advisory(approve, changes, attacked(1)), facts(t, "S1 fixed"), []string{"the plan is not approved"}, ""},
		{"changes after the last round", advisory(changes, changes, changes, attacked(1)), facts(t, "S1 fixed"), nil, ""},
		{"no plan verdict and no attack", advisory(), facts(t, "S1 fixed"), []string{"the plan is not approved", "no attack"}, ""},
		{"user decision, direct run", advisory(approve, attacked(1), userDecision("S2")), trust, []string{"S3: ", "--topic residual:S3 --by user"}, "S2"},
		{"user decisions, direct run", advisory(approve, userDecision("S3"), attacked(1), userDecision("S2")), trust, nil, ""},
		{"user decision in a lane", advisory(attacked(1), userDecision("S2"), userDecision("S3")), residual, []string{"S2: ", "S3: "}, ""},
		{"the lead's decision", advisory(attacked(1), userDecision("S3"), Event{Kind: KindDecision, From: ByLead, Name: ResidualTopic + "S2", Note: "x"}), trust, []string{"S2: "}, "S3"},
		{"decided before the bypass", advisory(userDecision("S2"), userDecision("S3"), attacked(1, "S2"), approve, attacked(2)), trust, []string{"S2: "}, "S3"},
		{"decided again after the bypass", advisory(userDecision("S2"), userDecision("S3"), attacked(1, "S2"), userDecision("S2"), approve, attacked(2)), trust, nil, ""},
		{"no attack", advisory(approve), facts(t, "S1 fixed"), []string{"no attack", "qa/attack.r1.md"}, ""},
		{"failed attack", advisory(attacked(1, "S1")), facts(t, "S1 fixed"), []string{"attack r1 failed", "loops run phase plan"}, ""},
		{"verified again without a replan", advisory(attacked(1, "S1"), attacked(2)), facts(t, "S1 fixed"), []string{"attack r1 failed", "replan"}, ""},
		{"verified after changes with rounds left", advisory(attacked(1, "S1"), changes, attacked(2)), facts(t, "S1 fixed"), []string{"replan"}, ""},
		{"verified after a replan", advisory(attacked(1, "S1"), approve, attacked(2)), facts(t, "S1 fixed"), nil, ""},
		{"ingest closes each finding after the round", advisory(attacked(1, "S1", "+S2"), approve, attacked(2), verdict("attack:S1", StatusVerified, 2), verdict("attack-row:S2", StatusVerified, 2)), facts(t, "S1 fixed", "S2 safe"), nil, ""},
		{"ingest closes each finding before the round", advisory(attacked(1, "S1"), approve, verdict("attack:S1", StatusVerified, 2), attacked(2)), facts(t, "S1 fixed"), nil, ""},
		{"the map changed", done, with(facts(t, "S1 fixed"), func(f *AdvisoryFacts) { f.MapSHA = "other" }), []string{"the map changed after attack r1", "round 2"}, ""},
		{"the map's hash is not known", done, with(facts(t, "S1 fixed"), func(f *AdvisoryFacts) { f.MapSHA = "" }), []string{"the map changed"}, ""},
		{"neither hash is known", advisory(verdict("attack", StatusVerified, 1)), with(facts(t, "S1 fixed"), func(f *AdvisoryFacts) { f.MapSHA = "" }), []string{"the map changed"}, ""},
		{"a row an attack named is gone", advisory(attacked(1, "S1", "+S4"), approve, attacked(2)), facts(t, "S2 fixed"), []string{"S1: ", "S4: ", "the map lacks it"}, ""},
		{"a finding without its round's verdict", advisory(attacked(1), verdict("attack:S1", StatusFailed, 2)), facts(t, "S1 fixed"), []string{"replan"}, ""},
		{"a verdict nobody knows", advisory(verdict("attack", "MAYBE", 1)), facts(t, "S1 fixed"), []string{"attack r1"}, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := AdvisoryEnd(c.s, c.f)
			if c.want == nil {
				wantAllowed(t, "end", got)
				return
			}
			wantRefused(t, "end", got, c.want...)
			rest := got
			for _, w := range c.want { // the reasons come in map order
				_, after, ok := strings.Cut(rest, w)
				if !ok {
					t.Errorf("%q is out of order in %s", w, got)
				}
				rest = after
			}
			if c.not != "" && strings.Contains(got, c.not+": ") {
				t.Errorf("%s is refused too: %s", c.not, got)
			}
		})
	}
}

func TestAdvisoryEnd_ReviewRun(t *testing.T) {
	cases := []struct {
		name string
		s    State
		f    AdvisoryFacts
		want []string
	}{
		{"verified, no plan verdict asked", review(attacked(1)), facts(t, "S1 open", "S2 safe"), nil},
		{"the map may change after the attack", review(attacked(1)), AdvisoryFacts{Map: theMap(t, "S1 open"), MapSHA: "other"}, nil},
		{"failed, every row open", review(attacked(1, "S1", "+S2")), facts(t, "S1 open", "S2 open"), nil},
		{"failed, two rounds", review(attacked(1, "S1"), attacked(2, "S2")), facts(t, "S1 open", "S2 open"), nil},
		{"verified after a failure", review(attacked(1, "S1"), attacked(2)), facts(t, "S1 safe"), nil},
		{"failed, a row called safe", review(attacked(1, "S1", "+S2")), facts(t, "S1 open", "S2 safe"), []string{"S2: ", "set it to open"}},
		{"failed, a row left out", review(attacked(1, "S1", "+S2")), facts(t, "S1 open"), []string{"S2: ", "the map lacks it"}},
		{"failed without naming a row", review(Event{Kind: KindVerdict, Name: "attack", Status: StatusFailed, Round: 1}), facts(t, "S1 open"), []string{"names no row", "round 2"}},
		{"a fixed row", review(attacked(1)), facts(t, "S1 fixed"), []string{"S1: a review run changes nothing"}},
		{"a residual row", review(attacked(1)), facts(t, "S1 residual"), []string{"S1: ", "set it to open"}},
		{"no attack", review(), facts(t, "S1 open"), []string{"no attack"}},
		{"a stale attack", review(attacked(1), phase(PhasePlan)), facts(t, "S1 open"), []string{"stale"}},
		{"no map", review(attacked(1)), AdvisoryFacts{MapErr: errors.New("gone")}, []string{"gone"}},
		{"a source edit before the attack", review(sourceEdit, attacked(1)), facts(t, "S1 open"), []string{"changed source", "abandoned"}},
		{"a source edit and a green gate", review(sourceEdit, Event{Kind: KindGate, Name: GateAll, OK: Bool(true)}, attacked(1)), facts(t, "S1 open"), []string{"changed source"}},
		{"an edit of another language", review(Event{Kind: KindStep, Name: "Edit", Target: "x.py"}, attacked(1)), facts(t, "S1 open"), []string{"changed source"}},
		{"a source edit without a time", Fold(events(reviewTriage, sourceEdit, attacked(1))), facts(t, "S1 open"), []string{"changed source"}},
		{"a verdict nobody knows", review(verdict("attack", "MAYBE", 1), verdict("attack:S1", StatusFailed, 1)), facts(t, "S1 open"), []string{"attack r1"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := AdvisoryEnd(c.s, c.f)
			if c.want == nil {
				wantAllowed(t, "end", got)
				return
			}
			wantRefused(t, "end", got, c.want...)
		})
	}
}

// --- AC-11 ---

func TestAdvisoryRules_SayNothingWithoutTheSignal(t *testing.T) {
	s := state(triageEvent(Signals{Kind: TaskBugfix, Files: 2}), attacked(1, "S1")[0], sourceEdit)
	bad := AdvisoryFacts{MapErr: errors.New("no map")}
	wantAllowed(t, "plan", AdvisoryPlan(s, bad))
	wantAllowed(t, "enter", AdvisoryEnter(s, PhaseImplement, bad))
	wantAllowed(t, "end", AdvisoryEnd(s, bad))
	if s.Attack != (AttackInfo{}) || s.UserResiduals != nil {
		t.Errorf("an ordinary run folds an attack: %+v %v", s.Attack, s.UserResiduals)
	}
	b, _ := json.Marshal(state(userDecision("S1")))
	if strings.Contains(string(b), "user_residuals") {
		t.Errorf("an ordinary run's JSON changed: %s", b)
	}
}

// The hint for a missing attack names the command with its file.
func TestNoAttackNamesTheWholeCommand(t *testing.T) {
	if got := noAttack(); !strings.Contains(got, "`loops run ingest <run dir>/qa/attack.r1.md`") {
		t.Errorf("hint = %q", got)
	}
}
