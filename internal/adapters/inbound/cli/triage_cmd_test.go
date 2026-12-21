package cli

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/arxdsilva/ai-loops/internal/domain/run"
)

// lastTriage is the newest triage event, decoded.
func (e *rcEnv) lastTriage(t *testing.T) run.Triage {
	t.Helper()
	evs := e.events()
	for i := len(evs) - 1; i >= 0; i-- {
		if evs[i].Kind == run.KindTriage {
			var tr run.Triage
			if err := json.Unmarshal([]byte(evs[i].Note), &tr); err != nil {
				t.Fatalf("triage note: %v", err)
			}
			return tr
		}
	}
	t.Fatal("no triage event")
	return run.Triage{}
}

func TestRunTriage(t *testing.T) {
	e := rcSetup(t, "")
	if e.do("run", "triage", "--kind", "typo", "--files", "1") != 1 || !strings.Contains(e.err.String(), "no active run") {
		t.Fatalf("no run: %q", e.err)
	}
	e.do("run", "start", "--title", "x")

	if e.do("run", "triage", "--kind", "typo", "--files", "1") != 0 {
		t.Fatalf("trivial: %q", e.err)
	}
	out := e.out.String()
	for _, want := range []string{"triage: trivial (kind=typo files=1 langs=1 touches=none)", "skip: clarify, memory,", "run: none; loops gate always"} {
		if !strings.Contains(out, want) {
			t.Errorf("output misses %q:\n%s", want, out)
		}
	}
	if tr := e.lastTriage(t); tr.Tier != run.TierTrivial || len(tr.Skip) != len(run.Steps) {
		t.Errorf("recorded %+v", tr)
	}
	for step, want := range map[string]string{"qa-verify": "skip", "reflect": "skip"} {
		if e.do("run", "step", step) != 0 || strings.TrimSpace(e.out.String()) != want {
			t.Errorf("step %s = %q, want %s", step, e.out, want)
		}
	}

	// A bigger real diff adds the later steps back.
	e.do("run", "phase", "implement")
	if e.do("run", "triage", "--recheck", "--files", "9") != 0 {
		t.Fatalf("recheck: %q", e.err)
	}
	tr := e.lastTriage(t)
	if tr.Tier != run.TierStandard || !tr.Recheck || tr.Signals.Kind != run.TaskTypo {
		t.Errorf("recheck recorded %+v", tr)
	}
	if e.do("run", "step", "qa-verify"); strings.TrimSpace(e.out.String()) != "run" {
		t.Errorf("qa-verify after recheck = %q, want run", e.out)
	}
	if e.do("run", "step", "planner"); strings.TrimSpace(e.out.String()) != "skip" {
		t.Errorf("planner after recheck = %q, want skip (its phase passed)", e.out)
	}
}

// A run without ui never lists the mockup step, in either list and with
// --full too; a ui run shows it with the steps it runs (WORKFLOW §2.8).
func TestRunTriageListsTheMockupOnlyWithUI(t *testing.T) {
	e := rcSetup(t, "")
	e.do("run", "start", "--title", "x")
	for _, args := range [][]string{
		{"--kind", "typo", "--files", "1"},
		{"--kind", "feature", "--files", "9"},
		{"--full"},
	} {
		e.out.Reset()
		if e.do(append([]string{"run", "triage"}, args...)...) != 0 {
			t.Fatalf("%v: %q", args, e.err)
		}
		if out := e.out.String(); strings.Contains(out, "mockup") {
			t.Errorf("%v lists the mockup without ui:\n%s", args, out)
		}
	}
	e.out.Reset()
	if e.do("run", "triage", "--kind", "typo", "--files", "1", "--touches", "ui") != 0 {
		t.Fatalf("ui: %q", e.err)
	}
	if out := e.out.String(); !strings.Contains(out, "planner, mockup, qa-verify, product-proof;") {
		t.Errorf("ui run must list the mockup and the manual proof:\n%s", out)
	}
}

