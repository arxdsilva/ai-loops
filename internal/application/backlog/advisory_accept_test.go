package backlog

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/arxdsilva/ai-loops/internal/domain/backlog"
	"github.com/arxdsilva/ai-loops/internal/domain/run"
)

// residualLane is a lane that finished its work, left the given rows as
// residuals and asked for the human.
func residualLane(ids ...string) backlog.LaneRun {
	ask := run.Event{Kind: run.KindDecision, Name: backlog.NeedsHumanTopic, Note: "residual: the field can still be named"}
	return laneRun(residualMap(ids...), run.OutcomeAbandoned, "", "Field access is now enforced.", ask)
}

// handedOver is a rig whose lane was handed over with those residual rows.
func handedOver(t *testing.T, ids ...string) *advRig {
	t.Helper()
	r := readyAdv(t)
	r.agent.outcome = laneWith(residualLane(ids...))
	if res := r.work(t); res.Status != backlog.Human || !strings.Contains(res.Reason, "residual rows: "+ids[0]) {
		t.Fatalf("not handed over: %+v", res)
	}
	noPublication(t, r)
	if it := r.item(t, 1); it.Advisory.HandedHead != "head1" {
		t.Fatalf("handed head = %q", it.Advisory.HandedHead)
	}
	r.log.reset()
	return r
}

