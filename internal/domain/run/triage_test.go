package run

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestDecideTiers(t *testing.T) {
	cases := []struct {
		name string
		sig  Signals
		want Tier
	}{
		{"typo one file", Signals{Kind: TaskTypo, Files: 1}, TierTrivial},
		{"docs two files", Signals{Kind: TaskDocs, Files: 2}, TierTrivial},
		{"docs three files", Signals{Kind: TaskDocs, Files: 3}, TierSmall},
		{"config with deps", Signals{Kind: TaskConfig, Files: 1, Touches: []Touch{TouchDeps}}, TierSmall},
		{"bugfix one file", Signals{Kind: TaskBugfix, Files: 1}, TierSmall},
		{"feature five files", Signals{Kind: TaskFeature, Files: 5}, TierSmall},
		{"feature six files", Signals{Kind: TaskFeature, Files: 6}, TierStandard},
		{"two languages", Signals{Kind: TaskDocs, Files: 1, Langs: 2}, TierStandard},
		{"api", Signals{Kind: TaskBugfix, Files: 1, Touches: []Touch{TouchAPI}}, TierStandard},
		{"schema", Signals{Kind: TaskTypo, Files: 1, Touches: []Touch{TouchSchema}}, TierStandard},
		{"concurrency", Signals{Kind: TaskRefactor, Files: 2, Touches: []Touch{TouchConcurrency}}, TierStandard},
		{"unknown kind", Signals{Kind: "rewrite", Files: 1}, TierStandard},
		{"upgrade", Signals{Kind: TaskUpgrade, Files: 2}, TierSmall},
		{"ui alone stays small", Signals{Kind: TaskFeature, Files: 3, Touches: []Touch{TouchUI}}, TierSmall},
		{"ui on a typo is no longer trivial", Signals{Kind: TaskTypo, Files: 1, Touches: []Touch{TouchUI}}, TierSmall},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Decide(c.sig).Tier; got != c.want {
				t.Errorf("Decide(%v).Tier = %s, want %s", c.sig, got, c.want)
			}
		})
	}
}