func TestRunTriageOverridesAndFull(t *testing.T) {
	e := rcSetup(t, "")
	e.do("run", "start", "--title", "x")

	if e.do("run", "triage", "--kind", "bugfix", "--files", "2", "--keep", "qa-quality") != 2 || !strings.Contains(e.err.String(), "need --reason") {
		t.Fatalf("override without reason: %q", e.err)
	}
	if e.do("run", "triage", "--kind", "bugfix", "--files", "2", "--keep", "qa-quality", "--skip", "memory", "--reason", "hot path") != 0 {
		t.Fatalf("override: %q", e.err)
	}
	tr := e.lastTriage(t)
	if slices.Contains(tr.Skip, run.StepQuality) || !slices.Contains(tr.Skip, run.StepMemory) {
		t.Errorf("overrides not applied: %v", tr.Skip)
	}
	evs := e.events()
	if d := evs[len(evs)-1]; d.Kind != run.KindDecision || d.Name != "triage" || !strings.Contains(d.Note, "hot path") {
		t.Errorf("override decision: %+v", d)
	}

	if e.do("run", "triage", "--full") != 0 || !strings.Contains(e.out.String(), "triage: standard, full") {
		t.Fatalf("full: %q %q", e.out, e.err)
	}
	if tr := e.lastTriage(t); !tr.Full || tr.Skip != nil {
		t.Errorf("full recorded %+v", tr)
	}

	e.app.TriageOff = true
	if e.do("run", "triage", "--kind", "typo", "--files", "1") != 0 || !e.lastTriage(t).Full {
		t.Errorf("config off must force full: %q", e.out)
	}
}

func TestRunTriageUsage(t *testing.T) {
	e := rcSetup(t, "")
	e.do("run", "start", "--title", "x")
	bad := []struct {
		args []string
		want string
	}{
		{[]string{"run", "triage", "--files", "1"}, "--kind is required"},
		{[]string{"run", "triage", "--kind", "typo"}, "--files N is required"},
		{[]string{"run", "triage", "--kind", "chore", "--files", "1"}, "unknown kind"},
		{[]string{"run", "triage", "--kind", "typo", "--files", "1", "--touches", "frontend"}, "unknown touch"},
		{[]string{"run", "triage", "--kind", "typo", "--files", "1", "--skip", "gate", "--reason", "r"}, "never a step"},
		{[]string{"run", "triage", "--recheck", "--files", "3"}, "needs an earlier triage"},
		{[]string{"run", "triage", "extra"}, "usage"},
		{[]string{"run", "step"}, "usage"},
		{[]string{"run", "step", "gate"}, "not one step"},
	}
	for _, c := range bad {
		if code := e.do(c.args...); code != 2 || !strings.Contains(e.err.String(), c.want) {
			t.Errorf("%v: code %d, err %q, want 2 and %q", c.args, code, e.err, c.want)
		}
	}
	for _, ev := range e.events() {
		if ev.Kind == run.KindTriage || ev.Kind == run.KindDecision {
			t.Errorf("a usage error recorded %+v", ev)
		}
	}
	// An untriaged run runs every step.
	if e.do("run", "step", "reflect") != 0 || strings.TrimSpace(e.out.String()) != "run" {
		t.Errorf("untriaged step = %q, want run", e.out)
	}
	e.do("run", "triage", "--kind", "bugfix", "--files", "2")
	if e.do("run", "triage", "--recheck") != 2 || !strings.Contains(e.err.String(), "needs --files") {
		t.Errorf("recheck without files: %q", e.err)
	}
}

func TestRunBriefJSONTriage(t *testing.T) {
	e := rcSetup(t, "")
	e.do("run", "start", "--title", "x")
	e.do("run", "triage", "--kind", "bugfix", "--files", "2")
	if e.do("run", "brief", "--json") != 0 {
		t.Fatalf("brief: %q", e.err)
	}
	var b briefJSON
	if err := json.Unmarshal(e.out.Bytes(), &b); err != nil {
		t.Fatal(err)
	}
	if b.Triage.Tier != run.TierSmall || !slices.Contains(b.Skipped, run.StepPlanReview) {
		t.Errorf("brief json triage = %+v skipped %v", b.Triage, b.Skipped)
	}
}

