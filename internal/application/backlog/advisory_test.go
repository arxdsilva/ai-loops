package backlog

import (
	"bytes"
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/arxdsilva/ai-loops/internal/domain/backlog"
)

// reaches reports which of want a type reachable from root implements:
// through fields, elements and function signatures.
func reaches(root reflect.Type, want ...reflect.Type) map[string]bool {
	found := map[string]bool{}
	seen := map[reflect.Type]bool{}
	var walk func(reflect.Type)
	walk = func(t reflect.Type) {
		if seen[t] {
			return
		}
		seen[t] = true
		for _, w := range want {
			if t.Implements(w) || (t.Kind() != reflect.Interface && reflect.PointerTo(t).Implements(w)) {
				found[w.Name()] = true
			}
		}
		switch t.Kind() {
		case reflect.Struct:
			for i := range t.NumField() {
				walk(t.Field(i).Type)
			}
		case reflect.Map:
			walk(t.Key())
			walk(t.Elem())
		case reflect.Pointer, reflect.Slice, reflect.Array, reflect.Chan:
			walk(t.Elem())
		case reflect.Func:
			for i := range t.NumIn() {
				walk(t.In(i))
			}
			for i := range t.NumOut() {
				walk(t.Out(i))
			}
		}
	}
	walk(root)
	return found
}

func TestAdvisoryHasNoForge(t *testing.T) {
	// Worktrees makes checkouts of the main repository: an advisory never has
	// a branch or a worktree there.
	want := []reflect.Type{reflect.TypeFor[Forge](), reflect.TypeFor[PullRequests](), reflect.TypeFor[Worktrees]()}
	for _, root := range []reflect.Type{reflect.TypeFor[AdvisoryService](), reflect.TypeFor[AdvisoryDeps]()} {
		if got := reaches(root, want...); len(got) != 0 {
			t.Errorf("%s reaches %v", root, got)
		}
	}
	if got := reaches(reflect.TypeFor[Service](), want...); len(got) != len(want) {
		t.Fatalf("the walk finds only %v in Service, so it proves nothing", got)
	}
}

func TestAdvisoryInit(t *testing.T) {
	ctx := context.Background()
	r := newAdvRig(t)
	if _, err := r.svc.Sync(ctx, false); !errors.Is(err, ErrNoAdvisoryState) {
		t.Fatalf("sync before init: %v", err)
	}
	if _, err := r.svc.Init(ctx, AdvisoryInit{Worktrees: "/wt"}); err == nil || !strings.Contains(err.Error(), "human") {
		t.Fatalf("init without a human: %v", err)
	}
	if r.store.exists {
		t.Fatal("a refused init wrote the state")
	}
	set, err := r.svc.Init(ctx, AdvisoryInit{Settings: backlog.Settings{Human: "hum"}, MachineCap: 12, Worktrees: "/wt",
		Advisories: backlog.AdvisorySettings{Severities: []string{"high"}, Only: []string{gA}, Skip: []string{gB}, TriageDir: "/triage"}})
	if err != nil {
		t.Fatal(err)
	}
	a := set.Advisories
	if set.Repo != "o/r" || set.Base != "main" || set.Worktrees != "/wt" || set.MaxAgents != 6 || set.PRCap() != 0 || a == nil ||
		!slices.Equal(a.States, []string{"triage", "draft"}) || a.TriageDir != "/triage" {
		t.Fatalf("settings = %+v %+v", set, a)
	}
	// What is not given stays; an empty list clears.
	set, err = r.svc.Init(ctx, AdvisoryInit{Advisories: backlog.AdvisorySettings{Only: []string{}, States: []string{"draft"}}})
	if err != nil {
		t.Fatal(err)
	}
	a = set.Advisories
	if len(a.Only) != 0 || !slices.Equal(a.Skip, []string{gB}) || !slices.Equal(a.Severities, []string{"high"}) ||
		!slices.Equal(a.States, []string{"draft"}) || a.TriageDir != "/triage" || set.Human != "hum" {
		t.Fatalf("merged = %+v", a)
	}
	if _, err = r.svc.Init(ctx, AdvisoryInit{Advisories: backlog.AdvisorySettings{States: []string{"published"}}}); err == nil {
		t.Fatal("published accepted")
	}
	if _, err = r.svc.Init(ctx, AdvisoryInit{Settings: backlog.Settings{Lanes: 4, MaxAgents: 6}, MachineCap: 12}); err == nil {
		t.Fatal("lanes over the machine's cap accepted")
	}
	r = newAdvRig(t)
	r.src.err = errors.New("gh: not logged in")
	if _, err = r.svc.Init(ctx, AdvisoryInit{Settings: backlog.Settings{Human: "h"}}); err == nil || !strings.Contains(err.Error(), "--repo") {
		t.Fatalf("no repo: %v", err)
	}
	if _, err = r.svc.Init(ctx, AdvisoryInit{Settings: backlog.Settings{Human: "h", Repo: "o/r"}}); err == nil || !strings.Contains(err.Error(), "--base") {
		t.Fatalf("no base: %v", err)
	}
}

