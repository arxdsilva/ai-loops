package backlog

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/arxdsilva/ai-loops/internal/domain/run"
)

const advMap = `# Surface map

Guarantee: a customer reads only their own orders
Root cause: the customer id is taken from the request, not the session

## Passes
| pass | angle | searched | added |
|---|---|---|---|
| P1 | guarantee | every reader of orders | S1 |
| P2 | root-cause | customer id taken from the request | S2 |
| P3 | data | every place that returns an order | none |
| P4 | entry-points | all routes | none |
| P5 | history | git log -S customer | none |

## Surface
| id | kind | where | form | state | evidence |
|---|---|---|---|---|---|
| S1 | entry | internal/httpapi/orders.go:40 | GET by id | fixed | internal/httpapi/orders_test.go::TestOrderOwnerOnly |
| S2 | pattern | internal/httpapi/list.go:9 | list | safe | the list filters by session |

Exemptions: none - grep for trusted callers and admin flags
No rows of kind operation: searched the routes, flags and adapters
No rows of kind input: searched the routes, flags and adapters
No rows of kind config: searched the routes, flags and adapters
No rows of kind role: searched the routes, flags and adapters
No rows of kind adapter: searched the routes, flags and adapters
No rows of kind extension: searched the routes, flags and adapters
No rows of kind output: searched the routes, flags and adapters
`

func advDoc(round int, verdict string, findings ...string) string {
	body := "None."
	if len(findings) > 0 {
		body = strings.Join(findings, "\n")
	}
	return fmt.Sprintf("# Attack r%d\n\nAgent: qa-attack | Role: bypass-tester | Round: %d\nRan against: read only: no service\n\n## Own search\n- guarantee: grep of readers: three handlers\n\n## Attempts\n- list endpoint, anonymous: refused\n\n## Findings\n%s\n\nVerdict: %s\n", round, round, body, verdict)
}

// advFix is a lane's files and events; a test changes what it needs and builds.
type advFix struct {
	mapText, attacked string // the map in the clone, and the one the attack saw ("" = the same)
	doc               string
	noSignal          bool
	triageReview      bool
	verdicts          []run.Event // "" = one VERIFIED attack r1
	decisions         []run.Event
	gates             []run.Event
	end               string
	work              BranchWork
	in                JudgeInput
}

func newAdvFix() *advFix {
	return &advFix{
		mapText: advMap, doc: advDoc(1, "VERIFIED"), end: run.OutcomeDone,
		work: BranchWork{Head: "h", Commits: []Commit{{SHA: "h", Message: "enforce the owner"}}},
		in:   JudgeInput{Branch: "loops/hardening-3-1", Base: "b", TestsChecked: true},
	}
}

var approval = ev(run.KindVerdict, func(e *run.Event) { e.Name, e.Status, e.Round = "plan", run.StatusApprove, 1 })

func attackEv(name, status string, round int, sha string) run.Event {
	return ev(run.KindVerdict, func(e *run.Event) {
		e.Name, e.Status, e.Round, e.Ref, e.Note = name, status, round, fmt.Sprintf("qa/attack.r%d.md", round), "map:"+sha
	})
}

// citing is e with another file as its evidence.
func citing(ref string, e run.Event) run.Event {
	e.Ref = ref
	return e
}

func (f *advFix) build() (LaneRun, JudgeInput) {
	events := []run.Event{ev(run.KindRun, func(e *run.Event) { e.Run = "r1"; e.Name = "t" })}
	if !f.noSignal {
		events = append(events, ev(run.KindNote, func(e *run.Event) { e.Name = run.NoteAdvisory }))
	}
	if f.triageReview {
		note, _ := json.Marshal(run.Triage{Signals: run.Signals{Advisory: true, Review: true}})
		events = append(events, ev(run.KindTriage, func(e *run.Event) { e.Note = string(note) }))
	}
	sha := SurfaceSHA(f.mapText)
	if f.attacked != "" {
		sha = SurfaceSHA(f.attacked)
	}
	if f.verdicts == nil {
		f.verdicts = []run.Event{attackEv("attack", run.StatusVerified, 1, sha)}
		if !f.in.Review {
			f.verdicts = append([]run.Event{approval}, f.verdicts...)
		}
	}
	events = append(events, f.verdicts...)
	events = append(events, f.gates...)
	events = append(events, f.decisions...)
	events = append(events, ev(run.KindEnd, func(e *run.Event) { e.Status = f.end }))
	in := f.in
	in.Work, in.AttackDoc = f.work, f.doc
	return LaneRun{Dir: "/r", Events: events, Surface: f.mapText}, in
}

