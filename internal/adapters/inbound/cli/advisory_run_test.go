package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arxdsilva/ai-loops/internal/application/ticket"
	"github.com/arxdsilva/ai-loops/internal/domain/backlog"
	"github.com/arxdsilva/ai-loops/internal/domain/run"
)

const (
	advID  = "GHSA-aaaa-bbbb-cccc"
	advURL = "https://github.com/acme/widgets/security/advisories/" + advID
)

// fakeCheckout answers whether the checkout is a clone of a private fork.
type fakeCheckout struct {
	err  error
	asks []string
}

func (f *fakeCheckout) AdvisoryClone(_ context.Context, dir, ghsa string) error {
	f.asks = append(f.asks, dir+"|"+ghsa)
	return f.err
}

// advSetup is a run environment whose project root is the run store, so the
// run's files are under the root.
func advSetup(t *testing.T) *rcEnv {
	t.Helper()
	e := rcSetup(t, "")
	e.app.Root = e.log.dir
	return e
}

func (e *rcEnv) setEnv(kv map[string]string) {
	e.app.Getenv = func(k string) string { return kv[k] }
}

func (e *rcEnv) inLane() { e.setEnv(map[string]string{advisoryLaneEnv: "1"}) }

func (e *rcEnv) runPath(rel string) string { return filepath.Join(e.log.Dir(e.ptr.id), rel) }

func (e *rcEnv) put(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func (e *rcEnv) putRun(t *testing.T, rel, text string) { t.Helper(); e.put(t, e.runPath(rel), text) }

func (e *rcEnv) mustDo(t *testing.T, args ...string) {
	t.Helper()
	if code := e.do(args...); code != 0 {
		t.Fatalf("%v: exit %d: %s", args, code, e.err)
	}
}

const mapTest = "internal/httpapi/orders_test.go::TestOrderOwnerOnly"

// advMap is a valid surface map: S1 is an entry and S2 an exemption.
func advMap(s1State, s1Evidence, s2State, s2Evidence string) string {
	return fmt.Sprintf(`# Surface map

Guarantee: a customer reads only their own orders
Root cause: the customer id is taken from the request, not the session

## Passes
| pass | angle | searched | added |
|---|---|---|---|
| P1 | guarantee | every reader of orders: grep OrderStore, httpapi routes | S1 |
| P2 | root-cause | customer id taken from the request: grep r.URL.Query | S2 |
| P3 | data | every place that returns or logs an order | none |
| P4 | entry-points | all routes in httpapi.go, cmd/shop flags | none |
| P5 | history | git log -S customer, earlier fixes and their tests | none |

## Surface
| id | kind | where | form | state | evidence |
|---|---|---|---|---|---|
| S1 | entry | internal/httpapi/orders.go:40 | GET by id | %s | %s |
| S2 | exemption | internal/httpapi/auth.go:12 | internal header | %s | %s |

No rows of kind operation: searched the routes, flags and adapters
No rows of kind input: searched the routes, flags and adapters
No rows of kind config: searched the routes, flags and adapters
No rows of kind role: searched the routes, flags and adapters
No rows of kind adapter: searched the routes, flags and adapters
No rows of kind extension: searched the routes, flags and adapters
No rows of kind output: searched the routes, flags and adapters
No rows of kind pattern: searched the routes, flags and adapters
`, s1State, s1Evidence, s2State, s2Evidence)
}

func planMap() string { return advMap("fix", mapTest, "safe", "the header is stripped at the edge") }
func doneMap() string { return advMap("fixed", mapTest, "safe", "the header is stripped at the edge") }

const testFile = "package httpapi\n\nfunc TestOrderOwnerOnly(t *testing.T) {}\n"

func attackFile(round int, failed bool) string {
	findings, verdict := "None.", "VERIFIED"
	if failed {
		findings, verdict = "### S1 bypass: list endpoint skips the owner filter\nThe handler builds its query first.", "FAILED"
	}
	return fmt.Sprintf(`# Attack r%d

Agent: qa-attack | Role: bypass-tester | Round: %d
Ran against: read only: no service could run here

## Own search
- guarantee: grep of every reader of orders: three handlers

## Attempts
- list endpoint, anonymous caller: read by code, nothing leaked

## Findings
%s

Verdict: %s
`, round, round, findings, verdict)
}

// directRun starts a direct advisory run in a marked clone and triages it.
func directRun(t *testing.T) *rcEnv {
	t.Helper()
	e := advSetup(t)
	e.app.Checkout = &fakeCheckout{}
	e.mustDo(t, "run", "start", "--title", "adv", "--ticket", advURL)
	e.mustDo(t, "run", "triage", "--advisory", "--kind", "bugfix", "--files", "3")
	return e
}

// approvedRun is a direct run with an approved plan, in the implement phase.
func approvedRun(t *testing.T) *rcEnv {
	t.Helper()
	e := directRun(t)
	e.putRun(t, "surface.md", planMap())
	e.mustDo(t, "run", "phase", "research")
	e.mustDo(t, "run", "phase", "plan")
	e.mustDo(t, "run", "verdict", "--name", "plan", "--status", "APPROVE")
	e.mustDo(t, "run", "phase", "implement")
	return e
}

// finishedRun is an approved run whose fix is done and attacked.
func finishedRun(t *testing.T) *rcEnv {
	t.Helper()
	e := approvedRun(t)
	e.put(t, filepath.Join(e.app.Root, "internal/httpapi/orders_test.go"), testFile)
	e.putRun(t, "surface.md", doneMap())
	e.mustDo(t, "run", "phase", "qa")
	e.putRun(t, "qa/attack.r1.md", attackFile(1, false))
	e.mustDo(t, "run", "ingest", e.runPath("qa/attack.r1.md"))
	return e
}

func (e *rcEnv) errHas(t *testing.T, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(e.err.String(), w) {
			t.Errorf("stderr misses %q:\n%s", w, e.err)
		}
	}
}

