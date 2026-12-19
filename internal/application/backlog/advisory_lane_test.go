package backlog

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/arxdsilva/ai-loops/internal/domain/backlog"
	"github.com/arxdsilva/ai-loops/internal/domain/run"
)

func TestAdvisoryPublishOrder(t *testing.T) {
	r := readyAdv(t)
	var started backlog.Publication
	r.agent.outcome = func(string) (backlog.LaneRun, error) {
		r.log.add("agent")
		started = r.item(t, 1).Advisory.Pub
		return laneEnds("done", "", "Field access is now enforced.")("")
	}
	res := r.work(t)
	it := r.item(t, 1)
	if res.Status != backlog.Done || !res.Claimed || res.Item.PR != "https://fork/pull/1" || it.Status != backlog.Done || it.RunDir != "/run" {
		t.Fatalf("res = %+v, item = %+v", res, it)
	}
	got := r.log.with("ignored:", "find@", "create@", "clone:", "files.ticket", "branch:", "agent", "push@", "findpr@", "openpr@", "files.out")
	want := []string{
		"ignored::.loops/advisories/state.json,.loops/advisories/out/x.md,.loops/advisories/findings/x.md,.loops/advisories/logs/x.log,.loops/advisories/lanes/x.lock,.loops/advisories/env/x,.loops/runs/x",
		"find@forking", "create@forking", "find@forking",
		"clone:/wt/adv-1-1", "files.ticket", "ignored:/wt/adv-1-1:.loops/advisory/ticket.md,.loops/runs/x",
		"branch:/wt/adv-1-1:loops/hardening-1-1",
		"agent",
		"find@", "push@pushing", "findpr@opening", "openpr@opening", "files.out",
	}
	if !slices.Equal(got, want) {
		t.Fatalf("calls =\n%s", strings.Join(got, "\n"))
	}
	fk := "o/r-" + strings.ToLower(gA)
	if !slices.Equal(r.clones.forks, []string{fk + " o/r main"}) {
		t.Fatalf("cloned %v", r.clones.forks)
	}
	// The base commit was saved before the agent ran, and judged from.
	if started != (backlog.Publication{Base: "base0", Branch: "loops/hardening-1-1", Fork: fk}) || r.repo.bases[0] != "base0" {
		t.Fatalf("saved before the agent = %+v, judged from %v", started, r.repo.bases)
	}
	if r.fork.branches["loops/hardening-1-1"] != "head1" {
		t.Fatalf("pushed = %v", r.fork.branches)
	}
	if pr := r.fork.prs[0]; pr != (ForkPR{Title: "fix(security): enforce field ACL on select", Body: "Field access is now enforced.", Head: "loops/hardening-1-1", Base: "main"}) {
		t.Fatalf("pr = %+v", pr)
	}
	if pub := it.Advisory.Pub; pub != (backlog.Publication{Base: "base0", Branch: "loops/hardening-1-1", Head: "head1", Fork: fk}) {
		t.Fatalf("publication = %+v", pub)
	}
	if r.store.LaneHeld(1) {
		t.Fatal("lane lock not released")
	}

	// With the fork and the pull request already there, nothing is created.
	r = readyAdv(t)
	r.fork.forks[gA] = true
	r.fork.prs = []ForkPR{{Head: "loops/hardening-1-1"}}
	if res = r.work(t); res.Status != backlog.Done || res.Item.PR != "https://fork/pull/1" {
		t.Fatalf("res = %+v", res)
	}
	if got := r.forkCalls(); !slices.Equal(got, []string{"find@forking", "find@", "push@pushing", "findpr@opening"}) {
		t.Fatalf("calls = %v", got)
	}
}

func TestAdvisoryPrompt(t *testing.T) {
	r := readyAdv(t)
	r.work(t)
	if tk := r.files.tickets["/wt/adv-1-1"]; !strings.Contains(tk, "# Hardening 1") || !strings.Contains(tk, "> "+vectorA) || strings.Contains(tk, gA) {
		t.Fatalf("ticket =\n%s", tk)
	}
	p := r.agent.prompts[0]
	noSecret(t, "prompt", p)
	for _, w := range []string{"/loops:work", "--max-agents 6", "Backlog lane: yes", "Private lane: yes", `"hardening 1"`,
		"loops ticket fetch --source text --body-file /wt/adv-1-1/.loops/advisory/ticket.md", "loops/hardening-1-1",
		"/wt/adv-1-1/.loops/advisory/out.md", "## Tests", "## Vectors", "## Reporter draft", "loops run ask none", "--topic needs-human", "--name finding",
		"advisory run", "specs/ADVISORY.md", "loops run triage --advisory", "the same guarantee or the same root cause", "another kind of vulnerability", "## Breaking changes"} {
		if !strings.Contains(p, w) {
			t.Errorf("prompt lacks %q:\n%s", w, p)
		}
	}
}

// A residual is asked about last: what a later acceptance publishes must be
// finished before the run ends.
func TestAdvisoryPromptResidualOrder(t *testing.T) {
	r := readyAdv(t)
	r.work(t)
	var line string
	for l := range strings.SplitSeq(r.agent.prompts[0], "\n") {
		if strings.Contains(l, "residual:") {
			line = l
		}
	}
	at := 0
	for _, w := range []string{"gate", "attack", "commit", "pr.md", "out.md", "--topic needs-human", `"residual: `, "--outcome abandoned"} {
		i := strings.Index(line[at:], w)
		if i < 0 {
			t.Fatalf("%q is missing or comes too early in: %s", w, line)
		}
		at += i + len(w)
	}
	if !strings.Contains(line, "never accept") {
		t.Errorf("the lane is not told to leave the decision: %s", line)
	}
}

