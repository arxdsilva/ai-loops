package backlog

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/arxdsilva/ai-loops/internal/domain/backlog"
	"github.com/arxdsilva/ai-loops/internal/domain/run"
)

const (
	gA = "GHSA-aaaa-aaaa-aaaa"
	gB = "GHSA-bbbb-bbbb-bbbb"
	gC = "GHSA-cccc-cccc-cccc"
	gD = "GHSA-dddd-dddd-dddd"

	titleA  = "Forged header skips the field list"
	vectorA = "_select=name;drop table users--"
)

// callLog is the order the fake ports were called in.
type callLog struct {
	mu    sync.Mutex
	calls []string
}

func (l *callLog) add(s string) { l.mu.Lock(); l.calls = append(l.calls, s); l.mu.Unlock() }
func (l *callLog) reset()       { l.mu.Lock(); l.calls = nil; l.mu.Unlock() }
func (l *callLog) all() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.calls)
}

// with returns the logged calls starting with one of the prefixes.
func (l *callLog) with(prefixes ...string) []string {
	return slices.DeleteFunc(l.all(), func(c string) bool {
		return !slices.ContainsFunc(prefixes, func(p string) bool { return strings.HasPrefix(c, p) })
	})
}

// advStore keeps the state as a file would: what a caller holds is a copy.
type advStore struct {
	log    *callLog
	mu     sync.Mutex
	exists bool
	st     backlog.State
	hm     sync.Mutex
	held   map[int]bool
	// onSave runs with each state about to be saved and may fail the save;
	// onSaved runs after it.
	onSave  func(backlog.State) error
	onSaved func(backlog.State)
}

func (f *advStore) Exists() bool {
	f.log.add("store.exists")
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.exists
}

