//go:build unix

package loops

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// noPulls answers the fork's list of open pull requests with none, and leaves
// every other call to the recording gh.
func (w *world) noPulls() {
	w.t.Helper()
	gh := filepath.Join(w.bin, "gh")
	if err := os.Rename(gh, gh+"-recorder"); err != nil {
		w.t.Fatal(err)
	}
	body := fmt.Sprintf("#!/bin/sh\ncase \"$*\" in\n*--method\\ GET*/pulls) echo '[]' ;;\n*) exec '%s-recorder' \"$@\" ;;\nesac\n", gh)
	if err := os.WriteFile(gh, []byte(body), 0o755); err != nil {
		w.t.Fatal(err)
	}
}

// TestAdvisoryDirectClone runs `loops advisory clone` as the binary is wired,
// on local repositories: the clone is made outside the main checkout, a second
// call finds it as it is, and the main checkout does not change by a byte.
func TestAdvisoryDirectClone(t *testing.T) {
	w := newWorld(t)
	w.noPulls()
	c := w.contain()
	defer func() { c.check(nil); w.noSecret() }()
	a := testAdvs[advDone]
	snapshot := w.snapshotMain() // may refresh the index, so it comes first
	files, gitDir := treeDigest(t, w.main), treeDigest(t, filepath.Join(w.main, ".git"))
	unchanged := func(after string) {
		t.Helper()
		if got := treeDigest(t, filepath.Join(w.main, ".git")); got != gitDir {
			t.Errorf("%s: the main checkout's .git changed:\n%s\nwas\n%s", after, got, gitDir)
		}
		if got := treeDigest(t, w.main); got != files {
			t.Errorf("%s: the main checkout's files changed:\n%s\nwas\n%s", after, got, files)
		}
		if got := w.snapshotMain(); got != snapshot {
			t.Errorf("%s: the main checkout changed:\n%s\nwas\n%s", after, got, snapshot)
		}
	}
	posts := func() (n int) {
		for _, e := range w.ghLog() {
			if ghMethod(e.Args) == "POST" {
				n++
			}
		}
		return n
	}

	// A directory in the main checkout is refused before a fork is made.
	for _, dir := range []string{w.main, "x", filepath.Join(w.main, ".git", "x"), w.root} {
		if code, out, errs := w.loops("advisory", "clone", a.id, "--dir", dir); code == 0 || !strings.Contains(errs, "main checkout") {
			t.Errorf("--dir %s: exit %d\n%s%s", dir, code, out, errs)
		}
	}
	if n := posts(); n != 0 {
		t.Errorf("a refused directory made %d forks", n)
	}
	unchanged("after the refusals")

	clone := filepath.Join(w.root, "main.loops-worktrees", "direct-"+strings.ToLower(a.id))
	tip := strings.TrimSpace(w.git(w.base, "rev-parse", "refs/heads/main"))
	run := func() string {
		t.Helper()
		code, out, errs := w.loops("advisory", "clone", a.id)
		if code != 0 {
			t.Fatalf("advisory clone: exit %d\n%s%s", code, out, errs)
		}
		for _, want := range []string{"clone: " + clone + "\n", "base commit " + tip + "\n", "reporter pull requests: none\n"} {
			if !strings.Contains(out, want) {
				t.Errorf("the output lacks %q:\n%s", want, out)
			}
		}
		return out
	}
	if out := run(); !strings.Contains(out, "(created now)") {
		t.Errorf("the fork is not new:\n%s", out)
	}
	unchanged("after the clone")
	if got := strings.TrimSpace(w.git(clone, "config", "--local", "remote.origin.url")); got != forkURL(a.id) {
		t.Errorf("origin = %s, want the fork", got)
	}
	if got := strings.TrimSpace(w.git(clone, "rev-parse", "HEAD")); got != tip {
		t.Errorf("HEAD = %s, want the base branch's %s", got, tip)
	}

	made := treeDigest(t, clone) + treeDigest(t, filepath.Join(clone, ".git"))
	if out := run(); !strings.Contains(out, "(already existed)") {
		t.Errorf("the second call made a fork:\n%s", out)
	}
	if got := treeDigest(t, clone) + treeDigest(t, filepath.Join(clone, ".git")); got != made {
		t.Errorf("the second call changed the clone:\n%s\nwas\n%s", got, made)
	}
	unchanged("after the second call")
	if n := posts(); n != 1 {
		t.Errorf("gh was asked for %d writes, want the fork only", n)
	}
	// Another advisory's clone is not taken for this one's, and no fork is made.
	if code, out, errs := w.loops("advisory", "clone", testAdvs[advLeak].id, "--dir", clone); code == 0 || !strings.Contains(errs, "is a clone of the private fork of") {
		t.Errorf("another advisory's clone: exit %d\n%s%s", code, out, errs)
	}
	if n := posts(); n != 1 {
		t.Errorf("gh was asked for %d writes, want still one", n)
	}
}

