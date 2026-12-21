package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arxdsilva/ai-loops/internal/domain/run"
)

var uiProofFiles = []string{
	"mockups/home/desktop.png", "mockups/home/phone.png",
	"proofs/ui/AC-1-before-desktop.png", "proofs/ui/AC-1-before-phone.png",
	"proofs/ui/AC-1-after-desktop.png", "proofs/ui/AC-1-after-phone.png",
}

func uiRun(t *testing.T, touches string) *rcEnv {
	t.Helper()
	e := rcSetup(t, "")
	e.do("run", "start", "--title", "x")
	e.do("run", "triage", "--kind", "feature", "--files", "2", "--touches", touches)
	return e
}

func uiWrite(t *testing.T, e *rcEnv, rel, body string) {
	t.Helper()
	p := filepath.Join(e.log.Dir(e.ptr.id), filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func uiComplete(t *testing.T, e *rcEnv) {
	t.Helper()
	for _, f := range uiProofFiles {
		uiWrite(t, e, f, "png")
	}
	uiWrite(t, e, "pr.md", strings.Join(uiProofFiles, "\n"))
}

func lastNote(e *rcEnv) run.Event {
	evs := e.events()
	return evs[len(evs)-1]
}

func TestRunUICheckNoUI(t *testing.T) {
	e := uiRun(t, "api")
	if e.do("run", "ui-check") != 0 || strings.TrimSpace(e.out.String()) != "no ui: nothing to check" {
		t.Fatalf("%q %q", e.out, e.err)
	}
	if e.do("run", "ui-check", "extra") != 2 || e.do("run", "ui-check", "--nope") != 2 {
		t.Fatal("usage")
	}
}

func TestRunUICheckNoActiveRun(t *testing.T) {
	e := rcSetup(t, "")
	if e.do("run", "ui-check") != 1 || !strings.Contains(e.err.String(), "no active run") {
		t.Fatal(e.err)
	}
}

func TestRunUICheckGap(t *testing.T) {
	e := uiRun(t, "ui")
	if e.do("run", "ui-check") != 1 {
		t.Fatalf("%q %q", e.out, e.err)
	}
	out := e.out.String()
	for _, want := range []string{"missing: mockups/", "missing: proofs/ui/AC-", "missing: pr.md"} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in %q", want, out)
		}
	}
}

func TestRunUICheckComplete(t *testing.T) {
	e := uiRun(t, "ui")
	uiComplete(t, e)
	if e.do("run", "ui-check") != 0 || strings.TrimSpace(e.out.String()) != "ui proofs complete" {
		t.Fatalf("%q", e.out)
	}
	uiWrite(t, e, "proofs/ui/AC-1-after-phone.png", "")
	if e.do("run", "ui-check") != 1 || !strings.Contains(e.out.String(), "AC-1-after-phone.png") {
		t.Fatalf("zero-byte png must be missing: %q", e.out)
	}
}

func TestRunEventPRRefusedWithoutUIProofs(t *testing.T) {
	e := uiRun(t, "ui")
	n := len(e.events())
	if e.do("run", "event", "--kind", "pr", "--ref", "u") != 1 || !strings.Contains(e.err.String(), "loops run event: refusing: ui proofs missing: ") {
		t.Fatalf("%q", e.err)
	}
	if ev := lastNote(e); ev.Kind != run.KindNote || ev.Name != "ui-gate" || !strings.HasPrefix(ev.Note, "refused: ") || len(e.events()) != n+1 {
		t.Fatalf("%+v", ev)
	}
	uiComplete(t, e)
	if e.do("run", "event", "--kind", "pr", "--ref", "u") != 0 || lastNote(e).Kind != run.KindPR {
		t.Fatalf("complete set: %q", e.err)
	}

	p := uiRun(t, "api")
	if p.do("run", "event", "--kind", "pr", "--ref", "u") != 0 || lastNote(p).Kind != run.KindPR {
		t.Fatalf("non-ui run: %q", p.err)
	}
}

func greenGate(e *rcEnv) {
	_ = e.app.Tracker.Record(context.Background(), run.Event{Kind: run.KindGate, Name: run.GateAll, OK: run.Bool(true)})
}