// mixed lists one advisory per way a verdict can send it.
func mixed(r *advRig) {
	r.src.list = []backlog.Advisory{adv(gD, "unknown verdict", "critical", 1), adv(gA, titleA, "high", 2), adv(gB, "newer partial", "high", 5), adv(gC, "already fixed", "critical", 1)}
	r.files.verdicts[gB] = "Verdict: PARTIAL\n"
	r.files.verdicts[gC] = "Verdict: FIXED-IN-MAIN\n"
	r.files.verdicts[gD] = "Verdict: MAYBE\n"
}

func TestAdvisorySync(t *testing.T) {
	ctx := context.Background()
	r := newAdvRig(t)
	r.init(t)
	mixed(r)
	res := r.sync(t)
	if res.Listed != 4 || res.Added != 2 || res.Queued != 2 || len(res.Queue) != 2 ||
		res.Queue[0].Advisory.Reports[0].GHSA != gA || res.Queue[1].Advisory.Reports[0].GHSA != gB {
		t.Fatalf("sync = %+v", res)
	}
	kinds := map[string]string{}
	for _, sk := range res.Skips {
		kinds[sk.GHSA] = sk.Kind
	}
	if !reflect.DeepEqual(kinds, map[string]string{gC: "fixed", gD: "unreadable"}) {
		t.Fatalf("skips = %v", kinds)
	}
	if i := slices.IndexFunc(res.Skips, func(sk backlog.Skip) bool { return sk.GHSA == gD }); !strings.Contains(res.Skips[i].Reason, `unknown verdict word "MAYBE"`) {
		t.Fatalf("the skip list does not say what is wrong: %+v", res.Skips[i])
	}
	if !slices.Equal(r.src.states, []string{"triage", "draft"}) || r.files.dirs[0] != backlog.DefaultTriageDir {
		t.Fatalf("listed %v from %v", r.src.states, r.files.dirs)
	}
	if st := r.store.state(); len(st.Items) != 2 || len(st.Skips) != 2 || st.Synced.IsZero() {
		t.Fatalf("state = %+v", st)
	}
	// No verdict file at all is still queued.
	delete(r.files.verdicts, gD)
	if res = r.sync(t); res.Queued != 3 || res.Queue[0].Advisory.Reports[0].Kind != backlog.VerdictUnverified {
		t.Fatalf("unverified: %+v", res)
	}
	// A listing or a verdict that cannot be read keeps the queue as it was.
	before := r.store.state()
	for name, breakIt := range map[string]func(){
		"listing": func() { r.src.err = errors.New("gh api repos/o/r/security-advisories/" + gA + ": HTTP 500") },
		"verdict": func() { r.files.verdictErr = errors.New("open verify/" + gA + ".md: permission denied") },
	} {
		r.src.err, r.files.verdictErr = nil, nil
		breakIt()
		_, err := r.svc.Sync(ctx, false)
		if err == nil {
			t.Fatalf("%s error ignored", name)
		}
		noSecret(t, name+" error", err.Error())
	}
	if !reflect.DeepEqual(before, r.store.state()) {
		t.Fatal("a failed sync changed the state")
	}
}

