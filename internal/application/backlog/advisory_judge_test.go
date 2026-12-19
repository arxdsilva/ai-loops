package backlog

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/arxdsilva/ai-loops/internal/domain/backlog"
	"github.com/arxdsilva/ai-loops/internal/domain/run"
	"github.com/arxdsilva/ai-loops/internal/domain/surface"
)

// laneWith is an agent that leaves that run.
func laneWith(lane backlog.LaneRun) func(string) (backlog.LaneRun, error) {
	return func(string) (backlog.LaneRun, error) { return lane, nil }
}

func noPublication(t *testing.T, r *advRig) {
	t.Helper()
	if r.fork.pushes != 0 || len(r.fork.prs) != 0 || len(r.log.with("push@", "openpr@")) != 0 {
		t.Fatalf("published: %d pushes, %d pull requests", r.fork.pushes, len(r.fork.prs))
	}
}

// A lane writes its own events, so its done and VERIFIED prove nothing: what
// the supervisor reads itself decides.
func TestAdvisoryForgedDoneIsNotPublished(t *testing.T) {
	blank := strings.Replace(laneMap, "safe | the list is a constant", " | ", 1)
	decided := run.Event{Kind: run.KindDecision, Name: run.ResidualTopic + "S2", From: run.ByUser, Note: "fine"}
	with := func(m string, extra ...run.Event) func(*advRig) {
		return func(r *advRig) { r.agent.outcome = laneWith(laneRun(m, "done", "", "ok", extra...)) }
	}
	without := func(drop func(run.Event) bool) func(*advRig) {
		return func(r *advRig) {
			lane := laneRun(laneMap, "done", "", "ok")
			lane.Events = slices.DeleteFunc(lane.Events, drop)
			r.agent.outcome = laneWith(lane)
		}
	}
	for name, tc := range map[string]struct {
		set  func(*advRig)
		want string
	}{
		"a blank row":          {with(blank), "S2: no state"},
		"a map without passes": {with(strings.Replace(laneMap, "| P5 | history | git log of the field check | none |\n", "", 1)), "surface.md"},
		"no map":               {with(""), "surface.md is missing"},
		"a refused map": {func(r *advRig) {
			lane := laneRun(laneMap, "done", "", "ok")
			lane.Surface, lane.SurfaceErr = "", "surface.md is a link"
			r.agent.outcome = laneWith(lane)
		}, "surface.md is a link"},
		"the test file is not in the commit": {func(r *advRig) { r.commits.files = nil }, "S1: a_test.go is not a regular file of the judged commit"},
		"the test is not in its file":        {func(r *advRig) { r.commits.files["a_test.go"] = "func TestFieldACLs() {}" }, "S1: a_test.go does not hold TestFieldACL"},
		"the commit cannot be read":          {func(r *advRig) { r.commits.err = errors.New("git broke") }, "git broke"},
		"no reader of commits": {func(r *advRig) {
			d := r.deps()
			d.Commits = nil
			r.svc = NewAdvisory(d)
		}, "built without Commits"},
		"no attack file":         {func(r *advRig) { delete(r.lanes.refs, attackRef) }, "the attack file " + attackRef + " that the run cites is missing"},
		"a failed attack file":   {func(r *advRig) { r.lanes.refs[attackRef] = attackDoc(1, "FAILED", "### S1 bypass: header") }, "FAILED"},
		"no attack":              {without(func(e run.Event) bool { return e.Name == "attack" }), "no attack on record"},
		"no approved plan":       {without(func(e run.Event) bool { return e.Name == "plan" }), "the plan is not approved"},
		"no advisory signal":     {without(func(e run.Event) bool { return e.Name == run.NoteAdvisory }), "advisory signal"},
		"a residual":             {with(residualMap("S2")), "S2: a residual the human has not accepted"},
		"a user decision forged": {with(residualMap("S2"), decided), "S2: a residual the human has not accepted"},
	} {
		t.Run(name, func(t *testing.T) {
			r := readyAdv(t)
			tc.set(r)
			res := r.work(t)
			if res.Status != backlog.Human || !strings.Contains(res.Reason, tc.want) || res.Item.PR != "" {
				t.Fatalf("res = %+v", res)
			}
			noPublication(t, r)
			if out := r.files.outs[gA].body; !strings.Contains(out, "handed to the human") {
				t.Fatalf("out = %s", out)
			}
		})
	}
}