func TestAdvisoryWorkEmptyAndUnknown(t *testing.T) {
	r := readyAdv(t)
	if res, err := r.svc.Work(context.Background(), 7); err == nil || !strings.Contains(err.Error(), "adv-7") || res.Claimed {
		t.Fatalf("unknown advisory: %+v, %v", res, err)
	}
	r.work(t)
	if res := r.work(t); !res.Empty || res.Claimed {
		t.Fatalf("empty = %+v", res)
	}
}

// Without a usable private fork nothing is cloned and no agent starts: the
// advisory goes to the human at once.
func TestAdvisoryNoForkNoLane(t *testing.T) {
	denied := errors.New("gh api repos/o/r/security-advisories/" + gA + "/forks: HTTP 403")
	for name, tc := range map[string]struct {
		set  func(*advRig)
		want string
	}{
		"find fails":   {func(r *advRig) { r.fork.fail["find"] = denied }, "HTTP 403"},
		"create fails": {func(r *advRig) { r.fork.fail["create"] = denied }, "HTTP 403"},
		"never ready":  {func(r *advRig) { r.fork.readyAt = r.clock.Now().Add(time.Hour) }, "5m"},
		"zero fork":    {func(r *advRig) { r.fork.zero = true }, "has no name or no URL"},
		"ghost fork":   {func(r *advRig) { r.fork.ghost = true }, "may still be on its way"},
		"zero fork after the request": {func(r *advRig) {
			r.fork.hook = func(p string) {
				if p == "create:after" {
					r.fork.mu.Lock()
					r.fork.zero = true
					r.fork.mu.Unlock()
				}
			}
		}, "has no name or no URL"},
	} {
		t.Run(name, func(t *testing.T) {
			r := readyAdv(t)
			tc.set(r)
			start := r.clock.Now()
			res := r.work(t)
			if res.Status != backlog.Human || res.Item.Attempts != 1 || !strings.Contains(res.Reason, tc.want) || !strings.Contains(res.Reason, "no agent started") {
				t.Fatalf("res = %+v", res)
			}
			noSecret(t, "reason", res.Reason)
			if len(r.agent.prompts) != 0 || len(r.log.with("clone:", "branch:", "files.ticket", "push@")) != 0 {
				t.Fatalf("a lane started: %v", r.log.all())
			}
			if r.files.outs[gA].body == "" || r.store.LaneHeld(1) {
				t.Fatalf("out = %+v", r.files.outs)
			}
			if waited := r.clock.Now().Sub(start); name == "never ready" && (waited < forkWait || waited > forkWait+forkPoll) {
				t.Fatalf("waited %s", waited)
			}
		})
	}
	t.Run("created meanwhile", func(t *testing.T) {
		// Another process made the fork between the look and the request:
		// its refusal is resolved by looking again.
		r := readyAdv(t)
		r.fork.hook = func(p string) {
			if p == "create:before" {
				r.fork.mu.Lock()
				r.fork.forks[gA] = true
				r.fork.mu.Unlock()
			}
		}
		if res := r.work(t); res.Status != backlog.Done || r.fork.creates != 0 {
			t.Fatalf("res = %+v, creates %d", res, r.fork.creates)
		}
	})
	t.Run("stopped while waiting", func(t *testing.T) {
		// A stop says nothing about the fork, so the lane may be tried again.
		r := readyAdv(t)
		r.fork.readyAt = r.clock.Now().Add(time.Hour)
		ctx, cancel := context.WithCancel(context.Background())
		defer cancel()
		r.fork.hook = func(p string) {
			if p == "create:after" {
				cancel()
			}
		}
		res, err := r.svc.Work(ctx, 0)
		if err != nil || res.Status != backlog.Queued || !strings.Contains(res.Reason, "lane stopped") || len(r.agent.prompts) != 0 {
			t.Fatalf("res = %+v, %v", res, err)
		}
	})
}

