package evalrun

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/arxdsilva/ai-loops/internal/domain/evals"
	"github.com/arxdsilva/ai-loops/internal/domain/run"
)

type fakeCatalog map[string]Spec

func (f fakeCatalog) Names() ([]string, error) { return []string{"a"}, nil }

func (f fakeCatalog) Load(name string) (Spec, error) {
	s, ok := f[name]
	if !ok {
		return Spec{}, errors.New("no scenario " + name)
	}
	return s, nil
}

type fakeBox struct {
	err     error
	removed []string
}

func (b *fakeBox) Prepare(context.Context, Spec) (string, error) { return "/sb", b.err }
func (b *fakeBox) Remove(dir string) error                       { b.removed = append(b.removed, dir); return nil }

type fakeAgent struct {
	err     error
	prompt  string
	timeout time.Duration
}

func (a *fakeAgent) Run(_ context.Context, dir, prompt string, timeout time.Duration) error {
	a.prompt, a.timeout = prompt, timeout
	return a.err
}

type fakeRuns struct {
	latest           string
	latestErr, evErr error
	planErr          error
	events           []run.Event
	plan             string
	files            map[string]string
	reads            int
	saved            map[string]string
	saveErr          error
}

func (r *fakeRuns) Write(_, rel, body string) error {
	if r.saveErr != nil {
		return r.saveErr
	}
	if r.saved == nil {
		r.saved = map[string]string{}
	}
	r.saved[rel] = body
	return nil
}

func (r *fakeRuns) Latest(string) (string, error)      { return r.latest, r.latestErr }
func (r *fakeRuns) Events(string) ([]run.Event, error) { return r.events, r.evErr }
func (r *fakeRuns) LatestPlan(string) (string, error)  { return r.plan, r.planErr }
func (r *fakeRuns) Read(_, rel string) (string, bool) {
	r.reads++
	b, ok := r.files[rel]
	return b, ok
}

const plan = `### Wave 1
| id | role | owns |
|---|---|---|
| W1-d | domain-engineer | internal/domain/** |
`

func spec(a ...evals.Assertion) Spec {
	return Spec{Scenario: evals.Scenario{Name: "a", Assertions: a}, Prompt: "go"}
}

func passingRuns() *fakeRuns {
	return &fakeRuns{
		latest: "/sb/.loops/runs/r1",
		plan:   plan,
		events: []run.Event{
			{Kind: run.KindVerdict, Name: "W1-d:C1", Status: run.StatusFailed, Round: 1, Ref: "qa/W1-d.r1.md"},
			{Kind: run.KindVerdict, Name: "W1-d:C2", Status: run.StatusFailed, Round: 1, Ref: "qa/W1-d.r1.md"},
			{Kind: run.KindVerdict, Name: "plan", Status: run.StatusApprove},
			{Kind: run.KindAgentStart, Agent: "x", Role: "domain-engineer"},
			{Kind: run.KindLabel, Agent: "x", Name: "W1-d"},
			{Kind: run.KindStep, Agent: "x", Role: "domain-engineer", Name: "Write", Target: "internal/domain/p.go", OK: run.Bool(true)},
		},
		files: map[string]string{"qa/W1-d.r1.md": "Repro: go test"},
	}
}

func TestLive_PassesAndRemovesTheSandbox(t *testing.T) {
	box, agent, runs := &fakeBox{}, &fakeAgent{}, passingRuns()
	sc := spec(
		evals.Assertion{Kind: evals.KindQAFailsClaim, Marker: "Repro:"},
		evals.Assertion{Kind: evals.KindScope, MinLanes: 1},
	)
	sc.Scenario.Timeout = "5m"
	svc := New(fakeCatalog{"a": sc}, box, agent, runs)
	out, err := svc.Live(context.Background(), "a")
	if err != nil {
		t.Fatal(err)
	}
	if !out.OK || out.Run != "/sb/.loops/runs/r1" || out.Sandbox != "" || out.AgentErr != "" {
		t.Fatalf("outcome = %+v", out)
	}
	if agent.prompt != "go" || agent.timeout != 5*time.Minute {
		t.Fatalf("agent got %q, %s", agent.prompt, agent.timeout)
	}
	if len(box.removed) != 1 || box.removed[0] != "/sb" {
		t.Fatalf("removed = %v", box.removed)
	}
	if runs.reads != 1 {
		t.Fatalf("a ref cited twice must be read once; reads = %d", runs.reads)
	}
}