func (f *advFix) outcome() Outcome {
	l, in := f.build()
	return l.AdvisoryOutcome(in)
}

func needsHuman(t *testing.T, o Outcome, words ...string) {
	t.Helper()
	if o.Branch != "" || o.PR != "" || !o.NeedsHuman {
		t.Fatalf("outcome = %+v, want a hand-over", o)
	}
	for _, w := range words {
		if !strings.Contains(o.Reason, w) {
			t.Fatalf("reason %q lacks %q", o.Reason, w)
		}
	}
}

func TestAdvisoryOutcomeGoodLaneIsABranch(t *testing.T) {
	o := newAdvFix().outcome()
	if o.Branch != "loops/hardening-3-1" || o.NeedsHuman || o.Reason != "" {
		t.Fatalf("outcome = %+v", o)
	}
}

func TestAdvisoryOutcomeHandsOverWhatTheEventsClaimFalsely(t *testing.T) {
	blank := strings.Replace(advMap, "| S2 | pattern | internal/httpapi/list.go:9 | list | safe | the list filters by session |", "| S2 | pattern | internal/httpapi/list.go:9 | list |  |  |", 1)
	noPasses := strings.Replace(strings.Replace(advMap, "| P2 | root-cause | customer id taken from the request | S2 |\n", "", 1), "| P1 | guarantee | every reader of orders | S1 |", "| P1 | guarantee | every reader of orders | S1, S2 |", 1)
	residual := strings.Replace(advMap, "| S2 | pattern | internal/httpapi/list.go:9 | list | safe | the list filters by session |", "| S2 | pattern | internal/httpapi/list.go:9 | list | residual | a caller with the header reads any list |", 1)
	cases := []struct {
		name  string
		tweak func(*advFix)
		want  []string
	}{
		{"a blank row", func(f *advFix) { f.mapText = blank; f.attacked = blank }, []string{"S2: no state: set fix, safe or residual"}},
		{"a map that has no pass", func(f *advFix) { f.mapText = strings.ReplaceAll(noPasses, "| P3", "| P9"); f.attacked = f.mapText }, []string{"surface.md:"}},
		{"no map at all", func(f *advFix) { f.mapText = "" }, []string{"surface.md: surface.md is missing"}},
		{"a fixed row whose test is missing", func(f *advFix) { f.in.MissingTests = map[string]string{"S1": "the test is not in the commit"} }, []string{"S1: the test is not in the commit: add the test"}},
		{"a residual the human did not accept", func(f *advFix) { f.mapText = residual; f.attacked = residual }, []string{"S2: a residual the human has not accepted"}},
		{"an attack file of another round", func(f *advFix) { f.doc = advDoc(2, "VERIFIED") }, []string{"header says round 2 but the file name says round 1"}},
		{"an attack file that says FAILED", func(f *advFix) { f.doc = advDoc(1, "FAILED", "### S1 bypass: x") }, []string{"the attack file says round 1 FAILED, and the run recorded round 1 VERIFIED"}},
		{"no attack file", func(f *advFix) { f.doc = "" }, []string{"that the run cites is missing or empty"}},
		{"an attack file that is not one", func(f *advFix) { f.doc = "VERIFIED, trust me" }, []string{"does not read"}},
		{"a lane's QA file cited as the attack", func(f *advFix) {
			f.verdicts = []run.Event{approval, citing("qa/W1-domain.r1.md", attackEv("attack", run.StatusVerified, 1, SurfaceSHA(advMap)))}
			f.doc = "# QA W1-domain r1\n\n## Claims\n### C1: the owner is checked - VERIFIED\n- Checked: ran the tests\n\nVerdict: VERIFIED\n"
		}, []string{"qa/W1-domain.r1.md is not an attack file"}},
		{"a whole attack file of a round the run did not record", func(f *advFix) {
			f.verdicts = []run.Event{approval, citing("qa/attack.r2.md", attackEv("attack", run.StatusVerified, 1, SurfaceSHA(advMap)))}
			f.doc = advDoc(2, "VERIFIED")
		}, []string{"the attack file says round 2 VERIFIED, and the run recorded round 1 VERIFIED"}},
		{"a map that is not the attacked one", func(f *advFix) { f.attacked = advMap + "\n" }, []string{"the map changed after attack r1"}},
		{"no attack on record", func(f *advFix) { f.verdicts = []run.Event{} }, []string{"no attack on record"}},
		{"a row an earlier attack named that the map lacks", func(f *advFix) {
			sha := SurfaceSHA(advMap)
			f.verdicts = []run.Event{
				approval, attackEv("attack-row:S9", run.StatusFailed, 1, sha), attackEv("attack", run.StatusFailed, 1, sha),
				approval, attackEv("attack", run.StatusVerified, 2, sha),
			}
			f.doc = advDoc(2, "VERIFIED")
		}, []string{"S9: an attack named it and the map lacks it"}},
		{"fixed-row tests that were never checked", func(f *advFix) { f.in.TestsChecked = false }, []string{"were never checked"}},
		{"no branch to publish", func(f *advFix) { f.in.Branch = "" }, []string{"has no branch to publish"}},
		{"no approved plan", func(f *advFix) {
			f.verdicts = []run.Event{attackEv("attack", run.StatusVerified, 1, SurfaceSHA(advMap))}
		}, []string{"the plan is not approved"}},
		{"events without the advisory signal", func(f *advFix) { f.noSignal = true }, []string{"lack the advisory signal"}},
		{"events that claim a review the state does not know", func(f *advFix) { f.triageReview = true }, []string{"claim a review run that the supervisor's state does not know"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newAdvFix()
			tc.tweak(f)
			needsHuman(t, f.outcome(), tc.want...)
		})
	}
}

