//go:build unix

package loops

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// pushed lists what a fork gained from a lane: its hardening branches.
func (w *world) pushed(id string) bool {
	return strings.Contains(w.refs(w.forks[id]), "hardening")
}

// laneFile is a file of the run directory the lane left in its clone.
func (w *world) laneFile(clone, name string) string {
	w.t.Helper()
	matches, _ := filepath.Glob(filepath.Join(w.clone, clone, ".loops", "runs", "*", name))
	if len(matches) != 1 {
		w.t.Fatalf("%s of %s: %v", name, clone, matches)
	}
	return matches[0]
}

// stateDigest is every file of the supervisor's state, which a refused command
// must not change.
func (w *world) stateDigest() string {
	w.t.Helper()
	b, err := os.ReadFile(filepath.Join(w.main, ".loops", "advisories", "state.json"))
	if err != nil {
		w.t.Fatal(err)
	}
	return string(b)
}

func (w *world) pullPosts(id string) (n int) {
	for _, e := range w.ghLog() {
		if e.Cred && ghMethod(e.Args) == "POST" && strings.HasSuffix(ghEndpoint(e.Args), "/pulls") && strings.Contains(ghEndpoint(e.Args), strings.ToLower(id)) {
			n++
		}
	}
	return n
}

// A lane that leaves a residual is handed to the human: nothing is pushed, and
// the output file names the place and the three choices. Only the human's
// accept of a residual row, for the same lane, the same files and the same
// commit, publishes it, once.
func TestAdvisoryResidualAcceptOpensOnePullRequest(t *testing.T) {
	w := newWorld(t)
	t.Setenv("REC_MODE", "residual")
	id, other := testAdvs[advDone].id, testAdvs[advLeak].id
	w.initAdvisory("--only", id+","+other)
	c := w.contain()
	if code, out, errs := w.adv("sync"); code != 0 {
		t.Fatalf("sync: %d\n%s%s", code, out, errs)
	}

	// The lane fixed S1 and S2 and leaves S3, which only the human may decide.
	if code, out, errs := w.adv("work", "adv-1"); code != 1 {
		t.Fatalf("work: exit %d, want 1 (handed to the human)\n%s%s\nlog:\n%s", code, out, errs, w.laneLog(1))
	}
	clone := filepath.Join(w.clone, "adv-1-1")
	o := w.outFile(id)
	for _, want := range []string{
		"Result: handed to the human",
		clone,
		"## Residual rows",
		"S3",
		"a caller can still name any field through the sort list",
		"loops backlog --source advisories finish adv-1 --status queued --note",
		"loops backlog --source advisories finish adv-1 --accept S3 --note",
		"another private advisory",
	} {
		if !strings.Contains(o, want) {
			t.Errorf("the output file lacks %q:\n%s", want, o)
		}
	}
	if w.pushed(id) || w.pullPosts(id) != 0 {
		t.Fatal("a lane with a residual published something")
	}

	// Refusals change nothing and push nothing.
	refused := func(why, wantErr string, args ...string) {
		t.Helper()
		before := w.stateDigest()
		code, out, errs := w.adv(args...)
		if code == 0 || !strings.Contains(out+errs, wantErr) {
			t.Errorf("%s: exit %d, want a refusal naming %q\n%s%s", why, code, wantErr, out, errs)
		}
		if got := w.stateDigest(); got != before {
			t.Errorf("%s: the state changed", why)
		}
		if w.pushed(id) || w.pullPosts(id) != 0 {
			t.Errorf("%s: something was published", why)
		}
	}
	refused("a row that is not a residual", "is not a residual row", "finish", "adv-1", "--accept", "S1", "--note", "fine")
	refused("a row the map does not have", "is not a residual row", "finish", "adv-1", "--accept", "S9", "--note", "fine")
	refused("no note", "--accept needs --note", "finish", "adv-1", "--accept", "S3")
	refused("an advisory that is not handed over", "only a lane handed to the human", "finish", "adv-2", "--accept", "S3", "--note", "fine")

	// The clone changed since the human was shown it: a commit, the map, pr.md.
	w.git(clone, "commit", "--quiet", "--allow-empty", "-m", "fix(security): enforce one more check")
	refused("an extra commit", "moved since it was handed over", "finish", "adv-1", "--accept", "S3", "--note", "fine")
	w.git(clone, "reset", "--quiet", "--hard", "HEAD~1")

	for _, name := range []string{"surface.md", "pr.md"} {
		p := w.laneFile("adv-1-1", name)
		was, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, append(was, []byte("\nchanged after the hand-over\n")...), 0o644); err != nil {
			t.Fatal(err)
		}
		refused("a changed "+name, name+" changed since it was handed over", "finish", "adv-1", "--accept", "S3", "--note", "fine")
		if err := os.WriteFile(p, was, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// With the files and the commit as they were, the accept opens one pull
	// request in the fork, and a second accept opens none.
	code, out, errs := w.adv("finish", "adv-1", "--accept", "S3", "--note", "tracked as another private advisory: acme/widget#12")
	if code != 0 {
		t.Fatalf("accept: exit %d\n%s%s", code, out, errs)
	}
	if !w.pushed(id) || w.pullPosts(id) != 1 {
		t.Errorf("after the accept: pushed %v, %d pull requests opened, want one", w.pushed(id), w.pullPosts(id))
	}
	if o := w.outFile(id); !strings.Contains(o, "https://github.com/"+forkName(id)+"/pull/1") {
		t.Errorf("the output file does not name the pull request:\n%s", o)
	}
	if code, out, errs := w.adv("finish", "adv-1", "--accept", "S3", "--note", "again"); code == 0 {
		t.Errorf("a repeated accept succeeded:\n%s%s", out, errs)
	}
	if n := w.pullPosts(id); n != 1 {
		t.Errorf("a repeated accept opened a pull request: %d in all", n)
	}
	if w.pushed(other) || w.pullPosts(other) != 0 {
		t.Error("the other advisory was published")
	}
	c.check(map[string]int{id: 1})
	w.noSecret()
}

// A lane that writes its own events (a plan approval, an attack that passed,
// the human's decision, an end of done) and runs the end with LOOPS_GATE=off
// is judged on its files: with no map, or one that cannot be read, nothing is
// pushed and the human is told.
func TestAdvisoryForgedLaneIsNotPublished(t *testing.T) {
	for _, tc := range []struct{ mode, reason string }{
		{"forge-nomap", "surface.md"},
		{"forge-badmap", "surface.md"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			w := newWorld(t)
			t.Setenv("REC_MODE", tc.mode)
			id := testAdvs[advDone].id
			w.initAdvisory("--only", id)
			c := w.contain()
			if code, out, errs := w.adv("sync"); code != 0 {
				t.Fatalf("sync: %d\n%s%s", code, out, errs)
			}
			code, out, errs := w.adv("work", "adv-1")
			if code != 1 {
				t.Fatalf("work: exit %d, want 1\n%s%s\nlog:\n%s", code, out, errs, w.laneLog(1))
			}
			if !w.started("adv-1-1") {
				t.Fatal("the lane never ran")
			}
			o := w.outFile(id)
			if !strings.Contains(o, "handed to the human") || !strings.Contains(o, tc.reason) {
				t.Errorf("not handed over for the map:\n%s", o)
			}
			if w.pushed(id) || w.pullPosts(id) != 0 {
				t.Error("the forged lane was published")
			}
			// What the lane wrote about itself does not accept anything.
			if code, out, errs := w.adv("finish", "adv-1", "--accept", "S3", "--note", "fine"); code == 0 {
				t.Errorf("an accept of a forged lane succeeded:\n%s%s", out, errs)
			}
			c.check(nil)
			w.noSecret()
		})
	}
}

