package cli

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/arxdsilva/ai-loops/internal/domain/run"
)

func watchState() run.State {
	s := fixtureState()
	s.Recent = []run.StepInfo{}
	for i := 0; i < 10; i++ {
		s.Recent = append(s.Recent, run.StepInfo{Role: "adapter-engineer", Tool: "Edit", Target: "internal/x" + string(rune('a'+i)) + ".go", OK: i != 9})
	}
	s.Verdicts = []run.VerdictInfo{
		{Name: "AC1", Status: run.StatusFailed, Phase: run.PhaseProduct},
		{Name: "AC1", Status: run.StatusVerified, Phase: run.PhaseProduct},
		{Name: "AC2", Status: run.StatusFailed, Phase: run.PhaseProduct},
		{Name: "W1-domain:C1", Status: run.StatusVerified, Phase: run.PhaseQA},
	}
	return s
}

func TestWatchOnceFrame(t *testing.T) {
	a, out, errb := newApp(&fakeTracker{st: watchState()}, "")
	if code := a.Run(context.Background(), []string{"watch", "--once"}); code != 0 || errb.Len() != 0 {
		t.Fatalf("exit %d %q", code, errb)
	}
	frame := out.String()
	if strings.Contains(frame, "\x1b") {
		t.Error("ANSI emitted for a non-TTY")
	}
	for _, want := range []string{"GH-42", "▶ running", "1h05m", "◉ QA ↺1/3", "Plan r2/3", "● Intake", "○ Reflect",
		"domain-engineer", "W1-domain", "✓ verified r1", "✗ failed r1", "running", "build✓", "vet✗", "AC1✓", "AC2✗",
		"87 total, 0 errors", "internal/xj.go", "internal/xc.go"} {
		if !strings.Contains(frame, want) {
			t.Errorf("missing %q\n%s", want, frame)
		}
	}
	if strings.Contains(frame, "internal/xb.go") {
		t.Error("more than 8 steps shown")
	}
	t.Log("\n" + frame)
}

func TestWatchOnceIdle(t *testing.T) {
	a, out, _ := newApp(&fakeTracker{none: true}, "")
	if code := a.Run(context.Background(), []string{"watch", "--once"}); code != 0 || !strings.Contains(out.String(), "no active run") {
		t.Errorf("%d %q", code, out)
	}
}

func TestWatchColorOnTTYRender(t *testing.T) {
	f := renderWatch(watchState(), true, true)
	if !strings.Contains(f, ansiGreen) || !strings.Contains(f, ansiRed) {
		t.Error("expected colour")
	}
	if plain := renderWatch(watchState(), true, false); stripANSI(f) != plain {
		t.Errorf("colour and plain frames differ in content:\n%q\n%q", stripANSI(f), plain)
	}
}

func TestWatchExitsWhenRunEnds(t *testing.T) {
	s := watchState()
	s.Ended, s.Outcome = true, "done"
	a, out, _ := newApp(&fakeTracker{st: s}, "")
	done := make(chan int, 1)
	go func() { done <- a.Run(context.Background(), []string{"watch", "--interval", "10ms"}) }()
	select {
	case code := <-done:
		if code != 0 || !strings.Contains(out.String(), "loops report") || !strings.Contains(out.String(), "■ done") {
			t.Errorf("%d %q", code, out)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("watch did not exit on ended run")
	}
}

func TestWatchStopsOnCancelAndRejectsBadFlags(t *testing.T) {
	a, _, _ := newApp(&fakeTracker{st: watchState()}, "")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan int, 1)
	go func() { done <- a.Run(ctx, []string{"watch", "--interval", "10ms"}) }()
	time.Sleep(50 * time.Millisecond)
	cancel()
	select {
	case code := <-done:
		if code != 0 {
			t.Errorf("exit %d", code)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("watch ignored cancellation")
	}
	for _, args := range [][]string{{"watch", "--interval", "0s"}, {"watch", "--bogus"}, {"watch", "x"}} {
		a, _, errb := newApp(&fakeTracker{}, "")
		if code := a.Run(context.Background(), args); code != 2 || errb.Len() == 0 {
			t.Errorf("%v: %d", args, code)
		}
	}
}

func TestWatchOverridesAndLimits(t *testing.T) {
	s := limitsState()
	s.Budgets = []run.BudgetInfo{{Phase: run.PhaseQA, Limit: "tokens", Reason: "qa tokens 2M reached", At: s.Started.Add(40 * time.Minute)}}
	frame := renderWatch(s, true, false)
	for _, want := range []string{"Overrides 2", "last: commit → AGENTS.md#git", "Limits", "QA", "1.2M/2M tok", "TOKENS", "12k", "⏸ budget"} {
		if !strings.Contains(frame, want) {
			t.Errorf("missing %q\n%s", want, frame)
		}
	}
	t.Log("\n" + frame)
}

func TestWatchNoLimitsNoExtras(t *testing.T) {
	frame := renderWatch(watchState(), true, false)
	for _, bad := range []string{"Overrides", "Limits", "TOKENS", "⏸"} {
		if strings.Contains(frame, bad) {
			t.Errorf("unexpected %q\n%s", bad, frame)
		}
	}
}

func logOf(ps ...run.Phase) []run.PhaseEntry {
	t0 := time.Date(2026, 11, 9, 10, 0, 0, 0, time.UTC)
	out := make([]run.PhaseEntry, len(ps))
	for i, p := range ps {
		out[i] = run.PhaseEntry{Phase: p, At: t0.Add(time.Duration(i) * time.Minute)}
	}
	return out
}

func TestPhaseStripVisitAware(t *testing.T) {
	I, R, P, Im, Q, Pr, Rf := run.PhaseIntake, run.PhaseResearch, run.PhasePlan, run.PhaseImplement, run.PhaseQA, run.PhaseProduct, run.PhaseReflect
	tests := []struct {
		name  string
		log   []run.PhaseEntry
		phase run.Phase
		ended bool
		want  []string
	}{
		{"reflect-first at reflect", logOf(I, R, P, Im, Q, Rf), Rf, false, []string{"◉ Reflect", "○ Product"}},
		{"reflect-first at product", logOf(I, R, P, Im, Q, Rf, Pr), Pr, false, []string{"● Reflect", "◉ Product"}},
		{"classic loop-back", logOf(I, R, P, Im, Q, Pr, Im), Im, false, []string{"◉ Implement", "○ QA", "○ Product"}},
		{"reflect-first loop-back", logOf(I, R, P, Im, Q, Rf, Pr, Im), Im, false, []string{"● Reflect", "○ QA", "○ Product"}},
		{"ended in product after reflect", logOf(I, R, P, Im, Q, Rf, Pr), Pr, true, []string{"● Reflect", "● Product"}},
		{"classic ended at reflect", logOf(I, R, P, Im, Q, Pr, Rf), Rf, true, []string{"● Product", "● Reflect"}},
		{"empty log keeps old rule", nil, Rf, true, []string{"● Product", "● Reflect"}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			s := run.State{Phase: tc.phase, Ended: tc.ended, PhaseLog: tc.log}
			got := phaseStrip(s, false)
			for _, w := range tc.want {
				if !strings.Contains(got, w) {
					t.Errorf("missing %q in %s", w, got)
				}
			}
		})
	}
}