// loopsIn runs the loops binary as a process in dir.
func (w *world) loopsIn(dir string, extra []string, args ...string) (int, string) {
	w.t.Helper()
	out, code := runCmd(dir, append(os.Environ(), extra...), filepath.Join(w.bin, "loops"), args...)
	w.record(args, out, "")
	return code, out
}

// direct is a direct run driven through the binary, command by command.
type direct struct {
	w      *world
	t      *testing.T
	dir    string
	runDir string
	ghsa   string
}

func (d *direct) cmd(want int, extra []string, args ...string) string {
	d.t.Helper()
	code, out := d.w.loopsIn(d.dir, extra, args...)
	if code != want {
		d.t.Fatalf("loops %v: exit %d, want %d\n%s", args, code, want, out)
	}
	return out
}

// start begins the run in d.dir and fetches the advisory ticket.
func (d *direct) start() {
	d.t.Helper()
	url := "https://github.com/acme/widget/security/advisories/" + d.ghsa
	out := d.cmd(0, nil, "run", "start", "--title", "harden the field check", "--ticket", url)
	m := regexp.MustCompile(`(?m)^dir (.+)$`).FindStringSubmatch(out)
	if m == nil {
		d.t.Fatalf("no run dir in %s", out)
	}
	d.runDir = m[1]
	d.cmd(0, nil, "ticket", "fetch", url)
	d.cmd(0, nil, "run", "triage", "--kind", "bugfix", "--files", "2")
}

func (d *direct) write(rel, text string) {
	d.t.Helper()
	p := filepath.Join(d.runDir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		d.t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		d.t.Fatal(err)
	}
}