func (r *advRig) accept(t *testing.T, rows ...string) LaneResult {
	t.Helper()
	res, err := r.svc.Accept(context.Background(), 1, rows, "tracked elsewhere")
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func published(t *testing.T, r *advRig) {
	t.Helper()
	it := r.item(t, 1)
	if it.Status != backlog.Done || it.PR != "https://fork/pull/1" || len(r.fork.prs) != 1 || r.fork.branches["loops/hardening-1-1"] != "head1" || len(r.fork.branches) != 1 {
		t.Fatalf("item = %+v, branches %v, pull requests %d", it, r.fork.branches, len(r.fork.prs))
	}
	if r.store.LaneHeld(1) {
		t.Fatal("the lane is still held")
	}
}

func TestAcceptEveryResidualPublishesTheJudgedCommit(t *testing.T) {
	r := handedOver(t, "S2", "S3")
	before := r.item(t, 1)
	res := r.accept(t, "S2", "S3", "S2")
	published(t, r)
	it := r.item(t, 1)
	if !res.Claimed || res.Status != backlog.Done || res.Item.PR != it.PR {
		t.Fatalf("res = %+v", res)
	}
	if it.Attempts != before.Attempts || it.Lanes != before.Lanes || len(r.agent.prompts) != 1 {
		t.Fatalf("it started a lane: %+v, agent ran %d times", it, len(r.agent.prompts))
	}
	got := it.Advisory.Accepted
	if len(got) != 2 || got[0].Row != "S2" || got[1].Row != "S3" || got[0].Lane != 1 || got[0].Note != "tracked elsewhere" || got[0].At.IsZero() ||
		!strings.Contains(got[0].Text, "a caller can still name any field through S2") {
		t.Fatalf("accepted = %+v", got)
	}
}

// Every residual row needs its own acceptance, and an earlier one stays.
func TestAcceptSomeResidualsHandsOverNamingTheRest(t *testing.T) {
	r := handedOver(t, "S2", "S3")
	res := r.accept(t, "S2")
	if res.Status != backlog.Human || !strings.Contains(res.Reason, "S2 [accepted]") || !strings.Contains(res.Reason, "S3: ") || strings.Contains(res.Reason, "S3 [accepted]") {
		t.Fatalf("res = %+v", res)
	}
	noPublication(t, r)
	if it := r.item(t, 1); it.Advisory.HandedHead != "head1" || it.Attempts != 1 {
		t.Fatalf("item = %+v", it)
	}
	r.accept(t, "S3")
	published(t, r)
}

// What is refused changes nothing in the state.
func TestAcceptRefusals(t *testing.T) {
	one := func(fn func(*backlog.Item)) func(*advRig) {
		return func(r *advRig) { fn(&r.store.st.Items[0]) }
	}
	for name, tc := range map[string]struct {
		set  func(*advRig)
		n    int
		rows []string
		note string
		want string
	}{
		"no note":             {nil, 1, []string{"S2"}, " \n", "note"},
		"no row":              {nil, 1, []string{" "}, "x", "row"},
		"another row":         {nil, 1, []string{"S2", "S9"}, "x", "S9"},
		"a row that is fixed": {nil, 1, []string{"S1"}, "x", "S1"},
		"unknown advisory":    {nil, 7, []string{"S2"}, "x", "adv-7"},
		"queued":              {one(func(it *backlog.Item) { it.Status = backlog.Queued }), 1, []string{"S2"}, "x", "queued"},
		"done":                {one(func(it *backlog.Item) { it.Status = backlog.Done }), 1, []string{"S2"}, "x", "done"},
		"a review lane": {one(func(it *backlog.Item) { it.Advisory.Review = []backlog.ReviewPull{{Number: 1}} }),
			1, []string{"S2"}, "x", "review"},
		"no handed commit": {one(func(it *backlog.Item) { it.Advisory.HandedHead = "" }), 1, []string{"S2"}, "x", "is not recorded"},
		"no commit on either side": {func(r *advRig) {
			r.store.st.Items[0].Advisory.HandedHead, r.repo.work.Head = "", ""
		}, 1, []string{"S2"}, "x", "is not recorded"},
		"the clone moved": {func(r *advRig) { r.repo.work.Head = "head9" }, 1, []string{"S2"}, "x", "restore"},
		"the branch is unreadable": {func(r *advRig) { r.repo.workErr = errors.New("not on branch") },
			1, []string{"S2"}, "x", "not on branch"},
		"the clone is gone": {func(r *advRig) { delete(r.clones.present, "/wt/adv-1-1") }, 1, []string{"S2"}, "x", "clone is gone"},
		"no clone":          {one(func(it *backlog.Item) { it.Worktree = "" }), 1, []string{"S2"}, "x", "clone is gone"},
		"the run is unreadable": {func(r *advRig) { r.lanes.failLatest = errors.New("half a line in " + gA) },
			1, []string{"S2"}, "x", "half a line"},
		"a refused file":   {func(r *advRig) { r.lanes.failLatest = errPipe }, 1, []string{"S2"}, "x", "not a regular file"},
		"the map is gone":  {func(r *advRig) { r.lanes.runs["/wt/adv-1-1"] = laneRun("", "done", "", "") }, 1, []string{"S2"}, "x", "surface.md is missing"},
		"held":             {func(r *advRig) { r.store.held[1] = true }, 1, []string{"S2"}, "x", "adv-1"},
		"files not hidden": {func(r *advRig) { r.repo.ignored = func(string, []string) (bool, error) { return false, nil } }, 1, []string{"S2"}, "x", "git does not ignore"},
		"not saved":        {func(r *advRig) { r.store.onSave = func(backlog.State) error { return errors.New("no space") } }, 1, []string{"S2"}, "x", "no space"},
		"ruled meanwhile": {func(r *advRig) {
			r.repo.onWork = func(_ int, _ *backlog.BranchWork) {
				r.store.mu.Lock()
				defer r.store.mu.Unlock()
				r.store.st.Items[0].Status = backlog.Skipped
			}
		}, 1, []string{"S2"}, "x", "changed"},
	} {
		t.Run(name, func(t *testing.T) {
			r := handedOver(t, "S2")
			if tc.set != nil {
				tc.set(r)
			}
			res, err := r.svc.Accept(context.Background(), tc.n, tc.rows, tc.note)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("res = %+v, err = %v", res, err)
			}
			noSecret(t, "error", err.Error())
			noPublication(t, r)
			it := r.item(t, 1)
			if it.Status == backlog.Running || len(it.Advisory.Accepted) != 0 || len(r.agent.prompts) != 1 {
				t.Fatalf("the state changed: %+v", it)
			}
			if name != "held" && r.store.LaneHeld(1) {
				t.Fatal("the lane is still held")
			}
		})
	}
	if _, err := newAdvRig(t).svc.Accept(context.Background(), 1, []string{"S2"}, "x"); !errors.Is(err, ErrNoAdvisoryState) {
		t.Fatalf("no state: %v", err)
	}
}

