package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// markerEnv is an ordinary run whose project root is then moved to dir.
func markerEnv(t *testing.T) (*rcEnv, *fakeCheckout) {
	t.Helper()
	e := advSetup(t)
	e.mustDo(t, "run", "start", "--title", "x")
	co := &fakeCheckout{}
	e.app.Checkout = co
	return e, co
}

func realTemp(t *testing.T) string {
	t.Helper()
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

// makeClone writes the marker of a clone of a private fork into dir.
func makeClone(t *testing.T, e *rcEnv, dir string) {
	t.Helper()
	e.put(t, filepath.Join(dir, ".git", "loops-clone"), "marker")
}

func (e *rcEnv) probe() int {
	return e.do("run", "verdict", "--name", "attack", "--status", "VERIFIED")
}

func TestAdvisoryMarkerSeenFromBelowTheCloneRoot(t *testing.T) {
	e, _ := markerEnv(t)
	clone := filepath.Join(realTemp(t), "clone")
	makeClone(t, e, clone)
	sub := filepath.Join(clone, "internal", "x")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	e.app.Root = sub
	n := len(e.events())
	if code := e.probe(); code != 2 || !strings.Contains(e.err.String(), clone) || !strings.Contains(e.err.String(), "from there") {
		t.Fatalf("exit %d %q", code, e.err)
	}
	e.noNewEvent(t, n)
	if code := e.do("run", "end", "--no-clean"); code != 2 {
		t.Fatalf("end below the clone root: exit %d", code)
	}
	if e.do("run", "dir") != 0 {
		t.Fatal("plain reading keeps working")
	}
}

func TestAdvisoryMarkerSeenFromAWorktreeOfTheClone(t *testing.T) {
	e, _ := markerEnv(t)
	tmp := realTemp(t)
	clone, wt := filepath.Join(tmp, "clone"), filepath.Join(tmp, "wt")
	makeClone(t, e, clone)
	gitdir := filepath.Join(clone, ".git", "worktrees", "w")
	e.put(t, filepath.Join(gitdir, "commondir"), "../..\n")
	e.put(t, filepath.Join(wt, ".git"), "gitdir: "+gitdir+"\n")
	e.app.Root = wt
	if code := e.probe(); code != 2 || !strings.Contains(e.err.String(), clone) {
		t.Fatalf("exit %d %q", code, e.err)
	}
	// A relative gitdir leads to the same place.
	e.put(t, filepath.Join(wt, ".git"), "gitdir: ../clone/.git/worktrees/w\n")
	if code := e.probe(); code != 2 || !strings.Contains(e.err.String(), clone) {
		t.Fatalf("relative: exit %d %q", code, e.err)
	}
}

func TestAdvisoryOrdinarySubmodulesAndWorktreesStayOrdinary(t *testing.T) {
	e, co := markerEnv(t)
	tmp := realTemp(t)
	repo := filepath.Join(tmp, "repo")
	e.put(t, filepath.Join(repo, ".git", "HEAD"), "ref: refs/heads/main\n")
	e.put(t, filepath.Join(repo, ".git", "modules", "sub", "HEAD"), "x")
	e.put(t, filepath.Join(repo, "sub", ".git"), "gitdir: ../.git/modules/sub\n")
	e.put(t, filepath.Join(repo, ".git", "worktrees", "w", "commondir"), "../..\n")
	e.put(t, filepath.Join(tmp, "wt", ".git"), "gitdir: "+filepath.Join(repo, ".git", "worktrees", "w")+"\n")
	e.put(t, filepath.Join(tmp, "lost", ".git"), "gitdir: "+filepath.Join(tmp, "gone")+"\n")
	for _, root := range []string{repo, filepath.Join(repo, "sub"), filepath.Join(tmp, "wt"), filepath.Join(tmp, "lost"), filepath.Join(repo, "src")} {
		if err := os.MkdirAll(root, 0o755); err != nil {
			t.Fatal(err)
		}
		e.app.Root = root
		if code := e.probe(); code != 0 || e.err.Len() != 0 {
			t.Errorf("%s: exit %d %q", root, code, e.err)
		}
	}
	if len(co.asks) != 0 {
		t.Fatalf("an ordinary checkout was checked: %v", co.asks)
	}
}

func TestAdvisoryMarkerSearchRefusesWhatCouldHideOne(t *testing.T) {
	e, _ := markerEnv(t)
	tmp := realTemp(t)
	for name, content := range map[string]string{"junk": "not a git file", "empty": "gitdir:", "long": "gitdir: " + strings.Repeat("a", 5000)} {
		root := filepath.Join(tmp, name)
		e.put(t, filepath.Join(root, ".git"), content)
		e.app.Root = root
		if code := e.probe(); code != 2 || !strings.Contains(e.err.String(), ".git") {
			t.Errorf("%s: exit %d %q", name, code, e.err)
		}
	}
	// A worktree whose commondir cannot be read.
	root, gd := filepath.Join(tmp, "wt"), filepath.Join(tmp, "gd")
	e.put(t, filepath.Join(root, ".git"), "gitdir: "+gd+"\n")
	e.put(t, filepath.Join(gd, "commondir", "x"), "a directory where a file belongs")
	e.app.Root = root
	if code := e.probe(); code != 2 {
		t.Errorf("unreadable commondir: exit %d", code)
	}
}

func TestAdvisoryMarkerPermissionDeniedRefuses(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads everything")
	}
	e, _ := markerEnv(t)
	root := filepath.Join(realTemp(t), "r")
	e.put(t, filepath.Join(root, ".git", "HEAD"), "x")
	gitDir := filepath.Join(root, ".git")
	if err := os.Chmod(gitDir, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(gitDir, 0o755) })
	e.app.Root = root
	if code := e.probe(); code != 2 || !strings.Contains(e.err.String(), "marker") {
		t.Fatalf("exit %d %q", code, e.err)
	}
}