func TestDecideSkips(t *testing.T) {
	t.Run("trivial skips every step", func(t *testing.T) {
		got := Decide(Signals{Kind: TaskTypo, Files: 1}).Skip
		if !slices.Equal(got, Steps[:]) {
			t.Errorf("skip = %v, want every step", got)
		}
	})
	t.Run("trivial unclear keeps clarify", func(t *testing.T) {
		got := Decide(Signals{Kind: TaskDocs, Files: 1, Unclear: true}).Skip
		if slices.Contains(got, StepClarify) || len(got) != len(Steps)-1 {
			t.Errorf("skip = %v, want every step but clarify", got)
		}
	})
	t.Run("standard skips nothing while the rules are not cached", func(t *testing.T) {
		if got := Decide(Signals{Kind: TaskFeature, Files: 9}).Skip; !slices.Equal(got, []Step{StepMockup}) {
			t.Errorf("skip = %v, want only mockup (no ui touched)", got)
		}
	})
	cases := []struct {
		name       string
		sig        Signals
		keep, skip []Step
	}{
		{
			"small bugfix keeps the core and the proof",
			Signals{Kind: TaskBugfix, Files: 3, RulesCached: true},
			[]Step{StepMemory, StepResearchCode, StepPlanner, StepQAVerify, StepProductProof},
			[]Step{StepClarify, StepResearchWeb, StepResearchPractices, StepResearchHardware, StepPlanReview, StepArchitect, StepQAPerLane, StepQuality, StepSecurity, StepReflect},
		},
		{
			"small refactor skips the manual proof",
			Signals{Kind: TaskRefactor, Files: 4},
			[]Step{StepPlanner, StepQAVerify},
			[]Step{StepProductProof},
		},
		{
			"security keeps practices and the security pass",
			Signals{Kind: TaskBugfix, Files: 2, Touches: []Touch{TouchSecurity}},
			[]Step{StepResearchPractices, StepSecurity},
			[]Step{StepResearchWeb, StepArchitect},
		},
		{
			"deps keep web, practices, security and wave 0",
			Signals{Kind: TaskConfig, Files: 1, Touches: []Touch{TouchDeps}},
			[]Step{StepResearchWeb, StepResearchPractices, StepSecurity, StepArchitect},
			[]Step{StepPlanReview, StepQuality},
		},
		{
			"upgrade implies deps",
			Signals{Kind: TaskUpgrade, Files: 2},
			[]Step{StepResearchWeb, StepSecurity, StepArchitect, StepProductProof},
			[]Step{StepPlanReview},
		},
		{
			"external keeps web research",
			Signals{Kind: TaskFeature, Files: 2, Touches: []Touch{TouchExternal}, RulesCached: true},
			[]Step{StepResearchWeb},
			[]Step{StepResearchPractices, StepSecurity},
		},
		{
			"rules not cached keep practices",
			Signals{Kind: TaskBugfix, Files: 3},
			[]Step{StepResearchPractices},
			[]Step{StepResearchWeb},
		},
		{
			"a trivial run never refreshes the rules",
			Signals{Kind: TaskTypo, Files: 1},
			nil,
			[]Step{StepResearchPractices},
		},
		{
			"standard with cached rules skips only practices",
			Signals{Kind: TaskFeature, Files: 9, RulesCached: true},
			[]Step{StepClarify, StepResearchWeb, StepResearchCode, StepResearchHardware, StepPlanReview, StepArchitect, StepQAPerLane, StepQuality, StepSecurity, StepProductProof, StepReflect},
			[]Step{StepResearchPractices, StepMockup},
		},
		{
			"standard without cached rules skips only the mockup",
			Signals{Kind: TaskFeature, Files: 9},
			[]Step{StepClarify, StepResearchWeb, StepResearchPractices, StepPlanReview, StepProductProof},
			[]Step{StepMockup},
		},
		{
			"ui keeps the mockup in a small run",
			Signals{Kind: TaskFeature, Files: 3, Touches: []Touch{TouchUI}, RulesCached: true},
			[]Step{StepMockup, StepPlanner, StepProductProof},
			[]Step{StepResearchWeb, StepArchitect},
		},
		{
			"a ui typo keeps the mockup and the manual proof",
			Signals{Kind: TaskTypo, Files: 1, Touches: []Touch{TouchUI}},
			[]Step{StepMockup, StepProductProof},
			[]Step{StepPlanReview, StepArchitect},
		},
		{
			"ui keeps the manual proof of a small refactor",
			Signals{Kind: TaskRefactor, Files: 4, Touches: []Touch{TouchUI}},
			[]Step{StepMockup, StepProductProof},
			nil,
		},
		{
			"ui keeps every step in a standard run",
			Signals{Kind: TaskFeature, Files: 9, Touches: []Touch{TouchUI}},
			Steps[:],
			nil,
		},
		{
			"no ui skips the mockup in a small run",
			Signals{Kind: TaskFeature, Files: 3, RulesCached: true},
			nil,
			[]Step{StepMockup},
		},
		{
			"a new layer keeps practices",
			Signals{Kind: TaskFeature, Files: 9, Touches: []Touch{TouchLayer}, RulesCached: true},
			[]Step{StepResearchPractices},
			nil,
		},
		{
			"clarify-research keeps clarify and code research in a trivial run",
			Signals{Kind: TaskDocs, Files: 1, ClarifyResearch: true},
			[]Step{StepClarify, StepResearchCode},
			[]Step{StepResearchWeb, StepResearchPractices, StepPlanner},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := Decide(c.sig).Skip
			for _, st := range c.keep {
				if slices.Contains(got, st) {
					t.Errorf("%s skipped, want it kept (skip = %v)", st, got)
				}
			}
			for _, st := range c.skip {
				if !slices.Contains(got, st) {
					t.Errorf("%s kept, want it skipped (skip = %v)", st, got)
				}
			}
		})
	}
}