// An acceptance lifts the residual and nothing else.
func TestAcceptRepeatsEveryCheck(t *testing.T) {
	for name, tc := range map[string]struct {
		set  func(*advRig)
		want string
	}{
		"not neutral":     {func(r *advRig) { r.repo.work.Paths = []string{".loops/x"} }, "not neutral"},
		"dirty":           {func(r *advRig) { r.repo.work.Dirty = []string{"left.txt"} }, "left.txt"},
		"the test is out": {func(r *advRig) { r.commits.files = nil }, "S1: a_test.go"},
		"no attack file":  {func(r *advRig) { r.lanes.refs = nil }, "attack file"},
		"fork refused":    {func(r *advRig) { r.fork.zero = true }, "do not use it"},
		// Nothing was asked of a lane here, so nothing is queued again.
		"the run is not done": {func(r *advRig) {
			lane := r.lanes.runs["/wt/adv-1-1"]
			lane.Events = laneRun(lane.Surface, "abandoned", "", "").Events
			r.lanes.runs["/wt/adv-1-1"] = lane
		}, "abandoned"},
	} {
		t.Run(name, func(t *testing.T) {
			r := handedOver(t, "S2")
			tc.set(r)
			res := r.accept(t, "S2")
			if res.Status != backlog.Human || !strings.Contains(res.Reason, tc.want) {
				t.Fatalf("res = %+v", res)
			}
			noPublication(t, r)
		})
	}
}

// A remote error is tried again with the same command.
func TestAcceptAgainAfterARemoteError(t *testing.T) {
	r := handedOver(t, "S2")
	r.fork.fail["openpr"] = errors.New("HTTP 500")
	if res := r.accept(t, "S2"); res.Status != backlog.Human || !strings.Contains(res.Reason, "HTTP 500") {
		t.Fatalf("res = %+v", res)
	}
	delete(r.fork.fail, "openpr")
	r.accept(t, "S2")
	published(t, r)
	if got := r.item(t, 1).Advisory.Accepted; len(got) != 1 {
		t.Fatalf("accepted = %+v", got)
	}
}

// A commit made after the hand-over was never seen by the human. Accept
// refuses it each time, and so does the sync that finishes a crashed accept.
func TestAcceptRefusesACommitAddedAfterTheHandOver(t *testing.T) {
	r := handedOver(t, "S2")
	r.repo.work.Head = "head9"
	for range 2 {
		if _, err := r.svc.Accept(context.Background(), 1, []string{"S2"}, "x"); err == nil || !strings.Contains(err.Error(), "head1") || !strings.Contains(err.Error(), "queue") {
			t.Fatalf("err = %v", err)
		}
	}
	noPublication(t, r)
	r.repo.work.Head = "head1"
	r.store.onSaved = func(st backlog.State) {
		if st.Items[0].Status == backlog.Running {
			panic(crash{"accepted"})
		}
	}
	crashes(t, func() { _, _ = r.svc.Accept(context.Background(), 1, []string{"S2"}, "x") })
	r.store.onSaved = nil
	r.repo.work.Head = "head9"
	r.sync(t)
	it := r.item(t, 1)
	if it.Status != backlog.Human || !strings.Contains(it.Note, "restore") || it.Advisory.HandedHead != "head1" {
		t.Fatalf("item = %+v", it)
	}
	noPublication(t, r)
	// The moved commit was not taken over as the handed one.
	if _, err := r.svc.Accept(context.Background(), 1, []string{"S2"}, "x"); err == nil {
		t.Fatal("the moved commit was accepted")
	}
	r.repo.work.Head = "head1"
	r.accept(t, "S2")
	published(t, r)
}

// Accept stopped at any point is finished once by the next sync.
func TestAcceptCrashIsFinishedBySync(t *testing.T) {
	saved := func(at func(backlog.Item) bool) func(*advRig) {
		return func(r *advRig) {
			armed := true
			r.store.onSaved = func(st backlog.State) {
				if armed && at(st.Items[0]) {
					armed = false
					panic(crash{"saved"})
				}
			}
		}
	}
	write := func(at string) func(*advRig) { return func(r *advRig) { r.fork.hook = onceAt(at) } }
	for name, plant := range map[string]func(*advRig){
		"accepted":      saved(func(it backlog.Item) bool { return it.Status == backlog.Running }),
		"pushing saved": saved(func(it backlog.Item) bool { return it.Advisory.Pub.Stage == backlog.StagePushing }),
		"pushed":        write("push:after"),
		"opened":        write("openpr:after"),
	} {
		t.Run(name, func(t *testing.T) {
			r := handedOver(t, "S2")
			plant(r)
			crashes(t, func() { _, _ = r.svc.Accept(context.Background(), 1, []string{"S2"}, "x") })
			if it := r.item(t, 1); it.Status != backlog.Running || len(it.Advisory.Accepted) != 1 {
				t.Fatalf("after the crash = %+v", it)
			}
			if got := r.sync(t); got.Recovered != 1 {
				t.Fatalf("sync = %+v", got)
			}
			published(t, r)
			if it := r.item(t, 1); it.Attempts != 1 || len(it.LanePRs) != 1 || len(r.agent.prompts) != 1 {
				t.Fatalf("item = %+v, agent ran %d times", it, len(r.agent.prompts))
			}
			r.log.reset()
			if got := r.sync(t); got.Recovered != 0 || len(r.forkCalls()) != 0 {
				t.Fatalf("second sync = %+v, %v", got, r.forkCalls())
			}
		})
	}
}

