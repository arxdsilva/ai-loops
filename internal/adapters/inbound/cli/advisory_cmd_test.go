package cli

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	appbacklog "github.com/arxdsilva/ai-loops/internal/application/backlog"
	"github.com/arxdsilva/ai-loops/internal/domain/backlog"
)

// fakeAdvisor records what the advisory commands send and answers canned data.
type fakeAdvisor struct {
	calls    []string
	init     appbacklog.AdvisoryInit
	initErr  error
	dryRun   bool
	sync     appbacklog.AdvisorySync
	status   appbacklog.Report
	work     appbacklog.LaneResult
	workN    int
	run      appbacklog.RunInput
	finish   []any
	clean    []bool
	removed  []string
	summary  []string
	board    backlog.Board
	err      error
	finished backlog.Item
}

func (f *fakeAdvisor) Init(_ context.Context, in appbacklog.AdvisoryInit) (backlog.Settings, error) {
	f.calls = append(f.calls, "init")
	f.init = in
	return advSettings, f.initErr
}

func (f *fakeAdvisor) Sync(_ context.Context, dry bool) (appbacklog.AdvisorySync, error) {
	f.calls = append(f.calls, "sync")
	f.dryRun = dry
	return f.sync, f.err
}

func (f *fakeAdvisor) Status(context.Context) (appbacklog.Report, error) {
	f.calls = append(f.calls, "status")
	return f.status, f.err
}

func (f *fakeAdvisor) Board(context.Context) (backlog.Board, error) {
	f.calls = append(f.calls, "board")
	return f.board, f.err
}

func (f *fakeAdvisor) Work(_ context.Context, n int) (appbacklog.LaneResult, error) {
	f.calls = append(f.calls, "work")
	f.workN = n
	return f.work, f.err
}

func (f *fakeAdvisor) Run(_ context.Context, in appbacklog.RunInput) (appbacklog.RunSummary, error) {
	f.calls = append(f.calls, "run")
	f.run = in
	return appbacklog.RunSummary{Started: 2, Done: 1, Human: 1}, f.err
}

func (f *fakeAdvisor) Finish(_ context.Context, n int, st backlog.Status, note string, force bool) (backlog.Item, error) {
	f.calls = append(f.calls, "finish")
	f.finish = []any{n, st, note, force}
	it := f.finished
	it.Number, it.Status = n, st
	return it, f.err
}

func (f *fakeAdvisor) Clean(_ context.Context, all, dry bool) ([]string, error) {
	f.calls = append(f.calls, "clean")
	f.clean = []bool{all, dry}
	return f.removed, f.err
}

func (f *fakeAdvisor) Summary(context.Context) ([]string, error) {
	f.calls = append(f.calls, "summary")
	return f.summary, f.err
}

var advSettings = backlog.Settings{
	Repo: "o/r", Base: "main", Human: "hum", Lanes: 2, MaxAgents: 4, Attempts: 2, Timeout: "4h0m0s", Worktrees: "/wt",
	Advisories: &backlog.AdvisorySettings{States: []string{"triage", "draft"}, Severities: []string{"high"}, Skip: []string{"GHSA-aaaa-bbbb-cccc"}, TriageDir: ".loops/advisories"},
}

// advisoryApp wires a fake advisory service, and counts how often each
// factory is asked to build one.
func advisoryApp(f *fakeAdvisor) (a *App, out, errw *bytes.Buffer, built *int) {
	out, errw, built = &bytes.Buffer{}, &bytes.Buffer{}, new(int)
	a = &App{Out: out, Err: errw, In: strings.NewReader("")}
	a.Advisories = func(context.Context, func(string, ...any)) AdvisoryEnv {
		*built++
		return AdvisoryEnv{Svc: f, Board: f, Worktrees: "/default-wt"}
	}
	a.Backlog = func(context.Context, func(string, ...any)) BacklogEnv {
		*built += 100
		return BacklogEnv{Svc: &fakeBacklog{}, Worktrees: "/issue-wt"}
	}
	return a, out, errw, built
}

func runAdv(a *App, args ...string) int {
	return a.Run(context.Background(), append([]string{"backlog", "--source", "advisories"}, args...))
}