func TestStepPhases(t *testing.T) {
	prev := 0
	for _, st := range Steps {
		i := st.Phase().Index()
		if i < 0 {
			t.Fatalf("%s has no phase", st)
		}
		if i < prev {
			t.Errorf("%s (%s) is out of workflow order", st, st.Phase())
		}
		prev = i
	}
	if Step("gate").Phase() != "" {
		t.Error("the gate must never be a step")
	}
}

func TestRecheck(t *testing.T) {
	prev := Decide(Signals{Kind: TaskDocs, Files: 1})
	t.Run("same size keeps the skips", func(t *testing.T) {
		got := Recheck(prev, Signals{Kind: TaskDocs, Files: 2}, PhaseImplement)
		if got.Tier != TierTrivial || !slices.Equal(got.Skip, prev.Skip) || !got.Recheck {
			t.Errorf("got %+v, want trivial with the same skips", got)
		}
	})
	t.Run("a bigger diff adds later steps back only", func(t *testing.T) {
		got := Recheck(prev, Signals{Kind: TaskDocs, Files: 8}, PhaseImplement)
		if got.Tier != TierStandard {
			t.Errorf("tier = %s, want standard", got.Tier)
		}
		for _, st := range Steps {
			passed := st.Phase().Index() <= PhaseImplement.Index()
			if slices.Contains(got.Skip, st) != passed {
				t.Errorf("%s skipped = %v, want %v (phase passed = %v)", st, !passed, passed, passed)
			}
		}
	})
	t.Run("the tier never goes down", func(t *testing.T) {
		small := Decide(Signals{Kind: TaskBugfix, Files: 4})
		got := Recheck(small, Signals{Kind: TaskTypo, Files: 1}, PhaseImplement)
		if got.Tier != TierSmall || !slices.Equal(got.Skip, small.Skip) {
			t.Errorf("got %+v, want the small skips kept", got)
		}
	})
	t.Run("full stays full", func(t *testing.T) {
		got := Recheck(Full(Signals{}), Signals{Kind: TaskTypo, Files: 1}, PhaseImplement)
		if !got.Full || got.Skip != nil {
			t.Errorf("got %+v, want full", got)
		}
	})
}

func TestShortMode(t *testing.T) {
	small := Signals{Kind: TaskBugfix, Files: 3}
	short := small
	short.Short = true
	t.Run("a small task skips every step", func(t *testing.T) {
		got := Decide(short)
		if !got.Short || got.Tier != TierSmall || !slices.Equal(got.Skip, Steps[:]) {
			t.Errorf("got %+v, want small, short, every step skipped", got)
		}
	})
	t.Run("an unclear ticket keeps clarify", func(t *testing.T) {
		sig := short
		sig.Unclear = true
		if got := Decide(sig); !got.Short || slices.Contains(got.Skip, StepClarify) {
			t.Errorf("got %+v, want short with clarify kept", got)
		}
	})
	blocked := map[string]Signals{
		"standard":         {Kind: TaskFeature, Files: 9, Short: true},
		"security":         {Kind: TaskBugfix, Files: 2, Touches: []Touch{TouchSecurity}, Short: true},
		"deps":             {Kind: TaskUpgrade, Files: 2, Short: true},
		"clarify-research": {Kind: TaskBugfix, Files: 2, ClarifyResearch: true, Short: true},
		"ui":               {Kind: TaskFeature, Files: 2, Touches: []Touch{TouchUI}, Short: true},
	}
	for name, sig := range blocked {
		t.Run(name+" is not short", func(t *testing.T) {
			got := Decide(sig)
			plain := sig
			plain.Short = false
			if got.Short || !slices.Equal(got.Skip, Decide(plain).Skip) || ShortBlock(got.Tier, sig) == "" {
				t.Errorf("got %+v, want the plain decision and a reason", got)
			}
		})
	}
	t.Run("offered only on a small task that could run short", func(t *testing.T) {
		cases := []struct {
			tr   Triage
			want bool
		}{
			{Decide(small), true},
			{Decide(short), false},
			{Decide(Signals{Kind: TaskTypo, Files: 1}), false},
			{Decide(blocked["standard"]), false},
			{Decide(Signals{Kind: TaskBugfix, Files: 2, Touches: []Touch{TouchSecurity}}), false},
			{Full(small), false},
			{Recheck(Decide(small), small, PhaseImplement), false},
		}
		for i, c := range cases {
			if got := ShortOffer(c.tr); got != c.want {
				t.Errorf("case %d (%s): ShortOffer = %v, want %v", i, c.tr.Label(), got, c.want)
			}
		}
	})
	t.Run("a recheck that grows the task brings later steps back", func(t *testing.T) {
		grown := short
		grown.Files = 8
		got := Recheck(Decide(short), grown, PhaseImplement)
		if got.Short || got.Tier != TierStandard {
			t.Fatalf("got %+v, want standard and not short", got)
		}
		for _, st := range []Step{StepQAVerify, StepProductProof, StepReflect} {
			if slices.Contains(got.Skip, st) {
				t.Errorf("%s still skipped", st)
			}
		}
		if !slices.Contains(got.Skip, StepPlanner) {
			t.Error("planner came back after its phase passed")
		}
	})
	t.Run("a recheck of the same size stays short", func(t *testing.T) {
		if got := Recheck(Decide(short), short, PhaseImplement); !got.Short || !slices.Equal(got.Skip, Steps[:]) {
			t.Errorf("got %+v, want still short", got)
		}
	})
	if got := Decide(short).Label(); got != "small, short" {
		t.Errorf("Label = %q, want small, short", got)
	}
}