// relane changes what the lane left in its clone.
func (r *advRig) relane(change func(*backlog.LaneRun)) {
	lane := r.lanes.runs["/wt/adv-1-1"]
	change(&lane)
	r.lanes.runs["/wt/adv-1-1"] = lane
}

// The map and pr.md are not in the commit, so a process the lane left behind
// could change them between the hand-over and the acceptance. The human accepted
// the text they were shown, and only that is published.
func TestAcceptIsBoundToWhatTheHumanWasShown(t *testing.T) {
	ctx := context.Background()
	for name, tc := range map[string]struct {
		change func(*backlog.LaneRun)
		want   string
	}{
		"the residual says more": {func(l *backlog.LaneRun) {
			*l = residualLane("S2")
			m := strings.Replace(l.Surface, "name any field", "read every table", 1)
			*l = laneRun(m, run.OutcomeAbandoned, "", l.PRBody, run.Event{Kind: run.KindDecision, Name: backlog.NeedsHumanTopic, Note: "residual: S2"})
		}, "surface.md changed since it was handed over"},
		"another row changed": {func(l *backlog.LaneRun) { l.Surface = strings.Replace(l.Surface, "c.go:7", "d.go:7", 1) }, "surface.md changed since it was handed over"},
		"pr.md changed":       {func(l *backlog.LaneRun) { l.PRBody = "Another text." }, "pr.md changed since it was handed over"},
		"pr.md is gone":       {func(l *backlog.LaneRun) { l.PRBody = "" }, "pr.md changed since it was handed over"},
	} {
		t.Run(name, func(t *testing.T) {
			r := handedOver(t, "S2")
			shown, left := r.files.outs[gA], r.lanes.runs["/wt/adv-1-1"]
			if a := r.item(t, 1).Advisory; a.HandedMap != backlog.SurfaceSHA(left.Surface) || !strings.Contains(shown.body, "name any field through S2") || shown.pr != left.PRBody {
				t.Fatalf("handed %+v, shown %+v", a, shown)
			}
			r.relane(tc.change)
			for range 2 {
				_, err := r.svc.Accept(ctx, 1, []string{"S2"}, "x")
				if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "queue it again") {
					t.Fatalf("err = %v", err)
				}
			}
			if it := r.item(t, 1); it.Status != backlog.Human || len(it.Advisory.Accepted) != 0 {
				t.Fatalf("the state changed: %+v", it)
			}
			// A ruling does not show the changed files as the handed ones.
			if _, err := r.svc.Finish(ctx, 1, backlog.Human, "", false); err != nil {
				t.Fatal(err)
			}
			if r.files.outs[gA] != shown || len(r.warns) != 1 || !strings.Contains(r.warns[0], "changed since") {
				t.Fatalf("out = %+v, warnings %v", r.files.outs[gA], r.warns)
			}
			// A crashed accept meets the same change in the next sync.
			r.relane(func(l *backlog.LaneRun) { *l = left })
			r.store.onSaved = func(st backlog.State) {
				if st.Items[0].Status == backlog.Running {
					panic(crash{"accepted"})
				}
			}
			crashes(t, func() { _, _ = r.svc.Accept(ctx, 1, []string{"S2"}, "x") })
			r.store.onSaved = nil
			r.relane(tc.change)
			before := r.item(t, 1).Advisory
			r.sync(t)
			it := r.item(t, 1)
			if it.Status != backlog.Human || !strings.Contains(it.Note, tc.want) || it.Advisory.HandedMap != before.HandedMap || it.Advisory.HandedPRBody != before.HandedPRBody {
				t.Fatalf("item = %+v", it)
			}
			noPublication(t, r)
			// With the handed files back, the acceptance stands.
			r.relane(func(l *backlog.LaneRun) { *l = left })
			r.accept(t, "S2")
			published(t, r)
			if got := r.fork.prs[0].Body; got != left.PRBody {
				t.Fatalf("published %q", got)
			}
		})
	}
}