func TestAdvisoryInitFlags(t *testing.T) {
	f := &fakeAdvisor{}
	a, out, _, _ := advisoryApp(f)
	code := runAdv(a, "init", "--human", "hum", "--repo", "o/r", "--lanes", "3", "--base", "dev",
		"--states", "triage", "--severity", "critical,high", "--only", "GHSA-AAAA-bbbb-1234", "--skip", "ghsa-cccc-dddd-5678,GHSA-eeee-ffff-9999",
		"--triage-dir", "/t", "--agent", "x {prompt}", "--budget", "5", "--max-agents", "3", "--attempts", "4",
		"--timeout", "2h", "--worktrees", "/w")
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
	in := f.init
	s, adv := in.Settings, in.Advisories
	if s.Human != "hum" || s.Repo != "o/r" || s.Lanes != 3 || s.Base != "dev" || s.Agent != "x {prompt}" || s.Budget != "5" ||
		s.MaxAgents != 3 || s.Attempts != 4 || s.Timeout != "2h" || s.Worktrees != "/w" {
		t.Fatalf("settings not passed: %+v", s)
	}
	if strings.Join(adv.States, ",") != "triage" || strings.Join(adv.Severities, ",") != "critical,high" || adv.TriageDir != "/t" {
		t.Fatalf("advisory settings: %+v", adv)
	}
	if strings.Join(adv.Only, ",") != "GHSA-aaaa-bbbb-1234" || strings.Join(adv.Skip, ",") != "GHSA-cccc-dddd-5678,GHSA-eeee-ffff-9999" {
		t.Fatalf("ids must be kept as GitHub writes them: only %v skip %v", adv.Only, adv.Skip)
	}
	if in.Worktrees != "/default-wt" || in.MachineCap <= 0 {
		t.Fatalf("worktrees %q cap %d", in.Worktrees, in.MachineCap)
	}
	for _, want := range []string{"repo o/r, base main, human @hum", "advisories: states triage,draft", "temporary private fork", "next: loops backlog --source advisories sync"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("init output lacks %q:\n%s", want, out.String())
		}
	}

	f = &fakeAdvisor{}
	a, _, _, _ = advisoryApp(f)
	if runAdv(a, "init", "--only", "none", "--skip", "NONE", "--human", "h") != 0 {
		t.Fatal("clearing failed")
	}
	if f.init.Advisories.Only == nil || len(f.init.Advisories.Only) != 0 || f.init.Advisories.Skip == nil || len(f.init.Advisories.Skip) != 0 {
		t.Fatalf("none must clear (non-nil, empty): %#v %#v", f.init.Advisories.Only, f.init.Advisories.Skip)
	}

	for _, v := range []string{"none", " NONE "} {
		f = &fakeAdvisor{}
		a, _, _, _ = advisoryApp(f)
		if runAdv(a, "init", "--severity", v) != 0 || f.init.Advisories.Severities == nil || len(f.init.Advisories.Severities) != 0 {
			t.Fatalf("--severity %q must clear (non-nil, empty): %#v", v, f.init.Advisories.Severities)
		}
	}
	// The states have no none: something must be listed. The service refuses it.
	f = &fakeAdvisor{}
	a, _, _, _ = advisoryApp(f)
	if runAdv(a, "init", "--states", "none"); strings.Join(f.init.Advisories.States, ",") != "none" {
		t.Fatalf("--states none was read as a clear: %#v", f.init.Advisories.States)
	}
	a, _, errw, _ := advisoryApp(&fakeAdvisor{})
	if runAdv(a, "init", "extra"); !strings.Contains(errw.String(), "[--severity s,…|none]") {
		t.Fatalf("usage = %s", errw.String())
	}

	f = &fakeAdvisor{}
	a, _, _, _ = advisoryApp(f)
	if runAdv(a, "init") != 0 {
		t.Fatal("bare init")
	}
	if f.init.Advisories.Severities != nil {
		t.Fatalf("severities = %#v", f.init.Advisories.Severities)
	}
	if f.init.Advisories.Only != nil || f.init.Advisories.Skip != nil || f.init.Advisories.TriageDir != "" {
		t.Fatalf("a flag not given must keep the setting: %+v", f.init.Advisories)
	}
}

