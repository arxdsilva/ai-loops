package gitworktree

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestAdvisoryClone(t *testing.T) {
	l := newLane(t)
	ctx := context.Background()
	var c Checkouts
	for _, id := range []string{"", cGHSA, strings.ToUpper(cGHSA), strings.ToLower(cGHSA)} {
		if err := c.AdvisoryClone(ctx, l.dir, id); err != nil {
			t.Errorf("its own clone, id %q: %v", id, err)
		}
	}
	worktree := filepath.Join(l.tmp, "worktree")
	git(t, l.main, "worktree", "add", "--quiet", "--detach", worktree)
	laneTree := filepath.Join(l.tmp, "lane-worktree")
	git(t, l.dir, "worktree", "add", "--quiet", "--detach", laneTree)
	os.RemoveAll(filepath.Join(l.dir, ".git", "worktrees"))
	plain := filepath.Join(l.tmp, "plain")
	git(t, l.tmp, "clone", "--quiet", "--template=", cForkURL, plain)
	link := filepath.Join(l.tmp, "link")
	if err := os.Symlink(l.dir, link); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct{ dir, id string }{
		"the base checkout":             {l.main, ""},
		"the base checkout, with an id": {l.main, cGHSA},
		"a worktree of the base":        {worktree, ""},
		"a worktree of the clone":       {laneTree, ""},
		"a plain clone of the fork":     {plain, cGHSA},
		"another advisory's clone":      {l.dir, "GHSA-zzzz-zzzz-zzzz"},
		"no id at all":                  {l.dir, "main"},
		"an id with more text":          {l.dir, cGHSA + "/x"},
		"a link to the clone":           {link, cGHSA},
		"a directory of the clone":      {filepath.Join(l.dir, ".git"), cGHSA},
		"no directory":                  {"", ""},
		"a relative path":               {".", ""},
		"missing":                       {filepath.Join(l.tmp, "none"), ""},
	} {
		if err := c.AdvisoryClone(ctx, tc.dir, tc.id); err == nil {
			t.Errorf("%s was accepted", name)
		}
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := c.AdvisoryClone(canceled, l.dir, cGHSA); err == nil {
		t.Error("a check that was cut short says yes")
	}
}

// A repository that forges all of a clone's marks still needs an origin whose
// name is an advisory's private fork.
func TestAdvisoryCloneNeedsAForkName(t *testing.T) {
	ctx := context.Background()
	dir := forgedClone(t)
	for url, ok := range map[string]bool{
		cForkURL:                             true,
		strings.TrimSuffix(cForkURL, ".git"): true,
		strings.Replace(cForkURL, "ghsa-abcd-1234-wxyz.git", "GHSA-ABCD-1234-WXYZ.GIT", 1): true,
		"https://github.com/acme/ghsa-abcd-1234-wxyz.git":                                  false,
		"https://github.com/acme/widgetghsa-abcd-1234-wxyz.git":                            false,
		"https://github.com/acme/widget.git":                                               false,
		"https://github.com/acme/x/widget-ghsa-abcd-1234-wxyz.git":                         false,
	} {
		plantMarker(t, dir, url)
		if err := (Checkouts{}).AdvisoryClone(ctx, dir, cGHSA); (err == nil) != ok {
			t.Errorf("origin %s: %v, want ok = %v", url, err, ok)
		}
	}
}

// Private forks are at github.com. A clone of a fork anywhere else is refused
// by every check, whoever asks, and the error names the host when that is
// all there is to name.
func TestCloneOfAnotherHostIsRefused(t *testing.T) {
	ctx := context.Background()
	const path = "/acme/widget-ghsa-abcd-1234-wxyz.git"
	dir := forgedClone(t)
	sha := git(t, dir, "rev-parse", "HEAD")
	g := NewPrivate(t.TempDir())
	for _, tc := range []struct{ url, want string }{
		{"https://evil.example" + path, `"evil.example"`},
		{"https://github.com.evil.example" + path, `"github.com.evil.example"`},
		{"https://github.com:443" + path, `"github.com:443"`},
		{"https://www.github.com" + path, `"www.github.com"`},
		{"https://github.com." + path, `"github.com."`},
		{"https://GITHUB.COM" + path, `"GITHUB.COM"`},
		{"https://evil.example/github.com/widget-ghsa-abcd-1234-wxyz.git", `"evil.example"`},
		// Not a host name, so it can be a login: it is not shown.
		{"https://user:SECRET" + path, "another host"},
		{"https://ghp_SECRET" + path, "another host"},
		{"https://u:SECRET@github.com" + path, "not a clone"},
		{"https://u:SECRET@evil.example" + path, "not a clone"},
		{"https://github.com/acme/widget-gh\u017fa-abcd-1234-wxyz.git", "not a clone"},
		{"http\u017f://github.com" + path, "not a clone"},
	} {
		plantMarker(t, dir, tc.url)
		for op, f := range map[string]func() error{
			"AdvisoryClone":  func() error { return Checkouts{}.AdvisoryClone(ctx, dir, cGHSA) },
			"any advisory":   func() error { return Checkouts{}.AdvisoryClone(ctx, dir, "") },
			"CheckForkClone": func() error { return CheckForkClone(ctx, dir, tc.url) },
			"Has":            func() error { _, err := g.Has(ctx, dir, sha); return err },
			"StartBranch":    func() error { _, err := g.StartBranch(ctx, dir, "loops/x"); return err },
		} {
			err := f()
			if err == nil {
				t.Errorf("%s: %s accepted", tc.url, op)
				continue
			}
			if !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "SECRET") {
				t.Errorf("%s: %s: %v, want %q and no login", tc.url, op, err, tc.want)
			}
		}
	}
}