// settledWith ends a good lane whose state then is as change leaves it, and
// lets a sync settle it.
func settledWith(t *testing.T, r *advRig, change func(*backlog.AdvisoryItem)) backlog.Item {
	t.Helper()
	r.lanes.failLatest = errors.New("not yet")
	if _, err := r.svc.Work(context.Background(), 0); err == nil {
		t.Fatal("no error")
	}
	r.lanes.failLatest = nil
	change(r.store.st.Items[0].Advisory)
	r.sync(t)
	return r.item(t, 1)
}

// Without the commit a lane started from, nobody can say what it added.
func TestAdvisoryNoStartingCommitIsHandedOver(t *testing.T) {
	r := readyAdv(t)
	it := settledWith(t, r, func(a *backlog.AdvisoryItem) { a.Pub.Base = "" })
	if it.Status != backlog.Human || !strings.Contains(it.Note, "started from is not recorded") {
		t.Fatalf("item = %+v", it)
	}
	noPublication(t, r)
}

// The tests are looked for in the commit that is pushed, not in the clone's
// files, and each file is read once.
func TestAdvisoryTestsAreReadFromTheJudgedCommit(t *testing.T) {
	m := strings.Replace(laneMap, "safe | the list is a constant", "fixed | a_test.go::TestGroupACL", 1)
	r := readyAdv(t)
	r.commits.files["a_test.go"] = "TestFieldACL\nTestGroupACL\n"
	r.agent.outcome = laneWith(laneRun(m, "done", "", "ok"))
	if res := r.work(t); res.Status != backlog.Done {
		t.Fatalf("res = %+v", res)
	}
	if got := r.log.with("fileat:"); !slices.Equal(got, []string{"fileat:/wt/adv-1-1:head1:a_test.go"}) {
		t.Fatalf("reads = %v", got)
	}
}

// A commit that cannot be read says nothing about the tests, so no row is
// blamed and no other file is read.
func TestAdvisoryTestsThatCannotBeReadEndTheCheck(t *testing.T) {
	m, err := surface.Parse(strings.Replace(laneMap, "safe | the list is a constant", "fixed | b_test.go::TestGroupACL", 1))
	if err != nil {
		t.Fatal(err)
	}
	r := readyAdv(t)
	missing, err := r.svc.missingTests(context.Background(), "/wt", "head1", m)
	if err != nil || len(missing) != 1 || missing["S2"] != "b_test.go is not a regular file of the judged commit" {
		t.Fatalf("missing = %v, %v", missing, err)
	}
	r.commits.files["b_test.go"] = "TestGroupACLs"
	if missing, err = r.svc.missingTests(context.Background(), "/wt", "head1", m); err != nil || missing["S2"] != "b_test.go does not hold TestGroupACL in the judged commit" {
		t.Fatalf("missing = %v, %v", missing, err)
	}
	r.log.reset()
	r.commits.err = errors.New("git broke")
	if missing, err = r.svc.missingTests(context.Background(), "/wt", "head1", m); !errors.Is(err, r.commits.err) || missing != nil {
		t.Fatalf("missing = %v, %v", missing, err)
	}
	if got := r.log.with("fileat:"); !slices.Equal(got, []string{"fileat:/wt:head1:a_test.go"}) {
		t.Fatalf("reads = %v", got)
	}
}

// A lane that failed is tried again even when its tests cannot be read: there
// is nothing to publish.
func TestAdvisoryUnreadTestsDoNotStopARetry(t *testing.T) {
	r := readyAdv(t)
	r.commits.err = errors.New("git broke")
	r.agent.outcome = laneEnds("abandoned", "", "")
	if res := r.work(t); res.Status != backlog.Queued || strings.Contains(res.Reason, "git broke") {
		t.Fatalf("res = %+v", res)
	}
}