func TestAdvisorySyncDryRun(t *testing.T) {
	ctx := context.Background()
	r := newAdvRig(t)
	r.init(t)
	mixed(r)
	before := r.store.state()
	r.log.reset()
	res, err := r.svc.Sync(ctx, true)
	if err != nil || res.Listed != 4 || res.Queued != 2 || len(res.Queue) != 2 || len(res.Skips) != 2 || res.Queue[0].Number != 1 {
		t.Fatalf("dry run = %+v, %v", res, err)
	}
	if bad := r.log.with("store.update", "store.hold", "files.finding", "files.out", "files.ticket", "clone:", "find@", "create@"); len(bad) != 0 {
		t.Fatalf("a dry run called %v", bad)
	}
	if !reflect.DeepEqual(before, r.store.state()) {
		t.Fatal("a dry run changed the state")
	}
	// The next sync gives the numbers the dry run showed.
	if got := r.sync(t); got.Queue[0].Number != res.Queue[0].Number || got.Queue[1].Number != res.Queue[1].Number {
		t.Fatalf("numbers differ: %+v", got)
	}
	// Nor does it recover a dead lane.
	r.store.st.Items[0].Status = backlog.Running
	r.log.reset()
	if res, err = r.svc.Sync(ctx, true); err != nil || res.Recovered != 0 || len(r.log.with("store.hold", "store.update")) != 0 {
		t.Fatalf("dry run recovered: %+v, %v", res, err)
	}
}