// A ruling on an item of an older loops still writes its output files again.
func TestRulingRewritesTheOutputOfAnOlderHandOver(t *testing.T) {
	r := handedOver(t, "S2")
	a := r.store.st.Items[0].Advisory
	a.HandedMap, a.HandedPRBody = "", ""
	r.relane(func(l *backlog.LaneRun) { l.PRBody = "Another text." })
	if _, err := r.svc.Finish(context.Background(), 1, backlog.Human, "", false); err != nil {
		t.Fatal(err)
	}
	if got := r.files.outs[gA].pr; got != "Another text." || len(r.warns) != 0 {
		t.Fatalf("pr = %q, warnings %v", got, r.warns)
	}
}

// The output shows the acceptances of the lane it reports, not of another one.
func TestOutputShowsTheAcceptancesOfItsLaneOnly(t *testing.T) {
	it := backlog.Item{Number: 1, Lanes: 2, Advisory: &backlog.AdvisoryItem{Accepted: []backlog.Acceptance{
		{Row: "S2", Note: "old", Lane: 1}, {Row: "S3", Note: "now", Lane: 2},
	}}}
	got := whatRemains(&backlog.State{Items: []backlog.Item{it}}, it, residualLane("S2", "S3")).Accepted
	if len(got) != 1 || got[0].Row != "S3" {
		t.Fatalf("accepted = %+v", got)
	}
}

// An item handed over before loops recorded the files cannot say what the
// human was shown.
func TestAcceptRefusesAHandOverWithoutItsFiles(t *testing.T) {
	for name, drop := range map[string]func(*backlog.AdvisoryItem){
		"no map":   func(a *backlog.AdvisoryItem) { a.HandedMap = "" },
		"no pr.md": func(a *backlog.AdvisoryItem) { a.HandedPRBody = "" },
	} {
		t.Run(name, func(t *testing.T) {
			r := handedOver(t, "S2")
			drop(r.store.st.Items[0].Advisory)
			if _, err := r.svc.Accept(context.Background(), 1, []string{"S2"}, "x"); err == nil || !strings.Contains(err.Error(), "is not recorded") || !strings.Contains(err.Error(), "queue it again") {
				t.Fatalf("err = %v", err)
			}
			if it := r.item(t, 1); it.Status != backlog.Human || len(it.Advisory.Accepted) != 0 {
				t.Fatalf("the state changed: %+v", it)
			}
			noPublication(t, r)
		})
	}
}

// What a lane may still change after the hand-over without being bound is
// judged again, or changes nothing that is accepted or published.
func TestAcceptJudgesTheUnboundFilesAgain(t *testing.T) {
	t.Run("the attack file now fails", func(t *testing.T) {
		r := handedOver(t, "S2")
		r.lanes.refs[attackRef] = attackDoc(1, "FAILED", "### S1 bypass: header")
		if res := r.accept(t, "S2"); res.Status != backlog.Human || !strings.Contains(res.Reason, "FAILED") {
			t.Fatalf("res = %+v", res)
		}
		noPublication(t, r)
	})
	t.Run("the events now say done", func(t *testing.T) {
		r := handedOver(t, "S2", "S3")
		r.relane(func(l *backlog.LaneRun) { l.Events = laneRun(l.Surface, "done", "", "").Events })
		if res := r.accept(t, "S2"); res.Status != backlog.Human || !strings.Contains(res.Reason, "S3: a residual the human has not accepted") {
			t.Fatalf("res = %+v", res)
		}
		noPublication(t, r)
	})
	t.Run("out.md", func(t *testing.T) {
		r := handedOver(t, "S2")
		r.files.out = "## Tests\nnothing is left open\n\n## Residual rows\nnone\n"
		r.accept(t, "S2")
		published(t, r)
		if pr := r.fork.prs[0]; pr.Body != "Field access is now enforced." {
			t.Fatalf("pr = %+v", pr)
		}
		if out := r.files.outs[gA].body; !strings.Contains(out, "name any field through S2\n  Accepted by the human: tracked elsewhere") || strings.Contains(out, "## Your choices") {
			t.Fatalf("out =\n%s", out)
		}
	})
}

