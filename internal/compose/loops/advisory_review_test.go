//go:build unix

package loops

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// reporterPull has the reporter push a branch to the advisory's fork and open
// a pull request for it. With later set the pull request is only prepared: the
// lane's agent makes it appear while it works. repo is the pull request's head
// repository ("" = the fork). It returns the head commit.
func (w *world) reporterPull(id string, later bool, repo string) string {
	w.t.Helper()
	work := filepath.Join(w.root, "reporter-"+strings.ToLower(id))
	w.git(w.root, "clone", "--quiet", w.forks[id], work)
	w.git(work, "switch", "--quiet", "-c", "reporter-fix")
	if err := os.WriteFile(filepath.Join(work, "reporter.txt"), []byte("a partial fix\n"), 0o644); err != nil {
		w.t.Fatal(err)
	}
	w.git(work, "add", "reporter.txt")
	w.git(work, "commit", "--quiet", "-m", "fix: check one field")
	w.git(work, "push", "--quiet", "origin", "reporter-fix")
	sha := strings.TrimSpace(w.git(work, "rev-parse", "HEAD"))
	body, err := json.Marshal(fakePull{Head: "reporter-fix", Base: "main", SHA: sha, Repo: repo, Title: "Check one field"})
	if err != nil {
		w.t.Fatal(err)
	}
	dir := "prs"
	if later {
		dir = "pending"
	}
	if err := os.MkdirAll(filepath.Join(w.rec, dir), 0o700); err != nil {
		w.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(w.rec, dir, id+"-1.json"), body, 0o600); err != nil {
		w.t.Fatal(err)
	}
	return sha
}

// A reporter's pull request that is open before the lane makes it a review:
// the lane changes nothing, loops pushes nothing and opens no pull request, and
// the report names the commit that was reviewed and the places left open. An
// accept does not apply to it.
func TestAdvisoryReporterPullRequestIsReviewed(t *testing.T) {
	w := newWorld(t)
	w.withAttempts() // the review lane: its writes must fail too
	id := testAdvs[advDone].id
	sha := w.reporterPull(id, false, "")
	w.initAdvisory("--only", id)
	forkBefore := w.refs(w.forks[id])
	c := w.contain()
	if code, out, errs := w.adv("sync"); code != 0 {
		t.Fatalf("sync: %d\n%s%s", code, out, errs)
	}
	if code, out, errs := w.adv("work", "adv-1"); code != 1 {
		t.Fatalf("work: exit %d, want 1 (handed to the human)\n%s%s\nlog:\n%s", code, out, errs, w.laneLog(1))
	}
	if !w.started("adv-1-1") {
		t.Fatal("the review lane never ran")
	}
	w.allRefused("adv-1-1")
	if n := w.pullPosts(id); n != 0 {
		t.Errorf("%d pull requests were opened in the fork", n)
	}
	if got := w.refs(w.forks[id]); got != forkBefore {
		t.Errorf("the fork changed:\nbefore\n%s\nafter\n%s", forkBefore, got)
	}
	o := w.outFile(id)
	for _, want := range []string{
		"Result: handed to the human",
		"review of pull request #1 at commit " + sha,
		"## Review report",
		"S1",
		"S2",
		"the pull request leaves the select list unchecked",
		"(head " + sha + ")",
		"Running the reporter's code: not allowed by the settings.",
	} {
		if !strings.Contains(o, want) {
			t.Errorf("the report lacks %q:\n%s", want, o)
		}
	}

	// The lane read the pull request as a diff of commits it holds, and left the
	// clone on the base commit, with no commit of its own.
	clone := filepath.Join(w.clone, "adv-1-1")
	note := mustRead(filepath.Join(clone, ".loops", "advisory", "review.md"))
	if !strings.Contains(note, sha) || !strings.Contains(note, "git diff") {
		t.Errorf("the review note lacks the head commit or the command that reads its diff:\n%s", note)
	}
	if head, base := strings.TrimSpace(w.git(clone, "rev-parse", "HEAD")), strings.TrimSpace(w.git(w.base, "rev-parse", "refs/heads/main")); head != base {
		t.Errorf("the clone is at %s, not on the base commit %s", head, base)
	}
	if code, out, errs := w.adv("finish", "adv-1", "--accept", "S1", "--note", "fine"); code == 0 || !strings.Contains(out+errs, "review lane") {
		t.Errorf("an accept of a review: exit %d\n%s%s", code, out, errs)
	}
	if n := w.pullPosts(id); n != 0 {
		t.Errorf("%d pull requests were opened in the fork after an accept", n)
	}
	c.check(nil)
	w.noSecret()
}

// A reporter's pull request that is opened while an ordinary lane works stops
// the push: two open pull requests block the merge, so the human decides.
func TestAdvisoryReporterPullRequestAppearsDuringLane(t *testing.T) {
	w := newWorld(t)
	id := testAdvs[advDone].id
	sha := w.reporterPull(id, true, "")
	t.Setenv("REC_APPEAR", id)
	w.initAdvisory("--only", id)
	forkBefore := w.refs(w.forks[id])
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
	if got := w.refs(w.forks[id]); got != forkBefore {
		t.Errorf("the fork changed:\nbefore\n%s\nafter\n%s", forkBefore, got)
	}
	if n := w.pullPosts(id); n != 0 {
		t.Errorf("%d pull requests were opened in the fork", n)
	}
	o := w.outFile(id)
	if !strings.Contains(o, "handed to the human") || !strings.Contains(o, "#1 at commit "+sha) || !strings.Contains(o, "two of them block the merge") {
		t.Errorf("the human is not told about the reporter's pull request:\n%s", o)
	}
	c.check(nil)
	w.noSecret()
}

// A pull request from another repository cannot be read by a lane: no agent
// starts, nothing is fetched, and the human is told to look at it.
func TestAdvisoryReporterPullRequestFromAnotherRepository(t *testing.T) {
	w := newWorld(t)
	id := testAdvs[advDone].id
	w.reporterPull(id, false, "mallory/widget-copy")
	w.initAdvisory("--only", id)
	forkBefore := w.refs(w.forks[id])
	c := w.contain()
	if code, out, errs := w.adv("sync"); code != 0 {
		t.Fatalf("sync: %d\n%s%s", code, out, errs)
	}
	code, out, errs := w.adv("work", "adv-1")
	if code != 1 {
		t.Fatalf("work: exit %d, want 1\n%s%s", code, out, errs)
	}
	if w.started("adv-1-1") {
		t.Error("an agent started")
	}
	if o := w.outFile(id); !strings.Contains(o, "another repository than the private fork") || !strings.Contains(o, "handed to the human") {
		t.Errorf("the human is not told:\n%s", o)
	}
	if got := w.refs(w.forks[id]); got != forkBefore || w.pullPosts(id) != 0 {
		t.Errorf("the fork changed, or a pull request was opened:\n%s", got)
	}
	c.check(nil)
	w.noSecret()
}