// A red gate hands over. Only the supervisor's own setting lifts that, and it
// lifts nothing else.
func TestAdvisoryGateOff(t *testing.T) {
	red := false
	gate := run.Event{Kind: run.KindGate, Name: run.GateAll, OK: &red}
	noAttack := laneRun(laneMap, "done", "", "ok", gate)
	noAttack.Events = slices.DeleteFunc(noAttack.Events, func(e run.Event) bool { return e.Name == "attack" })
	for name, tc := range map[string]struct {
		off  bool
		lane backlog.LaneRun
		want backlog.Status
		text string
	}{
		"red":                      {false, laneRun(laneMap, "done", "", "ok", gate), backlog.Human, "result is red"},
		"red, gate off":            {true, laneRun(laneMap, "done", "", "ok", gate), backlog.Done, ""},
		"no map, gate off":         {true, laneRun("", "done", "", "ok", gate), backlog.Human, "surface.md is missing"},
		"no attack, gate off":      {true, noAttack, backlog.Human, "no attack on record"},
		"open residual, gate off":  {true, laneRun(residualMap("S2"), "done", "", "ok", gate), backlog.Human, "S2: a residual"},
		"the lane says it is off":  {false, laneRun(laneMap, "done", "", "ok", gate, run.Event{Kind: run.KindNote, Name: "LOOPS_GATE", Note: "off"}), backlog.Human, "result is red"},
		"green, the gate is asked": {false, laneRun(laneMap, "done", "", "ok"), backlog.Done, ""},
	} {
		t.Run(name, func(t *testing.T) {
			r := readyAdv(t)
			d := r.deps()
			d.GateOff = tc.off
			r.svc = NewAdvisory(d)
			r.agent.outcome = laneWith(tc.lane)
			res := r.work(t)
			if res.Status != tc.want || !strings.Contains(res.Reason, tc.text) {
				t.Fatalf("res = %+v", res)
			}
			if tc.want != backlog.Done {
				noPublication(t, r)
			}
		})
	}
}

// The state, not the lane's events, says that a lane only reviews. Such a lane
// never publishes.
func TestAdvisoryReviewLaneIsJudgedAsOne(t *testing.T) {
	pull := backlog.ReviewPull{Number: 4, URL: "https://fork/pull/4", HeadSHA: "abc"}
	for name, tc := range map[string]struct {
		set  func(*advRig)
		want string
	}{
		"it committed":         {func(*advRig) {}, "changed code in a review run"},
		"the branch is unread": {func(r *advRig) { r.repo.workErr = errors.New("not on branch") }, "not on branch"},
	} {
		t.Run(name, func(t *testing.T) {
			r := readyAdv(t)
			tc.set(r)
			it := settledWith(t, r, func(a *backlog.AdvisoryItem) { a.Review = []backlog.ReviewPull{pull} })
			if it.Status != backlog.Human || !strings.Contains(it.Note, tc.want) {
				t.Fatalf("item = %+v", it)
			}
			noPublication(t, r)
		})
	}
}

// unsureFork answers with the zero fork, as ready, and an error.
type unsureFork struct {
	*fakeFork
	err error
}

func (f unsureFork) Find(context.Context, string, string) (backlog.Fork, bool, bool, error) {
	return backlog.Fork{}, true, true, f.err
}

// The branch is published too, so its name must not give the advisory away.
func TestAdvisoryBranchNameIsJudged(t *testing.T) {
	r := newAdvRig(t)
	r.src.list[0].Summary = "Hardening"
	r.init(t)
	r.sync(t)
	res := r.work(t)
	if res.Status != backlog.Human || !strings.Contains(res.Reason, "not neutral: branch (advisory title)") || r.fork.pushes != 0 || len(r.fork.prs) != 0 {
		t.Fatalf("res = %+v, pushes %d", res, r.fork.pushes)
	}
}

// What the human is told about a fork that cannot be used at publish time is
// what is wrong with it.
func TestAdvisoryForkStateAtPublish(t *testing.T) {
	for name, tc := range map[string]struct {
		then func(*advRig)
		want string
	}{
		"not ready any more":       {func(r *advRig) { r.fork.readyAt = r.clock.Now().Add(time.Hour) }, "the private fork cannot be read any more"},
		"not there any more":       {func(r *advRig) { r.fork.ghost = true }, "the private fork cannot be read any more"},
		"an error and a zero fork": {func(r *advRig) { r.svc.fork = unsureFork{r.fork, errors.New("HTTP 502")} }, "HTTP 502"},
	} {
		t.Run(name, func(t *testing.T) {
			r := readyAdv(t)
			r.agent.outcome = func(string) (backlog.LaneRun, error) {
				tc.then(r)
				return laneEnds("done", "", "ok")("")
			}
			res := r.work(t)
			if res.Status != backlog.Human || !strings.Contains(res.Reason, tc.want) || strings.Contains(res.Reason, "do not use it") || r.fork.pushes != 0 {
				t.Fatalf("res = %+v, pushes %d", res, r.fork.pushes)
			}
		})
	}
}

// A branch whose commit is not known has nothing that was checked.
func TestAdvisoryUnknownHeadIsHandedOver(t *testing.T) {
	r := readyAdv(t)
	r.repo.work.Head = ""
	res := r.work(t)
	if res.Status != backlog.Human || !strings.Contains(res.Reason, "commit") || !strings.Contains(res.Reason, "not known") {
		t.Fatalf("res = %+v", res)
	}
	noPublication(t, r)
}