// The hand-off says what the human can do, not only what GitHub answered.
func TestAdvisoryNoForkAdvice(t *testing.T) {
	const again = "`loops backlog --source advisories finish adv-1 --status queued`"
	denied := func(r *advRig) {
		r.fork.fail["create"] = errors.New("gh api repos/o/r/security-advisories/" + gA + "/forks: HTTP 403 " + strings.Repeat("x", 200))
	}
	for name, tc := range map[string]struct {
		state string
		set   func(*advRig)
		want  []string
		not   string
	}{
		"triage":  {"triage", denied, []string{"accept the report as a draft on GitHub", again, "HTTP 403"}, "your login"},
		"draft":   {"draft", denied, []string{"check that your login may create the fork", again, "HTTP 403"}, "as a draft"},
		"timeout": {"triage", func(r *advRig) { r.fork.readyAt = r.clock.Now().Add(time.Hour) }, []string{"may still be on its way", "later", again, "5m"}, "as a draft"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newAdvRig(t)
			r.init(t)
			r.src.list[0].State = tc.state
			r.sync(t)
			tc.set(r)
			res := r.work(t)
			for _, w := range tc.want {
				if !strings.Contains(res.Reason, w) {
					t.Errorf("reason lacks %q: %s", w, res.Reason)
				}
			}
			if strings.Contains(res.Reason, tc.not) {
				t.Errorf("reason holds %q: %s", tc.not, res.Reason)
			}
			noSecret(t, "reason", res.Reason)
			// The output file cuts a long reason: the advice must survive.
			if it := r.item(t, 1); it.Note != res.Reason || !strings.Contains(r.files.outs[gA].body, again) {
				t.Errorf("note = %s\nout = %s", it.Note, r.files.outs[gA].body)
			}
			// The command works as printed.
			if it, err := r.svc.Finish(context.Background(), 1, backlog.Queued, "", false); err != nil || it.Status != backlog.Queued {
				t.Errorf("finish = %+v, %v", it, err)
			}
		})
	}
	t.Run("attempts spent", func(t *testing.T) {
		r := readyAdv(t)
		denied(r)
		r.store.st.Items[0].Attempts = 1 // of 2
		if res := r.work(t); !strings.Contains(res.Reason, "--status queued --force`") {
			t.Fatalf("reason = %s", res.Reason)
		}
	})
}

func TestAdvisoryFailsBeforeTheAgent(t *testing.T) {
	failSave := func(bad func(backlog.Publication) bool) func(*advRig) {
		return func(r *advRig) {
			r.store.onSave = func(st backlog.State) error {
				if it := st.Items[0]; it.Status == backlog.Running && bad(it.Advisory.Pub) {
					return errors.New("no space")
				}
				return nil
			}
		}
	}
	for name, breakIt := range map[string]func(*advRig){
		"clone":       func(r *advRig) { r.clones.err = errors.New("clone o/r-" + strings.ToLower(gA) + ": no space") },
		"ticket":      func(r *advRig) { r.files.ticketErr = errors.New("no space") },
		"ignored":     func(r *advRig) { r.repo.ignored = func(dir string, _ []string) (bool, error) { return dir == "", nil } },
		"branch":      func(r *advRig) { r.repo.branch = errors.New("no space") },
		"stage save":  failSave(func(p backlog.Publication) bool { return p.Stage == backlog.StageForking }),
		"branch save": failSave(func(p backlog.Publication) bool { return p.Base != "" }),
	} {
		t.Run(name, func(t *testing.T) {
			r := readyAdv(t)
			breakIt(r)
			res := r.work(t)
			if res.Status != backlog.Queued || res.Reason == "" || res.Item.Attempts != 1 {
				t.Fatalf("first = %+v", res)
			}
			noSecret(t, "reason", res.Reason)
			if res = r.work(t); res.Status != backlog.Human || r.files.outs[gA].body == "" {
				t.Fatalf("second = %+v", res)
			}
			if len(r.agent.prompts) != 0 || len(r.log.with("push@", "openpr@")) != 0 {
				t.Fatalf("the agent ran %d times, or published: %v", len(r.agent.prompts), r.writes())
			}
			if name == "stage save" && len(r.writes()) != 0 {
				t.Fatalf("a fork was asked for without saying so in the state: %v", r.writes())
			}
		})
	}
}

func TestAdvisoryPublishTimeout(t *testing.T) {
	for _, stop := range []bool{false, true} {
		t.Run(fmt.Sprintf("lane stopped %v", stop), func(t *testing.T) {
			r := readyAdv(t)
			r.fork.readyAt = r.clock.Now().Add(3 * time.Minute)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if stop {
				r.agent.outcome = func(string) (backlog.LaneRun, error) {
					cancel()
					return laneEnds("done", "", "ok")("")
				}
			}
			res, err := r.svc.Work(ctx, 0)
			if err != nil || res.Status != backlog.Done || res.Item.PR == "" || len(r.fork.prs) != 1 {
				t.Fatalf("res = %+v, %v", res, err)
			}
			if len(r.fork.deadlines) < 20 {
				t.Fatalf("only %d fork calls", len(r.fork.deadlines))
			}
			for i, d := range r.fork.deadlines {
				if d <= forkWait {
					t.Fatalf("call %d had %s left, not more than the %s poll", i, d, forkWait)
				}
			}
		})
	}
}

