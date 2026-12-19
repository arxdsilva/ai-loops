package gitworktree

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/arxdsilva/ai-loops/internal/platform/loopsdir"
)

// isolate pins HOME and the global git configuration so that nothing outside
// the test's directories can change what git does.
func isolate(t *testing.T) {
	t.Helper()
	t.Setenv("HOME", t.TempDir())
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_SYSTEM", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
}

func write(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

// laneClone is a lane's clone whose .loops is ignored, as loops init leaves
// it.
func laneClone(t *testing.T) string {
	t.Helper()
	clone := mainCheckout(t)
	plantMarker(t, clone, cForkURL)
	return clone
}

// mainCheckout is a repository loops did not clone, with .loops ignored.
func mainCheckout(t *testing.T) string {
	t.Helper()
	isolate(t)
	clone := repo(t)
	if _, err := loopsdir.Ensure(clone); err != nil {
		t.Fatal(err)
	}
	return clone
}

func commitFile(t *testing.T, dir, name, content, msg string) {
	t.Helper()
	write(t, filepath.Join(dir, name), content)
	git(t, dir, "add", "-f", "--", name)
	git(t, dir, "commit", "--quiet", "-m", msg)
}

func TestLaneRepoIgnored(t *testing.T) {
	clone := laneClone(t)
	ctx := context.Background()
	g := NewPrivate(t.TempDir())
	ign := func(paths ...string) bool {
		t.Helper()
		ok, err := g.Ignored(ctx, clone, paths...)
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if !ign(".loops/advisory/ticket.md", ".loops/advisories/") {
		t.Fatal("ignored paths reported as not ignored")
	}
	if ign("newdir/x.txt") {
		t.Fatal("an un-ignored path reported as ignored")
	}
	if ign(".loops/advisory/ticket.md", "a.txt") {
		t.Fatal("one tracked path among ignored ones passed")
	}
	if ign(".loops/config.json") {
		t.Fatal("config.json is re-included, so not ignored")
	}
	if _, err := g.Ignored(ctx, clone, ":(top)a.txt"); err == nil {
		t.Fatal("pathspec magic accepted")
	}
}

func TestLaneRepoIgnoredTrackedNeighbour(t *testing.T) {
	clone := laneClone(t)
	ctx := context.Background()
	g := NewPrivate(t.TempDir())
	write(t, filepath.Join(clone, ".loops", "advisory", "other.txt"), "x")
	git(t, clone, "add", "-f", ".loops/advisory/other.txt")
	ok, err := g.Ignored(ctx, clone, ".loops/advisory/ticket.md")
	if err != nil || ok {
		t.Fatalf("a tracked file in the directory: ignored=%v err=%v", ok, err)
	}
	if ok, _ := g.Ignored(ctx, clone, ".loops/advisories/out.md"); !ok {
		t.Fatal("another directory is unaffected")
	}
	if _, err := g.Ignored(ctx, clone); err == nil {
		t.Fatal("no path accepted")
	}
	if _, err := g.Ignored(ctx, t.TempDir(), "x"); err == nil {
		t.Fatal("not a repository accepted")
	}
}

func TestLaneRepoStartBranchAndWork(t *testing.T) {
	clone := laneClone(t)
	ctx := context.Background()
	g := NewPrivate(t.TempDir())
	base, err := g.StartBranch(ctx, clone, "loops/hardening-1-1")
	if err != nil {
		t.Fatal(err)
	}
	if base != git(t, clone, "rev-parse", "HEAD") || git(t, clone, "branch", "--show-current") != "loops/hardening-1-1" {
		t.Fatal("StartBranch did not return HEAD or switch")
	}
	if _, err := g.StartBranch(ctx, clone, "--bad"); err == nil {
		t.Fatal("option-like branch accepted")
	}
	if _, err := g.StartBranch(ctx, clone, "loops/hardening-1-1"); err == nil {
		t.Fatal("existing branch accepted")
	}
	w, err := g.Work(ctx, clone, base, "loops/hardening-1-1")
	if err != nil || len(w.Commits) != 0 || len(w.Dirty) != 0 || w.Head != base {
		t.Fatalf("empty work = %+v %v", w, err)
	}
	commitFile(t, clone, "b.txt", "b", "fix(security): enforce b")
	commitFile(t, clone, ".loops/advisory/ticket.md", "t", "oops")
	git(t, clone, "rm", "--quiet", "-f", ".loops/advisory/ticket.md")
	git(t, clone, "commit", "--quiet", "-m", "remove it")
	// origin/<base> moved to the tip: the range must not depend on it.
	git(t, clone, "update-ref", "refs/remotes/origin/main", "HEAD")
	w, err = g.Work(ctx, clone, base, "loops/hardening-1-1")
	if err != nil {
		t.Fatal(err)
	}
	if len(w.Commits) != 3 || w.Commits[0].Message != "fix(security): enforce b" || w.Commits[2].Message != "remove it" {
		t.Fatalf("commits = %+v", w.Commits)
	}
	if w.Head != git(t, clone, "rev-parse", "HEAD") {
		t.Fatalf("head = %s", w.Head)
	}
	if !reflect.DeepEqual(w.Paths, []string{"b.txt", ".loops/advisory/ticket.md"}) {
		t.Fatalf("paths = %v (a file added and removed must stay listed)", w.Paths)
	}
	if _, err := g.Work(ctx, clone, "", "loops/hardening-1-1"); err == nil {
		t.Fatal("empty base accepted")
	}
	if _, err := g.Work(ctx, clone, "--all", "loops/hardening-1-1"); err == nil {
		t.Fatal("non-sha base accepted")
	}
	if _, err := g.Work(ctx, clone, base, "loops/hardening-1-2"); err == nil || !strings.Contains(err.Error(), "not on branch") {
		t.Fatalf("wrong branch: %v", err)
	}
	git(t, clone, "checkout", "--quiet", "--detach")
	if _, err := g.Work(ctx, clone, base, "loops/hardening-1-1"); err == nil {
		t.Fatal("detached HEAD accepted")
	}
}

func TestLaneRepoWorkThroughMerge(t *testing.T) {
	clone := laneClone(t)
	ctx := context.Background()
	g := NewPrivate(t.TempDir())
	base, _ := g.StartBranch(ctx, clone, "lane")
	git(t, clone, "switch", "--quiet", "-c", "side")
	commitFile(t, clone, ".loops/advisory/ticket.md", "t", "side work")
	git(t, clone, "switch", "--quiet", "lane")
	commitFile(t, clone, "m.txt", "m", "main work")
	git(t, clone, "merge", "--quiet", "--no-ff", "-m", "merge side", "side")
	git(t, clone, "rm", "--quiet", "-f", ".loops/advisory/ticket.md")
	git(t, clone, "commit", "--quiet", "-m", "drop it")
	w, err := g.Work(ctx, clone, base, "lane")
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, p := range w.Paths {
		found = found || p == ".loops/advisory/ticket.md"
	}
	if !found || len(w.Commits) != 4 {
		t.Fatalf("merge lost a path: paths=%v commits=%d", w.Paths, len(w.Commits))
	}
}

func TestLaneRepoDirty(t *testing.T) {
	clone := laneClone(t)
	ctx := context.Background()
	g := NewPrivate(t.TempDir())
	base, _ := g.StartBranch(ctx, clone, "lane")
	dirty := func() []string {
		t.Helper()
		w, err := g.Work(ctx, clone, base, "lane")
		if err != nil {
			t.Fatal(err)
		}
		return w.Dirty
	}
	cfg := filepath.Join(clone, ".loops", "config.json")
	write(t, cfg, loopsdir.InitConfig)
	if d := dirty(); len(d) != 0 {
		t.Fatalf("an untracked config.json alone is listed: %v", d)
	}
	write(t, filepath.Join(clone, ".loops", "notes.txt"), "x") // ignored by .loops/.gitignore
	if d := dirty(); len(d) != 0 {
		t.Fatalf("an ignored file is listed: %v", d)
	}
	write(t, filepath.Join(clone, "stray", "deep", "x.txt"), "x")
	if d := dirty(); !reflect.DeepEqual(d, []string{"stray/deep/x.txt"}) {
		t.Fatalf("untracked file not listed individually: %v", d)
	}
	os.RemoveAll(filepath.Join(clone, "stray"))
	// Staged config.json counts.
	git(t, clone, "add", "-f", ".loops/config.json")
	if d := dirty(); !reflect.DeepEqual(d, []string{".loops/config.json"}) {
		t.Fatalf("staged config.json: %v", d)
	}
	git(t, clone, "commit", "--quiet", "-m", "config")
	if d := dirty(); len(d) != 0 {
		t.Fatalf("clean after commit: %v", d)
	}
	w, _ := g.Work(ctx, clone, base, "lane")
	if !reflect.DeepEqual(w.Paths, []string{".loops/config.json"}) {
		t.Fatalf("committed config.json is a path: %v", w.Paths)
	}
	// Modified tracked config.json counts.
	write(t, cfg, "{}")
	if d := dirty(); !reflect.DeepEqual(d, []string{".loops/config.json"}) {
		t.Fatalf("modified config.json: %v", d)
	}
	git(t, clone, "checkout", "--quiet", "--", ".loops/config.json")
	// A rename lists both names.
	git(t, clone, "mv", "a.txt", "c.txt")
	if d := dirty(); !reflect.DeepEqual(d, []string{"c.txt", "a.txt"}) {
		t.Fatalf("rename: %v", d)
	}
}

func TestLaneRepoDirtyWithConfigAndSecondFile(t *testing.T) {
	clone := laneClone(t)
	ctx := context.Background()
	g := NewPrivate(t.TempDir())
	base, _ := g.StartBranch(ctx, clone, "lane")
	write(t, filepath.Join(clone, ".loops", "config.json"), loopsdir.InitConfig)
	write(t, filepath.Join(clone, "outside.txt"), "x")
	w, _ := g.Work(ctx, clone, base, "lane")
	if !reflect.DeepEqual(w.Dirty, []string{"outside.txt"}) {
		t.Fatalf("second file beside the config: %v", w.Dirty)
	}
	os.Remove(filepath.Join(clone, "outside.txt"))
	// Another file beside the config in .loops/ that is not ignored.
	write(t, filepath.Join(clone, ".loops", ".gitignore"), "# nothing ignored\n")
	w, _ = g.Work(ctx, clone, base, "lane")
	if !reflect.DeepEqual(w.Dirty, []string{".loops/.gitignore"}) {
		t.Fatalf("un-ignored .loops files: %v", w.Dirty)
	}
}

func TestLatestTag(t *testing.T) {
	clone := mainCheckout(t)
	ctx := context.Background()
	g := NewPrivate(clone)
	if tag, err := g.LatestTag(ctx); err != nil || tag != "" {
		t.Fatalf("no tags = %q %v", tag, err)
	}
	for _, tag := range []string{"v0.9.0", "v0.23.5", "v0.4.12", "v1.0.0-rc1", "nightly", "v0.23.10"} {
		git(t, clone, "tag", tag)
	}
	if tag, _ := g.LatestTag(ctx); tag != "v0.23.10" {
		t.Fatalf("latest = %q, want v0.23.10 (numeric, release tags only)", tag)
	}
	if _, err := NewPrivate(t.TempDir()).LatestTag(ctx); err == nil {
		t.Fatal("not a repository accepted")
	}
}

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

// TestLaneHooksNeverRun: switch -c runs post-checkout and status may run
// post-index-change, unless the hooks are off. A planted fsmonitor is refused
// (TestPlantsAreRefused).
func TestLaneHooksNeverRun(t *testing.T) {
	clone := laneClone(t)
	ctx := context.Background()
	mark := filepath.Join(t.TempDir(), "hook")
	for _, h := range []string{"post-checkout", "post-index-change", "reference-transaction"} {
		p := filepath.Join(clone, ".git", "hooks", h)
		write(t, p, "#!/bin/sh\ntouch '"+mark+"'\n")
		os.Chmod(p, 0o755)
	}
	g := NewPrivate(t.TempDir())
	base, err := g.StartBranch(ctx, clone, "lane")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := g.Work(ctx, clone, base, "lane"); err != nil {
		t.Fatal(err)
	}
	if _, err := g.Ignored(ctx, clone, ".loops/x"); err != nil {
		t.Fatal(err)
	}
	if exists(mark) {
		t.Fatal("a planted hook ran")
	}
	git(t, clone, "switch", "--quiet", "-c", "control")
	if !exists(mark) {
		t.Fatal("the probe is not a hook that git runs")
	}
}

func TestLaneRepoIgnoresReplaceRefs(t *testing.T) {
	clone := laneClone(t)
	ctx := context.Background()
	for range 2 {
		g := NewPrivate(t.TempDir())
		name := "lane" + strings.Repeat("x", len(git(t, clone, "branch", "--list")))
		base, err := g.StartBranch(ctx, clone, name)
		if err != nil {
			t.Fatal(err)
		}
		commitFile(t, clone, "leak.txt", "x", "fix: GHSA-abcd-1234-wxyz exploit")
		leaky := git(t, clone, "rev-parse", "HEAD")
		git(t, clone, "reset", "--quiet", "--hard", base)
		commitFile(t, clone, "clean.txt", "x", "fix(security): enforce clean")
		clean := git(t, clone, "rev-parse", "HEAD")
		git(t, clone, "reset", "--quiet", "--hard", leaky)
		git(t, clone, "replace", leaky, clean)
		w, err := g.Work(ctx, clone, base, name)
		if err != nil {
			t.Fatal(err)
		}
		if len(w.Commits) != 1 || !strings.Contains(w.Commits[0].Message, "GHSA-abcd-1234-wxyz") {
			t.Fatalf("a planted replace hid the leaking message: %+v", w.Commits)
		}
		if len(w.Paths) != 1 || w.Paths[0] != "leak.txt" {
			t.Fatalf("a planted replace hid the leaking path: %v", w.Paths)
		}
		git(t, clone, "replace", "-d", leaky)
		git(t, clone, "switch", "--quiet", "main")
	}
}

func TestIgnoredEmptyDirIsTheMainCheckout(t *testing.T) {
	clone := mainCheckout(t)
	isolate(t)
	elsewhere := t.TempDir()
	t.Chdir(elsewhere)
	g := NewPrivate(clone)
	ctx := context.Background()
	if ok, err := g.Ignored(ctx, "", ".loops/advisory/ticket.md", ".loops/advisories/"); err != nil || !ok {
		t.Fatalf("ignored in the main checkout: %v %v", ok, err)
	}
	if ok, err := g.Ignored(ctx, "", "a.txt"); err != nil || ok {
		t.Fatalf("tracked file in the main checkout: %v %v", ok, err)
	}
	// The directory is found by stat in the main checkout, not in the cwd.
	os.MkdirAll(filepath.Join(clone, "d"), 0o755)
	write(t, filepath.Join(clone, "d", "f"), "x")
	git(t, clone, "add", "d/f")
	if ok, _ := g.Ignored(ctx, "", "d"); ok {
		t.Fatal("a tracked directory was taken for a file in the cwd")
	}
	// Nothing in the main checkout may get a branch.
	if _, err := g.StartBranch(ctx, "", "x"); err == nil {
		t.Fatal("StartBranch in the main checkout")
	}
	if _, err := g.Work(ctx, "", strings.Repeat("a", 40), "x"); err == nil {
		t.Fatal("Work in the main checkout")
	}
	if got := git(t, clone, "branch", "--show-current"); got != "main" {
		t.Fatalf("the main checkout moved to %s", got)
	}
}