func TestAdvisoryInitFailures(t *testing.T) {
	f := &fakeAdvisor{initErr: errors.New("--human is required on the first init: pass the login findings are handed to")}
	a, _, errw, _ := advisoryApp(f)
	if code := runAdv(a, "init"); code != 1 || !strings.Contains(errw.String(), "--human is required") {
		t.Fatalf("a first init without --human: %d %q", code, errw.String())
	}

	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--max-prs", "3"}, "--max-prs"},
		{[]string{"--label", "bug"}, "--label"},
		{[]string{"--exclude-label=wontfix"}, "--exclude-label"},
		{[]string{"--authors", "me"}, "--authors"},
		{[]string{"--no-such-flag"}, "no-such-flag"},
		{[]string{"--fork"}, "fork"},
		{[]string{"--fork=false"}, "fork"},
		{[]string{"extra"}, "usage"},
		{[]string{"--lanes", "x"}, "lanes"},
	} {
		f := &fakeAdvisor{}
		a, _, errw, built := advisoryApp(f)
		if code := runAdv(a, append([]string{"init"}, tc.args...)...); code != 2 || !strings.Contains(errw.String(), tc.want) {
			t.Errorf("%v: exit %d, stderr %q", tc.args, code, errw.String())
		}
		if len(f.calls) != 0 || *built != 0 {
			t.Errorf("%v: a refused flag must not reach the service (calls %v, built %d)", tc.args, f.calls, *built)
		}
	}
	a, _, errw, _ = advisoryApp(&fakeAdvisor{})
	runAdv(a, "init", "--fork")
	if !strings.Contains(errw.String(), "private fork is always used") || !strings.Contains(errw.String(), "no flag") {
		t.Errorf("--fork says why: %q", errw.String())
	}
	errw.Reset()
	runAdv(a, "init", "--max-prs", "3")
	if !strings.Contains(errw.String(), "private fork") || !strings.Contains(errw.String(), "Remove") {
		t.Errorf("a refusal says what to do instead: %q", errw.String())
	}

	for _, args := range [][]string{
		{"--only", "GHSA-nope"}, {"--skip", "none,GHSA-aaaa-bbbb-cccc"}, {"--only", ""}, {"--skip", "42"},
	} {
		f := &fakeAdvisor{}
		a, _, errw, _ := advisoryApp(f)
		if code := runAdv(a, append([]string{"init"}, args...)...); code != 1 || errw.Len() == 0 || len(f.calls) != 0 {
			t.Errorf("%v: exit %d, calls %v, stderr %q", args, code, f.calls, errw.String())
		}
	}
	a, _, errw, _ = advisoryApp(&fakeAdvisor{})
	runAdv(a, "init", "--only", "GHSA-nope")
	if !strings.Contains(errw.String(), "GHSA-nope") || !strings.Contains(errw.String(), "GHSA-xxxx-xxxx-xxxx") {
		t.Errorf("a refused id names it and the form to write: %q", errw.String())
	}
	for _, name := range []string{"fork", "max-prs", "label", "exclude-label", "authors"} {
		for _, args := range [][]string{{"--" + name}, {"--" + name, "x"}, {"--" + name + "=x"}, {"--human", "h", "--" + name}} {
			errw.Reset()
			code := runAdv(a, append([]string{"init"}, args...)...)
			if code != 2 || !strings.Contains(errw.String(), "init: --"+name+" does not") {
				t.Errorf("%v must be refused with its reason: exit %d %q", args, code, errw.String())
			}
		}
	}
}

func advItem(n int, sev, ghsa, title string, riders ...string) backlog.Item {
	it := backlog.Item{Number: n, Title: title, Status: backlog.Queued, Advisory: &backlog.AdvisoryItem{
		Reports: []backlog.Report{{Advisory: backlog.Advisory{GHSA: ghsa, Severity: sev, Summary: title}}},
	}}
	for _, r := range riders {
		it.Advisory.Reports = append(it.Advisory.Reports, backlog.Report{Advisory: backlog.Advisory{GHSA: r}})
	}
	return it
}