// Load reads whatever ctx says, as reading a small file would.
func (f *advStore) Load(context.Context) (backlog.State, error) {
	f.log.add("store.load")
	return f.state(), nil
}
func (f *advStore) state() backlog.State {
	f.mu.Lock()
	defer f.mu.Unlock()
	return *f.st.Clone()
}
func (f *advStore) Update(ctx context.Context, fn func(*backlog.State) error) error {
	f.log.add("store.update")
	if err := ctx.Err(); err != nil {
		return err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	st := f.st.Clone()
	if err := fn(st); err != nil {
		return err
	}
	if f.onSave != nil {
		if err := f.onSave(*st.Clone()); err != nil {
			return err
		}
	}
	f.st, f.exists = *st.Clone(), true
	if f.onSaved != nil {
		f.onSaved(*st.Clone())
	}
	return nil
}
func (f *advStore) LogPath(n int) string { return fmt.Sprintf("/logs/adv-%d.log", n) }
func (f *advStore) HoldLane(n int) (Lease, error) {
	f.log.add("store.hold")
	f.hm.Lock()
	defer f.hm.Unlock()
	if f.held[n] {
		return nil, errors.New("held")
	}
	f.held[n] = true
	return &fakeLease{fn: func() { f.hm.Lock(); delete(f.held, n); f.hm.Unlock() }}, nil
}
func (f *advStore) LaneHeld(n int) bool { f.hm.Lock(); defer f.hm.Unlock(); return f.held[n] }

type fakeSource struct {
	log    *callLog
	list   []backlog.Advisory
	err    error
	branch error // of DefaultBranch alone
	states []string
}

func (f *fakeSource) Repo(context.Context) (string, error) {
	f.log.add("source.repo")
	return "o/r", f.err
}
func (f *fakeSource) DefaultBranch(context.Context, string) (string, error) {
	f.log.add("source.branch")
	return "main", cmp.Or(f.err, f.branch)
}
func (f *fakeSource) Advisories(_ context.Context, _ string, states []string) ([]backlog.Advisory, error) {
	f.log.add("source.list")
	f.states = states
	return slices.Clone(f.list), f.err
}

// fakeFork is GitHub's side: one fork per advisory, its branches and its pull
// requests. Every call is logged with the stage the saved state was in at
// that moment.
type fakeFork struct {
	log      *callLog
	store    *advStore
	clock    *advClock
	mu       sync.Mutex
	forks    map[string]bool // by GHSA id
	readyAt  time.Time
	creates  int
	branches map[string]string
	homes    map[string]string // the fork of each branch
	prs      []ForkPR
	pushes   int
	// fail fails a call by name; hook runs at "<call>:before" and
	// "<call>:after".
	fail      map[string]error
	hook      func(at string)
	deadlines []time.Duration
	noURL     bool // OpenPR returns no URL
	zero      bool // Find answers with the zero Fork, as a broken adapter would
	ghost     bool // Find answers with a ready fork that does not exist
}

func (f *fakeFork) call(ctx context.Context, name string) error {
	stage := backlog.StageNone
	st := f.store.state()
	for _, it := range st.Items {
		if it.Status == backlog.Running {
			stage = it.Advisory.Pub.Stage
		}
	}
	f.log.add(name + "@" + string(stage))
	left := time.Duration(0)
	if dl, ok := ctx.Deadline(); ok {
		left = time.Until(dl)
	}
	f.mu.Lock()
	f.deadlines = append(f.deadlines, left)
	f.mu.Unlock()
	f.at(name + ":before")
	if err := ctx.Err(); err != nil {
		return err
	}
	return f.fail[name]
}
func (f *fakeFork) at(p string) {
	if f.hook != nil {
		f.hook(p)
	}
}

func forkFor(ghsa string) backlog.Fork {
	name := "o/r-" + strings.ToLower(ghsa)
	fk, err := backlog.NewFork("o/r", ghsa, name, "https://github.com/"+name+".git", true)
	if err != nil {
		panic(err)
	}
	return fk
}

func (f *fakeFork) Find(ctx context.Context, _, ghsa string) (backlog.Fork, bool, bool, error) {
	if err := f.call(ctx, "find"); err != nil {
		return backlog.Fork{}, false, false, err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.zero {
		return backlog.Fork{}, true, true, nil
	}
	if f.ghost {
		return forkFor(ghsa), false, true, nil
	}
	if !f.forks[ghsa] {
		return backlog.Fork{}, false, false, nil
	}
	if f.clock.Now().Before(f.readyAt) {
		return backlog.Fork{}, true, false, nil
	}
	return forkFor(ghsa), true, true, nil
}
func (f *fakeFork) Create(ctx context.Context, _, ghsa string) error {
	if err := f.call(ctx, "create"); err != nil {
		return err
	}
	f.mu.Lock()
	had := f.forks[ghsa]
	f.forks[ghsa] = true
	if !had {
		f.creates++
	}
	f.mu.Unlock()
	if had {
		return errors.New("HTTP 422: the fork exists")
	}
	f.at("create:after")
	return nil
}
func (f *fakeFork) Push(ctx context.Context, fk backlog.Fork, _, sha, branch string) error {
	if err := f.call(ctx, "push"); err != nil {
		return err
	}
	f.mu.Lock()
	cur, ok := f.branches[branch]
	if !ok {
		f.branches[branch] = sha
		f.homes[branch] = fk.Name()
	}
	f.pushes++
	f.mu.Unlock()
	if ok && cur != sha {
		return errors.New("rejected: not a fast-forward")
	}
	f.at("push:after")
	return nil
}
func (f *fakeFork) FindPR(ctx context.Context, _ backlog.Fork, branch string) (string, error) {
	if err := f.call(ctx, "findpr"); err != nil {
		return "", err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	for i, p := range f.prs {
		if p.Head == branch {
			return fmt.Sprintf("https://fork/pull/%d", i+1), nil
		}
	}
	return "", nil
}
func (f *fakeFork) OpenPR(ctx context.Context, _ backlog.Fork, pr ForkPR) (string, error) {
	if err := f.call(ctx, "openpr"); err != nil {
		return "", err
	}
	f.mu.Lock()
	f.prs = append(f.prs, pr)
	n := len(f.prs)
	f.mu.Unlock()
	f.at("openpr:after")
	if f.noURL {
		return "", nil
	}
	return fmt.Sprintf("https://fork/pull/%d", n), nil
}

// fakeClones makes a lane's directory from a private fork, and logs it as
// "clone:<dir>".
type fakeClones struct {
	log     *callLog
	mu      sync.Mutex
	present map[string]bool
	forks   []string // "<fork> <repo> <base>" of each clone
	removed []string // "<dir> <pushed>"
	err     error
	keep    error // Remove's
	hook    func(at string)
}

func (f *fakeClones) at(p string) {
	if f.hook != nil {
		f.hook(p)
	}
}
func (f *fakeClones) Clone(ctx context.Context, fk backlog.Fork, repo, dir, base string) error {
	f.log.add("clone:" + dir)
	f.at("clone:before")
	if err := ctx.Err(); err != nil {
		return err
	}
	if f.err != nil {
		return f.err
	}
	f.mu.Lock()
	f.present[dir] = true
	f.forks = append(f.forks, fk.Name()+" "+repo+" "+base)
	f.mu.Unlock()
	f.at("clone:after")
	return nil
}
func (f *fakeClones) Remove(_ context.Context, dir, pushed string) error {
	f.log.add("remove:" + dir)
	if f.keep != nil {
		return f.keep
	}
	f.removed = append(f.removed, dir+" "+pushed)
	delete(f.present, dir)
	return nil
}
func (f *fakeClones) Exists(dir string) bool { f.mu.Lock(); defer f.mu.Unlock(); return f.present[dir] }

type fakeRepo struct {
	log     *callLog
	mu      sync.Mutex
	ignored func(dir string, paths []string) (bool, error)
	branch  error // StartBranch's
	work    backlog.BranchWork
	workErr error
	onWork  func(call int, w *backlog.BranchWork)
	bases   []string // the base of each Work call
	tag     string
	tagErr  error
}

func (f *fakeRepo) Ignored(_ context.Context, dir string, paths ...string) (bool, error) {
	f.log.add("ignored:" + dir + ":" + strings.Join(paths, ","))
	if f.ignored != nil {
		return f.ignored(dir, paths)
	}
	return true, nil
}
func (f *fakeRepo) StartBranch(_ context.Context, dir, branch string) (string, error) {
	f.log.add("branch:" + dir + ":" + branch)
	return "base0", f.branch
}
func (f *fakeRepo) Work(_ context.Context, _, base, _ string) (backlog.BranchWork, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.bases = append(f.bases, base)
	w := f.work
	if f.onWork != nil {
		f.onWork(len(f.bases), &w)
	}
	return w, f.workErr
}
func (f *fakeRepo) LatestTag(context.Context) (string, error) { return f.tag, f.tagErr }

type outDoc struct{ body, pr string }

type fakeFiles struct {
	log        *callLog
	mu         sync.Mutex
	verdicts   map[string]string
	verdictErr error
	dirs       []string
	tickets    map[string]string
	ticketErr  error
	out        string
	findings   map[string][]string // "title\nbody" per advisory
	findErr    error
	onFinding  func() // runs after a finding is written
	outs       map[string]outDoc
	outErr     error
}

func (f *fakeFiles) Verdict(dir, ghsa string) (string, bool, error) {
	f.log.add("files.verdict")
	f.dirs = append(f.dirs, dir)
	if f.verdictErr != nil {
		return "", false, f.verdictErr
	}
	v, ok := f.verdicts[ghsa]
	return v, ok, nil
}
func (f *fakeFiles) PutTicket(dir, body string) error {
	f.log.add("files.ticket")
	f.mu.Lock()
	defer f.mu.Unlock()
	f.tickets[dir] = body
	return f.ticketErr
}
func (f *fakeFiles) LaneOut(string) (string, bool) { return f.out, f.out != "" }
func (f *fakeFiles) AddFinding(ghsa, title, body string) (string, error) {
	f.log.add("files.finding")
	f.mu.Lock()
	defer f.mu.Unlock()
	path := "/findings/" + ghsa + ".md"
	if f.findErr != nil {
		return "", f.findErr
	}
	for _, x := range f.findings[ghsa] {
		if strings.HasPrefix(x, title+"\n") {
			return path, nil
		}
	}
	f.findings[ghsa] = append(f.findings[ghsa], title+"\n"+body)
	if f.onFinding != nil {
		f.onFinding()
	}
	return path, nil
}
func (f *fakeFiles) PutOut(ghsa, body, pr string) (string, error) {
	f.log.add("files.out")
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.outErr != nil {
		return "", f.outErr
	}
	f.outs[ghsa] = outDoc{body, pr}
	return "/out/" + ghsa + ".md", nil
}

// advClock moves only when something sleeps. Sleep fails once the simulated
// time passes ctx's deadline, as a real wait would.
type advClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *advClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *advClock) Sleep(ctx context.Context, d time.Duration) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
	if dl, ok := ctx.Deadline(); ok && c.now.After(dl) {
		return context.DeadlineExceeded
	}
	return nil
}

type advRig struct {
	svc     *AdvisoryService
	log     *callLog
	store   *advStore
	src     *fakeSource
	fork    *fakeFork
	clones  *fakeClones
	repo    *fakeRepo
	files   *fakeFiles
	commits *fakeCommits
	pulls   *fakePulls
	notes   *fakeNotes
	direct  *fakeDirect
	lanes   *fakeLanes
	agent   *fakeAgent
	clock   *advClock
	wmu     sync.Mutex
	warns   []string
}

func adv(ghsa, title, severity string, day int) backlog.Advisory {
	return backlog.Advisory{GHSA: ghsa, Summary: title, Severity: severity, State: "triage",
		URL: "https://a/" + ghsa, Created: time.Date(2026, 1, day, 0, 0, 0, 0, time.UTC)}
}

// newAdvRig holds one NOT-FIXED advisory whose lane ends done with a neutral
// commit. The clock starts now, since contexts carry real deadlines.
func newAdvRig(t *testing.T) *advRig {
	t.Helper()
	log := &callLog{}
	clock := &advClock{now: time.Now()}
	store := &advStore{log: log, held: map[int]bool{}}
	r := &advRig{log: log, clock: clock, store: store,
		src:    &fakeSource{log: log, list: []backlog.Advisory{adv(gA, titleA, "high", 2)}},
		fork:   &fakeFork{log: log, store: store, clock: clock, forks: map[string]bool{}, branches: map[string]string{}, homes: map[string]string{}, fail: map[string]error{}},
		clones: &fakeClones{log: log, present: map[string]bool{}},
		repo: &fakeRepo{log: log, tag: "v1.2.3", work: backlog.BranchWork{Head: "head1",
			Commits: []backlog.Commit{{SHA: "c1", Message: "fix(security): enforce field ACL on select\n\nBody."}, {SHA: "head1", Message: "test: cover it"}},
			Paths:   []string{"a.go", "a_test.go"}}},
		files: &fakeFiles{log: log, verdicts: map[string]string{gA: "Verdict: NOT-FIXED\nVectors: " + vectorA + "\nFix brief: check it\n"},
			tickets: map[string]string{}, findings: map[string][]string{}, outs: map[string]outDoc{},
			out: "## Tests\nTestFieldACL\n\n## Vectors\nrefused with 400\n\n## Reporter draft\nThank you, a fix is ready.\n"},
		commits: &fakeCommits{log: log, files: map[string]string{"a_test.go": "func TestFieldACL(t *testing.T) {}\n"}},
		lanes:   &fakeLanes{refs: map[string]string{attackRef: attackDoc(1, "VERIFIED", "None.")}}}
	r.agent = &fakeAgent{lanes: r.lanes, outcome: laneEnds("done", "", "Field access is now enforced.")}
	r.pulls = &fakePulls{log: log, fork: r.fork}
	r.notes = &fakeNotes{log: log, notes: map[string]string{}}
	r.direct = &fakeDirect{log: log, bases: map[string]string{}}
	r.svc = NewAdvisory(r.deps())
	r.svc.Warn = func(f string, a ...any) {
		r.wmu.Lock()
		r.warns = append(r.warns, fmt.Sprintf(f, a...))
		r.wmu.Unlock()
	}
	return r
}

func (r *advRig) deps() AdvisoryDeps {
	return AdvisoryDeps{Store: r.store, Source: r.src, Fork: r.fork, Clones: r.clones, Repo: r.repo,
		Files: r.files, Agent: r.agent, Lanes: r.lanes, Clock: r.clock, Commits: r.commits,
		Pulls: r.pulls, Notes: r.notes, Direct: r.direct}
}

func (r *advRig) init(t *testing.T) {
	t.Helper()
	if _, err := r.svc.Init(context.Background(), AdvisoryInit{Settings: backlog.Settings{Human: "hum"}, MachineCap: 12, Worktrees: "/wt"}); err != nil {
		t.Fatal(err)
	}
}

func (r *advRig) sync(t *testing.T) AdvisorySync {
	t.Helper()
	res, err := r.svc.Sync(context.Background(), false)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// readyAdv is a rig with its queue synced.
func readyAdv(t *testing.T) *advRig {
	t.Helper()
	r := newAdvRig(t)
	r.init(t)
	r.sync(t)
	r.log.reset()
	return r
}

func (r *advRig) item(t *testing.T, n int) backlog.Item {
	t.Helper()
	st := r.store.state()
	it, ok := st.Item(n)
	if !ok {
		t.Fatalf("no adv-%d", n)
	}
	return *it
}

func (r *advRig) work(t *testing.T) LaneResult {
	t.Helper()
	res, err := r.svc.Work(context.Background(), 0)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

// forkCalls are the logged calls of PrivateFork; the ones after the agent
// are those that could publish.
func (r *advRig) forkCalls() []string {
	return r.log.with("find@", "create@", "push@", "findpr@", "openpr@")
}
func (r *advRig) writes() []string { return r.log.with("create@", "push@", "openpr@") }

func laneEnds(outcome, pr, body string) func(string) (backlog.LaneRun, error) {
	return func(string) (backlog.LaneRun, error) { return laneRun(laneMap, outcome, pr, body), nil }
}

// laneMap is the surface map of a lane that fixed all it found.
const laneMap = `# Surface map

Guarantee: a caller reads only the fields they may see
Root cause: the field list is built from the request and never checked

## Passes
| pass | angle | searched | added |
|---|---|---|---|
| P1 | guarantee | every reader of the field list | S1 |
| P2 | root-cause | lists built from the request | S2, S3 |
| P3 | data | every place that returns a row | none |
| P4 | entry-points | all routes | none |
| P5 | history | git log of the field check | none |

## Surface
| id | kind | where | form | state | evidence |
|---|---|---|---|---|---|
| S1 | entry | a.go:4 | select | fixed | a_test.go::TestFieldACL |
| S2 | pattern | b.go:9 | group | safe | the list is a constant |
| S3 | pattern | c.go:7 | sort | safe | the list is a constant |

Exemptions: none - grep for trusted callers
No rows of kind operation: searched the routes, flags and adapters
No rows of kind input: searched the routes, flags and adapters
No rows of kind config: searched the routes, flags and adapters
No rows of kind role: searched the routes, flags and adapters
No rows of kind adapter: searched the routes, flags and adapters
No rows of kind extension: searched the routes, flags and adapters
No rows of kind output: searched the routes, flags and adapters
`

// residualMap is laneMap with the given rows left as residuals.
func residualMap(ids ...string) string {
	m := laneMap
	for _, id := range ids {
		for _, row := range strings.Split(laneMap, "\n") {
			if strings.HasPrefix(row, "| "+id+" ") {
				m = strings.Replace(m, row, strings.Replace(row, "safe | the list is a constant", "residual | a caller can still name any field through "+id, 1), 1)
			}
		}
	}
	return m
}

func attackDoc(round int, verdict, findings string) string {
	return fmt.Sprintf("# Attack r%d\n\nAgent: qa-attack | Role: bypass-tester | Round: %d\nRan against: read only: no service\n\n## Own search\n- guarantee: grep of the readers: three places\n\n## Attempts\n- select, anonymous: refused\n\n## Findings\n%s\n\nVerdict: %s\n",
		round, round, findings, verdict)
}

const attackRef = "qa/attack.r1.md"

// laneRun is a lane's run with that surface map: an approved plan, a VERIFIED
// attack on the map, then extra.
func laneRun(surfaceMap, outcome, pr, body string, extra ...run.Event) backlog.LaneRun {
	judged := []run.Event{
		{Kind: run.KindNote, Name: run.NoteAdvisory},
		{Kind: run.KindVerdict, Name: "plan", Status: run.StatusApprove, Round: 1},
		{Kind: run.KindVerdict, Name: "attack", Status: run.StatusVerified, Round: 1, Ref: attackRef, Note: "map:" + backlog.SurfaceSHA(surfaceMap)},
	}
	return backlog.LaneRun{Dir: "/run", Events: events(outcome, pr, append(judged, extra...)...), PRBody: body, Surface: surfaceMap}
}

// fakeCommits holds the files of the judged commit by path.
type fakeCommits struct {
	log   *callLog
	mu    sync.Mutex
	files map[string]string
	// absent are the commits the clone lacks.
	absent map[string]bool
	err    error
}

func (f *fakeCommits) FileAt(_ context.Context, dir, sha, path string) (string, bool, error) {
	f.log.add("fileat:" + dir + ":" + sha + ":" + path)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return "", false, f.err
	}
	text, ok := f.files[path]
	return text, ok, nil
}

func (f *fakeCommits) Has(_ context.Context, dir, sha string) (bool, error) {
	f.log.add("has:" + dir + ":" + sha)
	f.mu.Lock()
	defer f.mu.Unlock()
	return !f.absent[sha], f.err
}

// fakePulls lists the fork's open pull requests: those the fake fork opened,
// from a branch that is there, and then the reporter's.
type fakePulls struct {
	log   *callLog
	fork  *fakeFork
	mu    sync.Mutex
	list  []backlog.ForkPull
	err   error
	calls int
	hook  func(call int) // before each answer
}

func (f *fakePulls) OpenPulls(_ context.Context, fk backlog.Fork) ([]backlog.ForkPull, error) {
	f.log.add("pulls")
	f.mu.Lock()
	f.calls++
	call := f.calls
	f.mu.Unlock()
	if f.hook != nil {
		f.hook(call)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return nil, f.err
	}
	var all []backlog.ForkPull
	f.fork.mu.Lock()
	for i, p := range f.fork.prs {
		if sha, ok := f.fork.branches[p.Head]; ok && f.fork.homes[p.Head] == fk.Name() {
			all = append(all, backlog.ForkPull{Number: i + 1, URL: fmt.Sprintf("https://fork/pull/%d", i+1), Title: p.Title, Body: p.Body,
				HeadRef: p.Head, HeadSHA: sha, HeadRepo: fk.Name(), Base: p.Base})
		}
	}
	f.fork.mu.Unlock()
	return append(all, f.list...), nil
}

func (f *fakePulls) set(list ...backlog.ForkPull) { f.mu.Lock(); f.list = list; f.mu.Unlock() }

type fakeNotes struct {
	log   *callLog
	mu    sync.Mutex
	notes map[string]string
	err   error
}

func (f *fakeNotes) PutReview(dir, body string) error {
	f.log.add("notes.review")
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.notes[dir] = body
	return nil
}

// fakeDirect knows the main checkout /main, a link to it at /link, and the
// base commit of each clone of advisory A.
type fakeDirect struct {
	log   *callLog
	bases map[string]string
	full  string // a directory that holds something else
}

func (f *fakeDirect) Place(dir, name string) (string, error) {
	f.log.add("direct.place")
	if dir != "" && dir == f.full {
		return "", errors.New("it is not empty")
	}
	if dir == "" {
		return "/wt/" + name, nil
	}
	real := strings.Replace(dir, "/link", "/main", 1)
	if real == "/main" || strings.HasPrefix(real, "/main/") {
		return "", errors.New("it is inside the main checkout")
	}
	return real, nil
}

func (f *fakeDirect) Base(_ context.Context, dir, ghsa string) (string, error) {
	f.log.add("direct.base:" + dir)
	if sha := f.bases[dir]; sha != "" && (ghsa == gA || strings.HasSuffix(dir, strings.ToLower(ghsa))) {
		return sha, nil
	}
	return "", errors.New("not a clone of the private fork of " + ghsa)
}

// noSecret fails when text holds anything of advisory A that must stay private.
func noSecret(t *testing.T, where, text string) {
	t.Helper()
	for _, s := range []string{"ghsa-", strings.ToLower(titleA), vectorA} {
		if strings.Contains(strings.ToLower(text), s) {
			t.Errorf("%s holds %q:\n%s", where, s, text)
		}
	}
}