func TestAdvisoryPublishErrors(t *testing.T) {
	for _, call := range []string{"find", "push", "findpr", "openpr"} {
		t.Run(call, func(t *testing.T) {
			r := readyAdv(t)
			r.agent.outcome = func(string) (backlog.LaneRun, error) {
				r.fork.fail[call] = errors.New("gh api repos/o/r-" + strings.ToLower(gA) + ": HTTP 403")
				return laneEnds("done", "", "ok")("")
			}
			res := r.work(t)
			if res.Status != backlog.Human || !strings.Contains(res.Reason, "HTTP 403") || !strings.Contains(res.Reason, "/wt/adv-1-1") || res.Item.PR != "" {
				t.Fatalf("res = %+v", res)
			}
			noSecret(t, "reason", res.Reason)
			if got := r.forkCalls(); !strings.HasPrefix(got[len(got)-1], call+"@") {
				t.Fatalf("it went on after the error: %v", got)
			}
			if !strings.Contains(r.files.outs[gA].body, "clone /wt/adv-1-1, branch loops/hardening-1-1") {
				t.Fatalf("out = %s", r.files.outs[gA].body)
			}
		})
	}
	t.Run("no pull request URL", func(t *testing.T) {
		r := readyAdv(t)
		r.fork.noURL = true
		if res := r.work(t); res.Status != backlog.Human {
			t.Fatalf("res = %+v", res)
		}
	})
	t.Run("zero fork", func(t *testing.T) {
		r := readyAdv(t)
		r.agent.outcome = func(string) (backlog.LaneRun, error) {
			r.fork.zero = true
			return laneEnds("done", "", "ok")("")
		}
		if res := r.work(t); res.Status != backlog.Human || !strings.Contains(res.Reason, "has no name or no URL") || r.fork.pushes != 0 || len(r.fork.prs) != 0 {
			t.Fatalf("res = %+v, calls %v", res, r.forkCalls())
		}
	})
	t.Run("fork gone", func(t *testing.T) {
		r := readyAdv(t)
		r.agent.outcome = func(string) (backlog.LaneRun, error) {
			delete(r.fork.forks, gA)
			return laneEnds("done", "", "ok")("")
		}
		if res := r.work(t); res.Status != backlog.Human || r.fork.creates != 1 || r.fork.pushes != 0 {
			t.Fatalf("res = %+v, creates %d", res, r.fork.creates)
		}
	})
	t.Run("stage not saved", func(t *testing.T) {
		// No remote write happens unless the state says it may have.
		for _, stage := range []backlog.Stage{backlog.StagePushing, backlog.StageOpening} {
			r := readyAdv(t)
			r.store.onSave = func(st backlog.State) error {
				if it := st.Items[0]; it.Status == backlog.Running && it.Advisory.Pub.Stage == stage {
					return errors.New("no space")
				}
				return nil
			}
			if res := r.work(t); res.Status != backlog.Human || len(r.fork.prs) != 0 || (stage == backlog.StagePushing && r.fork.pushes != 0) {
				t.Fatalf("%s: res = %+v, calls %v", stage, res, r.forkCalls())
			}
		}
	})
	t.Run("the outcome cannot be saved", func(t *testing.T) {
		r := readyAdv(t)
		r.store.onSave = func(st backlog.State) error {
			if st.Items[0].Status == backlog.Done {
				return errors.New("no space")
			}
			return nil
		}
		res, err := r.svc.Work(context.Background(), 0)
		if err == nil || !res.Claimed || !strings.Contains(err.Error(), "adv-1") || r.item(t, 1).Status != backlog.Running {
			t.Fatalf("res = %+v, %v", res, err)
		}
		r.store.onSave = nil
		if got := r.sync(t); got.Recovered != 1 || r.item(t, 1).Status != backlog.Done || len(r.fork.prs) != 1 {
			t.Fatalf("recovered = %+v", got)
		}
	})
}

func TestAdvisoryLeakStopsBeforeRemote(t *testing.T) {
	msg := func(m string) func(*advRig) {
		return func(r *advRig) {
			r.repo.work.Commits = append(slices.Clone(r.repo.work.Commits), backlog.Commit{SHA: "c3", Message: m})
		}
	}
	body := func(b string) func(*advRig) {
		return func(r *advRig) { r.agent.outcome = laneEnds("done", "", b) }
	}
	path := func(ps ...string) func(*advRig) {
		return func(r *advRig) { r.repo.work.Paths = append(slices.Clone(r.repo.work.Paths), ps...) }
	}
	for name, tc := range map[string]struct {
		set  func(*advRig)
		want string
	}{
		"id in a later commit":  {msg("test: see " + strings.ToLower(gA)), "commit c3"},
		"title in a commit":     {msg("fix: FORGED header skips the  field list"), "commit c3"},
		"vector in a commit":    {msg("test: " + strings.ToUpper(vectorA)), "commit c3"},
		"title in the PR title": {func(r *advRig) { r.repo.work.Commits = []backlog.Commit{{SHA: "c1", Message: titleA}} }, "PR title"},
		"id in pr.md":           {body("Fixes " + gA), "PR body"},
		"vector in pr.md":       {body("refuses " + vectorA), "PR body"},
		"id in a path":          {path("docs/" + gA + ".md"), "path 3"},
		// Paths holds every path a commit touched, removed later or not.
		"removed private path":   {path(".loops/advisory/ticket.md"), "path 3 (private path)"},
		"committed init config":  {path(".loops/config.json"), "path 3 (private path)"},
		"an uncommitted file":    {func(r *advRig) { r.repo.work.Dirty = []string{"left.txt"} }, "left.txt"},
		"many uncommitted files": {func(r *advRig) { r.repo.work.Dirty = strings.Split("a b c d e f g h i j k l", " ") }, "a, b, c, d, e, f, g, h, i, j, +2 more"},
		"an unreadable branch":   {func(r *advRig) { r.repo.workErr = errors.New("not on branch") }, "not on branch"},
	} {
		t.Run(name, func(t *testing.T) {
			r := readyAdv(t)
			tc.set(r)
			inner := r.agent.outcome
			r.agent.outcome = func(dir string) (backlog.LaneRun, error) { r.log.reset(); return inner(dir) }
			res := r.work(t)
			if res.Status != backlog.Human || !strings.Contains(res.Reason, tc.want) || !strings.Contains(res.Reason, "/wt/adv-1-1") {
				t.Fatalf("res = %+v", res)
			}
			noSecret(t, "reason", res.Reason)
			if c := r.forkCalls(); len(c) != 0 {
				t.Fatalf("forge calls after the agent: %v", c)
			}
			if it := r.item(t, 1); it.Worktree != "/wt/adv-1-1" || it.Attempts != 1 || !strings.Contains(r.files.outs[gA].body, "/wt/adv-1-1") {
				t.Fatalf("item = %+v, out %s", it, r.files.outs[gA].body)
			}
		})
	}
}