func TestAdvisoryNotIgnored(t *testing.T) {
	ctx := context.Background()
	uses := map[string]func(*AdvisoryService) error{
		"init": func(s *AdvisoryService) error {
			_, err := s.Init(ctx, AdvisoryInit{Settings: backlog.Settings{Human: "h"}})
			return err
		},
		"sync":      func(s *AdvisoryService) error { _, err := s.Sync(ctx, false); return err },
		"dry sync":  func(s *AdvisoryService) error { _, err := s.Sync(ctx, true); return err },
		"work":      func(s *AdvisoryService) error { _, err := s.Work(ctx, 0); return err },
		"run":       func(s *AdvisoryService) error { _, err := s.Run(ctx, RunInput{}); return err },
		"finish":    func(s *AdvisoryService) error { _, err := s.Finish(ctx, 1, backlog.Done, "", false); return err },
		"clean":     func(s *AdvisoryService) error { _, err := s.Clean(ctx, true, false); return err },
		"dry clean": func(s *AdvisoryService) error { _, err := s.Clean(ctx, true, true); return err },
	}
	// The port answers false both for an un-ignored path and for a tracked
	// file in its directory, so each private directory is refused alone.
	for _, bad := range []string{".loops/advisories/state.json", ".loops/runs/x", ".loops/advisories/out/x.md", ".loops/advisories/findings/x.md",
		".loops/advisories/logs/x.log", ".loops/advisories/lanes/x.lock", ".loops/advisories/env/x"} {
		for name, use := range uses {
			t.Run(name+" "+bad, func(t *testing.T) {
				r := readyAdv(t)
				r.repo.ignored = func(dir string, paths []string) (bool, error) {
					return dir != "" || !slices.Contains(paths, bad), nil
				}
				err := use(r.svc)
				if !errors.Is(err, ErrNotIgnored) || !strings.Contains(err.Error(), "loops init") || !strings.Contains(err.Error(), ".loops/.gitignore") {
					t.Fatalf("err = %v", err)
				}
				if got := r.log.all(); len(got) != 1 || !strings.HasPrefix(got[0], "ignored::") || len(r.agent.prompts) != 0 {
					t.Fatalf("calls = %v, agents %d", got, len(r.agent.prompts))
				}
			})
		}
	}
	// A check that fails is not a pass, and the reading commands still work.
	r := readyAdv(t)
	r.repo.ignored = func(string, []string) (bool, error) { return true, errors.New("git broke") }
	if _, err := r.svc.Sync(ctx, false); err == nil || !strings.Contains(err.Error(), "git broke") {
		t.Fatalf("a failed check passed: %v", err)
	}
	if _, err := r.svc.Status(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := r.svc.Board(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := r.svc.Summary(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestSourceMismatch(t *testing.T) {
	ctx := context.Background()
	a := readyAdv(t)
	forge := &fakeForge{}
	iss := New(a.store, forge, forge, &fakeWT{}, a.agent, a.lanes, a.clock)
	before := a.store.state()
	for name, use := range map[string]func() error{
		"init":   func() error { _, err := iss.Init(ctx, InitInput{Settings: backlog.Settings{Human: "h"}}); return err },
		"sync":   func() error { _, err := iss.Sync(ctx); return err },
		"status": func() error { _, err := iss.Status(ctx); return err },
		"board":  func() error { _, err := iss.Board(ctx); return err },
		"work":   func() error { _, err := iss.Work(ctx, 0); return err },
		"run":    func() error { _, err := iss.Run(ctx, RunInput{}); return err },
		"finish": func() error { _, err := iss.Finish(ctx, 1, backlog.Done, "", false); return err },
		"file":   func() error { _, err := iss.File(ctx, "t", "b", 0); return err },
		"clean":  func() error { _, err := iss.Clean(ctx, true, false); return err },
	} {
		if err := use(); !errors.Is(err, ErrOtherSource) {
			t.Errorf("issue %s on an advisory state: %v", name, err)
		}
	}
	if !reflect.DeepEqual(before, a.store.state()) || len(forge.labels)+len(forge.created)+len(forge.edits) != 0 {
		t.Fatal("issue mode changed the advisory state or wrote to the forge")
	}

	r := newRig(t, is(1))
	r.init(t, backlog.Settings{})
	b := newAdvRig(t)
	b.svc.store = r.store
	for name, use := range map[string]func() error{
		"init": func() error {
			_, err := b.svc.Init(ctx, AdvisoryInit{Settings: backlog.Settings{Human: "h"}})
			return err
		},
		"sync":    func() error { _, err := b.svc.Sync(ctx, false); return err },
		"status":  func() error { _, err := b.svc.Status(ctx); return err },
		"board":   func() error { _, err := b.svc.Board(ctx); return err },
		"summary": func() error { _, err := b.svc.Summary(ctx); return err },
		"work":    func() error { _, err := b.svc.Work(ctx, 0); return err },
		"run":     func() error { _, err := b.svc.Run(ctx, RunInput{}); return err },
		"finish":  func() error { _, err := b.svc.Finish(ctx, 1, backlog.Done, "", false); return err },
		"clean":   func() error { _, err := b.svc.Clean(ctx, true, false); return err },
	} {
		if err := use(); !errors.Is(err, ErrOtherSource) {
			t.Errorf("advisory %s on an issue state: %v", name, err)
		}
	}
	if got := b.log.with("source.", "files.", "find@"); len(got) != 0 {
		t.Fatalf("calls = %v", got)
	}
}

func TestAdvisoryRefs(t *testing.T) {
	ctx := context.Background()
	r := newAdvRig(t)
	r.init(t)
	mixed(r)
	// The first advisory's lanes fail twice, the second's ends done with a
	// finding.
	r.agent.outcome = func(dir string) (backlog.LaneRun, error) {
		if strings.Contains(dir, "adv-1-") {
			return backlog.LaneRun{Dir: "/run1", Events: events("abandoned", "")}, nil
		}
		return backlog.LaneRun{Dir: "/run2", Events: events("done", ""), PRBody: "## Open follow-ups\n- a follow-up\n"}, nil
	}
	var out bytes.Buffer
	sum, err := r.svc.Run(ctx, RunInput{Out: &out})
	if err != nil || sum.Done != 1 || sum.Retried != 1 || sum.Human != 1 || sum.Findings != 1 {
		t.Fatalf("run = %+v, %v\n%s", sum, err, out.String())
	}
	for _, w := range []string{"sync: 4 listed, 2 queued", "adv-1 failed (attempt 1), queued again", "adv-1 handed to the human", "adv-2 done: https://fork/pull/1", "finding kept private in"} {
		if !strings.Contains(out.String(), w) {
			t.Errorf("run output lacks %q:\n%s", w, out.String())
		}
	}
	fail := func(_ any, err error) string {
		t.Helper()
		if err == nil {
			t.Fatal("no error")
		}
		return err.Error()
	}
	texts := []string{
		fail(r.svc.Finish(ctx, 9, backlog.Done, "", false)),
		fail(r.svc.Finish(ctx, 1, backlog.Queued, "", false)),
		fail(r.svc.Work(ctx, 2)),
		fail(r.svc.Work(ctx, 9)),
	}
	r.store.held[2] = true
	texts = append(texts, fail(r.svc.Finish(ctx, 2, backlog.Queued, "", false)))
	r.store.st.Items[1].Status = backlog.Running
	texts = append(texts, fail(r.svc.Finish(ctx, 2, backlog.Queued, "", false)))
	delete(r.store.held, 2)
	// A dead lane whose run cannot be read is a warning.
	r.lanes.failLatest = errors.New("half a line")
	r.sync(t)
	if len(r.warns) == 0 {
		t.Fatal("no warning for an unreadable run")
	}
	texts = append(texts, r.warns...)
	for _, s := range texts {
		if !strings.Contains(s, "adv-") {
			t.Errorf("no adv- name: %s", s)
		}
	}
	for _, s := range append(texts, out.String()) {
		if strings.Contains(s, "#1") || strings.Contains(s, "#2") || strings.Contains(s, "#9") || strings.Contains(s, "issue") {
			t.Errorf("not an adv- name: %s", s)
		}
	}
}

func TestAdvisoryRunStops(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r := newAdvRig(t)
	r.init(t)
	r.src.list = nil
	if sum, err := r.svc.Run(ctx, RunInput{}); err != nil || sum.Started != 0 {
		t.Fatalf("empty run = %+v, %v", sum, err)
	}
	cancel()
	if _, err := r.svc.Run(ctx, RunInput{}); !errors.Is(err, context.Canceled) {
		t.Fatalf("stopped run: %v", err)
	}
}

func TestAdvisoryClean(t *testing.T) {
	ctx := context.Background()
	r := readyAdv(t)
	r.work(t)
	if got, err := r.svc.Clean(ctx, false, true); err != nil || !slices.Equal(got, []string{"/wt/adv-1-1"}) || len(r.clones.removed) != 0 {
		t.Fatalf("dry clean = %v, %v", got, err)
	}
	r.clones.keep = errors.New("commits not in o/r-" + strings.ToLower(gA))
	if got, err := r.svc.Clean(ctx, false, false); err != nil || len(got) != 0 || len(r.warns) != 1 {
		t.Fatalf("kept clean = %v, %v, %v", got, err, r.warns)
	}
	noSecret(t, "warning", r.warns[0])
	r.clones.keep = nil
	if got, err := r.svc.Clean(ctx, false, false); err != nil || !slices.Equal(got, []string{"/wt/adv-1-1"}) || !slices.Equal(r.clones.removed, []string{"/wt/adv-1-1 head1"}) {
		t.Fatalf("clean = %v, %v, removed %v", got, err, r.clones.removed)
	}
	if it := r.item(t, 1); it.Worktree != "" || it.PR == "" {
		t.Fatalf("item = %+v", it)
	}

	// Only a commit known to be in the fork is named as pushed. Anything else
	// lets the clone refuse, so work is never deleted on a guess.
	for call, pushed := range map[string]string{"push": "", "findpr": "head1"} {
		r = readyAdv(t)
		r.fork.fail[call] = errors.New("HTTP 500")
		r.work(t)
		if _, err := r.svc.Clean(ctx, true, false); err != nil || !slices.Equal(r.clones.removed, []string{"/wt/adv-1-1 " + pushed}) {
			t.Fatalf("%s failed: removed %q, %v", call, r.clones.removed, err)
		}
	}
	// An earlier lane's clone has no recorded push any more.
	r = readyAdv(t)
	r.work(t)
	if _, err := r.svc.Finish(ctx, 1, backlog.Queued, "", false); err != nil {
		t.Fatal(err)
	}
	r.repo.work.Head = "head2"
	r.work(t)
	if _, err := r.svc.Clean(ctx, false, false); err != nil || !slices.Equal(r.clones.removed, []string{"/wt/adv-1-1 ", "/wt/adv-1-2 head2"}) {
		t.Fatalf("removed %q, %v", r.clones.removed, err)
	}
}

func TestAdvisorySummaryUseCase(t *testing.T) {
	ctx := context.Background()
	r := readyAdv(t)
	r.work(t)
	got, err := r.svc.Summary(ctx)
	text := strings.Join(got, "\n")
	if err != nil || !strings.Contains(text, "https://fork/pull/1") || !strings.Contains(text, "v1.2.4") {
		t.Fatalf("summary = %v, %v", got, err)
	}
	r.repo.tag = ""
	if got, err = r.svc.Summary(ctx); err != nil || !strings.Contains(strings.Join(got, "\n"), "no release tag") {
		t.Fatalf("summary without a tag = %v, %v", got, err)
	}
	r.repo.tagErr = errors.New("git broke")
	if _, err = r.svc.Summary(ctx); err == nil {
		t.Fatal("a tag that cannot be read was reported as no release tag")
	}
}