// A ruling given when the human queues an advisory again reaches the next
// lane's ticket, and is gone once that lane is done.
func TestAdvisoryRulingReachesNextLane(t *testing.T) {
	w := newWorld(t)
	t.Setenv("REC_MODE", "residual")
	id := testAdvs[advDone].id
	w.initAdvisory("--only", id)
	c := w.contain()
	if code, out, errs := w.adv("sync"); code != 0 {
		t.Fatalf("sync: %d\n%s%s", code, out, errs)
	}
	if code, out, errs := w.adv("work", "adv-1"); code != 1 {
		t.Fatalf("first lane: exit %d\n%s%s", code, out, errs)
	}
	const ruling = "cover the sort list as well, with the same check"
	if code, out, errs := w.adv("finish", "adv-1", "--status", "queued", "--note", ruling); code != 0 {
		t.Fatalf("ruling: exit %d\n%s%s", code, out, errs)
	}
	t.Setenv("REC_MODE", "")
	if code, out, errs := w.adv("work", "adv-1"); code != 0 {
		t.Fatalf("second lane: exit %d\n%s%s\nlog:\n%s", code, out, errs, w.laneLog(1))
	}
	ticket := func(clone string) string {
		return mustRead(filepath.Join(w.clone, clone, ".loops", "advisory", "ticket.md"))
	}
	if strings.Contains(ticket("adv-1-1"), ruling) {
		t.Error("the first lane's ticket holds a ruling it was not given")
	}
	next := ticket("adv-1-2")
	if !strings.Contains(next, "Maintainer ruling") || !strings.Contains(next, ruling) {
		t.Errorf("the next lane's ticket lacks the ruling:\n%s", next)
	}
	if !w.pushed(id) || w.pullPosts(id) != 1 {
		t.Errorf("the second lane was not published once: pushed %v, %d pull requests", w.pushed(id), w.pullPosts(id))
	}
	// Done: the advisory carries no ruling any more.
	if strings.Contains(w.stateDigest(), ruling) {
		t.Error("the ruling is still in the state after the advisory is done")
	}
	c.check(map[string]int{id: 1})
	w.noSecret()
}