func (e *rcEnv) noNewEvent(t *testing.T, before int) {
	t.Helper()
	if n := len(e.events()); n != before {
		t.Errorf("a refusal recorded %d event(s): %+v", n-before, e.events()[before:])
	}
}

func TestAdvisoryLaneTriageRecordsTheSignal(t *testing.T) {
	e := advSetup(t)
	e.inLane()
	e.mustDo(t, "run", "start", "--title", "lane")
	if got, ok := e.advisoryNote(); !ok || got.Target != "" {
		t.Fatalf("a lane's start records the advisory note with no id: %+v", got)
	}
	e.mustDo(t, "run", "triage", "--kind", "docs", "--files", "1")
	if tr := e.lastTriage(t); !tr.Signals.Advisory || tr.Signals.Review {
		t.Fatalf("a lane's triage must carry the signal: %+v", tr.Signals)
	}
	for _, want := range []string{"surface.md", "loops surface check", "qa/attack.r<N>.md"} {
		if !strings.Contains(e.out.String(), want) {
			t.Errorf("the triage output does not name %q:\n%s", want, e.out)
		}
	}
	// A plain re-triage keeps it.
	e.mustDo(t, "run", "triage", "--full")
	if !e.lastTriage(t).Signals.Advisory {
		t.Fatal("a later triage turned the signal off")
	}
	n := len(e.events())
	if code := e.do("run", "triage", "--kind", "docs", "--files", "1", "--short"); code != 2 || !strings.Contains(e.err.String(), "--short") {
		t.Fatalf("--short: exit %d %q", code, e.err)
	}
	if code := e.do("run", "triage", "--kind", "docs", "--files", "1", "--skip", "plan-review", "--reason", "x"); code != 2 || !strings.Contains(e.err.String(), "plan-review") {
		t.Fatalf("--skip plan-review: exit %d %q", code, e.err)
	}
	e.noNewEvent(t, n)
}

