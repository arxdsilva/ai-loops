package gitworktree

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arxdsilva/ai-loops/internal/domain/backlog"
	"github.com/arxdsilva/ai-loops/internal/platform/loopsdir"
)

const (
	cBase    = "acme/widget"
	cGHSA    = "GHSA-abcd-1234-wxyz"
	cForkNm  = "acme/widget-ghsa-abcd-1234-wxyz"
	cForkURL = "https://github.com/acme/widget-ghsa-abcd-1234-wxyz.git"
)

// world is two bare repositories standing in for github.com: the fork holds
// commit A on main, the base holds A and B, so the fork is behind the base.
type world struct {
	tmp, forkBare, baseBare, a, b string
	fork                          backlog.Fork
}

func newWorld(t *testing.T) world {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	tmp, _ := filepath.EvalSymlinks(t.TempDir())
	w := world{tmp: tmp, forkBare: filepath.Join(tmp, "fork.git"), baseBare: filepath.Join(tmp, "base.git")}
	tpl := filepath.Join(tmp, "template", "hooks")
	os.MkdirAll(tpl, 0o755)
	os.WriteFile(filepath.Join(tpl, "post-checkout"), []byte("#!/bin/sh\ntouch '"+filepath.Join(tmp, "template-hook-ran")+"'\n"), 0o755)
	cfg := filepath.Join(tmp, "gitconfig")
	os.WriteFile(cfg, []byte("[user]\n\tname = t\n\temail = t@example.com\n[init]\n\ttemplateDir = "+filepath.Join(tmp, "template")+
		"\n[url \""+w.forkBare+"\"]\n\tinsteadOf = "+cForkURL+
		"\n[url \""+w.baseBare+"\"]\n\tinsteadOf = https://github.com/acme/widget.git\n"), 0o600)
	t.Setenv("HOME", filepath.Join(tmp, "home"))
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	t.Setenv("GIT_CONFIG_SYSTEM", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	git(t, tmp, "init", "--quiet", "--bare", "-b", "main", w.forkBare)
	git(t, tmp, "init", "--quiet", "--bare", "-b", "main", w.baseBare)
	seed := filepath.Join(tmp, "seed")
	git(t, tmp, "init", "--quiet", "-b", "main", seed)
	write(t, filepath.Join(seed, "a.txt"), "a\n")
	git(t, seed, "add", ".")
	git(t, seed, "commit", "--quiet", "-m", "A")
	w.a = git(t, seed, "rev-parse", "HEAD")
	git(t, seed, "push", "--quiet", w.forkBare, "main")
	write(t, filepath.Join(seed, "b.txt"), "b\n")
	git(t, seed, "add", ".")
	git(t, seed, "commit", "--quiet", "-m", "B")
	w.b = git(t, seed, "rev-parse", "HEAD")
	git(t, seed, "push", "--quiet", w.baseBare, "main")
	f, err := backlog.NewFork(cBase, cGHSA, cForkNm, cForkURL, true)
	if err != nil {
		t.Fatal(err)
	}
	w.fork = f
	os.Remove(filepath.Join(tmp, "template-hook-ran"))
	return w
}

func (w world) clone(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(w.tmp, "lanes", "adv-1-1")
	if err := NewClones(t.TempDir()).Clone(context.Background(), w.fork, cBase, dir, "main"); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestCloneFork(t *testing.T) {
	w := newWorld(t)
	dir := w.clone(t)
	c := NewClones(t.TempDir())
	if !c.Exists(dir) {
		t.Fatal("Exists false for a good clone")
	}
	if got := git(t, dir, "rev-parse", "HEAD"); got != w.b {
		t.Fatalf("HEAD = %s, want the base's tip %s", got, w.b)
	}
	if git(t, dir, "branch", "--show-current") != "" {
		t.Fatal("HEAD is not detached")
	}
	if got := git(t, dir, "config", "--local", "remote.origin.url"); got != cForkURL {
		t.Fatalf("origin = %s, want the fork", got)
	}
	if got := git(t, dir, "remote"); got != "origin" {
		t.Fatalf("remotes = %q, want origin only", got)
	}
	if got := git(t, dir, "rev-parse", "refs/remotes/origin/main"); got != w.a {
		t.Fatalf("origin/main = %s, want the fork's A %s", got, w.a)
	}
	if got := git(t, dir, "rev-parse", "refs/loops/base"); got != w.b {
		t.Fatalf("fetched base = %s", got)
	}
	cfg, _ := os.ReadFile(filepath.Join(dir, ".git", "config"))
	for _, bad := range []string{"credential", "helper", "gh auth", "insteadOf", "acme/widget.git"} {
		if strings.Contains(string(cfg), bad) {
			t.Errorf(".git/config holds %q:\n%s", bad, cfg)
		}
	}
	if fi, _ := os.Stat(dir); fi.Mode().Perm() != 0o700 {
		t.Errorf("clone mode %o, want 700", fi.Mode().Perm())
	}
	if _, err := os.Stat(dir + ".partial"); err == nil {
		t.Error("staging directory left behind")
	}
	if _, err := os.Stat(filepath.Join(w.tmp, "template-hook-ran")); err == nil {
		t.Error("a hook of the template directory ran")
	}
	if ents, _ := os.ReadDir(filepath.Join(dir, ".git", "hooks")); len(ents) > 0 {
		t.Errorf("hooks in the clone: %v", ents)
	}
	if git(t, dir, "status", "--porcelain") != "" {
		t.Error("fresh clone is not clean")
	}
}

func TestCloneRefusesAndReplaces(t *testing.T) {
	w := newWorld(t)
	c := NewClones(t.TempDir())
	ctx := context.Background()
	dir := filepath.Join(w.tmp, "lanes", "adv-2-1")
	mk := func() error { return c.Clone(ctx, w.fork, cBase, dir, "main") }

	// A dir that holds anything is refused and left alone.
	os.MkdirAll(dir, 0o700)
	write(t, filepath.Join(dir, "keep.txt"), "mine")
	if err := mk(); err == nil {
		t.Fatal("non-empty dir accepted")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "keep.txt")); string(b) != "mine" {
		t.Fatal("the dir's content changed")
	}
	os.RemoveAll(dir)
	// An empty dir is taken.
	os.MkdirAll(dir, 0o700)
	if err := mk(); err != nil || !c.Exists(dir) {
		t.Fatalf("empty dir: %v", err)
	}
	// A complete clone is refused, not replaced.
	if err := mk(); err == nil {
		t.Fatal("existing clone replaced")
	}
	if err := c.Remove(ctx, dir, ""); err != nil {
		t.Fatal(err)
	}
	// A staging directory that is not ours is refused and left alone.
	os.MkdirAll(dir+".partial", 0o700)
	write(t, filepath.Join(dir+".partial", "x"), "mine")
	if err := mk(); err == nil || !exists(filepath.Join(dir+".partial", "x")) {
		t.Fatalf("foreign .partial: %v", err)
	}
	os.RemoveAll(dir + ".partial")
	// A half-made clone (crash) is replaced, and is never taken for a good one.
	git(t, w.tmp, "init", "--quiet", dir+".partial")
	os.WriteFile(filepath.Join(dir+".partial", ".git", partialMarker), nil, 0o600)
	write(t, filepath.Join(dir+".partial", "junk"), "x")
	if c.Exists(dir+".partial") || c.Exists(dir) {
		t.Fatal("a half-made clone counts as a clone")
	}
	if err := mk(); err != nil || !c.Exists(dir) {
		t.Fatalf("replace half-made: %v", err)
	}
	if exists(filepath.Join(dir, "junk")) || exists(dir+".partial") {
		t.Fatal("the half-made clone was reused")
	}
}

func TestCloneFailureLeavesNothing(t *testing.T) {
	w := newWorld(t)
	c := NewClones(t.TempDir())
	dir := filepath.Join(w.tmp, "lanes", "adv-3-1")
	// The base repository cannot be fetched: no branch of that name.
	if err := c.Clone(context.Background(), w.fork, cBase, dir, "no-such-branch"); err == nil {
		t.Fatal("unknown base branch accepted")
	}
	if exists(dir) || exists(dir+".partial") || c.Exists(dir) {
		t.Fatal("a failed clone left something behind")
	}
	// A cancelled context.
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := c.Clone(ctx, w.fork, cBase, dir, "main"); err == nil {
		t.Fatal("cancelled clone succeeded")
	}
	if exists(dir) || exists(dir+".partial") {
		t.Fatal("a cancelled clone left something behind")
	}
	// Bad input never reaches git.
	for name, tc := range map[string]struct {
		repo, dir, base string
		fork            backlog.Fork
	}{
		"zero fork":        {cBase, dir, "main", backlog.Fork{}},
		"the fork as repo": {cForkNm, dir, "main", w.fork},
		"bad repo":         {"../x", dir, "main", w.fork},
		"option branch":    {cBase, dir, "-x", w.fork},
		"dotdot branch":    {cBase, dir, "a..b", w.fork},
		"relative dir":     {cBase, "lanes/x", "main", w.fork},
		"unclean dir":      {cBase, dir + "/../x", "main", w.fork},
	} {
		if err := c.Clone(context.Background(), tc.fork, tc.repo, tc.dir, tc.base); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestRemove(t *testing.T) {
	w := newWorld(t)
	c := NewClones(t.TempDir())
	ctx := context.Background()

	// Clean clone: removed; a second call has nothing to do.
	dir := w.clone(t)
	if err := c.Remove(ctx, dir, ""); err != nil || exists(dir) {
		t.Fatalf("clean remove: %v", err)
	}
	if err := c.Remove(ctx, dir, ""); err != nil {
		t.Fatalf("missing dir: %v", err)
	}

	// The sole untracked init config does not count; an edited one does.
	dir = w.clone(t)
	write(t, filepath.Join(dir, ".loops", "config.json"), loopsdir.InitConfig)
	if err := c.Remove(ctx, dir, ""); err != nil || exists(dir) {
		t.Fatalf("init config only: %v", err)
	}
	dir = w.clone(t)
	write(t, filepath.Join(dir, ".loops", "config.json"), `{"edited": true}`)
	if err := c.Remove(ctx, dir, ""); err == nil || !exists(dir) {
		t.Fatal("edited config.json let the clone go")
	}
	os.RemoveAll(dir)

	// Uncommitted files: untracked, modified, staged.
	for name, mod := range map[string]func(dir string){
		"untracked": func(d string) { write(t, filepath.Join(d, "new.txt"), "x") },
		"modified":  func(d string) { write(t, filepath.Join(d, "a.txt"), "changed") },
		"staged": func(d string) {
			write(t, filepath.Join(d, "s.txt"), "x")
			git(t, d, "add", "s.txt")
		},
	} {
		dir = w.clone(t)
		mod(dir)
		if err := c.Remove(ctx, dir, ""); err == nil || !strings.Contains(err.Error(), "uncommitted") || !exists(dir) {
			t.Fatalf("%s: %v", name, err)
		}
		os.RemoveAll(dir)
	}

	// Commits: on a branch, on a tag only, on HEAD only (detached), in a stash.
	commit := func(d string) string {
		write(t, filepath.Join(d, "fix.txt"), "fix")
		git(t, d, "add", "fix.txt")
		git(t, d, "commit", "--quiet", "-m", "fix")
		return git(t, d, "rev-parse", "HEAD")
	}
	dir = w.clone(t)
	git(t, dir, "switch", "--quiet", "-c", "lane")
	sha := commit(dir)
	if err := c.Remove(ctx, dir, ""); err == nil || !exists(dir) {
		t.Fatal("unpushed branch commit let the clone go")
	}
	if err := c.Remove(ctx, dir, w.a); err == nil || !exists(dir) {
		t.Fatal("another pushed commit let the clone go")
	}
	if err := c.Remove(ctx, dir, "nonsense"); err == nil {
		t.Fatal("a bad pushed id accepted")
	}
	if err := c.Remove(ctx, dir, sha); err != nil || exists(dir) {
		t.Fatalf("pushed commit: %v", err)
	}
	dir = w.clone(t)
	commit(dir)
	git(t, dir, "tag", "keep")
	git(t, dir, "checkout", "--quiet", "--detach", w.b)
	if err := c.Remove(ctx, dir, ""); err == nil || !exists(dir) {
		t.Fatal("a commit only a tag holds was lost")
	}
	os.RemoveAll(dir)
	dir = w.clone(t)
	commit(dir) // HEAD is detached on it
	if err := c.Remove(ctx, dir, ""); err == nil || !exists(dir) {
		t.Fatal("a detached commit was lost")
	}
	os.RemoveAll(dir)
	dir = w.clone(t)
	write(t, filepath.Join(dir, "a.txt"), "stashed")
	git(t, dir, "stash", "push", "--quiet")
	if err := c.Remove(ctx, dir, ""); err == nil || !exists(dir) {
		t.Fatal("a stash was lost")
	}
	os.RemoveAll(dir)

	// A commit the fetched refs contain is not lost: the fork's own A.
	dir = w.clone(t)
	git(t, dir, "branch", "old", w.a)
	if err := c.Remove(ctx, dir, ""); err != nil || exists(dir) {
		t.Fatalf("a branch inside the fetched refs: %v", err)
	}
}

func TestRemoveOnlyOurClones(t *testing.T) {
	w := newWorld(t)
	c := NewClones(t.TempDir())
	ctx := context.Background()
	// A plain repository, even a clean one, is not ours.
	plain := filepath.Join(w.tmp, "plain")
	git(t, w.tmp, "init", "--quiet", plain)
	if err := c.Remove(ctx, plain, ""); err == nil || !exists(plain) {
		t.Fatal("a repository not made by loops was removed")
	}
	// Never through a symlink.
	dir := w.clone(t)
	link := filepath.Join(w.tmp, "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	if err := c.Remove(ctx, link, ""); err == nil || !exists(dir) || !exists(filepath.Join(dir, "a.txt")) {
		t.Fatalf("removed through a link: %v", err)
	}
	if c.Exists(link) {
		t.Fatal("Exists follows a link")
	}
	// A link in a clone's place is not a clone either.
	os.Remove(link)
	os.RemoveAll(dir)
	target := filepath.Join(w.tmp, "target")
	os.MkdirAll(target, 0o755)
	write(t, filepath.Join(target, "precious"), "x")
	os.Symlink(target, dir)
	if err := c.Remove(ctx, dir, ""); err == nil || !exists(filepath.Join(target, "precious")) {
		t.Fatal("link target removed")
	}
	if err := w2(t, w, dir); err == nil {
		t.Fatal("clone into a link accepted")
	}
}

// w2 tries to clone into a link: it must be refused as an existing dir.
func w2(t *testing.T, w world, dir string) error {
	return NewClones(t.TempDir()).Clone(context.Background(), w.fork, cBase, dir, "main")
}

// A directory that cannot be written to stops Clone before it runs git, and
// the error names what failed.
func TestCloneInAReadOnlyDirectory(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes everywhere")
	}
	fork, err := backlog.NewFork(cBase, cGHSA, cForkNm, cForkURL, true)
	if err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		dir, fails string
		there      string // what exists before the call
	}{
		"the empty directory stays":    {"adv", "adv", "adv"},
		"the half-made clone stays":    {"adv", "adv.partial", "adv.partial"},
		"no parent directory":          {"lanes/adv", "lanes", ""},
		"no room for the staging copy": {"adv", "adv.partial", ""},
	} {
		t.Run(name, func(t *testing.T) {
			root := t.TempDir()
			if tc.there != "" {
				if err := os.Mkdir(filepath.Join(root, tc.there), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.Chmod(root, 0o500); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { os.Chmod(root, 0o700) })
			err := NewClones(t.TempDir()).Clone(context.Background(), fork, cBase, filepath.Join(root, filepath.FromSlash(tc.dir)), "main")
			var pe *fs.PathError
			if !errors.As(err, &pe) || !errors.Is(err, fs.ErrPermission) || pe.Path != filepath.Join(root, tc.fails) {
				t.Fatalf("Clone = %v, want permission denied on %s", err, tc.fails)
			}
		})
	}
}

// The steps after the fetches can fail too (a full disk, another process in
// the directory). None of them may leave a clone that looks complete. A git
// first on PATH breaks one thing just before rev-parse, Clone's last git call.
func TestCloneFailsAfterTheFetch(t *testing.T) {
	w := newWorld(t)
	bin := filepath.Join(w.tmp, "bin")
	real, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not installed")
	}
	write(t, filepath.Join(bin, "git"), "#!/bin/sh\ncase \"$*\" in *rev-parse*) eval \"$LOOPS_TEST_BREAK\";; esac\nexec '"+real+"' \"$@\"\n")
	if err := os.Chmod(filepath.Join(bin, "git"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	dir := filepath.Join(w.tmp, "lanes", "adv-1-1")
	c := NewClones(t.TempDir())
	for _, tc := range []struct{ name, script, want string }{
		{"the base commit cannot be read", "exit 3", "rev-parse"},
		{"the staging directory is gone", `echo ` + w.b + `; rm -rf "$PWD"; exit 0`, "chmod"},
		{"the marker cannot be written", "mkdir .git/" + cloneMarker, cloneMarker},
		{"the half-made marker is gone", "rm .git/" + partialMarker, partialMarker},
		{"the directory was taken", `mkdir "$LOOPS_TEST_DIR"; echo mine > "$LOOPS_TEST_DIR/keep"`, "rename"},
	} {
		t.Setenv("LOOPS_TEST_BREAK", tc.script)
		t.Setenv("LOOPS_TEST_DIR", dir)
		err := c.Clone(context.Background(), w.fork, cBase, dir, "main")
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: Clone = %v, want an error about %s", tc.name, err, tc.want)
		}
		if c.Exists(dir) || exists(dir+".partial") {
			t.Errorf("%s: a failed clone was left behind", tc.name)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "keep")); string(b) != "mine\n" {
		t.Errorf("the directory that was taken now holds %q", b)
	}
	// Control: the same git breaks nothing when it is not told to.
	t.Setenv("LOOPS_TEST_BREAK", "")
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := c.Clone(context.Background(), w.fork, cBase, dir, "main"); err != nil || !c.Exists(dir) {
		t.Fatalf("control: %v", err)
	}
}

// Variables that point git at another repository do not reach Clone's git.
func TestCloneIgnoresGitVariables(t *testing.T) {
	w := newWorld(t)
	elsewhere := filepath.Join(w.tmp, "elsewhere")
	t.Setenv("GIT_DIR", elsewhere)
	t.Setenv("GIT_INDEX_FILE", elsewhere+".index")
	dir := w.clone(t)
	if exists(elsewhere) || exists(elsewhere+".index") || !exists(filepath.Join(dir, ".git", "HEAD")) {
		t.Fatal("Clone worked on the repository that the environment names")
	}
}

// Each argument Clone must not put in a git argument or a path is refused for
// its own reason, so dropping any one check shows here.
func TestCheckCloneArgs(t *testing.T) {
	t.Parallel()
	fork := func(repo, name string) backlog.Fork {
		t.Helper()
		f, err := backlog.NewFork(repo, cGHSA, name, "https://github.com/"+name+".git", true)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	good := fork(cBase, cForkNm)
	const noFork, noRepo, noBase, noDir = "no fork to clone", "is not the base owner/name", "is not allowed", "is not a clean absolute path"
	for name, tc := range map[string]struct {
		fork            backlog.Fork
		repo, dir, base string
		want            string
	}{
		"all good":                  {good, cBase, "/x/y", "release/1.x", ""},
		"no fork":                   {backlog.Fork{}, cBase, "/x/y", "main", noFork},
		"fork address not GitHub's": {fork("acme/wid~get", "acme/wid~get-ghsa-abcd-1234-wxyz"), cBase, "/x/y", "main", noFork},
		"repo leaves its owner":     {good, "acme/..", "/x/y", "main", noRepo},
		"repo is the fork":          {good, strings.ToUpper(cForkNm), "/x/y", "main", noRepo},
		"base goes up":              {good, cBase, "/x/y", "a/../b", noBase},
		"base ends in a slash":      {good, cBase, "/x/y", "main/", noBase},
		"base is an option":         {good, cBase, "/x/y", "--upload-pack=x", noBase},
		"dir goes up":               {good, cBase, "/x/../y", "main", noDir},
		"dir has an empty element":  {good, cBase, "/x//y", "main", noDir},
		"dir is relative":           {good, cBase, "x/y", "main", noDir},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			u, err := checkCloneArgs(tc.fork, tc.repo, tc.dir, tc.base)
			if tc.want == "" {
				if err != nil || u == nil || u.String() != cForkURL {
					t.Fatalf("= %v, %v", u, err)
				}
				return
			}
			if err == nil || u != nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("= %v, %v, want %q", u, err, tc.want)
			}
		})
	}
}
