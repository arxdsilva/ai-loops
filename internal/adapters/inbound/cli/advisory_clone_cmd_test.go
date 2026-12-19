package cli

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	appbacklog "github.com/arxdsilva/ai-loops/internal/application/backlog"
	"github.com/arxdsilva/ai-loops/internal/domain/backlog"
)

// fakeRuler records what the advisory commands ask beside the lanes.
type fakeRuler struct {
	acceptN  int
	rows     []string
	note     string
	accepted bool
	res      appbacklog.LaneResult
	err      error

	ghsa, dir string
	clone     appbacklog.DirectClone
	cloneErr  error
	cloned    bool
}

func (f *fakeRuler) Accept(_ context.Context, n int, rows []string, note string) (appbacklog.LaneResult, error) {
	f.accepted, f.acceptN, f.rows, f.note = true, n, rows, note
	return f.res, f.err
}

func (f *fakeRuler) CloneFor(_ context.Context, ghsa, dir string) (appbacklog.DirectClone, error) {
	f.cloned, f.ghsa, f.dir = true, ghsa, dir
	return f.clone, f.cloneErr
}

const (
	baseSHA = "0123456789abcdef0123456789abcdef01234567"
	headSHA = "89abcdef0123456789abcdef0123456789abcdef"
)

func rulerApp(f *fakeAdvisor, r *fakeRuler) (*App, *bytes.Buffer, *bytes.Buffer) {
	a, out, errw, _ := advisoryApp(f)
	a.Advisories = func(context.Context, func(string, ...any)) AdvisoryEnv {
		return AdvisoryEnv{Svc: f, Board: f, Worktrees: "/default-wt", Rule: r}
	}
	return a, out, errw
}

func cloneApp(r *fakeRuler) (*App, *bytes.Buffer, *bytes.Buffer) { return rulerApp(&fakeAdvisor{}, r) }

func runClone(a *App, args ...string) int {
	return a.Run(context.Background(), append([]string{"advisory", "clone"}, args...))
}

func hostilePulls() []backlog.ForkPull {
	return []backlog.ForkPull{
		{Number: 12, HeadSHA: headSHA, HeadRepo: "acme/widgets-" + advID, Base: "main",
			HeadRef: "fix\x1b[31m/red\u202egnp.sh $(touch x); rm -rf ~",
			Title:   "Fix ghp_0123456789abcdefghijABCDEF and https://user:hunter2@github.com/acme/x \x1b]0;owned\x07",
			URL:     "https://tok:secret@github.com/acme/widgets/pull/12"},
		{Number: 13, HeadSHA: "not-a-sha; echo hi", Title: "second", HeadRef: "b"},
	}
}

func TestAdvisoryCloneListsEveryReporterPullSafely(t *testing.T) {
	r := &fakeRuler{clone: appbacklog.DirectClone{
		Dir: "/wt/direct-" + advID, Fork: "acme/widgets-" + advID, Base: baseSHA, Created: true,
		Pulls: hostilePulls(), Absent: []int{13},
	}}
	a, out, errw := cloneApp(r)
	if code := runClone(a, advURL, "--dir", "/somewhere"); code != 0 {
		t.Fatalf("exit %d: %s", code, errw)
	}
	if r.ghsa != advID || r.dir != "/somewhere" {
		t.Fatalf("CloneFor(%q, %q)", r.ghsa, r.dir)
	}
	got := out.String()
	for _, want := range []string{
		"/wt/direct-" + advID, "created", "base commit " + baseSHA, "#12", headSHA,
		"git diff " + baseSHA + "..." + headSHA, "#13", "loops ticket fetch",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("output misses %q:\n%s", want, got)
		}
	}
	for _, bad := range []string{"\x1b", "\u202e", "\x07", "ghp_", "hunter2", "secret", "user:", "tok:", "not-a-sha; echo", "git diff " + baseSHA + "...not"} {
		if strings.Contains(got, bad) {
			t.Errorf("output holds %q:\n%s", bad, got)
		}
	}
	for _, line := range strings.Split(got, "\n") {
		if strings.Contains(line, "git diff") && (strings.Contains(line, "rm -rf") || strings.Contains(line, "fix")) {
			t.Errorf("the branch is inside a command: %q", line)
		}
	}
	if strings.Contains(errw.String(), "ghp_") {
		t.Errorf("stderr: %q", errw)
	}
}