func TestAdvisoryTriageKeepsReviewAndRefusesItLate(t *testing.T) {
	e := advSetup(t)
	e.inLane()
	e.mustDo(t, "run", "start", "--title", "r")
	p := advSetup(t)
	p.mustDo(t, "run", "start", "--title", "plain")
	n := len(p.events())
	if code := p.do("run", "triage", "--review", "--kind", "bugfix", "--files", "2"); code != 2 || !strings.Contains(p.err.String(), "--advisory") {
		t.Fatalf("--review alone: exit %d %q", code, p.err)
	}
	p.noNewEvent(t, n)
	e.mustDo(t, "run", "triage", "--advisory", "--review", "--kind", "bugfix", "--files", "2")
	if tr := e.lastTriage(t); !tr.Signals.Review || slicesHas(tr.Skip, run.StepPlanner) == false {
		t.Fatalf("review triage: %+v", tr)
	}
	e.mustDo(t, "run", "triage", "--kind", "bugfix", "--files", "2")
	if !e.lastTriage(t).Signals.Review {
		t.Fatal("a plain re-triage turned a review run into a fix run")
	}
	e.mustDo(t, "run", "phase", "research")
	e.mustDo(t, "run", "triage", "--recheck", "--files", "2")
	if tr := e.lastTriage(t); !tr.Signals.Review || !tr.Signals.Advisory {
		t.Fatalf("recheck: %+v", tr.Signals)
	}

	f := advSetup(t)
	f.mustDo(t, "run", "start", "--title", "fix")
	f.mustDo(t, "run", "triage", "--advisory", "--kind", "bugfix", "--files", "2")
	if code := f.do("run", "triage", "--advisory", "--review", "--kind", "bugfix", "--files", "2"); code != 2 || !strings.Contains(f.err.String(), "began as a fix") {
		t.Fatalf("late --review: exit %d %q", code, f.err)
	}
}

func (e *rcEnv) advisoryNote() (run.Event, bool) {
	for _, ev := range e.events() {
		if ev.Kind == run.KindNote && ev.Name == run.NoteAdvisory {
			return ev, true
		}
	}
	return run.Event{}, false
}

func slicesHas(l []run.Step, s run.Step) bool {
	for _, x := range l {
		if x == s {
			return true
		}
	}
	return false
}

func TestAdvisoryPlanApprovalNeedsAFinishedMap(t *testing.T) {
	cases := map[string]struct {
		text string
		want []string
	}{
		"no map":      {"", []string{"surface.md", "missing", "loops surface check"}},
		"a blank row": {advMap("", "", "safe", "the header is stripped at the edge"), []string{"S1"}},
		"no passes":   {strings.Replace(planMap(), "## Passes", "## Searches", 1), []string{"surface.md", "Passes"}},
		"last pass adds rows": {strings.Replace(planMap(), "| P5 | history | git log -S customer, earlier fixes and their tests | none |",
			"| P5 | history | git log -S customer, earlier fixes and their tests | S3 |", 1) + "| S3 | entry | a.go:1 | x | fix | internal/httpapi/orders_test.go::TestOrderOwnerOnly |\n", []string{"surface.md"}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			e := directRun(t)
			if tc.text != "" {
				e.putRun(t, "surface.md", tc.text)
			}
			e.mustDo(t, "run", "phase", "research")
			e.mustDo(t, "run", "phase", "plan")
			n := len(e.events())
			if code := e.do("run", "verdict", "--name", "plan", "--status", "APPROVE"); code != 2 {
				t.Fatalf("approval: exit %d, want 2", code)
			}
			e.errHas(t, tc.want...)
			e.noNewEvent(t, n)
			if code := e.do("run", "phase", "implement"); code != 2 {
				t.Fatalf("implement: exit %d, want 2", code)
			}
			e.errHas(t, tc.want...)
			e.noNewEvent(t, n)
			if e.do("run", "phase", "plan") != 0 {
				t.Fatal("going back to plan is always open")
			}
		})
	}
}