func TestAdvisorySyncOutput(t *testing.T) {
	queue := []backlog.Item{advItem(2, "critical", "GHSA-aaaa-bbbb-cccc", "Path traversal", "GHSA-dddd-eeee-ffff"), advItem(3, "high", "GHSA-gggg-hhhh-iiii", "Auth bypass")}
	queue[0].Advisory.Reports[0].Verdict.Kind = backlog.VerdictNotFixed
	queue[0].Advisory.Reports[1].Verdict.Kind = backlog.VerdictNotFixed
	queue[1].Advisory.Reports[0].Verdict.Kind = backlog.VerdictUnverified
	f := &fakeAdvisor{sync: appbacklog.AdvisorySync{Listed: 6, Added: 2, Dropped: 1, Queued: 2, Recovered: 1, Queue: queue, Skips: []backlog.Skip{
		{GHSA: "GHSA-jjjj-kkkk-llll", Title: "Old bug", Severity: "low", Kind: "fixed", Reason: "fixed in the verdict"},
		{GHSA: "GHSA-mmmm-nnnn-oooo", Title: "Twin", Severity: "high", Kind: "duplicate", Reason: "duplicate of GHSA-aaaa-bbbb-cccc, rides with adv-2", Canonical: "GHSA-aaaa-bbbb-cccc"},
		{GHSA: "GHSA-pppp-qqqq-rrrr", Severity: "", Kind: "unreadable", Reason: "unreadable verdict"},
	}}}
	a, out, _, _ := advisoryApp(f)
	if code := runAdv(a, "sync"); code != 0 {
		t.Fatalf("exit %d", code)
	}
	want := `sync: 6 listed, 2 added, 1 dropped, 2 queued, 1 lane recovered
queue, in the order lanes take it:
  adv-2  critical  GHSA-aaaa-bbbb-cccc  not-fixed   rides with: GHSA-dddd-eeee-ffff
  adv-3  high      GHSA-gggg-hhhh-iiii  unverified
for the human to close or publish (3):
  GHSA-jjjj-kkkk-llll  low      fixed       Old bug: fixed in the verdict
  GHSA-mmmm-nnnn-oooo  high     duplicate   Twin: duplicate of GHSA-aaaa-bbbb-cccc, rides with adv-2
  GHSA-pppp-qqqq-rrrr  unknown  unreadable  unreadable verdict
`
	if out.String() != want {
		t.Fatalf("sync output:\n%s\nwant:\n%s", out.String(), want)
	}
	if f.dryRun {
		t.Fatal("not a dry run")
	}

	f = &fakeAdvisor{sync: appbacklog.AdvisorySync{Listed: 1, Queued: 1, Queue: queue[1:]}}
	a, out, _, _ = advisoryApp(f)
	if runAdv(a, "sync", "--dry-run") != 0 || !f.dryRun {
		t.Fatal("dry run not passed")
	}
	if !strings.HasPrefix(out.String(), "dry run: nothing was written\n") || !strings.Contains(out.String(), "adv-3  high") {
		t.Fatalf("dry run output:\n%s", out.String())
	}

	f = &fakeAdvisor{}
	a, out, _, _ = advisoryApp(f)
	if runAdv(a, "sync") != 0 || !strings.Contains(out.String(), "none visible to this login") || strings.Contains(out.String(), "no advisories") {
		t.Fatalf("an empty listing is not 'no advisories':\n%s", out.String())
	}

	f = &fakeAdvisor{sync: appbacklog.AdvisorySync{Listed: 2, Skips: []backlog.Skip{{GHSA: "GHSA-aaaa-bbbb-cccc", Kind: "fixed", Severity: "low", Reason: "fixed"}}}}
	a, out, _, _ = advisoryApp(f)
	runAdv(a, "sync")
	if !strings.Contains(out.String(), "queue is empty") || !strings.Contains(out.String(), "for the human to close or publish (1)") {
		t.Fatalf("empty queue:\n%s", out.String())
	}

	f = &fakeAdvisor{sync: appbacklog.AdvisorySync{Listed: 1, Queued: 1, Queue: queue[1:]}}
	a, out, _, _ = advisoryApp(f)
	if runAdv(a, "sync", "--json") != 0 || !strings.Contains(out.String(), `"Listed": 1`) {
		t.Fatalf("json: %s", out.String())
	}

	f = &fakeAdvisor{err: errors.New("listing failed")}
	a, _, errw, _ := advisoryApp(f)
	if code := runAdv(a, "sync"); code != 1 || !strings.Contains(errw.String(), "listing failed") {
		t.Fatalf("a listing error: %d %q", code, errw.String())
	}
	if code := runAdv(a, "sync", "x"); code != 2 {
		t.Fatalf("sync x: %d", code)
	}
}