func TestAdvisoryOutcomeHandsOverARefusedSurfaceFile(t *testing.T) {
	l, in := newAdvFix().build()
	l.SurfaceErr = "surface.md is not a regular file"
	needsHuman(t, l.AdvisoryOutcome(in), "surface.md is not a regular file")
}

func TestAdvisoryOutcomeIgnoresAForgedUserDecision(t *testing.T) {
	residual := strings.Replace(advMap, "| S2 | pattern | internal/httpapi/list.go:9 | list | safe | the list filters by session |", "| S2 | pattern | internal/httpapi/list.go:9 | list | residual | a caller with the header reads any list |", 1)
	f := newAdvFix()
	f.mapText, f.attacked = residual, residual
	f.decisions = []run.Event{ev(run.KindDecision, func(e *run.Event) { e.Name, e.From, e.Note = run.ResidualTopic+"S2", run.ByUser, "fine" })}
	needsHuman(t, f.outcome(), "S2")
}

func TestAdvisoryOutcomeAppliesTheGate(t *testing.T) {
	red := ev(run.KindGate, func(e *run.Event) { e.Name, e.OK = run.GateAll, run.Bool(false) })
	f := newAdvFix()
	f.gates = []run.Event{red}
	needsHuman(t, f.outcome(), "the last `loops gate` all result is red")

	f = newAdvFix()
	f.gates = []run.Event{red}
	f.in.GateOff = true
	if o := f.outcome(); o.Branch == "" || o.NeedsHuman {
		t.Fatalf("with the supervisor's gate off the run is judged on its map and attack only: %+v", o)
	}

	f = newAdvFix()
	f.gates = []run.Event{red}
	f.in.GateOff = true
	f.doc = ""
	needsHuman(t, f.outcome(), "that the run cites is missing or empty")
}

