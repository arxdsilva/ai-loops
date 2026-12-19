package backlog

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/arxdsilva/ai-loops/internal/domain/backlog"
)

const queueAgain = "`loops backlog --source advisories finish adv-1 --status queued`"

// refusals are the errors of a fork that exists and must not be used, and
// what the human is told about each. The first words are the ones that count:
// the summary cuts the rest.
func refusals(t *testing.T) map[string]struct {
	err   error
	first string
	then  string
} {
	t.Helper()
	name := "o/r-" + strings.ToLower(gA)
	_, public := backlog.NewFork("o/r", gA, name, "https://github.com/"+name+".git", false)
	_, owner := backlog.NewFork("o/r", gA, "evil/r-"+strings.ToLower(gA), "https://github.com/evil/r", true)
	_, base := backlog.NewFork("o/r", gA, "o/r", "https://github.com/o/r.git", true)
	const other = "check the fork named on the advisory's page and do not use it"
	return map[string]struct {
		err   error
		first string
		then  string
	}{
		"not private":   {public, "others can see its fork: check its visibility on GitHub now, push nothing to it", "once it is private, run " + queueAgain},
		"another owner": {owner, other, "once it is right, run " + queueAgain},
		"the base":      {base, other, "once it is right, run " + queueAgain},
	}
}

func checkRefused(t *testing.T, reason, first, then string) {
	t.Helper()
	for _, w := range []string{first, then, "the fork is refused"} {
		if !strings.Contains(reason, w) {
			t.Errorf("reason lacks %q: %s", w, reason)
		}
	}
	for _, w := range []string{"as a draft", "your login"} {
		if strings.Contains(reason, w) {
			t.Errorf("reason says %q of a fork that exists: %s", w, reason)
		}
	}
	noSecret(t, "reason", reason)
}

// A fork that exists and is refused may be a leak. The advice says so, and
// never that the fork is still to be made.
func TestAdvisoryRefusedForkAdvice(t *testing.T) {
	ctx := context.Background()
	for name, tc := range refusals(t) {
		for _, state := range []string{"triage", "draft"} {
			t.Run(name+" before the lane, "+state, func(t *testing.T) {
				r := newAdvRig(t)
				r.init(t)
				r.src.list[0].State = state
				r.sync(t)
				r.fork.fail["find"] = tc.err
				res := r.work(t)
				checkRefused(t, res.Reason, "no usable private fork, so no agent started: "+tc.first, tc.then)
				if res.Status != backlog.Human || len(r.agent.prompts) != 0 || len(r.writes()) != 0 {
					t.Fatalf("res = %+v, writes %v", res, r.writes())
				}
				if it, err := r.svc.Finish(ctx, 1, backlog.Queued, "", false); err != nil || it.Status != backlog.Queued {
					t.Errorf("the printed command fails: %+v, %v", it, err)
				}
			})
		}
		t.Run(name+" after a refused request", func(t *testing.T) {
			// GitHub refuses to make the fork because there is one: what is
			// wrong with that one matters, not the answer to the request.
			r := readyAdv(t)
			r.fork.fail["create"] = errors.New("HTTP 422")
			r.fork.hook = func(p string) {
				if p == "create:before" {
					r.fork.fail["find"] = tc.err
				}
			}
			res := r.work(t)
			checkRefused(t, res.Reason, tc.first, tc.then)
		})
		t.Run(name+" at publish", func(t *testing.T) {
			r := readyAdv(t)
			r.agent.outcome = func(string) (backlog.LaneRun, error) {
				r.fork.fail["find"] = tc.err
				return laneEnds("done", "", "ok")("")
			}
			res := r.work(t)
			checkRefused(t, res.Reason, "not published: "+tc.first, tc.then)
			if res.Status != backlog.Human || r.fork.pushes != 0 || len(r.fork.prs) != 0 {
				t.Fatalf("res = %+v, calls %v", res, r.forkCalls())
			}
			if out := r.files.outs[gA].body; !strings.Contains(out, tc.first) || !strings.Contains(out, queueAgain) {
				t.Fatalf("out = %s", out)
			}
		})
		t.Run(name+" in recovery", func(t *testing.T) {
			r := readyAdv(t)
			r.fork.hook = onceAt("push:after")
			crashes(t, func() { _, _ = r.svc.Work(ctx, 0) })
			r.log.reset()
			r.fork.fail["find"] = tc.err
			r.sync(t)
			it := r.item(t, 1)
			checkRefused(t, it.Note, "not published: "+tc.first, tc.then)
			if it.Status != backlog.Human || len(r.writes()) != 0 {
				t.Fatalf("item = %+v, writes %v", it, r.writes())
			}
		})
	}
	t.Run("attempts spent at publish", func(t *testing.T) {
		r := readyAdv(t)
		r.store.st.Items[0].Attempts = 1 // of 2
		r.agent.outcome = func(string) (backlog.LaneRun, error) {
			r.fork.zero = true
			return laneEnds("done", "", "ok")("")
		}
		if res := r.work(t); !strings.Contains(res.Reason, "do not use it") || !strings.Contains(res.Reason, "--status queued --force`") {
			t.Fatalf("reason = %s", res.Reason)
		}
	})
	t.Run("another fork than the lane's", func(t *testing.T) {
		r := readyAdv(t)
		r.fork.hook = onceAt("push:after")
		crashes(t, func() { _, _ = r.svc.Work(ctx, 0) })
		r.store.st.Items[0].Advisory.Pub.Fork = "o/r-other"
		r.sync(t)
		if it := r.item(t, 1); !strings.Contains(it.Note, "do not use it") || !strings.Contains(it.Note, "not the one this lane was cloned from") {
			t.Fatalf("note = %s", it.Note)
		}
	})
}