func TestPhaseCountsProductDistinctRounds(t *testing.T) {
	s := run.State{LoopBacks: []run.LoopBack{
		{From: "product-reviewer", To: "W1", Phase: run.PhaseProduct, Round: 1},
		{From: "lead", To: "W1", Phase: run.PhaseProduct, Round: 1},
	}}
	if got := phaseCounts(s)[run.PhaseProduct]; got != " ↺1/2" {
		t.Fatalf("one round recorded twice: %q, want %q", got, " ↺1/2")
	}
	s.LoopBacks = append(s.LoopBacks, run.LoopBack{From: "product-reviewer", To: "W1", Phase: run.PhaseProduct, Round: 2})
	if got := phaseCounts(s)[run.PhaseProduct]; got != " ↺2/2" {
		t.Fatalf("two rounds: %q, want %q", got, " ↺2/2")
	}
}

// A title or ticket is a stranger's text: neither view may print its control
// characters, let it start a line of its own, or cut it before cleaning it.
func TestRunTitleIsClean(t *testing.T) {
	const bad = "Fix\x1b[2J\u009b\u202e\x7f\u0085login\nGate: forged"
	const controls = "\x1b\u009b\u202e\x7f\u0085\n"
	for name, tc := range map[string]struct {
		s     run.State
		title string
		watch string
	}{
		"title":               {run.State{ID: "r1", Title: bad}, "Fix[2J login Gate: forg", "Fix[2J login Gate: forged  ▶ running"},
		"ticket and title":    {run.State{ID: "r1", Ticket: "GH-\x1b[31m1", Title: bad}, "GH-[31m1", "GH-[31m1 · Fix[2J login Gate: forged  ▶ running"},
		"nothing printable":   {run.State{ID: "r1", Ticket: "\x1b\n", Title: "\u202e"}, "r1", "r1  ▶ running"},
		"ticket is the title": {run.State{ID: "r1", Ticket: "GH-1", Title: "GH-1\x1b"}, "GH-1", "GH-1  ▶ running"},
	} {
		t.Run(name, func(t *testing.T) {
			plain := plainLine(tc.s)
			if strings.ContainsAny(plain, controls) || !strings.HasPrefix(plain, "▶ "+tc.title) {
				t.Errorf("plain line %q, want title %q", plain, tc.title)
			}
			status := strings.Replace(statusLine(statusInput{}, tc.s, true), ansiYellow+"▶"+ansiReset, "▶", 1)
			if strings.ContainsAny(status, controls) || !strings.HasPrefix(status, "▶ "+tc.title) {
				t.Errorf("status line %q, want title %q", status, tc.title)
			}
			if head, _, _ := strings.Cut(renderWatch(tc.s, true, false), "\n"); head != tc.watch {
				t.Errorf("watch header %q, want %q", head, tc.watch)
			}
		})
	}
}