// A stopped command still settles what it saved.
func TestAcceptOutlivesItsContext(t *testing.T) {
	r := handedOver(t, "S2")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r.store.onSaved = func(backlog.State) { cancel() }
	if res, err := r.svc.Accept(ctx, 1, []string{"S2"}, "x"); err != nil || res.Status != backlog.Done {
		t.Fatalf("res = %+v, %v", res, err)
	}
	published(t, r)
}

// The lane's findings were filed when it was handed over.
func TestAcceptFilesNoFindingTwice(t *testing.T) {
	r := readyAdv(t)
	lane := residualLane("S2")
	lane.PRBody = "## Open follow-ups\n- weak default\n"
	r.agent.outcome = laneWith(lane)
	r.work(t)
	res := r.accept(t, "S2")
	if st := r.store.state(); len(st.Findings) != 1 || len(st.Pending) != 0 || len(res.Findings) != 0 {
		t.Fatalf("findings = %+v, pending %v, res %+v", st.Findings, st.Pending, res)
	}
}

// The human's ruling reaches the next lane's ticket, and no lane after the one
// that ended done.
func TestRulingReachesTheNextLane(t *testing.T) {
	ctx := context.Background()
	const ruling = "close S2 in the same change"
	r := handedOver(t, "S2")
	if _, err := r.svc.Finish(ctx, 1, backlog.Queued, ruling, false); err != nil {
		t.Fatal(err)
	}
	r.agent.outcome = laneEnds("done", "", "ok")
	if res := r.work(t); res.Status != backlog.Done {
		t.Fatalf("res = %+v", res)
	}
	if old := r.files.tickets["/wt/adv-1-1"]; strings.Contains(old, ruling) {
		t.Fatalf("the first ticket holds it:\n%s", old)
	}
	if tk := r.files.tickets["/wt/adv-1-2"]; !strings.Contains(tk, "## Maintainer ruling") || !strings.Contains(tk, "> "+ruling) {
		t.Fatalf("ticket =\n%s", tk)
	}
	if a := r.item(t, 1).Advisory; a.Ruling != "" || len(a.Accepted) != 0 || a.HandedHead != "" {
		t.Fatalf("advisory = %+v", a)
	}
	if _, err := r.svc.Finish(ctx, 1, backlog.Queued, "", true); err != nil {
		t.Fatal(err)
	}
	r.work(t)
	if tk := r.files.tickets["/wt/adv-1-3"]; tk == "" || strings.Contains(tk, "Maintainer ruling") || strings.Contains(tk, ruling) {
		t.Fatalf("ticket =\n%s", tk)
	}
}

// relatedPair has two advisories that share a weakness. The first is done.
func relatedPair(t *testing.T) *advRig {
	t.Helper()
	r := newAdvRig(t)
	r.init(t)
	b := adv(gB, "another list", "high", 5)
	r.src.list[0].CWEs, b.CWEs = []string{"CWE-863"}, []string{"CWE-863"}
	r.src.list = append(r.src.list, b)
	r.sync(t)
	if res := r.work(t); res.Status != backlog.Done || len(res.Related) != 0 {
		t.Fatalf("res = %+v", res)
	}
	return r
}

// What another advisory is about stays in the main checkout.
func TestRelatedAdvisoryStaysOutOfTheClone(t *testing.T) {
	r := relatedPair(t)
	res := r.work(t)
	if len(res.Related) != 1 || res.Related[0].Number != 1 || res.Related[0].GHSA != gA {
		t.Fatalf("related = %+v", res.Related)
	}
	if out := r.files.outs[gB].body; !strings.Contains(out, "adv-1 ("+gA+") shares CWE CWE-863") {
		t.Fatalf("out =\n%s", out)
	}
	written := map[string]string{"ticket": r.files.tickets["/wt/adv-2-1"], "prompt": r.agent.prompts[1],
		"pull request": r.fork.prs[1].Title + r.fork.prs[1].Body}
	for where, text := range written {
		if text == "" {
			t.Errorf("no %s", where)
		}
		for _, w := range []string{"adv-1", "CWE-863", titleA} {
			if strings.Contains(text, w) {
				t.Errorf("the %s names the other advisory (%q):\n%s", where, w, text)
			}
		}
		noSecret(t, where, text)
	}
	// A ruling writes the file again and keeps the line.
	if _, err := r.svc.Finish(context.Background(), 2, backlog.Human, "look", false); err != nil {
		t.Fatal(err)
	}
	if out := r.files.outs[gB].body; !strings.Contains(out, "shares CWE CWE-863") || !strings.Contains(out, "5 passes, 3 rows") {
		t.Fatalf("out after a ruling =\n%s", out)
	}
}