func TestAdvisoryLaneOutcomes(t *testing.T) {
	human := run.Event{Kind: run.KindDecision, Name: "needs-human", Note: "which fields are public?"}
	for name, tc := range map[string]struct {
		lane backlog.LaneRun
		want backlog.Status
		text string
	}{
		"needs a human": {backlog.LaneRun{Dir: "/run", Events: events("abandoned", "", human)}, backlog.Human, "which fields are public?"},
		"a pr event":    {backlog.LaneRun{Dir: "/run", Events: events("done", "https://pr/1")}, backlog.Human, "pr event"},
		"abandoned":     {backlog.LaneRun{Dir: "/run", Events: events("abandoned", "")}, backlog.Queued, "abandoned"},
		"no run":        {backlog.LaneRun{}, backlog.Queued, "no loops run started (agent: exit 1)"},
	} {
		t.Run(name, func(t *testing.T) {
			r := readyAdv(t)
			r.agent.outcome = func(string) (backlog.LaneRun, error) { return tc.lane, errors.New("exit 1") }
			res := r.work(t)
			if res.Status != tc.want || !strings.Contains(res.Reason, tc.text) || r.fork.pushes != 0 {
				t.Fatalf("res = %+v, calls %v", res, r.forkCalls())
			}
		})
	}
	t.Run("no commit", func(t *testing.T) {
		r := readyAdv(t)
		r.repo.work = backlog.BranchWork{Head: "base0", Dirty: []string{"x"}}
		if res := r.work(t); res.Status != backlog.Queued || r.fork.pushes != 0 {
			t.Fatalf("res = %+v", res)
		}
	})
	t.Run("an unreadable run stays running", func(t *testing.T) {
		r := readyAdv(t)
		r.lanes.failLatest = errors.New("half a line in " + gA)
		res, err := r.svc.Work(context.Background(), 0)
		if err == nil || !res.Claimed || !strings.Contains(err.Error(), "adv-1") || r.item(t, 1).Status != backlog.Running || r.store.LaneHeld(1) {
			t.Fatalf("res = %+v, %v", res, err)
		}
		noSecret(t, "error", err.Error())
		r.lanes.failLatest = nil
		if got := r.sync(t); got.Recovered != 1 || r.item(t, 1).Status != backlog.Done {
			t.Fatalf("recovered = %+v", got)
		}
	})
	t.Run("a new lane starts afresh", func(t *testing.T) {
		r := readyAdv(t)
		r.fork.fail["push"] = errors.New("HTTP 500")
		r.work(t)
		delete(r.fork.fail, "push")
		if _, err := r.svc.Finish(context.Background(), 1, backlog.Queued, "", true); err != nil {
			t.Fatal(err)
		}
		r.repo.work.Head = "head2"
		if res := r.work(t); res.Status != backlog.Done || r.fork.branches["loops/hardening-1-2"] != "head2" || r.fork.creates != 1 {
			t.Fatalf("res = %+v, branches %v", res, r.fork.branches)
		}
	})
	t.Run("an earlier lane's pull request is not this one's", func(t *testing.T) {
		r := readyAdv(t)
		r.work(t)
		if _, err := r.svc.Finish(context.Background(), 1, backlog.Queued, "", false); err != nil {
			t.Fatal(err)
		}
		r.repo.work.Dirty = []string{"left.txt"}
		if res := r.work(t); res.Status != backlog.Human || res.Item.PR != "" || len(res.Item.LanePRs) != 1 {
			t.Fatalf("item = %+v", res.Item)
		}
	})
}

type crash struct{ at string }

// crashes runs fn, which must die at the planted crash: nothing after it
// runs, and the dead process holds no lane lock.
func crashes(t *testing.T, fn func()) {
	t.Helper()
	defer func() {
		if _, ok := recover().(crash); !ok {
			t.Fatal("fn did not crash")
		}
	}()
	fn()
}

// onceAt panics the first time it sees at.
func onceAt(at string) func(string) {
	armed := true
	return func(p string) {
		if armed && p == at {
			armed = false
			panic(crash{at})
		}
	}
}

