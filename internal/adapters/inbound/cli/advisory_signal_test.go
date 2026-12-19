package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arxdsilva/ai-loops/internal/domain/run"
)

func noteAdvisory() run.Event {
	return run.Event{Kind: run.KindNote, Name: run.NoteAdvisory}
}

// mark puts the marker of a clone of a private fork in the project root.
func (e *rcEnv) mark(t *testing.T) {
	t.Helper()
	e.put(t, filepath.Join(e.app.Root, ".git", "loops-clone"), "marker")
}

// A deciding command, and what it exits with where the run is an advisory run
// and where it is not.
type decider struct {
	name     string
	args     func(e *rcEnv) []string
	advisory int
	ordinary int
	laneOnly bool
	prepare  func(t *testing.T, e *rcEnv)
	gateOff  bool
}

func deciders() []decider {
	return []decider{
		{name: "triage --short", args: func(*rcEnv) []string { return []string{"run", "triage", "--kind", "docs", "--files", "1", "--short"} }, advisory: 2, ordinary: 0},
		{name: "phase implement", args: func(*rcEnv) []string { return []string{"run", "phase", "implement"} }, advisory: 2, ordinary: 0},
		{name: "verdict attack", args: func(*rcEnv) []string { return []string{"run", "verdict", "--name", "attack", "--status", "VERIFIED"} }, advisory: 2, ordinary: 0},
		{name: "event gate", args: func(*rcEnv) []string { return []string{"run", "event", "--kind", "gate", "--name", "x"} }, advisory: 2, ordinary: 0},
		{name: "end done", args: func(*rcEnv) []string { return []string{"run", "end", "--no-clean"} }, advisory: 1, ordinary: 0, gateOff: true},
		{name: "ingest attack", args: func(e *rcEnv) []string { return []string{"run", "ingest", e.runPath("qa/attack.r1.md")} }, advisory: 2, ordinary: 0,
			prepare: func(t *testing.T, e *rcEnv) { e.putRun(t, "qa/attack.r1.md", attackFile(1, false)) }},
		{name: "decide by user", args: func(*rcEnv) []string { return []string{"run", "decide", "--topic", "t", "--by", "user", "--note", "n"} }, advisory: 0, ordinary: 0, laneOnly: true},
	}
}

// The four ways to stand: a marked clone with a run that began before it was
// seen (no note, no triage), a lane env only, a folded signal only, and an
// ordinary checkout.
func TestAdvisorySignalHasOneAnswerForEveryDecidingCommand(t *testing.T) {
	for _, triageOff := range []bool{false, true} {
		for _, d := range deciders() {
			for _, where := range []string{"marked", "lane", "folded", "ordinary"} {
				t.Run(d.name+"/"+where+map[bool]string{true: "/triage off", false: ""}[triageOff], func(t *testing.T) {
					e := advSetup(t)
					e.app.TriageOff = triageOff
					e.mustDo(t, "run", "start", "--title", "x")
					env := map[string]string{}
					want := d.ordinary
					switch where {
					case "marked":
						e.app.Checkout = &fakeCheckout{}
						e.mark(t)
						want = d.advisory
					case "lane":
						env[advisoryLaneEnv] = "1"
						want = d.advisory
						if d.laneOnly {
							want = 2
						}
					case "folded":
						if err := e.app.Tracker.Record(t.Context(), noteAdvisory()); err != nil {
							t.Fatal(err)
						}
						want = d.advisory
					}
					if d.name == "phase implement" && where == "ordinary" && !triageOff {
						want = 1 // an untriaged ordinary run: the existing refusal
					}
					if d.gateOff {
						env["LOOPS_GATE"] = "off"
					}
					e.setEnv(env)
					if d.prepare != nil {
						d.prepare(t, e)
					}
					if code := e.do(d.args(e)...); code != want {
						t.Fatalf("exit %d, want %d: %q %q", code, want, e.out, e.err)
					}
				})
			}
		}
	}
}

func TestAdvisoryStartInAMarkedCloneRecordsTheNote(t *testing.T) {
	e := advSetup(t)
	e.app.Checkout = &fakeCheckout{}
	e.mark(t)
	e.mustDo(t, "run", "start", "--title", "third")
	if n, ok := e.advisoryNote(); !ok || n.Target != "" {
		t.Fatalf("the run does not know it is an advisory run: %+v", n)
	}
	if code := e.do("run", "end", "--no-clean"); code != 1 {
		t.Fatalf("end with no triage in a marked clone: exit %d %q", code, e.err)
	}
}

func TestAdvisoryMarkerThatIsNotAcceptedIsNeverAnOrdinaryRun(t *testing.T) {
	e := advSetup(t)
	e.mustDo(t, "run", "start", "--title", "x")
	co := &fakeCheckout{err: errors.New("the clone's base is wrong")}
	e.app.Checkout = co
	e.mark(t)
	for _, args := range [][]string{
		{"run", "triage", "--kind", "docs", "--files", "1"}, {"run", "phase", "research"}, {"run", "verdict", "--name", "w", "--status", "VERIFIED"},
		{"run", "event", "--kind", "gate", "--name", "x"}, {"run", "end", "--no-clean"}, {"run", "start", "--title", "y"},
	} {
		n := len(e.events())
		if code := e.do(args...); code != 2 || !strings.Contains(e.err.String(), "marker") || !strings.Contains(e.err.String(), "base is wrong") {
			t.Errorf("%v: exit %d %q", args, code, e.err)
		}
		e.noNewEvent(t, n)
	}
}

func TestAdvisoryOrdinaryCheckoutStartsNoCheck(t *testing.T) {
	e := advSetup(t)
	co := &fakeCheckout{err: errors.New("no")}
	e.app.Checkout = co
	e.mustDo(t, "run", "start", "--title", "x")
	e.mustDo(t, "run", "triage", "--kind", "docs", "--files", "1")
	e.mustDo(t, "run", "phase", "research")
	e.mustDo(t, "run", "end", "--no-clean")
	if len(co.asks) != 0 {
		t.Fatalf("an ordinary checkout was checked: %v", co.asks)
	}
	// A worktree's .git is a file: still ordinary.
	f := advSetup(t)
	f.app.Checkout = co
	f.put(t, filepath.Join(f.app.Root, ".git"), "gitdir: elsewhere")
	f.mustDo(t, "run", "start", "--title", "x")
	if len(co.asks) != 0 {
		t.Fatalf("a worktree was checked: %v", co.asks)
	}
}

func TestAdvisoryTestFilesAreReadWithoutFollowingLinks(t *testing.T) {
	e := finishedRun(t)
	e.setEnv(map[string]string{"LOOPS_GATE": "off"})
	path := filepath.Join(e.app.Root, "internal/httpapi/orders_test.go")
	outside := filepath.Join(t.TempDir(), "elsewhere_test.go")
	if err := os.WriteFile(outside, []byte(testFile), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, path); err != nil {
		t.Skip("no symbolic links here")
	}
	if code := e.do("run", "end", "--no-clean"); code != 1 || !strings.Contains(e.err.String(), "orders_test.go") {
		t.Fatalf("a linked test file counted: exit %d %q", code, e.err)
	}
}