// A hand-over says how far the search went, what remains, and what breaks.
func TestHandOverOutputNamesWhatRemains(t *testing.T) {
	r := readyAdv(t)
	r.files.out += "\n## Breaking changes\nthe wildcard is refused\n"
	r.agent.outcome = laneWith(residualLane("S2"))
	res := r.work(t)
	if ids := residualIDs(res); !slices.Equal(ids, []string{"S2"}) {
		t.Fatalf("residuals = %v", ids)
	}
	out := r.files.outs[gA].body
	for _, w := range []string{"5 passes, 3 rows (fixed 1, safe 1, residual 1)", "- S2 (pattern) at b.go:9, group: a caller can still name any field through S2",
		"finish adv-1 --accept S2", "> the wildcard is refused", "https://a/" + gA} {
		if !strings.Contains(out, w) {
			t.Errorf("out lacks %q:\n%s", w, out)
		}
	}
}

func residualIDs(res LaneResult) []string {
	var ids []string
	for _, row := range res.Residuals {
		ids = append(ids, row.ID)
	}
	return ids
}

// A crashed accept that the next sync settles on changed files must not show
// them: the human reads only the text whose hashes are recorded.
func TestAcceptCrashKeepsTheHandedOverText(t *testing.T) {
	ctx := context.Background()
	other := func(l *backlog.LaneRun) {
		l.Surface = strings.Replace(l.Surface, "name any field", "read every table", 1)
	}
	for name, tc := range map[string]struct {
		change func(*advRig)
		want   string
	}{
		"surface.md": {func(r *advRig) { r.relane(other) }, "surface.md changed since"},
		"pr.md": {func(r *advRig) {
			r.relane(func(l *backlog.LaneRun) { l.PRBody = "## Open follow-ups\n- planted later\n" })
		}, "pr.md changed since"},
		"the commit too": {func(r *advRig) {
			r.relane(other)
			r.repo.work.Head = "head9"
		}, "the clone moved since"},
		"a refused surface.md": {func(r *advRig) {
			r.relane(func(l *backlog.LaneRun) { l.Surface, l.SurfaceErr = "", "surface.md is a link" })
		}, "surface.md changed since"},
	} {
		t.Run(name, func(t *testing.T) {
			r := handedOver(t, "S2")
			shown, before := r.files.outs[gA], r.item(t, 1).Advisory
			r.store.onSaved = func(st backlog.State) {
				if st.Items[0].Status == backlog.Running {
					panic(crash{"accepted"})
				}
			}
			crashes(t, func() { _, _ = r.svc.Accept(ctx, 1, []string{"S2"}, "x") })
			r.store.onSaved = nil
			tc.change(r)
			r.files.out = "## Tests\nanother text\n"
			r.sync(t)
			it := r.item(t, 1)
			if it.Status != backlog.Human || !strings.Contains(it.Note, tc.want) || !strings.Contains(it.Note, "queue it again") {
				t.Fatalf("item = %+v", it)
			}
			if got := r.files.outs[gA]; got != shown {
				t.Fatalf("the human would read another text than the recorded one:\n%s\npr: %s", got.body, got.pr)
			}
			if it.Advisory.HandedMap != before.HandedMap || it.Advisory.HandedPRBody != before.HandedPRBody || len(r.store.state().Findings) != 0 {
				t.Fatalf("advisory = %+v, findings %v", it.Advisory, r.store.state().Findings)
			}
			if len(r.warns) != 1 || !strings.Contains(r.warns[0], "output file") {
				t.Fatalf("warnings = %v", r.warns)
			}
			noPublication(t, r)
		})
	}
}

// The terminal shows no row of a changed map either.
func TestAcceptOfAChangedMapNamesNoRow(t *testing.T) {
	r := handedOver(t, "S2")
	it := r.item(t, 1)
	it.Status = backlog.Running
	it.Advisory.Accepted = []backlog.Acceptance{{Row: "S2", Lane: 1}}
	r.store.st.Items[0] = it
	lane := residualLane("S2", "S3")
	res, err := r.svc.settle(context.Background(), r.store.state().Settings, it, lane, "")
	if err != nil || res.Status != backlog.Human || len(res.Residuals) != 0 {
		t.Fatalf("res = %+v, %v", res, err)
	}
}