func TestAdjust(t *testing.T) {
	base := Decide(Signals{Kind: TaskBugfix, Files: 2})
	got := Adjust(base, []Step{StepQuality}, []Step{StepMemory, StepMemory})
	if slices.Contains(got.Skip, StepQuality) {
		t.Error("kept step still skipped")
	}
	if !slices.Contains(got.Skip, StepMemory) {
		t.Error("forced step not skipped")
	}
	if !slices.IsSortedFunc(got.Skip, func(a, b Step) int { return slices.Index(Steps[:], a) - slices.Index(Steps[:], b) }) {
		t.Errorf("skip %v is not in workflow order", got.Skip)
	}
	if Adjust(Full(Signals{}), nil, []Step{StepReflect}).Full {
		t.Error("a forced skip must clear Full")
	}
}

func TestSkipsReflectComesBackOnLoopBack(t *testing.T) {
	tr := Decide(Signals{Kind: TaskTypo, Files: 1})
	note, _ := json.Marshal(tr)
	ev := Event{Kind: KindTriage, Name: string(tr.Tier), Note: string(note)}
	s := state(ev)
	if !Skips(s, StepReflect) || !Skips(s, StepQAVerify) {
		t.Fatalf("folded triage lost its skips: %+v", s.Triage)
	}
	s = state(ev, Event{Kind: KindLoopBack, From: "gate", To: "lead"})
	if Skips(s, StepReflect) {
		t.Error("reflect stays skipped after a loop-back")
	}
	if slices.Contains(Skipped(s), StepReflect) {
		t.Error("Skipped lists reflect after a loop-back")
	}
	if Skips(state(), StepReflect) {
		t.Error("an untriaged run skips nothing")
	}
}