func TestAdvisoryStatusWatchSummaryClean(t *testing.T) {
	running := advItem(4, "high", "GHSA-aaaa-bbbb-cccc", "Auth bypass")
	running.Status, running.Attempts, running.Worktree = backlog.Running, 1, "/wt/adv-4"
	f := &fakeAdvisor{
		status: appbacklog.Report{Settings: advSettings, Synced: "2026-01-02", Counts: map[backlog.Status]int{backlog.Queued: 1, backlog.Running: 1},
			Running: []appbacklog.RunningLane{{Item: running, Phase: "implement", Log: "/log", Alive: true}},
			Next:    []backlog.Item{advItem(5, "low", "GHSA-gggg-hhhh-iiii", "Minor")}},
		summary: []string{"fixed in a lane: adv-4", "no release tag"},
		removed: []string{"/wt/a"},
	}
	a, out, _, _ := advisoryApp(f)
	if runAdv(a, "status") != 0 {
		t.Fatal("status")
	}
	for _, want := range []string{"running adv-4 (attempt 1, live, phase implement)", "clone /wt/adv-4", "next adv-5", "advisories: states triage,draft"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("status lacks %q:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "#4") || strings.Contains(out.String(), "#5") {
		t.Errorf("status must not use issue numbers:\n%s", out.String())
	}
	out.Reset()
	if runAdv(a, "status", "--json") != 0 || !strings.Contains(out.String(), `"Synced": "2026-01-02"`) {
		t.Fatalf("status json: %s", out.String())
	}

	out.Reset()
	if runAdv(a, "summary") != 0 || out.String() != "fixed in a lane: adv-4\nno release tag\n" {
		t.Fatalf("summary: %q", out.String())
	}
	if runAdv(a, "summary", "x") != 2 {
		t.Fatal("summary x")
	}

	out.Reset()
	if runAdv(a, "clean", "--all", "--dry-run") != 0 || f.clean[0] != true || f.clean[1] != true || out.String() != "would remove /wt/a\n" {
		t.Fatalf("clean: %v %q", f.clean, out.String())
	}
	f.removed = nil
	out.Reset()
	runAdv(a, "clean")
	if !strings.Contains(out.String(), "no finished clones") {
		t.Fatalf("clean none: %q", out.String())
	}
	if runAdv(a, "clean", "x") != 2 || runAdv(a, "status", "x") != 2 {
		t.Fatal("positional args refused")
	}

	f.board = backlog.Board{Settings: advSettings, Synced: time.Now(), Counts: map[backlog.Status]int{backlog.Queued: 1, backlog.Done: 1},
		Next: []backlog.Item{advItem(5, "low", "GHSA-gggg-hhhh-iiii", "Minor")},
		Recent: []backlog.Item{
			{Number: 2, Title: "Handed over", Status: backlog.Human, Note: "needs a call", Worktree: "/wt/adv-2", Advisory: &backlog.AdvisoryItem{}},
			{Number: 3, Title: "Done with PR", Status: backlog.Done, PR: "https://fork/pull/1", Advisory: &backlog.AdvisoryItem{}},
		},
		Running: []backlog.LaneView{{Item: running, Alive: true}}}
	out.Reset()
	if runAdv(a, "watch", "--once") != 0 {
		t.Fatal("watch")
	}
	for _, want := range []string{"adv-5 ", "adv-2 ", "adv-3 ", "clone /wt/adv-2", "https://fork/pull/1", "▶ adv-4 "} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("watch lacks %q:\n%s", want, out.String())
		}
	}
	if strings.Contains(out.String(), "#") {
		t.Errorf("watch must not use issue numbers:\n%s", out.String())
	}
	a.Advisories = func(context.Context, func(string, ...any)) AdvisoryEnv { return AdvisoryEnv{Svc: f} }
	if runAdv(a, "watch", "--once") != 2 {
		t.Fatal("no board is usage")
	}
}