func TestAdvisoryApprovedPlanEntersImplement(t *testing.T) {
	e := approvedRun(t)
	if e.lastTriage(t).Signals.Advisory != true {
		t.Fatal("not advisory")
	}
	// A CHANGES verdict needs no map.
	f := directRun(t)
	f.mustDo(t, "run", "phase", "research")
	f.mustDo(t, "run", "phase", "plan")
	f.mustDo(t, "run", "verdict", "--name", "plan", "--status", "CHANGES")
}

func TestAdvisoryMapReadsRefuseOnError(t *testing.T) {
	e := directRun(t)
	e.mustDo(t, "run", "phase", "research")
	e.mustDo(t, "run", "phase", "plan")
	real := e.runPath("real.md")
	e.put(t, real, planMap())
	if err := os.Symlink(real, e.runPath("surface.md")); err != nil {
		t.Skip("no symbolic links here")
	}
	if code := e.do("run", "verdict", "--name", "plan", "--status", "APPROVE"); code != 2 || !strings.Contains(e.err.String(), "surface.md") {
		t.Fatalf("a linked map: exit %d %q", code, e.err)
	}
}

func TestAdvisoryEndRefusalsHoldWithTheGateOff(t *testing.T) {
	gateOff := map[string]string{"LOOPS_GATE": "off"}
	t.Run("a finished run ends done", func(t *testing.T) {
		e := finishedRun(t)
		e.mustDo(t, "run", "phase", "product")
		e.setEnv(gateOff)
		e.mustDo(t, "run", "end", "--no-clean")
	})
	t.Run("no attack", func(t *testing.T) {
		e := approvedRun(t)
		e.put(t, filepath.Join(e.app.Root, "internal/httpapi/orders_test.go"), testFile)
		e.putRun(t, "surface.md", doneMap())
		e.setEnv(gateOff)
		n := len(e.events())
		if code := e.do("run", "end", "--no-clean"); code != 1 || !strings.Contains(e.err.String(), "no attack on record") {
			t.Fatalf("exit %d %q", code, e.err)
		}
		e.noNewEvent(t, n)
	})
	t.Run("a row still fix", func(t *testing.T) {
		e := finishedRun(t)
		e.setEnv(gateOff)
		e.putRun(t, "surface.md", planMap())
		if code := e.do("run", "end", "--no-clean"); code != 1 || !strings.Contains(e.err.String(), "S1") {
			t.Fatalf("exit %d %q", code, e.err)
		}
	})
	t.Run("a bad map", func(t *testing.T) {
		e := finishedRun(t)
		e.setEnv(gateOff)
		e.putRun(t, "surface.md", "nothing")
		if code := e.do("run", "end", "--no-clean"); code != 1 || !strings.Contains(e.err.String(), "surface.md") {
			t.Fatalf("exit %d %q", code, e.err)
		}
	})
	t.Run("a missing test", func(t *testing.T) {
		e := finishedRun(t)
		e.setEnv(gateOff)
		if err := os.Remove(filepath.Join(e.app.Root, "internal/httpapi/orders_test.go")); err != nil {
			t.Fatal(err)
		}
		if code := e.do("run", "end", "--no-clean"); code != 1 || !strings.Contains(e.err.String(), "S1") || !strings.Contains(e.err.String(), "orders_test.go") {
			t.Fatalf("exit %d %q", code, e.err)
		}
	})
	t.Run("a stale attack", func(t *testing.T) {
		e := finishedRun(t)
		e.setEnv(gateOff)
		e.mustDo(t, "run", "phase", "plan")
		if code := e.do("run", "end", "--no-clean"); code != 1 || e.err.Len() == 0 {
			t.Fatalf("exit %d %q", code, e.err)
		}
	})
	t.Run("the map changed after the attack", func(t *testing.T) {
		e := finishedRun(t)
		e.setEnv(gateOff)
		e.putRun(t, "surface.md", doneMap()+"\n")
		if code := e.do("run", "end", "--no-clean"); code != 1 || !strings.Contains(e.err.String(), "the map changed after attack r1") {
			t.Fatalf("exit %d %q", code, e.err)
		}
	})
	t.Run("abandoned always ends", func(t *testing.T) {
		e := approvedRun(t)
		e.mustDo(t, "run", "end", "--outcome", "abandoned", "--no-clean")
	})
}