func TestAdvisoryBadMarkerTextKeepsTheChecksOn(t *testing.T) {
	e, co := markerEnv(t)
	co.err = errors.New("the clone's base is wrong")
	e.mark(t)
	e.app.Root = e.log.dir
	if e.probe() != 2 {
		t.Fatal("refused")
	}
	got := e.err.String()
	for _, want := range []string{"loops advisory clone <advisory URL>", "keep the clone's work", "original clone"} {
		if !strings.Contains(got, want) {
			t.Errorf("misses %q: %s", want, got)
		}
	}
	if strings.Contains(got, "remove it") {
		t.Errorf("it tells the user to remove the marker: %s", got)
	}
}

func TestAdvisoryMarkerSearchHasNoDepthLimit(t *testing.T) {
	e, _ := markerEnv(t)
	tmp := realTemp(t)
	deep := func(base string) string {
		p := base
		for i := 0; i < 70; i++ {
			p = filepath.Join(p, "d")
		}
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	clone := filepath.Join(tmp, "clone")
	makeClone(t, e, clone)
	e.app.Root = deep(clone)
	if code := e.probe(); code != 2 || !strings.Contains(e.err.String(), "at "+clone+", but") {
		t.Fatalf("70 levels below a clone: exit %d %q", code, e.err)
	}
	e.app.Root = deep(filepath.Join(tmp, "plain"))
	if code := e.probe(); code != 0 || e.err.Len() != 0 {
		t.Fatalf("70 levels with no repository: exit %d %q", code, e.err)
	}
}

func TestAdvisoryMarkerNamesTheRightRoot(t *testing.T) {
	e, _ := markerEnv(t)
	tmp := realTemp(t)
	// A git directory that is not called .git is its own owner.
	gd := filepath.Join(tmp, "mods", "x")
	e.put(t, filepath.Join(gd, "loops-clone"), "marker")
	e.put(t, filepath.Join(tmp, "wt", ".git"), "gitdir: "+gd+"\n")
	e.app.Root = filepath.Join(tmp, "wt")
	if code := e.probe(); code != 2 || !strings.Contains(e.err.String(), "at "+gd+", but") {
		t.Fatalf("exit %d %q", code, e.err)
	}
	// The root it names has its links resolved.
	real := filepath.Join(tmp, "real")
	if err := os.MkdirAll(real, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(real, filepath.Join(tmp, "via")); err != nil {
		t.Skip("no symbolic links here")
	}
	clone := filepath.Join(real, "clone")
	makeClone(t, e, clone)
	e.put(t, filepath.Join(clone, ".git", "worktrees", "w", "commondir"), "../..\n")
	e.put(t, filepath.Join(tmp, "wt2", ".git"), "gitdir: "+filepath.Join(tmp, "via", "clone", ".git", "worktrees", "w")+"\n")
	e.app.Root = filepath.Join(tmp, "wt2")
	if code := e.probe(); code != 2 || !strings.Contains(e.err.String(), "at "+clone+", but") {
		t.Fatalf("linked path: exit %d %q", code, e.err)
	}
}

func TestAdvisoryMarkerBehindASymlinkedGitDirectoryIsFound(t *testing.T) {
	e, co := markerEnv(t)
	tmp := realTemp(t)
	store := filepath.Join(tmp, "store", "gitdir")
	e.put(t, filepath.Join(store, "loops-clone"), "marker")
	root := filepath.Join(tmp, "clone")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(store, filepath.Join(root, ".git")); err != nil {
		t.Skip("no symbolic links here")
	}
	e.app.Root = root
	e.probe()
	if len(co.asks) == 0 || !strings.HasPrefix(co.asks[0], root+"|") {
		t.Fatalf("the marker behind the link was not seen: %v", co.asks)
	}
}