func TestRunPhaseNeedsTriage(t *testing.T) {
	e := rcSetup(t, "")
	e.do("run", "start", "--title", "x")
	if code := e.do("run", "phase", "research"); code != 1 || !strings.Contains(e.err.String(), "not triaged") || !strings.Contains(e.err.String(), "loops run triage --kind") {
		t.Fatalf("untriaged: %d %q", code, e.err)
	}
	for _, ev := range e.events() {
		if ev.Kind == run.KindPhase && ev.Phase == run.PhaseResearch {
			t.Fatal("a refused phase was recorded")
		}
	}
	e.do("run", "triage", "--kind", "typo", "--files", "1")
	if code := e.do("run", "phase", "plan"); code != 0 {
		t.Fatalf("triaged: %d %q", code, e.err)
	}
	off := rcSetup(t, "")
	off.app.TriageOff = true
	off.do("run", "start", "--title", "y")
	if code := off.do("run", "phase", "research"); code != 0 {
		t.Fatalf("triage off: %d %q", code, off.err)
	}
}

func TestRunTriageShort(t *testing.T) {
	e := rcSetup(t, "")
	e.do("run", "start", "--title", "x")

	// A small task is offered short mode; a trivial or standard one is not.
	if e.do("run", "triage", "--kind", "bugfix", "--files", "3") != 0 || !strings.Contains(e.out.String(), "short: offer: ask the user once") {
		t.Fatalf("small: %q %q", e.out, e.err)
	}
	for _, args := range [][]string{{"--kind", "typo", "--files", "1"}, {"--kind", "feature", "--files", "9"}} {
		if e.do(append([]string{"run", "triage"}, args...)...); strings.Contains(e.out.String(), "short:") {
			t.Errorf("%v offers short:\n%s", args, e.out)
		}
	}

	// On yes the lead triages again with --short: every step is skipped.
	if e.do("run", "triage", "--kind", "bugfix", "--files", "3", "--short") != 0 {
		t.Fatalf("short: %q", e.err)
	}
	for _, want := range []string{"triage: small, short (", "short: on: every step skipped", "run: none; loops gate always"} {
		if !strings.Contains(e.out.String(), want) {
			t.Errorf("output misses %q:\n%s", want, e.out)
		}
	}
	if tr := e.lastTriage(t); !tr.Short || len(tr.Skip) != len(run.Steps) {
		t.Errorf("recorded %+v", tr)
	}

	// The recheck keeps short mode until the diff outgrows a small task.
	e.do("run", "phase", "implement")
	if e.do("run", "triage", "--recheck", "--files", "3") != 0 || !e.lastTriage(t).Short || !strings.Contains(e.out.String(), "short: still short") {
		t.Errorf("same-size recheck: %q", e.out)
	}
	if e.do("run", "triage", "--recheck", "--files", "9") != 0 || e.lastTriage(t).Short || !strings.Contains(e.out.String(), "short: not for this run: a standard task") {
		t.Errorf("grown recheck: %q", e.out)
	}
	if e.do("run", "step", "qa-verify"); strings.TrimSpace(e.out.String()) != "run" {
		t.Errorf("qa-verify after the grown recheck = %q, want run", e.out)
	}
}

func TestRunTriageShortConfig(t *testing.T) {
	e := rcSetup(t, "")
	e.do("run", "start", "--title", "x")

	e.app.Short = "never"
	if e.do("run", "triage", "--kind", "bugfix", "--files", "3"); strings.Contains(e.out.String(), "short:") {
		t.Errorf("never still offers:\n%s", e.out)
	}
	e.app.Short = "always"
	if e.do("run", "triage", "--kind", "bugfix", "--files", "3"); !e.lastTriage(t).Short {
		t.Errorf("always did not apply short:\n%s", e.out)
	}
	if e.do("run", "triage", "--kind", "bugfix", "--files", "2", "--touches", "security"); e.lastTriage(t).Short || !strings.Contains(e.out.String(), "short: not for this run: it touches security; continuing as small") {
		t.Errorf("security under always:\n%s", e.out)
	}
	if e.do("run", "triage", "--full"); strings.Contains(e.out.String(), "short:") || e.lastTriage(t).Short {
		t.Errorf("full mentions short:\n%s", e.out)
	}
}