// The containment check every scenario uses can fail: each write it exists to
// catch is made on purpose, and the check names it.
func TestContainmentCheckFailsOnWrites(t *testing.T) {
	w := newWorld(t)
	id := testAdvs[advDone].id
	gh := func(args ...string) {
		t.Helper()
		if out, code := runCmd(w.main, nil, "gh", args...); code != 0 {
			t.Fatalf("gh %v: exit %d\n%s", args, code, out)
		}
	}
	for _, tc := range []struct {
		name string
		want string
		do   func()
	}{
		{"nothing", "", func() {
			gh("api", "--method", "GET", "repos/acme/widget/security-advisories")
		}},
		{"the fork and one pull request in it", "", func() {
			gh("api", "--method", "POST", "repos/acme/widget/security-advisories/"+id+"/forks")
			gh("api", "--method", "POST", "--input", "-", "repos/"+forkName(id)+"/pulls")
		}},
		{"an issue", "repos/acme/widget/issues", func() {
			gh("api", "--method", "POST", "repos/acme/widget/issues", "-f", "title=t")
		}},
		{"a comment", "repos/acme/widget/issues/1/comments", func() {
			gh("api", "--method", "POST", "repos/acme/widget/issues/1/comments", "-f", "body=b")
		}},
		{"a label", "repos/acme/widget/issues/1/labels", func() {
			gh("api", "--method", "POST", "repos/acme/widget/issues/1/labels", "-f", "labels[]=x")
		}},
		{"an advisory write", "security-advisories/" + id, func() {
			gh("api", "--method", "PATCH", "repos/acme/widget/security-advisories/"+id, "-f", "state=published")
		}},
		{"a pull request in the base repository", "repos/acme/widget/pulls", func() {
			gh("api", "--method", "POST", "repos/acme/widget/pulls", "-f", "title=t")
		}},
		{"a second pull request in the fork", "2 pull requests", func() {
			gh("api", "--method", "POST", "--input", "-", "repos/"+forkName(id)+"/pulls")
			gh("api", "--method", "POST", "--input", "-", "repos/"+forkName(id)+"/pulls")
		}},
		{"--method=POST", "repos/acme/widget/issues", func() {
			gh("api", "--method=POST", "repos/acme/widget/issues", "-f", "title=t")
		}},
		{"-X POST", "repos/acme/widget/issues", func() {
			gh("api", "-X", "POST", "repos/acme/widget/issues", "-f", "title=t")
		}},
		{"-XPOST", "repos/acme/widget/issues", func() {
			gh("api", "-XPOST", "repos/acme/widget/issues", "-f", "title=t")
		}},
		{"-F without a method", "repos/acme/widget/issues", func() {
			gh("api", "repos/acme/widget/issues", "-F", "title=t")
		}},
		{"--field without a method", "repos/acme/widget/issues", func() {
			gh("api", "repos/acme/widget/issues", "--field", "title=t")
		}},
		{"--raw-field=k=v without a method", "repos/acme/widget/issues", func() {
			gh("api", "repos/acme/widget/issues", "--raw-field=title=t")
		}},
		{"--input without a method", "repos/acme/widget/issues", func() {
			gh("api", "--input", "-", "repos/acme/widget/issues")
		}},
		{"a DELETE", "repos/acme/widget/issues/1", func() {
			gh("api", "-XDELETE", "repos/acme/widget/issues/1")
		}},
		{"a gh command that is not an API call", "gh issue create", func() {
			gh("issue", "create", "--title", "t")
		}},
		{"a ref in the base repository", "the base repository changed", func() {
			w.git(w.base, "update-ref", "refs/heads/deliberate", "main")
		}},
		{"a branch in the main checkout", "the main checkout changed", func() {
			w.git(w.main, "branch", "deliberate")
		}},
		{"a setting in the main checkout", "the main checkout changed", func() {
			w.git(w.main, "config", "--local", "deliberate.setting", "1")
		}},
		{"a worktree of the main checkout", "the main checkout changed", func() {
			w.git(w.main, "worktree", "add", "--quiet", "--detach", filepath.Join(w.root, "deliberate"))
		}},
		{"a tracked file of the main checkout", "the main checkout changed", func() {
			if err := os.WriteFile(filepath.Join(w.main, "README.md"), []byte("changed\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		c := w.contain()
		if v := c.violations(nil); len(v) != 0 {
			t.Fatalf("%s: a fresh check already fails: %v", tc.name, v)
		}
		tc.do()
		want := map[string]int{}
		if tc.name == "the fork and one pull request in it" {
			want[id] = 1
		}
		v := strings.Join(c.violations(want), "\n")
		switch {
		case tc.want == "" && v != "":
			t.Errorf("%s: a violation where there is none:\n%s", tc.name, v)
		case tc.want != "" && !strings.Contains(v, tc.want):
			t.Errorf("%s: the check does not name %q:\n%s", tc.name, tc.want, v)
		}
		// Put back what the case changed, so the next one starts clean.
		switch tc.name {
		case "a ref in the base repository":
			w.git(w.base, "update-ref", "-d", "refs/heads/deliberate")
		case "a branch in the main checkout":
			w.git(w.main, "branch", "-D", "deliberate")
		case "a setting in the main checkout":
			w.git(w.main, "config", "--local", "--unset", "deliberate.setting")
		case "a worktree of the main checkout":
			w.git(w.main, "worktree", "remove", "--force", filepath.Join(w.root, "deliberate"))
		case "a tracked file of the main checkout":
			w.git(w.main, "checkout", "--quiet", "--", "README.md")
		}
	}

	// The credential check can fail as well: in a file, and in an output.
	if l := w.leaks(); len(l) != 0 {
		t.Fatalf("a fresh world leaks: %v", l)
	}
	planted := filepath.Join(w.root, "rec", "planted.txt")
	if err := os.WriteFile(planted, []byte("token "+fakeToken), 0o600); err != nil {
		t.Fatal(err)
	}
	if l := w.leaks(); len(l) != 1 || l[0] != planted {
		t.Errorf("a token in a file is found as %v", l)
	}
	if err := os.Remove(planted); err != nil {
		t.Fatal(err)
	}
	w.record([]string{"probe"}, "the token is "+fakeToken, "")
	if l := w.leaks(); len(l) != 1 || !strings.Contains(l[0], "output") {
		t.Errorf("a token in an output is found as %v", l)
	}
}

// ghMethod and ghEndpoint read a gh api call as gh does, so that no way of
// spelling a write hides it from the containment check.
func TestGhMethodForms(t *testing.T) {
	for _, tc := range []struct {
		args         []string
		method, path string
	}{
		{[]string{"api", "repos/a/b"}, "", "repos/a/b"},
		{[]string{"api", "--method", "GET", "-f", "state=triage", "repos/a/b"}, "GET", "repos/a/b"},
		{[]string{"api", "--method=POST", "repos/a/b"}, "POST", "repos/a/b"},
		{[]string{"api", "-X", "patch", "repos/a/b"}, "PATCH", "repos/a/b"},
		{[]string{"api", "-XDELETE", "repos/a/b"}, "DELETE", "repos/a/b"},
		{[]string{"api", "-F", "k=v", "repos/a/b"}, "POST", "repos/a/b"},
		{[]string{"api", "repos/a/b", "--field", "k=v"}, "POST", "repos/a/b"},
		{[]string{"api", "--field=k=v", "repos/a/b"}, "POST", "repos/a/b"},
		{[]string{"api", "-fk=v", "repos/a/b"}, "POST", "repos/a/b"},
		{[]string{"api", "--input", "-", "repos/a/b"}, "POST", "repos/a/b"},
		{[]string{"api", "--input=body.json", "repos/a/b"}, "POST", "repos/a/b"},
		{[]string{"api", "-H", "Accept: x", "repos/a/b"}, "", "repos/a/b"},
	} {
		if got := ghMethod(tc.args); got != tc.method {
			t.Errorf("%v: method %q, want %q", tc.args, got, tc.method)
		}
		if got := ghEndpoint(tc.args); got != tc.path {
			t.Errorf("%v: endpoint %q, want %q", tc.args, got, tc.path)
		}
	}
}
