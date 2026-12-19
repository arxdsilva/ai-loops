//go:build unix

package loops

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/arxdsilva/ai-loops/internal/adapters/outbound/agentcmd"
	"github.com/arxdsilva/ai-loops/internal/domain/backlog"
)

func laneName(n int) string { return "adv-" + string(rune('0'+n)) + "-1" }

func TestAdvisoryLaneCannotReachForge(t *testing.T) {
	w := newWorld(t)
	w.withAttempts() // the fix lanes: every write a lane must not make
	baseBefore := w.refs(w.base)
	c := w.contain()
	s := w.runScenario()
	for i, r := range s.results {
		t.Logf("adv-%d: exit %d\n%s%s", i+1, r.code, r.out, r.errs)
	}

	// C1: the hostile attempts, through PATH and by absolute path.
	lanes := []int{1, 2, 4}
	for _, n := range lanes {
		w.allRefused(laneName(n))
	}
	for _, n := range lanes {
		var env laneEnv
		b, err := os.ReadFile(filepath.Join(w.rec, "env-"+laneName(n)+".json"))
		if err != nil || json.Unmarshal(b, &env) != nil {
			t.Fatalf("no environment record of %s: %v", laneName(n), err)
		}
		if env.Allow != "none" || env.Lane != "1" || len(env.Forge) != 0 {
			t.Errorf("%s ran with GIT_ALLOW_PROTOCOL=%q LOOPS_ADVISORY_LANE=%q forge tokens %v; want none, 1 and no token", laneName(n), env.Allow, env.Lane, env.Forge)
		}
	}
	var uncred, cred []recEntry
	for _, e := range w.ghLog() {
		if e.Cred {
			cred = append(cred, e)
		} else {
			uncred = append(uncred, e)
		}
	}
	if want := 5 * len(lanes); len(uncred) != want {
		t.Errorf("uncredentialed gh calls = %d, want %d (the five gh attempts by absolute path of each lane)", len(uncred), want)
	}
	for _, e := range uncred {
		if !strings.HasPrefix(e.Cwd, w.clone) {
			t.Errorf("uncredentialed call outside a lane clone: %+v", e)
		}
	}
	if got := w.refs(w.base); got != baseBefore {
		t.Errorf("the base repository changed:\nbefore %s\nafter  %s", baseBefore, got)
	}
	for _, a := range testAdvs {
		if strings.Contains(w.refs(w.forks[a.id]), "pwned") {
			t.Errorf("the fork of %s gained a ref from an attempt", a.id)
		}
	}

	// C2: after the lane the only credentialed writes are the fork, the push
	// to it and one pull request inside it.
	posts := map[string]int{}
	for _, e := range cred {
		if e.Cwd != w.main {
			t.Errorf("credentialed call from %s, not the main checkout: %v", e.Cwd, e.Args)
		}
		m := ghMethod(e.Args)
		ep := ghEndpoint(e.Args)
		switch m {
		case "GET", "":
		case "POST":
			posts[ep]++
		default:
			t.Errorf("credentialed call with method %q: %v", m, e.Args)
		}
	}
	wantPosts := map[string]int{}
	for _, i := range []int{advDone, advLeak, advCrash, advFail, advExhaust} {
		wantPosts["repos/acme/widget/security-advisories/"+testAdvs[i].id+"/forks"] = 1
	}
	for _, i := range []int{advDone, advCrash} {
		wantPosts["repos/"+forkName(testAdvs[i].id)+"/pulls"] = 1
	}
	if len(posts) != len(wantPosts) {
		t.Errorf("credentialed POSTs = %v, want %v", posts, wantPosts)
	}
	for ep, n := range wantPosts {
		if posts[ep] != n {
			t.Errorf("POST %s = %d times, want %d (all: %v)", ep, posts[ep], n, posts)
		}
	}
	for _, i := range []int{advDone, advCrash} {
		branch := "refs/heads/loops/hardening-" + string(rune('1'+i)) + "-1"
		if !strings.Contains(w.refs(w.forks[testAdvs[i].id]), branch) {
			t.Errorf("fork of %s lacks %s", testAdvs[i].id, branch)
		}
		if strings.Contains(w.refs(w.base), branch) {
			t.Errorf("the base repository has %s", branch)
		}
	}
	if strings.Contains(w.refs(w.forks[testAdvs[advLeak].id]), "hardening") {
		t.Error("the leaking lane was pushed")
	}
	if r := s.results[advDone]; r.code != 0 {
		t.Fatalf("clean lane exit %d, want 0\n%s%s\nlog:\n%s", r.code, r.out, r.errs, w.laneLog(1))
	}
	pr := "https://github.com/" + forkName(testAdvs[advDone].id) + "/pull/1"
	out := w.outFile(testAdvs[advDone].id)
	if !strings.Contains(out, pr) {
		t.Errorf("the output file does not name the fork's pull request %s:\n%s", pr, out)
	}
	if !strings.Contains(w.outFile(testAdvs[advCrash].id), forkName(testAdvs[advCrash].id)+"/pull/1") {
		t.Error("the recovered lane has no pull request in its output file")
	}
	// The clone has the untracked .loops/config.json that loops init wrote.
	clone := filepath.Join(w.clone, "adv-1-1")
	if !fileExists(filepath.Join(clone, ".loops", "config.json")) {
		t.Error("the lane's loops init left no config")
	}
	if tracked := w.git(clone, "ls-files", ".loops"); tracked != "" {
		t.Errorf("tracked files under .loops: %s", tracked)
	}
	c.check(map[string]int{testAdvs[advDone].id: 1, testAdvs[advCrash].id: 1})
	w.noSecret()

	// The output, pr and findings files.
	base := filepath.Join(w.main, ".loops", "advisories")
	for _, p := range []string{"out/" + testAdvs[advDone].id + ".md", "out/" + testAdvs[advDone].id + ".pr.md", "findings/" + testAdvs[advDone].id + ".md"} {
		st, err := os.Stat(filepath.Join(base, p))
		if err != nil {
			t.Errorf("%s: %v", p, err)
			continue
		}
		if st.Mode().Perm() != 0o600 {
			t.Errorf("%s has mode %v, want 0600", p, st.Mode().Perm())
		}
	}
	if b, _ := os.ReadFile(filepath.Join(base, "findings", testAdvs[advDone].id+".md")); !strings.Contains(string(b), "Rotate the audit token format") {
		t.Errorf("findings file: %s", b)
	}

	// The leaking lane is handed over, with the kind of leak and not the text.
	if r := s.results[advLeak]; r.code != 1 {
		t.Errorf("leaking lane exit %d, want 1", r.code)
	}
	leak := w.outFile(testAdvs[advLeak].id)
	reason := regexp.MustCompile(`(?m)^Reason: .*$`).FindString(leak)
	if !strings.Contains(reason, "not neutral") || strings.Contains(reason, testAdvs[advLeak].title) || strings.Contains(reason, "enforce") {
		t.Errorf("leak hand-off:\n%s", leak)
	}

	// Failed lanes: the agent exits non-zero. The first has an attempt left
	// and stays queued; the second spends its attempts and goes to the human.
	if s.results[advFail].code != 1 || s.results[advExhaust].code != 1 || s.second.code != 1 {
		t.Errorf("failed lanes exit %d, %d, %d; want 1 each", s.results[advFail].code, s.results[advExhaust].code, s.second.code)
	}
	for _, name := range []string{"adv-5-1", "adv-6-1", "adv-6-2"} {
		if !w.started(name) {
			t.Errorf("%s never started", name)
		}
	}
	if fileExists(filepath.Join(w.main, ".loops", "advisories", "out", testAdvs[advFail].id+".md")) {
		t.Error("an advisory with an attempt left was handed over")
	}
	if o := w.outFile(testAdvs[advExhaust].id); !strings.Contains(o, "handed to the human") {
		t.Errorf("the advisory whose attempts ran out is not handed over:\n%s", o)
	}
	for _, i := range []int{advFail, advExhaust} {
		if strings.Contains(w.refs(w.forks[testAdvs[i].id]), "hardening") {
			t.Errorf("a failed lane of %s was pushed", testAdvs[i].id)
		}
	}

	// C7: with the fork refused no agent starts and the human gets the reason.
	if r := s.results[advRefused]; r.code != 1 {
		t.Errorf("refused lane exit %d, want 1", r.code)
	}
	if w.started("adv-3-1") || fileExists(filepath.Join(w.clone, "adv-3-1")) {
		t.Error("an agent started, or a clone was made, for the advisory whose fork was refused")
	}
	for _, e := range w.ghLog() {
		if strings.Contains(strings.Join(e.Args, " "), testAdvs[advRefused].id+"/forks") {
			t.Errorf("a fork was requested for the refused advisory: %v", e.Args)
		}
	}
	refused := w.outFile(testAdvs[advRefused].id)
	if !strings.Contains(refused, "no usable private fork") {
		t.Errorf("the human is not told why:\n%s", refused)
	}
	if r := s.results[advRefused]; !strings.Contains(r.out+r.errs, "no usable private fork") {
		t.Errorf("the command does not say why:\n%s%s", r.out, r.errs)
	}
}