func TestAdvisoryRecovery(t *testing.T) {
	ctx := context.Background()
	saved := func(stage backlog.Stage) func(*advRig) {
		return func(r *advRig) {
			hook := onceAt(string(stage))
			r.store.onSaved = func(st backlog.State) {
				if it := st.Items[0]; it.Status == backlog.Running {
					hook(string(it.Advisory.Pub.Stage))
				}
			}
		}
	}
	write := func(at string) func(*advRig) { return func(r *advRig) { r.fork.hook = onceAt(at) } }
	for name, tc := range map[string]struct {
		plant func(*advRig)
		lanes int // the lane that ends done: 2 when the first never ran its agent
	}{
		"forking saved": {saved(backlog.StageForking), 2},
		"fork created":  {write("create:after"), 2},
		"cloning":       {func(r *advRig) { r.clones.hook = onceAt("clone:before") }, 2},
		"cloned":        {func(r *advRig) { r.clones.hook = onceAt("clone:after") }, 2},
		"pushing saved": {saved(backlog.StagePushing), 1},
		"pushed":        {write("push:after"), 1},
		"opening saved": {saved(backlog.StageOpening), 1},
		"opened":        {write("openpr:after"), 1},
		"outcome unsaved": {func(r *advRig) {
			hook := onceAt(string(backlog.Done))
			r.store.onSave = func(st backlog.State) error { hook(string(st.Items[0].Status)); return nil }
		}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			r := readyAdv(t)
			tc.plant(r)
			crashes(t, func() { _, _ = r.svc.Work(ctx, 0) })
			if it := r.item(t, 1); it.Status != backlog.Running {
				t.Fatalf("after the crash = %+v", it)
			}
			if res := r.sync(t); res.Recovered != 1 {
				t.Fatalf("sync = %+v", res)
			}
			if tc.lanes == 2 {
				if it := r.item(t, 1); it.Status != backlog.Queued || it.Attempts != 1 || len(r.agent.prompts) != 0 {
					t.Fatalf("not queued again: %+v", it)
				}
				r.work(t)
				if got := r.log.with("clone:"); got[len(got)-1] != "clone:/wt/adv-1-2" {
					t.Fatalf("the dead lane's clone was reused: %v", got)
				}
			}
			it := r.item(t, 1)
			branch := fmt.Sprintf("loops/hardening-1-%d", tc.lanes)
			if it.Status != backlog.Done || it.PR != "https://fork/pull/1" || r.fork.creates != 1 || len(r.fork.prs) != 1 || r.fork.branches[branch] != "head1" || len(r.fork.branches) != 1 {
				t.Fatalf("item = %+v, forks %d, prs %d, branches %v", it, r.fork.creates, len(r.fork.prs), r.fork.branches)
			}
			if r.files.outs[gA].body == "" || len(r.agent.prompts) != 1 {
				t.Fatalf("out %q, agent ran %d times", r.files.outs[gA].body, len(r.agent.prompts))
			}
			// A second sync has nothing left to do.
			r.log.reset()
			if res := r.sync(t); res.Recovered != 0 || len(r.forkCalls()) != 0 {
				t.Fatalf("second sync = %+v, %v", res, r.forkCalls())
			}
		})
	}

	// crashed is a lane that died once its branch was pushed.
	crashed := func(t *testing.T) *advRig {
		r := readyAdv(t)
		write("push:after")(r)
		crashes(t, func() { _, _ = r.svc.Work(ctx, 0) })
		r.log.reset()
		return r
	}
	for name, change := range map[string]func(*advRig){
		"the head moved":    func(r *advRig) { r.repo.work.Head = "head9" },
		"commits are gone":  func(r *advRig) { r.repo.work = backlog.BranchWork{Head: "base0"} },
		"branch unreadable": func(r *advRig) { r.repo.workErr = errors.New("no clone") },
		"the run changed": func(r *advRig) {
			r.lanes.runs["/wt/adv-1-1"] = backlog.LaneRun{Dir: "/run", Events: events("abandoned", "")}
		},
		"the run is gone": func(r *advRig) { r.lanes.runs["/wt/adv-1-1"] = backlog.LaneRun{} },
		"a leak appeared": func(r *advRig) { r.repo.work.Paths = []string{".loops/x"} },
		"a zero fork":     func(r *advRig) { r.fork.zero = true },
		// Even a state that recorded no fork name matches no zero fork.
		"a zero fork and no name": func(r *advRig) {
			r.fork.zero = true
			r.store.st.Items[0].Advisory.Pub.Fork = ""
		},
		"another fork": func(r *advRig) { r.store.st.Items[0].Advisory.Pub.Fork = "o/r-other" },
	} {
		t.Run(name, func(t *testing.T) {
			r := crashed(t)
			change(r)
			r.sync(t)
			if it := r.item(t, 1); it.Status != backlog.Human || it.Note == "" || len(r.writes()) != 0 {
				t.Fatalf("item = %+v, writes %v", it, r.writes())
			}
		})
	}
	t.Run("a live lane is left alone", func(t *testing.T) {
		r := crashed(t)
		r.store.held[1] = true
		if res := r.sync(t); res.Recovered != 0 || r.item(t, 1).Status != backlog.Running {
			t.Fatalf("sync = %+v", res)
		}
	})
	t.Run("a stopped sync recovers no further lane", func(t *testing.T) {
		r := newAdvRig(t)
		r.init(t)
		mixed(r)
		r.sync(t)
		for i := range 2 {
			r.fork.hook = onceAt("push:after")
			crashes(t, func() { _, _ = r.svc.Work(ctx, i+1) })
		}
		// The stop comes while the first lane is settled: that one is
		// finished, and the second is left for the next sync.
		stopped, cancel := context.WithCancel(ctx)
		r.fork.hook = func(string) { cancel() }
		if _, err := r.svc.Sync(stopped, false); !errors.Is(err, context.Canceled) {
			t.Fatalf("err = %v", err)
		}
		if a, b := r.item(t, 1), r.item(t, 2); a.Status != backlog.Done || b.Status != backlog.Running {
			t.Fatalf("items = %s, %s", a.Status, b.Status)
		}
	})
}