func TestAdvisoryResidualNeedsTheUser(t *testing.T) {
	residual := advMap("fixed", mapTest, "residual", "a caller who sets the header still reads any order")
	e := approvedRun(t)
	e.put(t, filepath.Join(e.app.Root, "internal/httpapi/orders_test.go"), testFile)
	e.putRun(t, "surface.md", residual)
	e.mustDo(t, "run", "phase", "qa")
	e.putRun(t, "qa/attack.r1.md", attackFile(1, false))
	e.mustDo(t, "run", "ingest", e.runPath("qa/attack.r1.md"))
	e.setEnv(map[string]string{"LOOPS_GATE": "off"})
	if code := e.do("run", "end", "--no-clean"); code != 1 || !strings.Contains(e.err.String(), "S2") || !strings.Contains(e.err.String(), "residual:S2") {
		t.Fatalf("exit %d %q", code, e.err)
	}
	e.mustDo(t, "run", "decide", "--topic", "residual:S2", "--by", "user", "--note", "the user accepts it")
	e.mustDo(t, "run", "end", "--no-clean")
}

func TestAdvisoryLaneIgnoresTheUserDecision(t *testing.T) {
	e := advSetup(t)
	e.inLane()
	e.mustDo(t, "run", "start", "--title", "lane")
	n := len(e.events())
	for _, topic := range []string{"residual:S2", "scope", "plan-limit"} {
		if code := e.do("run", "decide", "--topic", topic, "--by", "user", "--note", "x"); code != 2 || !strings.Contains(e.err.String(), "--by user") {
			t.Errorf("%s: exit %d %q", topic, code, e.err)
		}
	}
	e.noNewEvent(t, n)
	e.mustDo(t, "run", "decide", "--topic", "scope", "--note", "x")

	f := advSetup(t)
	f.mustDo(t, "run", "start", "--title", "plain")
	f.mustDo(t, "run", "decide", "--topic", "scope", "--by", "user", "--note", "x")
	g := directRun(t)
	g.mustDo(t, "run", "decide", "--topic", "residual:S2", "--by", "user", "--note", "x")
}

func TestAdvisoryEventRefusesTheKindsThatDecide(t *testing.T) {
	for _, mode := range []string{"lane", "direct"} {
		var e *rcEnv
		if mode == "lane" {
			e = advSetup(t)
			e.inLane()
			e.mustDo(t, "run", "start", "--title", "lane")
		} else {
			e = directRun(t)
		}
		n := len(e.events())
		for _, kind := range []string{"run", "phase", "triage", "verdict", "decision", "gate", "end"} {
			if code := e.do("run", "event", "--kind", kind, "--name", "x", "--status", "VERIFIED"); code != 2 || !strings.Contains(e.err.String(), kind) {
				t.Errorf("%s %s: exit %d %q", mode, kind, code, e.err)
			}
		}
		e.noNewEvent(t, n)
		for _, kind := range []string{"note", "proof", "pr", "memory", "agent_start", "agent_stop"} {
			if code := e.do("run", "event", "--kind", kind, "--name", "x"); code != 0 {
				t.Errorf("%s %s: exit %d %q", mode, kind, code, e.err)
			}
		}
	}
	f := advSetup(t)
	f.mustDo(t, "run", "start", "--title", "plain")
	for _, kind := range []string{"phase", "gate", "end"} {
		f.mustDo(t, "run", "event", "--kind", kind, "--name", "x")
	}
}