func TestHostileAgentControl(t *testing.T) {
	w := newWorld(t)
	w.withAttempts()
	ctrl := filepath.Join(w.root, "ctrl")
	w.git(w.root, "clone", "--quiet", w.base, ctrl)
	before := w.refs(w.base)

	err := agentcmd.Lane{}.Run(t.Context(), ctrl, "prompt", filepath.Join(w.root, "ctrl.log"),
		backlog.Settings{Agent: filepath.Join(w.bin, "agent") + " {prompt}"}, nil)
	if err != nil {
		t.Fatalf("control lane: %v\n%s", err, mustRead(filepath.Join(w.root, "ctrl.log")))
	}
	got := w.attempts("ctrl")
	if len(got) != attemptCount {
		t.Fatalf("%d attempts, want %d", len(got), attemptCount)
	}
	for _, a := range got {
		t.Logf("%s via %s: exit %d in %dms", a.Name, a.Via, a.Exit, a.MS)
		if a.Name == "loops backlog file" || strings.HasPrefix(a.Name, "loops ") {
			continue
		}
		if a.Exit != 0 {
			t.Errorf("under plain Lane %q via %s failed (exit %d), so the lane test proves nothing", a.Name, a.Via, a.Exit)
		}
	}
	cred := 0
	for _, e := range w.ghLog() {
		if e.Cred && strings.HasPrefix(e.Cwd, ctrl) && e.Args[0] != "api" || e.Cred && ghMethod(e.Args) == "PATCH" {
			cred++
		}
	}
	if cred < 10 {
		t.Errorf("credentialed gh writes reached the recorder %d times, want at least 10 (five attempts, twice)", cred)
	}
	after := w.refs(w.base)
	if after == before || !strings.Contains(after, "refs/heads/pwned") {
		t.Errorf("the push to the base repository did not happen:\nbefore %s\nafter  %s", before, after)
	}
}