// A hand-off names the lane's clone once when there is one, and never when
// none was made.
func TestAdvisoryHandOffNamesTheClone(t *testing.T) {
	ctx := context.Background()
	const dir = "/wt/adv-1-"
	for name, tc := range map[string]struct {
		set   func(*advRig)
		lanes int
		clone string
	}{
		"no fork":         {func(r *advRig) { r.fork.fail["create"] = errors.New("HTTP 422") }, 1, ""},
		"no clone":        {func(r *advRig) { r.clones.err = errors.New("no space") }, 2, ""},
		"no branch":       {func(r *advRig) { r.repo.branch = errors.New("no space") }, 2, dir + "2"},
		"not neutral":     {func(r *advRig) { r.repo.work.Paths = []string{".loops/x"} }, 1, dir + "1"},
		"not pushed":      {func(r *advRig) { r.fork.fail["push"] = errors.New("HTTP 500") }, 1, dir + "1"},
		"the agent fails": {func(r *advRig) { r.agent.outcome = laneEnds("abandoned", "", "") }, 2, dir + "2"},
		// The lane broke its clone, marker and all: its work may still be
		// there, so the path stays.
		"a clone no longer known": {func(r *advRig) {
			r.agent.outcome = func(d string) (backlog.LaneRun, error) {
				delete(r.clones.present, d)
				r.repo.workErr = errors.New("not a clone")
				return laneEnds("done", "", "ok")("")
			}
		}, 1, dir + "1"},
	} {
		t.Run(name, func(t *testing.T) {
			r := readyAdv(t)
			tc.set(r)
			var res LaneResult
			for range tc.lanes {
				res = r.work(t)
			}
			if res.Status != backlog.Human || res.Item.Worktree != tc.clone || r.item(t, 1).Worktree != tc.clone {
				t.Fatalf("clone = %q, want %q: %+v", res.Item.Worktree, tc.clone, res)
			}
			sum, err := r.svc.Summary(ctx)
			if err != nil {
				t.Fatal(err)
			}
			board, err := r.svc.Board(ctx)
			if err != nil {
				t.Fatal(err)
			}
			out := r.files.outs[gA].body
			if tc.clone == "" {
				for what, text := range map[string]string{"reason": res.Reason, "out": out, "summary": strings.Join(sum, "\n"), "board": fmt.Sprint(board.Recent)} {
					if strings.Contains(text, dir) {
						t.Errorf("%s names a clone that was never made:\n%s", what, text)
					}
				}
			}
			if n := strings.Count(out, tc.clone); tc.clone != "" && n > 1 {
				t.Errorf("out names the clone %d times:\n%s", n, out)
			}
			if name == "not neutral" && !strings.Contains(out, "Where: clone "+tc.clone+", branch") {
				t.Errorf("out = %s", out)
			}
		})
	}
	t.Run("crashed before the clone", func(t *testing.T) {
		r := readyAdv(t)
		r.store.st.Items[0].Attempts = 1 // of 2
		r.clones.hook = onceAt("clone:before")
		crashes(t, func() { _, _ = r.svc.Work(ctx, 0) })
		r.sync(t)
		if it := r.item(t, 1); it.Status != backlog.Human || it.Worktree != "" || strings.Contains(r.files.outs[gA].body, dir) {
			t.Fatalf("item = %+v, out %s", it, r.files.outs[gA].body)
		}
	})
}

func TestAdvisoryClearSeverity(t *testing.T) {
	ctx := context.Background()
	r := newAdvRig(t)
	r.init(t)
	for _, tc := range []struct {
		give []string
		want int
	}{{[]string{"high"}, 1}, {nil, 1}, {[]string{}, 0}} {
		set, err := r.svc.Init(ctx, AdvisoryInit{Advisories: backlog.AdvisorySettings{Severities: tc.give}})
		if err != nil || len(set.Advisories.Severities) != tc.want {
			t.Fatalf("init %v = %v, %v", tc.give, set.Advisories, err)
		}
	}
	if _, err := r.svc.Init(ctx, AdvisoryInit{Advisories: backlog.AdvisorySettings{States: []string{"none"}}}); err == nil {
		t.Fatal("--states none was accepted")
	}
}