func TestAdvisoryDirectRunNeedsItsClone(t *testing.T) {
	e := advSetup(t)
	co := &fakeCheckout{err: errors.New("not a clone")}
	e.app.Checkout = co
	e.mustDo(t, "run", "start", "--title", "adv", "--ticket", advURL)
	if got, ok := e.advisoryNote(); !ok || got.Target != advID {
		t.Fatalf("a start with an advisory URL records its id: %+v", got)
	}
	e.mustDo(t, "run", "triage", "--advisory", "--kind", "bugfix", "--files", "3")
	n := len(e.events())
	for _, p := range []string{"research", "plan", "implement", "qa", "product", "reflect"} {
		if code := e.do("run", "phase", p); code != 2 || !strings.Contains(e.err.String(), "loops advisory clone "+advID) {
			t.Errorf("%s: exit %d %q", p, code, e.err)
		}
	}
	e.noNewEvent(t, n)
	if !strings.Contains(e.err.String(), e.app.Root) {
		t.Errorf("the refusal names the checkout root %s: %q", e.app.Root, e.err)
	}
	if len(co.asks) == 0 || !strings.HasSuffix(co.asks[0], "|"+advID) {
		t.Errorf("the clone is asked for this advisory: %v", co.asks)
	}
	// The config that turns triage off skips neither.
	e.app.TriageOff = true
	if code := e.do("run", "phase", "research"); code != 2 {
		t.Fatalf("triage off: exit %d", code)
	}
	e.app.TriageOff = false
	// A clone of the fork lets it go on.
	co.err = nil
	e.mustDo(t, "run", "phase", "research")
}

func TestAdvisoryDirectRunNeedsAnAdvisoryID(t *testing.T) {
	e := advSetup(t)
	e.app.Checkout = &fakeCheckout{}
	e.mustDo(t, "run", "start", "--title", "adv")
	e.mustDo(t, "run", "triage", "--advisory", "--kind", "bugfix", "--files", "3")
	n := len(e.events())
	if code := e.do("run", "phase", "research"); code != 2 || !strings.Contains(e.err.String(), "loops ticket fetch <advisory URL>") {
		t.Fatalf("exit %d %q", code, e.err)
	}
	e.noNewEvent(t, n)
	if code := e.do("run", "phase", "intake"); code != 0 {
		t.Fatalf("intake is open: exit %d", code)
	}
}

func TestAdvisoryMarkedCloneForcesTheSignal(t *testing.T) {
	e := advSetup(t)
	co := &fakeCheckout{}
	e.app.Checkout = co
	e.mark(t)
	e.mustDo(t, "run", "start", "--title", "plain")
	e.mustDo(t, "run", "triage", "--kind", "bugfix", "--files", "2")
	if tr := e.lastTriage(t); !tr.Signals.Advisory {
		t.Fatalf("a marked clone must set the signal: %+v", tr.Signals)
	}
	if len(co.asks) == 0 || !strings.HasSuffix(co.asks[0], "|") {
		t.Fatalf("any advisory is accepted for the signal: %v", co.asks)
	}
	f := advSetup(t)
	f.app.Checkout = &fakeCheckout{err: errors.New("no")}
	f.mustDo(t, "run", "start", "--title", "plain")
	f.mustDo(t, "run", "triage", "--kind", "bugfix", "--files", "2")
	if f.lastTriage(t).Signals.Advisory {
		t.Fatal("a checkout that is no clone sets no signal")
	}
	g := advSetup(t)
	g.mustDo(t, "run", "start", "--title", "plain")
	g.mustDo(t, "run", "triage", "--kind", "bugfix", "--files", "2")
	if g.lastTriage(t).Signals.Advisory {
		t.Fatal("no checkout port sets no signal")
	}
}