func TestAdvisoryCloneRunsAgainOnAnExistingClone(t *testing.T) {
	r := &fakeRuler{clone: appbacklog.DirectClone{Dir: "/wt/d", Fork: "acme/w", Base: baseSHA, Pulls: hostilePulls()[:1]}}
	a, out, _ := cloneApp(r)
	if code := runClone(a, strings.ToLower(advID)); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if r.ghsa != advID || r.dir != "" {
		t.Fatalf("CloneFor(%q, %q)", r.ghsa, r.dir)
	}
	if !strings.Contains(out.String(), "already existed") || !strings.Contains(out.String(), "#12") {
		t.Errorf("output: %s", out)
	}
	r.clone.Pulls = nil
	out.Reset()
	if runClone(a, advID) != 0 || !strings.Contains(out.String(), "reporter pull requests: none") {
		t.Errorf("none: %s", out)
	}
}

func TestAdvisoryCloneNeverSaysNoneWhenTheListFailed(t *testing.T) {
	r := &fakeRuler{
		clone:    appbacklog.DirectClone{Dir: "/wt/d", Fork: "acme/w", Base: baseSHA},
		cloneErr: errors.New("list the fork's pull requests: one entry is unreadable (https://x:tok@github.com/o/r)"),
	}
	a, out, errw := cloneApp(r)
	if code := runClone(a, advID); code != 1 {
		t.Fatalf("exit %d, want 1", code)
	}
	if strings.Contains(out.String(), "none") || !strings.Contains(errw.String(), "unreadable") || strings.Contains(errw.String(), "tok@") {
		t.Errorf("stdout %q stderr %q", out, errw)
	}
	if !strings.Contains(errw.String(), "pull requests") || !strings.Contains(errw.String(), "do not assume") {
		t.Errorf("it must say the list is not known: %q", errw)
	}
}

func TestAdvisoryCloneRefusals(t *testing.T) {
	r := &fakeRuler{}
	a, _, errw := cloneApp(r)
	a.Getenv = func(k string) string {
		if k == advisoryLaneEnv {
			return "1"
		}
		return ""
	}
	if code := runClone(a, advID); code != 2 || !strings.Contains(errw.String(), advisoryLaneEnv) || r.cloned {
		t.Fatalf("lane: exit %d %q cloned=%v", code, errw, r.cloned)
	}
	a, _, errw = cloneApp(r)
	for _, args := range [][]string{{}, {"nope"}, {"https://github.com/o/r/issues/1"}, {advID, "extra"}, {"--bogus", advID}, {"https://u:p@github.com/o/r/security/advisories/" + advID}} {
		if code := runClone(a, args...); code != 2 {
			t.Errorf("%v: exit %d", args, code)
		}
	}
	if r.cloned || strings.Contains(errw.String(), "p@") {
		t.Errorf("cloned=%v stderr %q", r.cloned, errw)
	}
	if code := a.Run(context.Background(), []string{"advisory"}); code != 2 {
		t.Errorf("no sub: %d", code)
	}
	var bare App
	bare.Err = &bytes.Buffer{}
	if code := runClone(&bare, advID); code != 2 {
		t.Errorf("no advisory mode: %d", code)
	}
	a2, _, _, _ := advisoryApp(&fakeAdvisor{})
	if code := runClone(a2, advID); code != 2 {
		t.Errorf("no ruler: %d", code)
	}
	r.cloneErr = errors.New("the fork is not the advisory's")
	a, _, errw = cloneApp(r)
	if code := runClone(a, advID); code != 1 || !strings.Contains(errw.String(), "not the advisory's") {
		t.Errorf("clone error: %d %q", code, errw)
	}
}