func TestParseTriageInputs(t *testing.T) {
	if got, err := ParseSteps("reflect, qa-quality reflect"); err != nil || !slices.Equal(got, []Step{StepReflect, StepQuality}) {
		t.Errorf("ParseSteps = %v, %v", got, err)
	}
	if _, err := ParseSteps("gate"); err == nil || !strings.Contains(err.Error(), "never a step") {
		t.Errorf("ParseSteps(gate) err = %v, want the floor named", err)
	}
	if got, err := ParseTouches("api,deps none"); err != nil || !slices.Equal(got, []Touch{TouchAPI, TouchDeps}) {
		t.Errorf("ParseTouches = %v, %v", got, err)
	}
	if got, err := ParseTouches("ui"); err != nil || !slices.Equal(got, []Touch{TouchUI}) {
		t.Errorf("ParseTouches(ui) = %v, %v", got, err)
	}
	if _, err := ParseTouches("frontend"); err == nil {
		t.Error("ParseTouches(frontend) accepted an unknown touch")
	}
	if k, err := ParseTaskKind(" Bugfix "); err != nil || k != TaskBugfix {
		t.Errorf("ParseTaskKind = %q, %v", k, err)
	}
	if _, err := ParseTaskKind("chore"); err == nil {
		t.Error("ParseTaskKind(chore) accepted an unknown kind")
	}
	if got := (Signals{Kind: TaskBugfix, Files: 3, Touches: []Touch{TouchAPI}, Unclear: true}).String(); got != "kind=bugfix files=3 langs=1 touches=api unclear" {
		t.Errorf("Signals.String = %q", got)
	}
	if JoinSteps(nil) != "none" {
		t.Error("JoinSteps(nil) != none")
	}
}

func TestNextFollowsTriage(t *testing.T) {
	tri := func(sig Signals) Event {
		tr := Decide(sig)
		note, _ := json.Marshal(tr)
		return Event{Kind: KindTriage, Name: string(tr.Tier), Note: string(note)}
	}
	rechecked := func(sig Signals) Event {
		tr := Decide(sig)
		tr.Recheck = true
		note, _ := json.Marshal(tr)
		return Event{Kind: KindTriage, Name: string(tr.Tier), Note: string(note)}
	}
	trivial := Signals{Kind: TaskTypo, Files: 1}
	small := Signals{Kind: TaskBugfix, Files: 2}
	gateAll := Event{Kind: KindGate, Name: GateAll, OK: Bool(true)}
	files := Event{Kind: KindDecision, From: ByLead, Name: MemoryStoreTopic, Note: "files: x"}
	cases := []struct {
		name string
		s    State
		want string
	}{
		{"untriaged intake", state(phase(PhaseIntake)), "triage the request (loops run triage)"},
		{"trivial intake skips research", state(tri(trivial), phase(PhaseIntake)), "then enter plan: triage skipped research"},
		{"small research count", state(tri(small), phase(PhaseResearch)), "when the 2 researcher brief(s) triage kept exist, enter plan"},
		{"cached rules research count", state(tri(Signals{Kind: TaskBugfix, Files: 2, RulesCached: true}), phase(PhaseResearch)), "when the 1 researcher brief(s) triage kept exist"},
		{"standard research runs hw", state(tri(Signals{Kind: TaskFeature, Files: 9}), phase(PhaseResearch)), "run loops hw --write yourself; when the three researcher briefs exist, enter plan"},
		{"clarify-research after research", state(tri(Signals{Kind: TaskBugfix, Files: 2, ClarifyResearch: true}), phase(PhaseResearch)), "clarify again with the briefs (loops:clarify, research session)"},
		{"trivial plan", state(tri(trivial), phase(PhasePlan)), "write a short plan.v1.md yourself"},
		{"small plan", state(tri(small), phase(PhasePlan)), "triage skipped the plan-reviewer"},
		{"ui plan names the mockup", state(tri(Signals{Kind: TaskFeature, Files: 2, Touches: []Touch{TouchUI}}), phase(PhasePlan)), "spawn the ui-planner (loops:design"},
		{"ui approved plan names the mockup", state(tri(Signals{Kind: TaskFeature, Files: 9, Touches: []Touch{TouchUI}}), phase(PhasePlan), verdict("plan", StatusApprove, 1)), "spawn the ui-planner (loops:design"},
		{"implement asks for a recheck", state(tri(small), phase(PhaseImplement)), "loops run triage --recheck"},
		{"implement after recheck", state(rechecked(small), phase(PhaseImplement)), "enter qa and verify each report"},
		{"small qa", state(tri(small), phase(PhaseQA)), "when the last lane reports, run loops gate"},
		{"trivial qa", state(tri(trivial), phase(PhaseQA)), "triage skipped the verifiers: run loops gate"},
		{"security kept", state(tri(Signals{Kind: TaskBugfix, Files: 1, Touches: []Touch{TouchSecurity}}), phase(PhaseQA)), "start together loops gate in the background, the security pass"},
		{"file store, reflect skipped", state(files, tri(trivial), phase(PhaseQA), gateAll), "the gate is green: enter product"},
		{"trivial product", state(tri(trivial), phase(PhaseProduct)), "open the PR yourself"},
		{"small product keeps the proof", state(tri(small), phase(PhaseProduct)), "have the product-reviewer prove every AC"},
		{"trivial reflect", state(tri(trivial), phase(PhaseReflect)), "trivial run: no reflection.md"},
		{"small reflect", state(tri(small), phase(PhaseReflect)), "write a short reflection.md yourself"},
		{"short intake skips research", state(tri(Signals{Kind: TaskBugfix, Files: 3, Short: true}), phase(PhaseIntake)), "write a short charter.md (the goal and the ACs only), record the checkpoints (loops run ask), run loops lang detect --write, then enter plan"},
		{"short product", state(tri(Signals{Kind: TaskBugfix, Files: 3, Short: true}), phase(PhaseProduct)), "open the PR yourself"},
		{"short reflect", state(tri(Signals{Kind: TaskBugfix, Files: 3, Short: true}), phase(PhaseReflect)), "short run: no reflection.md"},
		{"trivial intake has a short charter", state(tri(trivial), phase(PhaseIntake)), "a short charter.md (the goal and the ACs only)"},
		{"loop-back brings the reflector back", state(tri(trivial), Event{Kind: KindLoopBack, From: "gate", To: "lead"}, phase(PhaseReflect)), "when reflection.md is written"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := Next(c.s); !strings.Contains(got, c.want) {
				t.Errorf("Next = %q, want it to contain %q", got, c.want)
			}
		})
	}
}