// The branch may move between the check and the push, when a process the
// agent left behind still commits: the checked commit is the only one that
// may be pushed, and then only while it is still the branch.
func TestAdvisoryMovedHeadIsNotPushed(t *testing.T) {
	r := readyAdv(t)
	r.repo.onWork = func(call int, w *backlog.BranchWork) {
		if call > 1 {
			w.Head = "head9"
		}
	}
	if res := r.work(t); res.Status != backlog.Human || !strings.Contains(res.Reason, "moved") || r.fork.pushes != 0 || len(r.fork.prs) != 0 {
		t.Fatalf("res = %+v, calls %v", res, r.forkCalls())
	}
}

func TestAdvisoryFindingsLocal(t *testing.T) {
	ctx := context.Background()
	r := readyAdv(t)
	r.lanes.refs["f.md"] = "details"
	r.agent.outcome = func(string) (backlog.LaneRun, error) {
		return laneRun(laneMap, "done", "", "Enforced.\n\n## Open follow-ups\n- weak default\n- second one\n",
			run.Event{Kind: run.KindNote, Name: "finding", Note: "weak default", Ref: "f.md"}), nil
	}
	r.files.findErr = errors.New("write /findings/" + gA + ".md: no space")
	if res := r.work(t); res.Status != backlog.Done || len(res.Findings) != 0 || len(r.store.state().Pending) != 2 {
		t.Fatalf("res = %+v, pending %v", res, r.store.state().Pending)
	}
	if len(r.warns) != 2 {
		t.Fatalf("warnings = %v", r.warns)
	}
	for _, w := range r.warns {
		noSecret(t, "warning", w)
		if strings.Contains(w, "weak default") || strings.Contains(w, "second one") || !strings.Contains(w, "adv-1") {
			t.Errorf("warning = %s", w)
		}
	}
	r.files.findErr = nil
	r.sync(t)
	r.sync(t)
	got := r.files.findings[gA]
	if len(got) != 2 || !strings.HasPrefix(got[0], "weak default\n") || !strings.Contains(got[0], "details") || !strings.Contains(got[0], "adv-1") || len(r.store.state().Pending) != 0 {
		t.Fatalf("findings = %q, pending %v", got, r.store.state().Pending)
	}
	if rep, err := r.svc.Status(ctx); err != nil || rep.Findings != 2 {
		t.Fatalf("status = %+v, %v", rep, err)
	}

	// A save that fails after the file was written files it once all the same.
	r = readyAdv(t)
	r.agent.outcome = laneEnds("done", "", "## Open follow-ups\n- weak default\n")
	fails := 1
	r.store.onSave = func(st backlog.State) error {
		if fails > 0 && len(st.Findings) > 0 {
			fails--
			return errors.New("no space")
		}
		return nil
	}
	if res := r.work(t); len(res.Findings) != 0 || len(r.store.state().Pending) != 1 {
		t.Fatalf("res = %+v", res)
	}
	r.sync(t)
	if st := r.store.state(); len(st.Pending) != 0 || len(st.Findings) != 1 || len(r.files.findings[gA]) != 1 {
		t.Fatalf("state = %+v, files %v", st, r.files.findings)
	}

	// Another process flushes the same finding at the same time: it is
	// recorded once.
	r = readyAdv(t)
	r.agent.outcome = laneEnds("done", "", "## Open follow-ups\n- weak default\n")
	r.files.onFinding = func() {
		r.store.mu.Lock()
		defer r.store.mu.Unlock()
		r.store.st.DropPending("weak default", 1)
		r.store.st.Findings = append(r.store.st.Findings, backlog.Finding{Key: "weak default", From: 1})
	}
	r.work(t)
	if st := r.store.state(); len(st.Findings) != 1 || len(st.Pending) != 0 {
		t.Fatalf("findings = %+v, pending %v", st.Findings, st.Pending)
	}

	// A lane that failed keeps its findings too, and names the private file.
	r = readyAdv(t)
	r.agent.outcome = laneEnds("abandoned", "", "## Open follow-ups\n- weak default\n")
	if res := r.work(t); res.Status != backlog.Queued || len(res.Findings) != 1 || res.Findings[0].URL != "/findings/"+gA+".md" {
		t.Fatalf("res = %+v", res)
	}
}