// The direct run, as the binary is wired: the base checkout refuses to leave
// intake and names the command, the clone takes the run to its end on a
// branch, and an attack that adds a row sends it back through the plan.
func TestAdvisoryDirectRunToEnd(t *testing.T) {
	w := newWorld(t)
	w.noPulls()
	c := w.contain()
	id := testAdvs[advDone].id
	base := &direct{w: w, t: t, dir: w.main, ghsa: id}
	base.start()
	if out := base.cmd(2, nil, "run", "phase", "plan"); !strings.Contains(out, "loops advisory clone "+id) {
		t.Errorf("the refusal does not name the command to run:\n%s", out)
	}
	cloneOut := base.cmd(0, nil, "advisory", "clone", id)
	m := regexp.MustCompile(`(?m)^clone: (.+)$`).FindStringSubmatch(cloneOut)
	if m == nil {
		t.Fatalf("no clone in %s", cloneOut)
	}
	d := &direct{w: w, t: t, dir: m[1], ghsa: id}
	d.cmd(0, nil, "init")
	d.start()

	// Plan, with a map that has three rows, and its approval.
	d.write("surface.md", laneMap(0, ""))
	d.cmd(0, nil, "surface", "check")
	d.cmd(0, nil, "run", "phase", "plan")
	d.cmd(0, nil, "run", "verdict", "--name", "plan", "--status", "APPROVE")
	d.cmd(0, nil, "run", "phase", "implement")
	w.git(d.dir, "switch", "--quiet", "-c", "harden-field-check")
	for f, text := range map[string]string{"fix.txt": "enforced\n", "access-0_test.txt": "func TestFieldACL\n"} {
		if err := os.WriteFile(filepath.Join(d.dir, f), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	w.git(d.dir, "add", "fix.txt", "access-0_test.txt")
	w.git(d.dir, "commit", "--quiet", "-m", "fix(security): enforce field ACL on handlers")
	d.cmd(0, nil, "run", "phase", "qa")

	// The attack finds a place the map lacks. Implement is refused until the
	// map has it, and the plan is approved again.
	d.write("qa/attack.r1.md", attackFile(1, "FAILED", "### S4 missing: the export path\nThe export route returns the same fields."))
	out := d.cmd(0, nil, "run", "ingest", filepath.Join(d.runDir, "qa", "attack.r1.md"))
	if !strings.Contains(out, "S4 (missing)") {
		t.Errorf("the ingest does not name the row:\n%s", out)
	}
	d.cmd(0, nil, "run", "phase", "plan")
	if out := d.cmd(2, nil, "run", "phase", "implement"); !strings.Contains(out, "S4") {
		t.Errorf("implement is refused without naming the row:\n%s", out)
	}
	if out := d.cmd(2, nil, "run", "verdict", "--name", "plan", "--status", "APPROVE"); !strings.Contains(out, "S4") {
		t.Errorf("the plan is approved without the row:\n%s", out)
	}
	withRow := strings.Replace(laneMap(0, ""), "| P5 | history | git log of the field check | none |\n",
		"| P5 | history | git log of the field check | none |\n| P6 | attack | the export route | S4 |\n| P7 | data | every place that returns a row, again | none |\n", 1)
	withRow = strings.Replace(withRow, "| S3 | pattern | c.go:7 | sort | safe | the list is a constant |\n",
		"| S3 | pattern | c.go:7 | sort | safe | the list is a constant |\n| S4 | entry | d.go:3 | export | fix | export-0_test.txt::TestExportACL |\n", 1)
	d.write("surface.md", withRow)
	d.cmd(0, nil, "surface", "check")
	d.cmd(0, nil, "run", "verdict", "--name", "plan", "--status", "APPROVE")
	d.cmd(0, nil, "run", "phase", "implement")
	if err := os.WriteFile(filepath.Join(d.dir, "export-0_test.txt"), []byte("func TestExportACL\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	w.git(d.dir, "add", "export-0_test.txt")
	w.git(d.dir, "commit", "--quiet", "-m", "fix(security): enforce field ACL on export")
	d.write("surface.md", strings.Replace(withRow, "| fix | export-0_test.txt", "| fixed | export-0_test.txt", 1))
	d.cmd(0, nil, "surface", "check")

	// The first attack does not count for the new map and plan: done is refused
	// until a fresh round attacks the map as it is.
	d.cmd(0, nil, "run", "phase", "qa")
	d.cmd(1, nil, "run", "end", "--outcome", "done")
	d.write("qa/attack.r2.md", attackFile(2, "VERIFIED", "None."))
	d.cmd(0, nil, "run", "ingest", filepath.Join(d.runDir, "qa", "attack.r2.md"))
	d.cmd(0, []string{"LOOPS_GATE=off"}, "run", "end", "--outcome", "done")

	if ref := strings.TrimSpace(w.git(d.dir, "symbolic-ref", "-q", "HEAD")); ref != "refs/heads/harden-field-check" {
		t.Errorf("the work is on %q, not on its branch", ref)
	}
	if n := strings.TrimSpace(w.git(d.dir, "rev-list", "--count", "HEAD", "^"+strings.TrimSpace(w.git(w.base, "rev-parse", "refs/heads/main")))); n != "2" {
		t.Errorf("the branch has %s commits of its own, want 2", n)
	}
	if w.pushed(id) {
		t.Error("something was pushed without the user's approval")
	}
	c.check(nil)
	w.noSecret()
}

// A direct run in the base checkout cannot end done, whatever its map, plan
// verdict and attack say, and LOOPS_GATE=off does not change that. It may end
// abandoned.
func TestAdvisoryDirectRunInBaseCheckoutCannotEndDone(t *testing.T) {
	w := newWorld(t)
	w.noPulls()
	c := w.contain()
	d := &direct{w: w, t: t, dir: w.main, ghsa: testAdvs[advDone].id}
	d.start()
	allSafe := strings.NewReplacer("| fixed | access-0_test.txt::TestFieldACL |", "| safe | the list is a constant |").Replace(laneMap(0, ""))
	d.write("surface.md", allSafe)
	d.cmd(0, nil, "surface", "check")
	d.cmd(0, nil, "run", "verdict", "--name", "plan", "--status", "APPROVE")
	d.write("qa/attack.r1.md", attackFile(1, "VERIFIED", "None."))
	d.cmd(0, nil, "run", "ingest", filepath.Join(d.runDir, "qa", "attack.r1.md"))
	for _, extra := range [][]string{nil, {"LOOPS_GATE=off"}} {
		code, out := w.loopsIn(d.dir, extra, "run", "end", "--outcome", "done")
		if code == 0 || !strings.Contains(out, "advisory clone "+d.ghsa) {
			t.Errorf("ending done in the base checkout (env %v): exit %d, want a refusal that names `loops advisory clone`:\n%s", extra, code, out)
		}
	}
	d.cmd(0, nil, "run", "end", "--outcome", "abandoned")
	c.check(nil)
	w.noSecret()
}