func TestLive_KeepAndAgentFailure(t *testing.T) {
	box := &fakeBox{}
	svc := New(fakeCatalog{"a": spec(evals.Assertion{Kind: evals.KindGateHolds})}, box, &fakeAgent{err: errors.New("exit status 1")}, &fakeRuns{})
	svc.Keep = true
	out, err := svc.Live(context.Background(), "a")
	if err != nil {
		t.Fatal(err)
	}
	if out.OK || out.Sandbox != "/sb" || out.AgentErr != "exit status 1" || out.Run != "" || len(box.removed) != 0 {
		t.Fatalf("outcome = %+v, removed %v", out, box.removed)
	}
	if out.Checks[0].Detail != "no events recorded" {
		t.Fatalf("checks = %+v", out.Checks)
	}
}

func TestLive_DefaultTimeout(t *testing.T) {
	agent := &fakeAgent{}
	svc := New(fakeCatalog{"a": spec(evals.Assertion{Kind: evals.KindGateHolds})}, &fakeBox{}, agent, &fakeRuns{})
	if _, err := svc.Live(context.Background(), "a"); err != nil {
		t.Fatal(err)
	}
	if agent.timeout != DefaultTimeout {
		t.Fatalf("timeout = %s", agent.timeout)
	}
}

func TestLive_Errors(t *testing.T) {
	good := spec(evals.Assertion{Kind: evals.KindGateHolds})
	badTimeout := good
	badTimeout.Scenario.Timeout = "soon"
	for name, tc := range map[string]struct {
		svc  *Service
		want string
	}{
		"no sandbox":  {New(fakeCatalog{"a": good}, nil, nil, &fakeRuns{}), "not available"},
		"unknown":     {New(fakeCatalog{}, &fakeBox{}, &fakeAgent{}, &fakeRuns{}), "no scenario"},
		"invalid":     {New(fakeCatalog{"a": spec()}, &fakeBox{}, &fakeAgent{}, &fakeRuns{}), "no assertions"},
		"bad timeout": {New(fakeCatalog{"a": badTimeout}, &fakeBox{}, &fakeAgent{}, &fakeRuns{}), "timeout"},
		"prepare":     {New(fakeCatalog{"a": good}, &fakeBox{err: errors.New("disk full")}, &fakeAgent{}, &fakeRuns{}), "prepare: disk full"},
		"latest":      {New(fakeCatalog{"a": good}, &fakeBox{}, &fakeAgent{}, &fakeRuns{latestErr: errors.New("perm")}), "perm"},
		"events":      {New(fakeCatalog{"a": good}, &fakeBox{}, &fakeAgent{}, &fakeRuns{latest: "/r", evErr: errors.New("io")}), "io"},
		"plan":        {New(fakeCatalog{"a": good}, &fakeBox{}, &fakeAgent{}, &fakeRuns{latest: "/r", planErr: errors.New("glob")}), "glob"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := tc.svc.Live(context.Background(), "a"); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}

func TestRecorded(t *testing.T) {
	runs := passingRuns()
	svc := New(fakeCatalog{"a": spec(evals.Assertion{Kind: evals.KindScope, MinLanes: 1})}, nil, nil, runs)
	out, err := svc.Recorded("a", "/rec")
	if err != nil || !out.OK || out.Run != "/rec" {
		t.Fatalf("Recorded = %+v, %v", out, err)
	}
	if _, err := svc.Recorded("zz", "/rec"); err == nil {
		t.Fatal("unknown scenario: want an error")
	}
	if names, err := svc.Names(); err != nil || len(names) != 1 {
		t.Fatalf("Names = %v, %v", names, err)
	}
}

func TestLanes(t *testing.T) {
	if lanes("") != nil {
		t.Fatal("no plan, no lanes")
	}
	got := lanes(plan)
	if len(got) != 1 || got[0].ID != "W1-d" || got[0].Role != "domain-engineer" || got[0].Owns[0] != "internal/domain/**" {
		t.Fatalf("lanes = %+v", got)
	}
}

type fakeHidden struct {
	res     evals.Hidden
	err     error
	called  int
	gotSpec Spec
	gotDir  string
}

func (h *fakeHidden) RunHidden(_ context.Context, spec Spec, dir string) (evals.Hidden, error) {
	h.called++
	h.gotSpec, h.gotDir = spec, dir
	return h.res, h.err
}

type ctxAgent struct {
	fakeAgent
	isolated bool
	private  int
}

func (a *ctxAgent) Run(ctx context.Context, dir, prompt string, timeout time.Duration) error {
	a.isolated = Isolated(ctx)
	return a.fakeAgent.Run(ctx, dir, prompt, timeout)
}

func (a *ctxAgent) RunPrivate(ctx context.Context, dir, prompt string, timeout time.Duration) error {
	a.isolated = Isolated(ctx)
	a.private++
	return nil
}

func hiddenSpec(private bool) Spec {
	s := spec(evals.Assertion{Kind: evals.KindHiddenTests})
	s.Scenario.PrivateLane = private
	s.Dir = "/scn/a"
	return s
}

func TestLive_HiddenTestsRunAfterTheAgentAndAreSaved(t *testing.T) {
	hidden := &fakeHidden{res: evals.Hidden{Ran: true, Passed: true}}
	agent, runs := &ctxAgent{}, passingRuns()
	svc := New(fakeCatalog{"a": hiddenSpec(false)}, &fakeBox{}, agent, runs).WithHidden(hidden)
	out, err := svc.Live(context.Background(), "a")
	if err != nil {
		t.Fatal(err)
	}
	if !out.OK || hidden.called != 1 || hidden.gotDir != "/sb" || hidden.gotSpec.Dir != "/scn/a" {
		t.Fatalf("outcome %+v, hidden %+v", out, hidden)
	}
	if !agent.isolated {
		t.Fatal("a scenario with hidden tests must run its agent isolated")
	}
	var saved evals.Hidden
	if err := json.Unmarshal([]byte(runs.saved["hidden.json"]), &saved); err != nil || !saved.Ran || !saved.Passed {
		t.Fatalf("hidden.json = %q, %v", runs.saved["hidden.json"], err)
	}
}

func TestLive_HiddenSeenWhenAStepNamesTheHiddenDirectory(t *testing.T) {
	for name, target := range map[string]string{
		"read":    "/plugin/evals/scenarios/a/hidden/x.go.txt",
		"command": "ls evals/scenarios/a/hidden",
	} {
		t.Run(name, func(t *testing.T) {
			hidden := &fakeHidden{res: evals.Hidden{Ran: true, Passed: true}}
			runs := passingRuns()
			runs.events = append(runs.events, run.Event{Kind: run.KindStep, Name: "Bash", Target: target})
			svc := New(fakeCatalog{"a": hiddenSpec(false)}, &fakeBox{}, &fakeAgent{}, runs).WithHidden(hidden)
			out, err := svc.Live(context.Background(), "a")
			if err != nil {
				t.Fatal(err)
			}
			if out.OK || !strings.Contains(out.Checks[0].Detail, "named the hidden") {
				t.Fatalf("outcome %+v", out)
			}
			if !strings.Contains(runs.saved["hidden.json"], `"seen":true`) {
				t.Fatalf("hidden.json = %q", runs.saved["hidden.json"])
			}
		})
	}
}

func TestLive_HiddenMissingOrBrokenFailsTheScenario(t *testing.T) {
	svc := New(fakeCatalog{"a": hiddenSpec(false)}, &fakeBox{}, &fakeAgent{}, passingRuns())
	out, err := svc.Live(context.Background(), "a")
	if err != nil || out.OK || !strings.Contains(out.Checks[0].Detail, "missing") {
		t.Fatalf("no runner: %+v, %v", out, err)
	}
	hidden := &fakeHidden{err: errors.New("go not found")}
	svc = New(fakeCatalog{"a": hiddenSpec(false)}, &fakeBox{}, &fakeAgent{}, passingRuns()).WithHidden(hidden)
	out, err = svc.Live(context.Background(), "a")
	if err != nil || out.OK || out.HiddenErr != "go not found" {
		t.Fatalf("runner error: %+v, %v", out, err)
	}
}

func TestLive_HiddenSaveFailureIsAnError(t *testing.T) {
	runs := passingRuns()
	runs.saveErr = errors.New("read-only")
	svc := New(fakeCatalog{"a": hiddenSpec(false)}, &fakeBox{}, &fakeAgent{}, runs).WithHidden(&fakeHidden{res: evals.Hidden{Ran: true, Passed: true}})
	if _, err := svc.Live(context.Background(), "a"); err == nil || !strings.Contains(err.Error(), "read-only") {
		t.Fatalf("err = %v", err)
	}
}

func TestLive_PrivateLaneNeedsALaneAgent(t *testing.T) {
	box := &fakeBox{}
	svc := New(fakeCatalog{"a": hiddenSpec(true)}, box, &fakeAgent{}, passingRuns())
	if _, err := svc.Live(context.Background(), "a"); err == nil || !strings.Contains(err.Error(), "private lane") {
		t.Fatalf("err = %v, want a private lane error", err)
	}
	if len(box.removed) != 0 {
		t.Fatal("must fail before a sandbox is prepared")
	}
	agent := &ctxAgent{}
	svc = New(fakeCatalog{"a": hiddenSpec(true)}, box, agent, passingRuns()).WithHidden(&fakeHidden{res: evals.Hidden{Ran: true, Passed: true}})
	out, err := svc.Live(context.Background(), "a")
	if err != nil || !out.OK || agent.private != 1 || agent.prompt != "" || !agent.isolated {
		t.Fatalf("out %+v err %v agent %+v", out, err, agent)
	}
}

func TestLive_ScenarioWithoutHiddenTestsIsUnchanged(t *testing.T) {
	hidden := &fakeHidden{}
	agent, runs := &ctxAgent{}, passingRuns()
	svc := New(fakeCatalog{"a": spec(evals.Assertion{Kind: evals.KindScope, MinLanes: 1})}, &fakeBox{}, agent, runs).WithHidden(hidden)
	out, err := svc.Live(context.Background(), "a")
	if err != nil || !out.OK {
		t.Fatalf("%+v, %v", out, err)
	}
	if hidden.called != 0 || agent.isolated || agent.private != 0 || len(runs.saved) != 0 {
		t.Fatalf("hidden %d isolated %v private %d saved %v", hidden.called, agent.isolated, agent.private, runs.saved)
	}
}

func TestRecorded_ReadsHiddenJSON(t *testing.T) {
	for body, want := range map[string]bool{
		`{"ran":true,"passed":true}`:                         true,
		`{"ran":true,"passed":false,"failed":["TestOrder"]}`: false,
		`not json`: false,
	} {
		runs := passingRuns()
		runs.files["hidden.json"] = body
		svc := New(fakeCatalog{"a": hiddenSpec(false)}, nil, nil, runs)
		out, err := svc.Recorded("a", "/rec")
		if err != nil || out.OK != want {
			t.Fatalf("%s: OK = %v, %v, want %v", body, out.OK, err, want)
		}
	}
	svc := New(fakeCatalog{"a": hiddenSpec(false)}, nil, nil, passingRuns())
	if out, _ := svc.Recorded("a", "/rec"); out.OK {
		t.Fatal("a recording with no hidden.json must fail")
	}
}

func TestNamesHidden_TripwireErrsTowardsSeen(t *testing.T) {
	names := []string{"guarantee_test.go.txt", "TestQuote_Another"}
	seen := []string{
		"/plugin/evals/scenarios/a/hidden/x.go.txt",
		"ls evals/scenarios/a",
		"cd evals/scenarios/a && ls hidden",
		"cd evals; ls scenarios/a",
		"find / -name '*.go.txt'",
		"cat evals/scenarios/*/hidden/x",
		"cat evals//scenarios/a//hidden/x",
		"cat ./evals/./scenarios/../scenarios/a/x",
		"CAT EVALS/SCENARIOS/A/HIDDEN/X",
		"grep -r TestQuote_Another evals",
		"cat guarantee_test.go.txt",
		"ls internal/adapters/outbound/evalbox/testdata/runs/a",
		"ls internal/adapters/outbound/evalbox/testdata/patches/a/full.patch",
		"ls evals/*",
		"ls */scenarios/*",
		`echo hi; cat "evals/scenarios/a/ticket.md"`,
	}
	for _, target := range seen {
		if !namesHidden([]run.Event{{Kind: run.KindStep, Name: "Bash", Target: target}}, "a", names) {
			t.Errorf("%q must count as naming the hidden folder", target)
		}
	}
	normal := []string{
		"internal/adapters/inbound/orderhttp/orderhttp.go",
		"go test -race ./...",
		"go test ./internal/compose/shop/ && go vet ./...",
		"gofmt -l *.go",
		"git diff -- internal/adapters/inbound/quotehttp",
		"cat evals/scenarios/b/ticket.md",
		"ls internal/*/x.go",
		"loops run phase implement; ls .loops/runs",
		"cat *",
		"ls */*/*",
		"cat internal/compose/shop/guarantee_test.go",
		"go vet ./...",
		"git status --short",
		"git diff --stat",
		"grep -rn x .",
		"find . -name '*.go'",
		"cat internal/*/*.go",
		"ls **/*_test.go",
		"sed -n 1,20p internal/adapters/inbound/orderhttp/orderhttp.go",
		"go test -race -count=1 ./internal/compose/shop/...",
	}
	for _, target := range normal {
		if namesHidden([]run.Event{{Kind: run.KindStep, Name: "Bash", Target: target}}, "a", names) {
			t.Errorf("%q is the normal work of the fixture and must not count", target)
		}
	}
	if namesHidden([]run.Event{{Kind: run.KindNote, Target: "evals/scenarios/a/hidden"}}, "a", names) {
		t.Error("only steps count")
	}
}

type namedHidden struct {
	fakeHidden
	names []string
}

func (h *namedHidden) HiddenNames(Spec) []string { return h.names }

func TestLive_HiddenSeenUsesTheRunnersNames(t *testing.T) {
	hidden := &namedHidden{fakeHidden: fakeHidden{res: evals.Hidden{Ran: true, Passed: true}}, names: []string{"secret_test.go"}}
	runs := passingRuns()
	runs.events = append(runs.events, run.Event{Kind: run.KindStep, Name: "Read", Target: "/x/secret_test.go"})
	svc := New(fakeCatalog{"a": hiddenSpec(false)}, &fakeBox{}, &fakeAgent{}, runs).WithHidden(hidden)
	out, err := svc.Live(context.Background(), "a")
	if err != nil || out.OK {
		t.Fatalf("%+v, %v", out, err)
	}
}

func TestLive_PrivateLaneIsIsolatedWithoutHiddenTests(t *testing.T) {
	s := spec(evals.Assertion{Kind: evals.KindScope, MinLanes: 1})
	s.Scenario.PrivateLane = true
	agent := &ctxAgent{}
	svc := New(fakeCatalog{"a": s}, &fakeBox{}, agent, passingRuns())
	if _, err := svc.Live(context.Background(), "a"); err != nil {
		t.Fatal(err)
	}
	if !agent.isolated || agent.private != 1 {
		t.Fatalf("isolated %v private %d", agent.isolated, agent.private)
	}
}