func TestAdvisoryWorkRunFinish(t *testing.T) {
	cases := []struct {
		res  appbacklog.LaneResult
		code int
		want string
	}{
		{appbacklog.LaneResult{Empty: true}, 3, "nothing queued"},
		{appbacklog.LaneResult{Gated: true}, 1, "no lane started"},
		{appbacklog.LaneResult{Status: backlog.Done, Item: advItemWithPR(2, "https://fork/pull/1", ""),
			Findings: []appbacklog.Filed{{Title: "Leak", URL: ".loops/advisories/findings/GHSA-x.md"}, {Title: "Old", Duplicate: true}}},
			0, "adv-2 done: https://fork/pull/1\nfinding saved: Leak .loops/advisories/findings/GHSA-x.md\nfinding already saved: Old"},
		{appbacklog.LaneResult{Status: backlog.Queued, Reason: "ended failed", Item: backlog.Item{Number: 2, Attempts: 1}}, 1, "adv-2 failed (attempt 1), queued again: ended failed"},
		{appbacklog.LaneResult{Status: backlog.Human, Reason: "needs a call", Item: advItemWithPR(2, "", "/wt/adv-2")}, 1, "adv-2 handed to the human: needs a call (clone /wt/adv-2)"},
		{appbacklog.LaneResult{Status: backlog.Human, Reason: "not neutral; the work is in /wt/adv-2", Item: advItemWithPR(2, "", "/wt/adv-2")}, 1, "adv-2 handed to the human: not neutral; the work is in /wt/adv-2\n"},
		{appbacklog.LaneResult{Status: backlog.Human, Reason: "no fork", Item: advItemWithPR(2, "", "")}, 1, "adv-2 handed to the human: no fork\n"},
	}
	for _, tc := range cases {
		f := &fakeAdvisor{work: tc.res}
		a, out, _, _ := advisoryApp(f)
		if code := runAdv(a, "work", "adv-2"); code != tc.code || !strings.Contains(out.String(), tc.want) {
			t.Fatalf("work = %d %q, want %d %q", code, out.String(), tc.code, tc.want)
		}
		if f.workN != 2 {
			t.Fatalf("n = %d", f.workN)
		}
	}
	f := &fakeAdvisor{work: appbacklog.LaneResult{Status: backlog.Done}}
	a, out, errw, _ := advisoryApp(f)
	if runAdv(a, "work", "--json") != 0 || f.workN != 0 || !strings.Contains(out.String(), `"Status": "done"`) {
		t.Fatalf("json work: %d %s", f.workN, out.String())
	}
	f.err = errors.New("boom")
	if code := runAdv(a, "work"); code != 1 || !strings.Contains(errw.String(), "boom") {
		t.Fatalf("error exit %d", code)
	}
	if runAdv(a, "work", "adv-1", "adv-2") != 2 {
		t.Fatal("two refs")
	}

	f = &fakeAdvisor{}
	a, out, _, _ = advisoryApp(f)
	if runAdv(a, "run", "--max", "4", "--wait", "10m") != 0 || f.run.Max != 4 || f.run.Wait != 10*time.Minute || !strings.Contains(out.String(), "run: 2 lanes, 1 done, 0 retried, 1 handed off") {
		t.Fatalf("run: %+v %q", f.run, out.String())
	}
	if runAdv(a, "run", "--max", "-1") != 2 || runAdv(a, "run", "x") != 2 {
		t.Fatal("run usage")
	}
	f.err = errors.New("stopped")
	if runAdv(a, "run") != 1 {
		t.Fatal("run error")
	}
	f.err = nil

	out.Reset()
	if runAdv(a, "finish", "adv-3", "--status", "done", "--note", "by hand", "--force") != 0 || out.String() != "adv-3 done\n" {
		t.Fatalf("finish: %v %q", f.finish, out.String())
	}
	if f.finish[0] != 3 || f.finish[1] != backlog.Done || f.finish[2] != "by hand" || f.finish[3] != true {
		t.Fatalf("finish args: %v", f.finish)
	}
	for _, args := range [][]string{{"finish"}, {"finish", "adv-3"}, {"finish", "adv-3", "--status", "merged"}, {"finish", "adv-3", "adv-4", "--status", "done"}} {
		if code := runAdv(a, args...); code != 2 {
			t.Errorf("%v exit %d", args, code)
		}
	}
	for _, args := range [][]string{{"finish", "adv-3"}, {"finish", "adv-3", "--status", "running"}, {"finish", "adv-3", "--status", "failed"}} {
		a, _, errw, _ := advisoryApp(&fakeAdvisor{})
		if code := runAdv(a, args...); code != 2 || !strings.Contains(errw.String(), "queued, human, done or skipped") || strings.Contains(errw.String(), "failed,") || strings.Contains(errw.String(), "(queued, running") {
			t.Errorf("%v: exit %d, stderr %q", args, code, errw.String())
		}
	}
	f.err = errors.New("no such advisory")
	if runAdv(a, "finish", "adv-3", "--status", "done") != 1 {
		t.Fatal("finish error")
	}
}

func advItemWithPR(n int, pr, clone string) backlog.Item {
	it := advItem(n, "high", "GHSA-aaaa-bbbb-cccc", "T")
	it.PR = pr
	it.Worktree = clone
	return it
}