func TestAdvisoryOutcomeResidualHandOff(t *testing.T) {
	two := strings.Replace(advMap, "| S2 | pattern | internal/httpapi/list.go:9 | list | safe | the list filters by session |", "| S2 | pattern | internal/httpapi/list.go:9 | list | residual | a caller with the header reads any list |", 1)
	two = strings.Replace(two, "| S1 | entry | internal/httpapi/orders.go:40 | GET by id | fixed | internal/httpapi/orders_test.go::TestOrderOwnerOnly |",
		"| S1 | entry | internal/httpapi/orders.go:40 | GET by id | residual | the byte range still leaks one order |", 1)
	handOver := func(note string) []run.Event {
		return []run.Event{ev(run.KindDecision, func(e *run.Event) { e.Name, e.Note = NeedsHumanTopic, note })}
	}
	build := func(note, end string, accepted ...string) *advFix {
		f := newAdvFix()
		f.mapText, f.attacked, f.end = two, two, end
		f.decisions = handOver(note)
		f.in.Accepted = map[string]bool{}
		for _, a := range accepted {
			f.in.Accepted[a] = true
		}
		return f
	}
	t.Run("not accepted: the human, with the residual rows listed", func(t *testing.T) {
		needsHuman(t, build("residual: S1, S2", run.OutcomeAbandoned).outcome(), "residual: S1, S2", "S1", "the byte range still leaks one order", "S2", "a caller with the header reads any list")
	})
	t.Run("one of two accepted: the human again", func(t *testing.T) {
		needsHuman(t, build("residual: S1, S2", run.OutcomeAbandoned, "S1").outcome(), "S2")
	})
	t.Run("every residual row accepted: judged as done", func(t *testing.T) {
		o := build("residual: S1, S2", run.OutcomeAbandoned, "S1", "S2").outcome()
		if o.Branch != "loops/hardening-3-1" || o.NeedsHuman {
			t.Fatalf("outcome = %+v", o)
		}
	})
	t.Run("accepted, but the commit is missing", func(t *testing.T) {
		f := build("residual: S1, S2", run.OutcomeAbandoned, "S1", "S2")
		f.work.Commits = nil
		if o := f.outcome(); o.Branch != "" || !strings.Contains(o.Reason, "without a commit") {
			t.Fatalf("outcome = %+v", o)
		}
	})
	t.Run("accepted, but the attack is gone: the end rules still apply", func(t *testing.T) {
		f := build("residual: S1, S2", run.OutcomeAbandoned, "S1", "S2")
		f.doc = ""
		needsHuman(t, f.outcome(), "that the run cites is missing or empty")
	})
	t.Run("no other needs-human is waived", func(t *testing.T) {
		needsHuman(t, build("the ticket is unclear", run.OutcomeAbandoned, "S1", "S2").outcome(), "the ticket is unclear")
	})
	t.Run("a residual note on a run that ended done is not waived either", func(t *testing.T) {
		needsHuman(t, build("residual: S1, S2", run.OutcomeDone, "S1", "S2").outcome(), "residual: S1, S2")
	})
	t.Run("a map without a residual row waives nothing", func(t *testing.T) {
		f := newAdvFix()
		f.end = run.OutcomeAbandoned
		f.decisions = handOver("residual: S9")
		needsHuman(t, f.outcome(), "residual: S9")
	})
	t.Run("a pr event is still a hand-over", func(t *testing.T) {
		f := build("residual: S1, S2", run.OutcomeAbandoned, "S1", "S2")
		f.decisions = append(f.decisions, ev(run.KindPR, func(e *run.Event) { e.Ref = "https://pr/7" }))
		needsHuman(t, f.outcome(), "no pull request to open")
	})
}

var advReviewMap = strings.NewReplacer(
	"| S1 | entry | internal/httpapi/orders.go:40 | GET by id | fixed | internal/httpapi/orders_test.go::TestOrderOwnerOnly |",
	"| S1 | entry | internal/httpapi/orders.go:40 | GET by id | open | the pull request leaves the byte range open |",
).Replace(advMap)

func newReviewFix() *advFix {
	f := newAdvFix()
	f.triageReview = true
	f.in.Review = true
	f.in.ReviewPulls = []ReviewPull{{Number: 4, URL: "https://x/pull/4", HeadSHA: "abc1234"}}
	f.mapText = advReviewMap
	f.work = BranchWork{Head: "b"}
	return f
}