func TestAdvisoryRefusesAttackVerdictsFromRunCommands(t *testing.T) {
	e := approvedRun(t)
	n := len(e.events())
	for _, name := range []string{"attack", "attack:S1", "attack-row:S9", "Attack:S1", " attack "} {
		for _, st := range []string{"VERIFIED", "FAILED"} {
			if code := e.do("run", "verdict", "--name", name, "--status", st); code != 2 || !strings.Contains(e.err.String(), "loops run ingest") {
				t.Errorf("%q %s: exit %d %q", name, st, code, e.err)
			}
		}
	}
	e.noNewEvent(t, n)
	if code := e.do("run", "event", "--kind", "verdict", "--name", "attack", "--status", "VERIFIED"); code != 2 {
		t.Fatalf("run event verdict: exit %d", code)
	}
	e.mustDo(t, "run", "verdict", "--name", "W1-domain:C1", "--status", "VERIFIED")

	f := advSetup(t)
	f.mustDo(t, "run", "start", "--title", "plain")
	f.mustDo(t, "run", "verdict", "--name", "attack", "--status", "VERIFIED")
	g := advSetup(t)
	g.inLane()
	g.mustDo(t, "run", "start", "--title", "lane")
	if code := g.do("run", "verdict", "--name", "attack:S1", "--status", "FAILED"); code != 2 {
		t.Fatalf("lane: exit %d", code)
	}
}

func TestAdvisoryIngestAttack(t *testing.T) {
	e := approvedRun(t)
	e.put(t, filepath.Join(e.app.Root, "internal/httpapi/orders_test.go"), testFile)
	e.putRun(t, "surface.md", doneMap())
	e.mustDo(t, "run", "phase", "qa")
	e.putRun(t, "qa/attack.r1.md", attackFile(1, false))
	e.mustDo(t, "run", "ingest", e.runPath("qa/attack.r1.md"))
	var rec *run.Event
	for i, ev := range e.events() {
		if ev.Kind == run.KindVerdict && ev.Name == "attack" {
			rec = &e.events()[i]
		}
	}
	sum := backlog.SurfaceSHA(doneMap())
	if rec == nil || rec.Note != "map:"+sum || rec.Status != "VERIFIED" || rec.Round != 1 || rec.Ref != "qa/attack.r1.md" {
		t.Fatalf("the attack event: %+v (want map:%s)", rec, sum)
	}
	if !strings.Contains(e.out.String(), "VERIFIED") || !strings.Contains(e.out.String(), "qa/attack.r1.md") {
		t.Errorf("output: %q", e.out)
	}
	n := len(e.events())
	e.mustDo(t, "run", "ingest", e.runPath("qa/attack.r1.md"))
	e.noNewEvent(t, n)

	// The same round with another verdict, and an older round, are refused.
	e.putRun(t, "qa/attack.r1.md", attackFile(1, true))
	if code := e.do("run", "ingest", e.runPath("qa/attack.r1.md")); code != 2 || !strings.Contains(e.err.String(), "round 2") {
		t.Fatalf("same round, other verdict: exit %d %q", code, e.err)
	}
	e.noNewEvent(t, n)
	e.putRun(t, "qa/attack.r2.md", attackFile(2, true))
	e.mustDo(t, "run", "ingest", e.runPath("qa/attack.r2.md"))
	if !strings.Contains(e.out.String(), "FAILED") || !strings.Contains(e.out.String(), "S1") || !strings.Contains(e.out.String(), "loops run phase plan") {
		t.Errorf("a failed attack says what to do: %q", e.out)
	}
	if st, _ := e.app.Tracker.State(context.Background(), ""); st.Attack.Status != "FAILED" || st.Attack.Round != 2 {
		t.Fatalf("state: %+v", st.Attack)
	}
	n = len(e.events())
	e.putRun(t, "qa/attack.r1.md", attackFile(1, false))
	if code := e.do("run", "ingest", e.runPath("qa/attack.r1.md")); code != 2 || !strings.Contains(e.err.String(), "round 3") {
		t.Fatalf("an older round revived: exit %d %q", code, e.err)
	}
	e.noNewEvent(t, n)
}

func TestAdvisoryIngestAttackNeedsAMap(t *testing.T) {
	e := directRun(t)
	e.putRun(t, "qa/attack.r1.md", attackFile(1, false))
	n := len(e.events())
	if code := e.do("run", "ingest", e.runPath("qa/attack.r1.md")); code != 2 || !strings.Contains(e.err.String(), "surface.md") {
		t.Fatalf("no map: exit %d %q", code, e.err)
	}
	e.noNewEvent(t, n)
}