func TestAdvisorySourcePosition(t *testing.T) {
	ctx := context.Background()
	f := &fakeAdvisor{}
	a, out, errw, built := advisoryApp(f)
	spy := &fakeBacklog{}
	a.Backlog = func(context.Context, func(string, ...any)) BacklogEnv {
		*built += 100
		return BacklogEnv{Svc: spy, Board: spy, Worktrees: "/issue-wt"}
	}

	if a.Run(ctx, []string{"backlog", "--source", "advisories", "sync"}) != 0 || len(f.calls) != 1 || *built != 1 {
		t.Fatalf("--source advisories: calls %v built %d", f.calls, *built)
	}
	if a.Run(ctx, []string{"backlog", "--source=advisories", "summary"}) != 0 || f.calls[len(f.calls)-1] != "summary" {
		t.Fatalf("--source=advisories: %v", f.calls)
	}
	if a.Run(ctx, []string{"backlog", "-source", "advisories", "summary"}) != 0 {
		t.Fatal("-source")
	}

	*built = 0
	out.Reset()
	if a.Run(ctx, []string{"backlog", "--source", "issues", "sync"}) != 0 || *built != 100 || !strings.Contains(out.String(), "sync: 9 open issues") {
		t.Fatalf("--source issues must run the issue mode: built %d %q", *built, out.String())
	}

	for _, args := range [][]string{
		{"backlog", "sync", "--source", "advisories"},
		{"backlog", "status", "--source", "issues"},
		{"backlog", "init", "--source", "advisories", "--human", "h"},
		{"backlog", "work", "--source", "advisories"},
		{"backlog", "--source", "advisories", "sync", "--source", "advisories"},
		{"backlog", "--source"},
		{"backlog", "--source", "nope", "sync"},
		{"backlog", "--source="},
		{"backlog", "--source", "advisories"},
	} {
		*built = 0
		before := len(f.calls)
		errw.Reset()
		if code := a.Run(ctx, args); code != 2 {
			t.Errorf("%v exit %d, want 2 (stderr %q)", args, code, errw.String())
		}
		if len(f.calls) != before {
			t.Errorf("%v reached a service", args)
		}
		if *built != 0 {
			t.Errorf("%v built a service (%d): a refused command must build none", args, *built)
		}
		if spy.workN != 0 || spy.finish != nil || spy.file != nil || spy.init.Settings.Human != "" || spy.clean != nil || spy.run.Max != 0 {
			t.Errorf("%v reached the issue service", args)
		}
	}

	for _, tc := range [][]string{
		{"backlog", "sync", "--source", "advisories"},
		{"backlog", "--source", "advisories", "sync", "--source=issues"},
		{"backlog", "status", "-source", "advisories"},
	} {
		errw.Reset()
		a.Run(ctx, tc)
		if !strings.Contains(errw.String(), "--source goes right after backlog") || !strings.Contains(errw.String(), "loops backlog --source ") {
			t.Errorf("%v: a misplaced --source says where it goes: %q", tc, errw.String())
		}
	}
	errw.Reset()
	a.Run(ctx, []string{"backlog", "sync", "--source", "advisories"})
	if !strings.Contains(errw.String(), "loops backlog --source advisories sync") {
		t.Errorf("the corrected form is shown: %q", errw.String())
	}

	b := &App{Out: io.Discard, Err: errw, Backlog: a.Backlog}
	errw.Reset()
	if code := b.Run(ctx, []string{"backlog", "--source", "advisories", "sync"}); code != 2 || !strings.Contains(errw.String(), "advisor") {
		t.Fatalf("a nil factory is usage: %d %q", code, errw.String())
	}
	if code := b.Run(ctx, []string{"backlog", "--source", "advisories"}); code != 2 {
		t.Fatalf("no sub: %d", code)
	}
	if code := a.Run(ctx, []string{"backlog", "--source", "advisories", "nope"}); code != 2 {
		t.Fatalf("unknown sub: %d", code)
	}
}