func TestBriefShowsTriage(t *testing.T) {
	tr := Decide(Signals{Kind: TaskBugfix, Files: 2})
	note, _ := json.Marshal(tr)
	got := Brief(state(Event{Kind: KindTriage, Name: string(tr.Tier), Note: string(note)}), "")
	for _, want := range []string{"Triage: small (kind=bugfix files=2 langs=1 touches=none)", "research-web", "loops gate always runs"} {
		if !strings.Contains(got, want) {
			t.Errorf("Brief misses %q:\n%s", want, got)
		}
	}
	sh := Decide(Signals{Kind: TaskBugfix, Files: 2, Short: true})
	note, _ = json.Marshal(sh)
	if got := Brief(state(Event{Kind: KindTriage, Name: string(sh.Tier), Note: string(note)}), ""); !strings.Contains(got, "Triage: small, short (kind=bugfix files=2 langs=1 touches=none short)") {
		t.Errorf("Brief misses the short label:\n%s", got)
	}
	if strings.Contains(Brief(state(), ""), "Triage:") {
		t.Error("an untriaged brief shows a triage line")
	}
}

func TestPhaseRefusal(t *testing.T) {
	triaged := Event{Kind: KindTriage, Name: string(TierSmall), Note: `{"tier":"small","signals":{"kind":"bugfix","files":2}}`}
	for _, c := range []struct {
		name   string
		s      State
		to     Phase
		refuse bool
	}{
		{"untriaged leaves intake", state(phase(PhaseIntake)), PhaseResearch, true},
		{"untriaged jumps to plan", state(), PhasePlan, true},
		{"untriaged stays in intake", state(phase(PhaseIntake)), PhaseIntake, false},
		{"triaged leaves intake", state(triaged, phase(PhaseIntake)), PhaseResearch, false},
		{"a run already past intake is never refused", state(phase(PhaseImplement)), PhaseQA, false},
	} {
		got := PhaseRefusal(c.s, c.to)
		if (got != "") != c.refuse {
			t.Errorf("%s: %q", c.name, got)
		}
		if c.refuse && !strings.Contains(got, "loops run triage --kind") {
			t.Errorf("%s: the refusal must name the fix: %q", c.name, got)
		}
	}
}