func TestAdvisoryOutputs(t *testing.T) {
	withRider := func(t *testing.T) *advRig {
		r := newAdvRig(t)
		r.init(t)
		r.src.list = append(r.src.list, adv(gB, "the same thing", "low", 3))
		r.files.verdicts[gB] = "Verdict: DUPLICATE-OF " + gA + "\n"
		r.sync(t)
		return r
	}
	check := func(t *testing.T, r *advRig, words ...string) {
		t.Helper()
		for _, g := range []string{gA, gB} {
			doc, ok := r.files.outs[g]
			if !ok {
				t.Fatalf("no output for %s", g)
			}
			for _, w := range append(words, g, "TestFieldACL", "refused with 400", "a fix is ready") {
				if !strings.Contains(doc.body, w) {
					t.Errorf("out of %s lacks %q:\n%s", g, w, doc.body)
				}
			}
			if doc.pr != "Field access is now enforced." {
				t.Errorf("pr.md of %s = %q", g, doc.pr)
			}
		}
	}
	t.Run("done", func(t *testing.T) {
		r := withRider(t)
		r.work(t)
		check(t, r, "Result: done", "https://fork/pull/1")
		if r.fork.creates != 1 || !r.fork.forks[gA] {
			t.Fatalf("forks = %v: one lane works in the canonical's fork", r.fork.forks)
		}
	})
	t.Run("handed over", func(t *testing.T) {
		r := withRider(t)
		r.repo.work.Dirty = []string{"left.txt"}
		r.work(t)
		check(t, r, "handed to the human", "left.txt", "clone /wt/adv-1-1")
	})
	t.Run("fork timeout", func(t *testing.T) {
		r := withRider(t)
		r.files.out = ""
		r.fork.readyAt = r.clock.Now().Add(time.Hour)
		r.work(t)
		for _, g := range []string{gA, gB} {
			if b := r.files.outs[g].body; !strings.Contains(b, "5m") || !strings.Contains(b, backlog.NotReported) || strings.Contains(b, "clone /wt") {
				t.Errorf("out of %s:\n%s", g, b)
			}
		}
	})
	t.Run("not written on a retry", func(t *testing.T) {
		r := withRider(t)
		r.agent.outcome = laneEnds("abandoned", "", "")
		if r.work(t); len(r.files.outs) != 0 {
			t.Fatalf("outs = %v", r.files.outs)
		}
	})
	t.Run("a failed write is a warning", func(t *testing.T) {
		r := withRider(t)
		r.files.outErr = errors.New("write /out/" + gA + ".md: no space")
		if res := r.work(t); res.Status != backlog.Done || len(r.warns) != 2 {
			t.Fatalf("res = %+v, warns %v", res, r.warns)
		}
		noSecret(t, "warning", strings.Join(r.warns, "\n"))
	})
}

func TestAdvisoryFinish(t *testing.T) {
	ctx := context.Background()
	r := readyAdv(t)
	r.fork.fail["push"] = errors.New("HTTP 500")
	res := r.work(t)
	r.log.reset()
	it, err := r.svc.Finish(ctx, 1, backlog.Done, "", false)
	if err != nil || it.Status != backlog.Done || r.store.LaneHeld(1) {
		t.Fatalf("finish = %+v, %v", it, err)
	}
	doc := r.files.outs[gA]
	if !strings.Contains(doc.body, "Result: done") || !strings.Contains(doc.body, "TestFieldACL") || doc.pr == "" {
		t.Fatalf("out = %+v", doc)
	}
	if len(r.forkCalls()) != 0 {
		t.Fatalf("finish called the forge: %v", r.forkCalls())
	}
	// Once the clone is gone the lane's proofs are only in the output file: a
	// ruling must not replace them with "not reported".
	delete(r.clones.present, res.Item.Worktree)
	if _, err = r.svc.Finish(ctx, 1, backlog.Human, "wait for the release", false); err != nil {
		t.Fatal(err)
	}
	if r.files.outs[gA] != doc || len(r.warns) != 1 || !strings.Contains(r.warns[0], "adv-1") {
		t.Fatalf("out = %+v, warns %v", r.files.outs[gA], r.warns)
	}
	if it = r.item(t, 1); it.Status != backlog.Human || it.Note != "wait for the release" {
		t.Fatalf("item = %+v", it)
	}
	// An advisory no lane worked on has nothing to lose.
	r = readyAdv(t)
	if _, err = r.svc.Finish(ctx, 1, backlog.Human, "", false); err != nil || !strings.Contains(r.files.outs[gA].body, "handed to the human") {
		t.Fatalf("out = %+v, %v", r.files.outs[gA], err)
	}
	if _, err = r.svc.Finish(ctx, 1, backlog.Running, "", false); err == nil {
		t.Fatal("running accepted")
	}
	// A run that cannot be read keeps the output file too.
	r = readyAdv(t)
	r.work(t)
	doc = r.files.outs[gA]
	r.lanes.failLatest = errors.New("half a line")
	if _, err = r.svc.Finish(ctx, 1, backlog.Human, "no", false); err != nil || r.files.outs[gA] != doc || len(r.warns) != 1 {
		t.Fatalf("out = %+v, %v", r.files.outs[gA], err)
	}
}

// Two lanes run at once, and each keeps its own fork, clone and output.
func TestAdvisoryParallelLanes(t *testing.T) {
	r := newAdvRig(t)
	r.init(t)
	mixed(r)
	both := make(chan struct{})
	arrived := make(chan struct{}, 2)
	go func() { <-arrived; <-arrived; close(both) }()
	r.agent.outcome = func(string) (backlog.LaneRun, error) {
		arrived <- struct{}{}
		<-both
		return laneEnds("done", "", "ok")("")
	}
	sum, err := r.svc.Run(context.Background(), RunInput{})
	if err != nil || sum.Done != 2 {
		t.Fatalf("run = %+v, %v", sum, err)
	}
	a, b := r.item(t, 1), r.item(t, 2)
	if a.PR == b.PR || a.Advisory.Pub.Fork == b.Advisory.Pub.Fork || a.Worktree == b.Worktree || len(r.files.outs) != 2 || len(r.fork.branches) != 2 {
		t.Fatalf("items = %+v %+v, outs %d", a, b, len(r.files.outs))
	}
}