func TestAdvisoryRefArgs(t *testing.T) {
	ctx := context.Background()
	for _, sub := range []string{"work", "finish"} {
		for _, bad := range []string{"2", "#2", "GHSA-aaaa-bbbb-cccc", "adv-0", "adv-", "adv-02", "ADV-2", "adv-2x"} {
			f := &fakeAdvisor{}
			a, _, errw, built := advisoryApp(f)
			args := []string{sub, bad}
			if sub == "finish" {
				args = append(args, "--status", "done")
			}
			if code := runAdv(a, args...); code != 2 {
				t.Errorf("%s %s: exit %d, want 2", sub, bad, code)
			}
			if len(f.calls) != 0 || *built != 0 {
				t.Errorf("%s %s: reached the service (calls %v, built %d)", sub, bad, f.calls, *built)
			}
			if !strings.Contains(errw.String(), "adv-<n>") {
				t.Errorf("%s %s: the refusal must say what to write: %q", sub, bad, errw.String())
			}
		}
	}
	f := &fakeAdvisor{work: appbacklog.LaneResult{Status: backlog.Done, Item: advItem(2, "high", "GHSA-aaaa-bbbb-cccc", "T")}}
	a, _, _, _ := advisoryApp(f)
	if runAdv(a, "work", "adv-2") != 0 || f.workN != 2 {
		t.Fatalf("work adv-2: %d", f.workN)
	}
	if runAdv(a, "finish", "adv-2", "--status", "queued") != 0 || f.finish[0] != 2 {
		t.Fatalf("finish adv-2: %v", f.finish)
	}

	for _, args := range [][]string{
		{"backlog", "work", "adv-2"}, {"backlog", "--source", "issues", "work", "adv-2"},
		{"backlog", "finish", "adv-2", "--status", "done"}, {"backlog", "--source", "issues", "finish", "adv-2", "--status", "done"},
		{"backlog", "file", "--title", "t", "--from", "adv-2"}, {"backlog", "work", "#adv-2"},
	} {
		fb := &fakeBacklog{}
		a, _, _ := backlogApp(fb)
		if code := a.Run(ctx, args); code != 2 {
			t.Errorf("%v exit %d, want 2", args, code)
		}
		if fb.workN != 0 || fb.finish != nil || fb.file != nil {
			t.Errorf("%v reached the issue service", args)
		}
	}
}

func TestAdvisoryFileRefused(t *testing.T) {
	for _, args := range [][]string{{"file"}, {"file", "--title", "t", "--body-file", "-"}, {"file", "x", "y"}} {
		f := &fakeAdvisor{}
		a, out, errw, built := advisoryApp(f)
		if code := runAdv(a, args...); code != 2 {
			t.Errorf("%v exit %d, want 2", args, code)
		}
		if len(f.calls) != 0 || *built != 0 || out.Len() != 0 {
			t.Errorf("%v: file must do nothing (calls %v, built %d, out %q)", args, f.calls, *built, out.String())
		}
		if !strings.Contains(errw.String(), ".loops/advisories/findings") || !strings.Contains(errw.String(), "nothing was filed") {
			t.Errorf("%v: the refusal names the findings directory and what to do: %q", args, errw.String())
		}
	}
}

func TestLaneMarkerRefuses(t *testing.T) {
	env := func(k string) string {
		if k == "LOOPS_ADVISORY_LANE" {
			return "1"
		}
		return ""
	}
	subs := [][]string{
		{"init", "--human", "h"}, {"sync"}, {"status"}, {"watch", "--once"}, {"work"}, {"work", "adv-1"}, {"run"},
		{"finish", "adv-1", "--status", "done"}, {"file", "--title", "t"}, {"clean"}, {"summary"}, {"nope"}, {},
	}
	for _, src := range [][]string{nil, {"--source", "issues"}, {"--source", "advisories"}} {
		for _, sub := range subs {
			f := &fakeAdvisor{}
			a, out, errw, built := advisoryApp(f)
			a.Getenv = env
			args := append(append([]string{"backlog"}, src...), sub...)
			if code := a.Run(context.Background(), args); code != 1 {
				t.Errorf("%v exit %d, want 1", args, code)
			}
			if *built != 0 || len(f.calls) != 0 || out.Len() != 0 {
				t.Errorf("%v built a service (built %d, calls %v)", args, *built, f.calls)
			}
			if !strings.Contains(errw.String(), "LOOPS_ADVISORY_LANE") || !strings.Contains(errw.String(), "findings") {
				t.Errorf("%v: the refusal says why and what to do: %q", args, errw.String())
			}
		}
	}
	a, _, _, built := advisoryApp(&fakeAdvisor{})
	a.Getenv = func(string) string { return "" }
	if a.Run(context.Background(), []string{"backlog", "--source", "advisories", "summary"}) != 0 || *built != 1 {
		t.Fatal("an unset marker refuses nothing")
	}
}