func TestAdvisoryPlainRunsAreUnchanged(t *testing.T) {
	e := advSetup(t)
	e.app.Checkout = &fakeCheckout{err: errors.New("no")}
	e.mustDo(t, "run", "start", "--title", "plain")
	e.mustDo(t, "run", "triage", "--kind", "typo", "--files", "1")
	if strings.Contains(e.out.String(), "surface.md") || strings.Contains(e.out.String(), "advisory") {
		t.Errorf("a plain triage says nothing of advisories: %q", e.out)
	}
	e.mustDo(t, "run", "phase", "research")
	e.mustDo(t, "run", "phase", "implement")
	e.mustDo(t, "run", "verdict", "--name", "plan", "--status", "APPROVE")
	e.mustDo(t, "run", "event", "--kind", "gate", "--name", "all", "--ok", "true")
	e.mustDo(t, "run", "decide", "--topic", "t", "--by", "user", "--note", "n")
	for _, ev := range e.events() {
		if ev.Name == run.NoteAdvisory {
			t.Fatalf("a plain run recorded the advisory note: %+v", ev)
		}
	}
}

func TestAdvisoryTicketFetchMarksTheRun(t *testing.T) {
	e := advSetup(t)
	e.tickets.t = ticket.Ticket{Source: ticket.SourceAdvisory, Ref: advID, Title: "T", Body: "B"}
	e.mustDo(t, "ticket", "fetch", advURL)
	if e.tickets.src != ticket.SourceAdvisory || e.tickets.ref != advURL {
		t.Fatalf("fetched %q %q", e.tickets.src, e.tickets.ref)
	}
	e.mustDo(t, "run", "start", "--title", "adv")
	e.mustDo(t, "ticket", "fetch", advURL)
	if n, ok := e.advisoryNote(); !ok || n.Target != advID {
		t.Fatalf("the run is not marked with its advisory: %+v", n)
	}
	e.app.Checkout = &fakeCheckout{}
	e.mustDo(t, "run", "triage", "--kind", "bugfix", "--files", "2")
	e.mustDo(t, "run", "phase", "research")

	f := advSetup(t)
	f.inLane()
	f.tickets.t = e.tickets.t
	f.mustDo(t, "run", "start", "--title", "lane")
	if code := f.do("ticket", "fetch", advURL); code != 1 || !strings.Contains(f.err.String(), advisoryLaneEnv) {
		t.Fatalf("a lane reads no advisory from the forge: exit %d %q", code, f.err)
	}
	if f.tickets.src != "" {
		t.Fatalf("the lane's fetch reached the ticket source: %q", f.tickets.src)
	}
}

// A map row, a file name or an address can hold terminal control characters:
// no refusal prints them, and none hides a token from the check.
func TestAdvisoryRefusalsPrintNoControlCharacters(t *testing.T) {
	t.Parallel()
	e := finishedRun(t)
	evil := "internal/\x1b]0;title\x07\x1b[2J\u202egone_test.go::TestOrderOwnerOnly"
	e.putRun(t, "surface.md", advMap("fixed", evil, "safe", "the header is stripped at the edge"))
	if code := e.do("run", "end", "--outcome", "done"); code != 1 {
		t.Fatalf("exit %d, want 1: %q", code, e.err)
	}
	e.errHas(t, "gone_test.go is not a regular file of this project")
	if got := e.err.String(); strings.ContainsAny(got, "\x1b\x07\u202e") {
		t.Errorf("the refusal prints control characters: %q", got)
	}

	token := "ghp_" + strings.Repeat("a", 8) + "\x1b" + strings.Repeat("a", 12)
	if got := scrub("see https://user:pw@example.com/x and " + token + "\nnext line"); strings.ContainsAny(got, "\x1b\n") ||
		strings.Contains(got, "pw") || strings.Contains(got, "aaaa") || !strings.Contains(got, "next line") {
		t.Errorf("scrub = %q", got)
	}
}