func TestMockupRunsOnlyWithUI(t *testing.T) {
	note := func(tr Triage) Event {
		b, _ := json.Marshal(tr)
		return Event{Kind: KindTriage, Name: string(tr.Tier), Note: string(b)}
	}
	ui := Signals{Kind: TaskFeature, Files: 2, Touches: []Touch{TouchUI}}
	cases := []struct {
		name string
		s    State
		want bool
	}{
		{"untriaged run", state(), true},
		{"ui small", state(note(Decide(ui))), false},
		{"no ui small", state(note(Decide(Signals{Kind: TaskFeature, Files: 2}))), true},
		{"full without ui", state(note(Full(Signals{Kind: TaskFeature, Files: 2}))), true},
		{"full with ui", state(note(Full(ui))), false},
		{"older run triaged before the step existed", state(Event{Kind: KindTriage, Name: "small", Note: `{"tier":"small","skip":["clarify"],"signals":{"kind":"feature","files":2}}`}), true},
	}
	for _, c := range cases {
		if got := Skips(c.s, StepMockup); got != c.want {
			t.Errorf("%s: Skips(mockup) = %v, want %v", c.name, got, c.want)
		}
	}
	if got := Recheck(Decide(ui), ui, PhaseImplement); slices.Contains(got.Skip, StepMockup) {
		t.Errorf("recheck skipped the mockup of a ui run: %v", got.Skip)
	}
}

func TestMockupApprovalIsAlwaysHuman(t *testing.T) {
	tri := func(sig Signals) Event {
		tr := Decide(sig)
		note, _ := json.Marshal(tr)
		return Event{Kind: KindTriage, Name: string(tr.Tier), Note: string(note)}
	}
	ui := tri(Signals{Kind: TaskFeature, Files: 2, Touches: []Touch{TouchUI}})
	plain := tri(Signals{Kind: TaskFeature, Files: 2})
	ask := Event{Kind: KindAsk, Note: "plan"}
	user := Event{Kind: KindDecision, From: ByUser, Name: "mockup", Note: "approved"}
	lead := Event{Kind: KindDecision, From: ByLead, Name: "mockup", Note: "looks fine"}
	otherUser := Event{Kind: KindDecision, From: ByUser, Name: "plan", Note: "approved"}
	cases := []struct {
		name    string
		s       State
		pending bool
	}{
		{"ui, no approval, ask plan", state(ask, ui, phase(PhasePlan)), true},
		{"ui approved by the user", state(ask, ui, user), false},
		{"the lead cannot approve", state(ask, ui, lead), true},
		{"a user decision on another topic is not approval", state(ask, ui, otherUser), true},
		{"no ui", state(plain), false},
		{"untriaged run already past intake", state(phase(PhaseImplement)), false},
	}
	for _, c := range cases {
		if got := MockupPending(c.s); got != c.pending {
			t.Errorf("%s: MockupPending = %v, want %v", c.name, got, c.pending)
		}
		refusal := PhaseRefusal(c.s, PhaseImplement)
		if (refusal != "") != c.pending {
			t.Errorf("%s: refusal = %q", c.name, refusal)
		}
		if c.pending {
			for _, want := range []string{"loops run decide --by user --topic mockup", "opted into the plan checkpoint"} {
				if !strings.Contains(refusal, want) {
					t.Errorf("%s: refusal %q lacks %q", c.name, refusal, want)
				}
			}
		}
	}
	if got := PhaseRefusal(state(ask, ui), PhaseQA); got != "" {
		t.Errorf("only implement waits for the mockup: %q", got)
	}
	if got := Next(state(ask, ui, phase(PhasePlan), verdict("plan", StatusApprove, 1), verdict("ui", StatusApprove, 1))); !strings.Contains(got, `loops run decide --by user --topic mockup --note "<answer>"`) {
		t.Errorf("Next = %q, want the approval command", got)
	}
}