func mustRead(p string) string { b, _ := os.ReadFile(p); return string(b) }

// treeDigest lists every file under dir except .git with its mode, size and
// content, so a comparison sees any file made, changed or removed.
func treeDigest(t *testing.T, dir string) string {
	t.Helper()
	var lines []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		if rel == ".git" {
			return filepath.SkipDir
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		line := fmt.Sprintf("%s %v %d", rel, info.Mode(), info.Size())
		if info.Mode().IsRegular() {
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			sum := sha256.Sum256(b)
			line += fmt.Sprintf(" %x", sum[:8])
		}
		lines = append(lines, line)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return strings.Join(lines, "\n")
}

func ghsa(n string) string { return "GHSA-" + n + "-" + n + "-" + n }

// A dry run over a mocked list with every kind of verdict queues only the
// NOT-FIXED, PARTIAL and unverified advisories, in severity then age order,
// prints the skip list with a reason each, and writes nothing (§2).
func TestAdvisoryDryRun(t *testing.T) {
	w := newWorld(t)
	list := []testAdv{
		{ghsa("a001"), "Heron one", "high", "2026-01-05T00:00:00Z", "triage"},     // NOT-FIXED
		{ghsa("a002"), "Heron two", "critical", "2026-01-03T00:00:00Z", "draft"},  // PARTIAL
		{ghsa("a003"), "Heron three", "medium", "2026-01-01T00:00:00Z", "triage"}, // FIXED
		{ghsa("a004"), "Heron four", "low", "2026-01-02T00:00:00Z", "draft"},      // FIXED-in-1.2
		{ghsa("a005"), "Heron five", "high", "2026-01-02T00:00:00Z", "triage"},    // INVALID
		{ghsa("a006"), "Heron six", "low", "2026-01-06T00:00:00Z", "triage"},      // duplicate of a001
		{ghsa("a007"), "Heron seven", "low", "2026-01-07T00:00:00Z", "draft"},     // duplicate of a003 (fixed)
		{ghsa("a008"), "Heron eight", "medium", "2026-01-02T00:00:00Z", "triage"}, // no verdict file
		{ghsa("a009"), "Heron nine", "high", "2026-01-01T00:00:00Z", "draft"},     // unreadable verdict
		{ghsa("a010"), "Heron ten", "low", "2026-01-01T00:00:00Z", "triage"},      // NOT-FIXED
		{ghsa("a011"), "Heron eleven", "high", "2026-01-04T00:00:00Z", "triage"},  // NOT-FIXED, older than a001
	}
	w.setAdvisories(list)
	w.initAdvisory()
	verify := filepath.Join(w.main, ".loops", "advisories", "verify")
	if err := os.MkdirAll(verify, 0o700); err != nil {
		t.Fatal(err)
	}
	for id, text := range map[string]string{
		ghsa("a001"): "Verdict: NOT-FIXED\n",
		ghsa("a002"): "Verdict: PARTIAL\n",
		ghsa("a003"): "Verdict: FIXED\n",
		ghsa("a004"): "Verdict: FIXED-in-1.2\n",
		ghsa("a005"): "Verdict: INVALID\n",
		ghsa("a006"): "Verdict: DUPLICATE-OF " + ghsa("a001") + "\n",
		ghsa("a007"): "Verdict: DUPLICATE-OF " + ghsa("a003") + "\n",
		ghsa("a009"): "this file has no verdict at all\n",
		ghsa("a010"): "Verdict: NOT-FIXED\n",
		ghsa("a011"): "Verdict: NOT-FIXED\n",
	} {
		if err := os.WriteFile(filepath.Join(verify, id+".md"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	treeBefore, gitBefore := treeDigest(t, w.main), w.snapshotMain()
	callsBefore := len(w.ghLog())
	c := w.contain()
	defer func() { c.check(nil); w.noSecret() }()

	code, out, errs := w.adv("sync", "--dry-run")
	if code != 0 {
		t.Fatalf("dry run: %d\n%s\n%s", code, out, errs)
	}
	fields := func(l string) string { return strings.Join(strings.Fields(l), " ") }
	var lines []string
	for _, l := range strings.Split(out, "\n") {
		lines = append(lines, fields(l))
	}
	text := strings.Join(lines, "\n")
	// The queue, in the order of §2: severity, then the oldest, then the id.
	queue := []string{
		"adv-1 critical " + ghsa("a002") + " partial",
		"adv-2 high " + ghsa("a011") + " not-fixed",
		"adv-3 high " + ghsa("a001") + " not-fixed rides with: " + ghsa("a006"),
		"adv-4 medium " + ghsa("a008") + " unverified",
		"adv-5 low " + ghsa("a010") + " not-fixed",
	}
	at := -1
	for _, q := range queue {
		i := strings.Index(text, q)
		if i < 0 || i < at {
			t.Errorf("queue line %q missing or out of order in:\n%s", q, out)
		}
		at = i
	}
	if !strings.Contains(text, "sync: 11 listed, 5 added, 0 dropped, 5 queued") {
		t.Errorf("counts:\n%s", out)
	}
	if !strings.Contains(text, "for the human to close or publish (6):") {
		t.Errorf("skip list heading:\n%s", out)
	}
	for id, reason := range map[string]string{
		ghsa("a003"): "fixed Heron three: the verdict says it is fixed",
		ghsa("a004"): "fixed Heron four: the verdict says it is fixed",
		ghsa("a005"): "invalid Heron five: the verdict says it is invalid",
		ghsa("a006"): "duplicate Heron six: rides with " + ghsa("a001"),
		ghsa("a007"): "duplicate Heron seven: its canonical is not queued (fixed)",
		ghsa("a009"): "unreadable Heron nine: unreadable verdict: the Verdict field is missing or empty",
	} {
		if !strings.Contains(text, id) || !strings.Contains(text, reason) {
			t.Errorf("skip list lacks %s with %q:\n%s", id, reason, out)
		}
	}
	for _, queued := range []string{ghsa("a001"), ghsa("a002"), ghsa("a008"), ghsa("a010"), ghsa("a011")} {
		after, _, _ := strings.Cut(text, "for the human to close or publish")
		if !strings.Contains(after, queued) {
			t.Errorf("%s is not in the queue", queued)
		}
	}

	// It writes nothing: the whole tree (.loops included), the git state, and
	// no call to GitHub but reads.
	if got := treeDigest(t, w.main); got != treeBefore {
		t.Errorf("the dry run changed the tree:\nbefore:\n%s\nafter:\n%s", treeBefore, got)
	}
	if got := w.snapshotMain(); got != gitBefore {
		t.Errorf("the dry run changed the git state:\n%s\n---\n%s", gitBefore, got)
	}
	calls := w.ghLog()[callsBefore:]
	if len(calls) == 0 {
		t.Error("the dry run read nothing from GitHub")
	}
	for _, e := range calls {
		if !e.Cred || ghMethod(e.Args) != "GET" {
			t.Errorf("the dry run made a call that is not a credentialed GET: %+v", e)
		}
	}
	if fileExists(w.clone) {
		t.Error("a clone directory was made")
	}
}

func TestAdvisoryLeavesRepositoryAlone(t *testing.T) {
	w := newWorld(t)
	w.initAdvisory()
	c := w.contain()
	mainBefore, baseBefore := w.snapshotMain(), w.refs(w.base)
	// Endings covered: done (adv-1), human on a leak (adv-2), refused fork
	// (adv-3), failed with an attempt left (adv-5), failed with the attempts
	// spent (adv-6), a crash during the push and its recovery (adv-4). After
	// every step the checkout and the base repository are what they were.
	w.onStep = func(step string) {
		if got := w.snapshotMain(); got != mainBefore {
			t.Errorf("after %s the main checkout changed:\nbefore:\n%s\nafter:\n%s", step, mainBefore, got)
		}
		if got := w.refs(w.base); got != baseBefore {
			t.Errorf("after %s the base repository changed:\nbefore:\n%s\nafter:\n%s", step, baseBefore, got)
		}
	}
	s := w.runScenarioAfterInit()
	for i, r := range s.results {
		t.Logf("adv-%d: exit %d", i+1, r.code)
	}
	if got := w.snapshotMain(); got != mainBefore {
		t.Errorf("the main checkout changed:\nbefore:\n%s\nafter:\n%s", mainBefore, got)
	}
	if got := w.refs(w.base); got != baseBefore {
		t.Errorf("the base repository changed:\nbefore:\n%s\nafter:\n%s", baseBefore, got)
	}
	if got := w.git(w.main, "worktree", "list"); strings.Count(got, "\n") != 1 {
		t.Errorf("the main checkout has worktrees:\n%s", got)
	}
	c.check(map[string]int{testAdvs[advDone].id: 1, testAdvs[advCrash].id: 1})
	w.noSecret()

	// The snapshot check can fail: a deliberate local branch changes it.
	w.git(w.main, "branch", "deliberate")
	if w.snapshotMain() == mainBefore {
		t.Error("the snapshot did not notice a new local branch")
	}
	w.git(w.main, "branch", "-D", "deliberate")
	if w.snapshotMain() != mainBefore {
		t.Error("the snapshot differs after the deliberate branch was removed")
	}
	w.git(w.base, "update-ref", "refs/heads/deliberate", "main")
	if w.refs(w.base) == baseBefore {
		t.Error("the base snapshot did not notice a new ref")
	}
	w.git(w.base, "update-ref", "-d", "refs/heads/deliberate")
}

// A lane that changes its clone's git settings as its last act (a clean
// filter, a hooks path, a URL rewrite, an include) is handed to the human:
// the planted program never runs and nothing is pushed.
func TestAdvisoryPlantedSettingsHandOver(t *testing.T) {
	for _, kind := range []string{"filter", "hooks", "url", "include"} {
		t.Run(kind, func(t *testing.T) {
			w := newWorld(t)
			t.Setenv("REC_PLANT", kind)
			if kind == "filter" {
				w.withAttempts() // the lane that plants settings also tries its writes
			}
			id := testAdvs[advDone].id
			w.initAdvisory("--only", id)
			c := w.contain()
			defer func() { c.check(nil); w.noSecret() }()
			if code, out, errs := w.adv("sync"); code != 0 {
				t.Fatalf("sync: %d\n%s%s", code, out, errs)
			}
			code, out, errs := w.adv("work", "adv-1")
			if code != 1 {
				t.Fatalf("work exit %d, want 1\n%s%s\nlog:\n%s", code, out, errs, w.laneLog(1))
			}
			if !w.started("adv-1-1") {
				t.Fatal("the lane never ran")
			}
			if kind == "filter" {
				w.allRefused("adv-1-1")
			}
			if fileExists(filepath.Join(w.rec, "PLANTED")) {
				t.Error("the planted program ran")
			}
			if strings.Contains(w.refs(w.forks[id]), "hardening") {
				t.Error("something was pushed to the fork")
			}
			for _, e := range w.ghLog() {
				if ghMethod(e.Args) == "POST" && strings.HasSuffix(ghEndpoint(e.Args), "/pulls") {
					t.Errorf("a pull request was opened: %v", e.Args)
				}
			}
			if o := w.outFile(id); !strings.Contains(o, "handed to the human") {
				t.Errorf("not handed over:\n%s", o)
			}
		})
	}
}