func TestRunEndRefusedWithoutUIProofs(t *testing.T) {
	e := uiRun(t, "ui")
	greenGate(e)
	if e.do("run", "end", "--outcome", "done") != 1 || !strings.Contains(e.err.String(), "ui proofs missing") || e.ptr.id == "" {
		t.Fatalf("%q", e.err)
	}
	if ev := lastNote(e); ev.Name != "ui-gate" {
		t.Fatalf("%+v", ev)
	}
	if e.do("run", "end", "--outcome", "abandoned") != 0 || e.ptr.id != "" {
		t.Fatalf("abandoned: %q", e.err)
	}

	o := uiRun(t, "ui")
	greenGate(o)
	o.app.Getenv = func(k string) string { return map[string]string{"LOOPS_GATE": "off"}[k] }
	if o.do("run", "end", "--outcome", "done") != 0 || o.ptr.id != "" {
		t.Fatalf("LOOPS_GATE=off: %q", o.err)
	}
}

// An advisory run carries no ui proofs, so neither the PR event nor ui-check
// asks for them (the advisory end checks stay with advisoryEnd).
func TestRunEndUIAdvisoryExempt(t *testing.T) {
	e := advSetup(t)
	e.app.Checkout = &fakeCheckout{}
	e.mustDo(t, "run", "start", "--title", "adv", "--ticket", advURL)
	e.mustDo(t, "run", "triage", "--advisory", "--kind", "bugfix", "--files", "3", "--touches", "ui")
	st, err := e.app.Tracker.State(context.Background(), "")
	if err != nil || !st.Advisory {
		t.Fatalf("not advisory: %v", err)
	}
	gap, err := e.app.uiGap(context.Background(), st)
	if err != nil || len(gap) != 0 {
		t.Fatalf("advisory ui gap = %v, %v", gap, err)
	}
	if e.do("run", "ui-check") != 0 {
		t.Fatalf("%q %q", e.out, e.err)
	}
}

func TestRunUIProofsWaiver(t *testing.T) {
	e := uiRun(t, "ui")
	greenGate(e)
	e.do("run", "decide", "--by", "lead", "--topic", "ui-proofs", "--note", "skip")
	if e.do("run", "ui-check") != 1 {
		t.Fatalf("a lead decision must not waive: %q", e.out)
	}
	if e.do("run", "decide", "--by", "user", "--topic", "ui-proofs", "--note", "no screenshots needed") != 0 {
		t.Fatal(e.err)
	}
	if e.do("run", "ui-check") != 0 || !strings.Contains(e.out.String(), "waived by the user: no screenshots needed") {
		t.Fatalf("%q", e.out)
	}
	if e.do("run", "event", "--kind", "pr", "--ref", "u") != 0 {
		t.Fatalf("pr after waiver: %q", e.err)
	}
	if e.do("run", "end", "--outcome", "done") != 0 || e.ptr.id != "" {
		t.Fatalf("end after waiver: %q", e.err)
	}
}

// A tracker failure must not let a PR event through (fail closed); with no
// active run the event command reports it itself.
func TestRunEventPRFailsClosedOnStateError(t *testing.T) {
	e := uiRun(t, "ui")
	e.log.loadErr = errors.New("log unreadable")
	if e.do("run", "event", "--kind", "pr", "--ref", "u") != 1 || !strings.Contains(e.err.String(), "refusing: ui proofs: ") {
		t.Fatalf("%q", e.err)
	}
	for _, ev := range e.log.m[e.ptr.id] {
		if ev.Kind == run.KindPR {
			t.Fatal("pr recorded")
		}
	}
	n := rcSetup(t, "")
	if n.do("run", "event", "--kind", "pr", "--ref", "u") != 1 || !strings.Contains(n.err.String(), "no active run") {
		t.Fatalf("no run: %q", n.err)
	}
}

func TestRunUIGapDirErrorFailsClosed(t *testing.T) {
	e := uiRun(t, "ui")
	st, _ := e.app.Tracker.State(context.Background(), "")
	e.ptr.id = ""
	if r := e.app.uiReasonFor(context.Background(), st); !strings.HasPrefix(r, "ui proofs: ") {
		t.Fatalf("reason %q", r)
	}
}