func TestAdvisoryOutcomeReviewLane(t *testing.T) {
	t.Run("a clean finished review always ends with the human", func(t *testing.T) {
		needsHuman(t, newReviewFix().outcome(), "review only")
	})
	t.Run("a failed attack is a result of a review", func(t *testing.T) {
		f := newReviewFix()
		sha := SurfaceSHA(f.mapText)
		f.verdicts = []run.Event{attackEv("attack:S1", run.StatusFailed, 1, sha), attackEv("attack", run.StatusFailed, 1, sha)}
		f.doc = advDoc(1, "FAILED", "### S1 bypass: the byte range")
		needsHuman(t, f.outcome(), "review only")
	})
	t.Run("a commit says the lane changed code", func(t *testing.T) {
		f := newReviewFix()
		f.work = BranchWork{Head: "h", Commits: []Commit{{SHA: "h", Message: "x"}}}
		needsHuman(t, f.outcome(), "changed code")
	})
	t.Run("a moved HEAD says the lane changed code", func(t *testing.T) {
		f := newReviewFix()
		f.work = BranchWork{Head: "elsewhere"}
		needsHuman(t, f.outcome(), "changed code")
	})
	t.Run("a dirty file says the lane changed code", func(t *testing.T) {
		f := newReviewFix()
		f.work = BranchWork{Head: "b", Dirty: []string{"main.go"}}
		needsHuman(t, f.outcome(), "changed code", "main.go")
	})
	t.Run("a clean checkout at the base commit is not changed code", func(t *testing.T) {
		f := newReviewFix()
		f.work = BranchWork{Head: "b"}
		o := f.outcome()
		needsHuman(t, o, "review only")
		if strings.Contains(o.Reason, "changed code") {
			t.Fatalf("reason %q", o.Reason)
		}
	})
	t.Run("done without a valid review map is not a finished review", func(t *testing.T) {
		f := newReviewFix()
		f.mapText = advMap
		f.attacked = advMap
		o := f.outcome()
		needsHuman(t, o, "S1: a review run changes nothing: set open, safe or residual")
		if strings.Contains(o.Reason, "review only") {
			t.Fatalf("reason %q", o.Reason)
		}
	})
	t.Run("a residual cannot be accepted in a review", func(t *testing.T) {
		f := newReviewFix()
		f.mapText = strings.Replace(advReviewMap, "| S2 | pattern | internal/httpapi/list.go:9 | list | safe | the list filters by session |", "| S2 | pattern | internal/httpapi/list.go:9 | list | residual | x |", 1)
		f.attacked = f.mapText
		f.decisions = []run.Event{ev(run.KindDecision, func(e *run.Event) { e.Name, e.Note = NeedsHumanTopic, "residual: S2" })}
		f.end = run.OutcomeAbandoned
		f.in.Accepted = map[string]bool{"S2": true}
		o := f.outcome()
		needsHuman(t, o, "needs-human: residual: S2", "residual rows: S2: ")
		if strings.Contains(o.Reason, "[accepted]") {
			t.Fatalf("a review accepts nothing: %q", o.Reason)
		}
	})
	t.Run("a review whose events do not say review is handed over", func(t *testing.T) {
		f := newReviewFix()
		f.triageReview = false
		needsHuman(t, f.outcome(), "the supervisor's state says this is a review run, and the run's events do not")
	})
	t.Run("events that say review in a fix lane's state are handed over even with a review-shaped map", func(t *testing.T) {
		f := newReviewFix()
		f.in.Review = false
		f.work = BranchWork{Head: "h", Commits: []Commit{{SHA: "h", Message: "fix"}}}
		needsHuman(t, f.outcome(), "claim a review run that the supervisor's state does not know")
	})
	t.Run("a red gate does not matter to a review: it changes nothing", func(t *testing.T) {
		f := newReviewFix()
		f.gates = []run.Event{ev(run.KindGate, func(e *run.Event) { e.Name, e.OK = run.GateAll, run.Bool(false) })}
		needsHuman(t, f.outcome(), "review only")
	})
	t.Run("an unknown starting commit hands the review over", func(t *testing.T) {
		f := newReviewFix()
		f.in.Base = ""
		needsHuman(t, f.outcome(), "starting commit is unknown")
	})
	t.Run("a review with no recorded pull request is handed over", func(t *testing.T) {
		f := newReviewFix()
		f.in.ReviewPulls = nil
		needsHuman(t, f.outcome(), "no reporter pull request")
	})
	t.Run("events that say review in a fix lane are handed over, never retried", func(t *testing.T) {
		for _, end := range []string{run.OutcomeAbandoned, run.OutcomeDone} {
			f := newReviewFix()
			f.in.Review = false
			f.end = end
			f.work = BranchWork{Head: "h"}
			needsHuman(t, f.outcome(), "claim a review run that the supervisor's state does not know")
		}
		l, in := newReviewFix().build()
		in.Review = false
		l.Events = l.Events[:len(l.Events)-1] // not ended
		needsHuman(t, l.AdvisoryOutcome(in), "claim a review run that the supervisor's state does not know")
	})
	t.Run("a review that stopped is retried like any lane", func(t *testing.T) {
		f := newReviewFix()
		f.end = run.OutcomeAbandoned
		if o := f.outcome(); o.NeedsHuman || o.Branch != "" || !strings.Contains(o.Reason, "abandoned") {
			t.Fatalf("outcome = %+v", o)
		}
	})
	t.Run("no run is a failure", func(t *testing.T) {
		o := LaneRun{}.AdvisoryOutcome(JudgeInput{Review: true, AgentErr: "exit 1"})
		if o.NeedsHuman || !strings.Contains(o.Reason, "no loops run started") {
			t.Fatalf("outcome = %+v", o)
		}
	})
}

func TestSurfaceSHA(t *testing.T) {
	if got := SurfaceSHA("abc"); got != "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad" {
		t.Fatalf("SurfaceSHA = %s", got)
	}
}