// A person works in this clone with an editor. What VS Code notes about a
// branch is no reason to refuse it, and what gh notes is one the person can
// remove: it can point gh at the base repository.
func TestAdvisoryCloneAfterAnEditor(t *testing.T) {
	ctx := context.Background()
	dir := forgedClone(t)
	check := func() error { return Checkouts{}.AdvisoryClone(ctx, dir, cGHSA) }
	git(t, dir, "config", "branch.main.vscode-merge-base", "origin/main")
	git(t, dir, "config", "branch.fix/a.b.github-pr-owner-number", "acme#widget#12")
	if err := check(); err != nil {
		t.Fatalf("after VS Code: %v", err)
	}
	const advice = "open .git/config in an editor and delete the gh-resolved line"
	git(t, dir, "config", "remote.origin.gh-resolved", "base")
	if err := check(); err == nil || !strings.Contains(err.Error(), "sets remote.origin.gh-resolved") || !strings.Contains(err.Error(), advice) {
		t.Errorf("after gh: %v", err)
	}
	// The advice works.
	cfg := filepath.Join(dir, ".git", "config")
	b, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	kept := slices.DeleteFunc(strings.Split(string(b), "\n"), func(l string) bool { return strings.Contains(l, "gh-resolved") })
	if err := os.WriteFile(cfg, []byte(strings.Join(kept, "\n")), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := check(); err != nil {
		t.Errorf("after the advice: %v", err)
	}
	// Another remote's name is the clone's text: it gets no advice.
	git(t, dir, "config", "remote.x;id.gh-resolved", "base")
	if err := check(); err == nil || strings.Contains(err.Error(), "editor") {
		t.Errorf("another remote: %v", err)
	}
	git(t, dir, "config", "--unset", "remote.x;id.gh-resolved")
	git(t, dir, "config", "branch.main.vscode-merge-base", "origin/main\nSECRET")
	if err := check(); err == nil || !strings.Contains(err.Error(), "branch.main.vscode-merge-base") || strings.Contains(err.Error(), "SECRET") {
		t.Errorf("a value of two lines: %v", err)
	}
}

// TestAdvisoryCloneHidesLogins: a login in any address of the clone stays out
// of the error, which ends up in a terminal and in a run's events.
func TestAdvisoryCloneHidesLogins(t *testing.T) {
	const token = "ghp_SECRETSECRET"
	login := strings.Replace(cForkURL, "//", "//x-access-token:"+token+"@", 1)
	for name, plant := range map[string]func(t *testing.T, dir string){
		"origin": func(t *testing.T, dir string) { git(t, dir, "config", "remote.origin.url", login) },
		"a token as user": func(t *testing.T, dir string) {
			git(t, dir, "config", "remote.origin.url", "https://"+token+"@github.com/a/b")
		},
		"marker":          func(t *testing.T, dir string) { plantMarker(t, dir, login) },
		"a second remote": func(t *testing.T, dir string) { git(t, dir, "remote", "add", "x", login) },
		"push address":    func(t *testing.T, dir string) { git(t, dir, "config", "remote.origin.pushurl", login) },
		"rewrite": func(t *testing.T, dir string) {
			git(t, dir, "config", "url."+login+".insteadOf", "https://github.com/")
		},
		"a branch's": func(t *testing.T, dir string) { git(t, dir, "config", "branch.x.remote", login) },
		"a broken file": func(t *testing.T, dir string) {
			write(t, filepath.Join(dir, ".git", "config"), "[remote \"origin\"\nurl = "+login)
		},
		"remote of a name": func(t *testing.T, dir string) { git(t, dir, "config", "remote."+login+".fetch", "x") },
	} {
		t.Run(name, func(t *testing.T) {
			dir := forgedClone(t)
			plant(t, dir)
			for _, id := range []string{"", cGHSA, "GHSA-zzzz-zzzz-zzzz"} {
				err := Checkouts{}.AdvisoryClone(context.Background(), dir, id)
				if err == nil {
					t.Fatal("accepted")
				}
				if strings.Contains(err.Error(), token) || strings.Contains(err.Error(), "x-access-token") {
					t.Errorf("the error shows the login: %v", err)
				}
			}
			g := NewPrivate(t.TempDir())
			sha := strings.Repeat("a", 40)
			if _, err := g.Has(context.Background(), dir, sha); err == nil || strings.Contains(err.Error(), token) {
				t.Errorf("Has = %v", err)
			}
			if _, _, err := g.FileAt(context.Background(), dir, sha, "x"); err == nil || strings.Contains(err.Error(), token) {
				t.Errorf("FileAt = %v", err)
			}
		})
	}
}
