package gitworktree

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	appbacklog "github.com/arxdsilva/ai-loops/internal/application/backlog"
)

var _ appbacklog.DirectDirs = (*Clones)(nil)

const directName = "direct-ghsa-abcd-1234-wxyz"

// tree is every path under dir with its mode, time and content.
func tree(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		fmt.Fprintf(&b, "%s %v %v", p, fi.Mode(), fi.ModTime().UnixNano())
		if fi.Mode().IsRegular() {
			text, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			fmt.Fprintf(&b, " %q", text)
		}
		b.WriteByte('\n')
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func symlink(t *testing.T, to, at string) string {
	t.Helper()
	if err := os.Symlink(to, at); err != nil {
		t.Fatal(err)
	}
	return at
}

// mainIn is a main checkout at <tmp>/in/main, with its links resolved.
func mainIn(t *testing.T) (tmp, main string) {
	t.Helper()
	isolate(t)
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	main = filepath.Join(tmp, "in", "main")
	git(t, tmp, "init", "--quiet", "-b", "main", main)
	git(t, main, "config", "user.name", "t")
	git(t, main, "config", "user.email", "t@example.com")
	commitFile(t, main, "sub/a.txt", "a\n", "A")
	return tmp, main
}

func TestPlace(t *testing.T) {
	tmp, main := mainIn(t)
	c := NewClones(main)
	other := filepath.Join(tmp, "other")
	os.MkdirAll(filepath.Join(other, "deep"), 0o755)
	link := symlink(t, filepath.Join(other, "deep"), filepath.Join(tmp, "link"))
	t.Chdir(other)
	before := tree(t, tmp)
	for name, tc := range map[string]struct{ dir, want string }{
		"the default":                  {"", filepath.Join(tmp, "in", "main.loops-worktrees", directName)},
		"a new directory":              {filepath.Join(other, "new"), filepath.Join(other, "new")},
		"one in directories to come":   {filepath.Join(other, "x", "y", "z"), filepath.Join(other, "x", "y", "z")},
		"one that is there":            {filepath.Join(other, "deep"), filepath.Join(other, "deep")},
		"a relative path":              {"new", filepath.Join(other, "new")},
		"a path that is not clean":     {other + "//deep/../new/", filepath.Join(other, "new")},
		"a link":                       {link, filepath.Join(other, "deep")},
		"a new directory below a link": {filepath.Join(link, "x", "new"), filepath.Join(other, "deep", "x", "new")},
		"beside the main checkout":     {main + "-2", main + "-2"},
		"a name that main's begins":    {filepath.Join(tmp, "in", "mai"), filepath.Join(tmp, "in", "mai")},
	} {
		if got, err := c.Place(tc.dir, directName); err != nil || got != tc.want {
			t.Errorf("%s: Place(%q) = %q, %v, want %q", name, tc.dir, got, err, tc.want)
		}
	}
	for _, name := range []string{"", ".", "..", "a/b", "../x", `a\b`, "/x", "a\x00b"} {
		if got, err := c.Place("", name); err == nil || got != "" {
			t.Errorf("Place of the name %q = %q, %v", name, got, err)
		}
	}
	if after := tree(t, tmp); after != before {
		t.Errorf("Place wrote something:\n%s\nwas\n%s", after, before)
	}
}

// Wherever the path leads, the place is judged, not its spelling.
func TestPlaceRefusesTheMainCheckout(t *testing.T) {
	tmp, main := mainIn(t)
	in := filepath.Dir(main)
	worktree := filepath.Join(tmp, "trees", "wt")
	git(t, main, "worktree", "add", "--quiet", "--detach", worktree)
	toMain := symlink(t, main, filepath.Join(tmp, "to-main"))
	dangling := symlink(t, filepath.Join(main, "new"), filepath.Join(tmp, "dangling"))
	file := filepath.Join(tmp, "file")
	write(t, file, "x")
	const isMain, isTree = "main checkout", "worktree"
	cases := map[string]struct{ dir, want string }{
		"itself":                         {main, isMain},
		"not clean":                      {in + "/x/../main/", isMain},
		"a directory of it":              {filepath.Join(main, "sub"), isMain},
		"a new directory in it":          {filepath.Join(main, "new"), isMain},
		"far below it":                   {filepath.Join(main, "x", "y", "z"), isMain},
		"its .git":                       {filepath.Join(main, ".git"), isMain},
		"in its .git":                    {filepath.Join(main, ".git", "x"), isMain},
		"its parent":                     {in, isMain},
		"further up":                     {tmp, isMain},
		"the root":                       {string(filepath.Separator), isMain},
		"a link to it":                   {toMain, isMain},
		"a new directory below the link": {filepath.Join(toMain, "x", "y"), isMain},
		"a link to its parent":           {symlink(t, in, filepath.Join(tmp, "to-in")), isMain},
		"a link to a link":               {filepath.Join(symlink(t, toMain, filepath.Join(tmp, "twice")), "new"), isMain},
		"a link into it":                 {filepath.Join(symlink(t, filepath.Join(main, "sub"), filepath.Join(tmp, "to-sub")), "new"), isMain},
		"a link that leads nowhere":      {dangling, "dangling"},
		"below such a link":              {filepath.Join(dangling, "x"), "dangling"},
		"below a file":                   {filepath.Join(file, "x"), "file"},
		"another worktree":               {worktree, isTree},
		"in another worktree":            {filepath.Join(worktree, "new"), isTree},
		"around another worktree":        {filepath.Dir(worktree), isTree},
		"no path":                        {"a\x00b", ""},
	}
	// On a file system that ignores case, another spelling is the same place.
	if upper := filepath.Join(tmp, "IN", "Main"); sameFile(upper, main) {
		cases["another case"] = struct{ dir, want string }{upper, isMain}
		cases["a new directory, another case"] = struct{ dir, want string }{filepath.Join(upper, "new"), isMain}
		cases["its parent, another case"] = struct{ dir, want string }{filepath.Join(tmp, "IN"), isMain}
		cases["another worktree, another case"] = struct{ dir, want string }{filepath.Join(tmp, "TREES", "WT", "new"), isTree}
	} else {
		t.Log("this file system tells case apart")
	}
	before := tree(t, tmp)
	// The same checkout, however the supervisor came to it.
	for _, root := range []string{main, toMain} {
		c := NewClones(root)
		for name, tc := range cases {
			got, err := c.Place(tc.dir, directName)
			if err == nil || got != "" || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("%s (main %s): Place(%q) = %q, %v, want an error with %q", name, filepath.Base(root), tc.dir, got, err, tc.want)
			}
		}
	}
	t.Chdir(main)
	for _, dir := range []string{"new", ".", "..", "sub/../x"} {
		if got, err := NewClones(main).Place(dir, directName); err == nil || !strings.Contains(err.Error(), isMain) {
			t.Errorf("from the main checkout: Place(%q) = %q, %v", dir, got, err)
		}
	}
	if after := tree(t, tmp); after != before {
		t.Errorf("Place wrote something:\n%s\nwas\n%s", after, before)
	}

	// The default place is no exception.
	symlink(t, filepath.Join(main, "sub"), DefaultWorktrees(main))
	if got, err := NewClones(main).Place("", directName); err == nil || !strings.Contains(err.Error(), isMain) {
		t.Errorf("the default place, in the main checkout = %q, %v", got, err)
	}
	// A worktree that is gone is in nobody's way.
	os.RemoveAll(worktree)
	if got, err := NewClones(main).Place(worktree, directName); err != nil || got != worktree {
		t.Errorf("where a worktree was = %q, %v", got, err)
	}
}

// Clone works in <dir>.partial and replaces one that it takes for its own, as
// it would a checkout without a commit.
func TestPlaceKeepsTheWorkingNameFree(t *testing.T) {
	isolate(t)
	tmp, _ := filepath.EvalSymlinks(t.TempDir())
	main := filepath.Join(tmp, "x.partial")
	git(t, tmp, "init", "--quiet", "-b", "main", main)
	if got, err := NewClones(main).Place(filepath.Join(tmp, "x"), directName); err == nil || !strings.Contains(err.Error(), "main checkout") {
		t.Errorf("Place = %q, %v", got, err)
	}
}

// A checkout can keep its git directory elsewhere, as a submodule does.
func TestPlaceRefusesAGitDirectoryElsewhere(t *testing.T) {
	isolate(t)
	tmp, _ := filepath.EvalSymlinks(t.TempDir())
	main, store := filepath.Join(tmp, "main"), filepath.Join(tmp, "store", "main.git")
	os.MkdirAll(filepath.Dir(store), 0o755)
	git(t, tmp, "init", "--quiet", "--separate-git-dir", store, main)
	c := NewClones(main)
	for _, dir := range []string{store, filepath.Join(store, "new"), filepath.Dir(store)} {
		if got, err := c.Place(dir, directName); err == nil || !strings.Contains(err.Error(), "git directory") {
			t.Errorf("Place(%q) = %q, %v", dir, got, err)
		}
	}
	if _, err := c.Place(filepath.Join(tmp, "other"), directName); err != nil {
		t.Errorf("beside them: %v", err)
	}
}

// Git can note a worktree by a path relative to its own note.
func TestPlaceReadsRelativeWorktreeNotes(t *testing.T) {
	tmp, main := mainIn(t)
	worktree := filepath.Join(tmp, "wt")
	git(t, main, "worktree", "add", "--quiet", "--detach", worktree)
	write(t, filepath.Join(main, ".git", "worktrees", "wt", "gitdir"), "../../../../../wt/.git\n")
	if got, err := NewClones(main).Place(filepath.Join(worktree, "new"), directName); err == nil || !strings.Contains(err.Error(), "worktree") {
		t.Errorf("Place = %q, %v", got, err)
	}
}

// When the main checkout cannot be told, no place is known to be outside it.
func TestPlaceNeedsTheMainCheckout(t *testing.T) {
	isolate(t)
	tmp, _ := filepath.EvalSymlinks(t.TempDir())
	plain := filepath.Join(tmp, "plain")
	os.Mkdir(plain, 0o755)
	for name, main := range map[string]string{"none": "", "missing": filepath.Join(tmp, "gone"), "no repository": plain} {
		for _, dir := range []string{"", filepath.Join(tmp, "new")} {
			if got, err := NewClones(main).Place(dir, directName); err == nil || got != "" || !strings.Contains(err.Error(), "main checkout") {
				t.Errorf("%s: Place(%q) = %q, %v", name, dir, got, err)
			}
		}
	}
}

func TestBase(t *testing.T) {
	l := newLane(t)
	ctx := context.Background()
	c := NewClones(l.main)
	before := tree(t, l.dir)
	// The lane has committed since: the base stays the commit it started on.
	for _, id := range []string{cGHSA, strings.ToLower(cGHSA)} {
		if got, err := c.Base(ctx, l.dir, id); err != nil || got != l.b {
			t.Errorf("Base(%s) = %q, %v, want %s", id, got, err, l.b)
		}
	}
	plain := filepath.Join(l.tmp, "plain")
	git(t, l.tmp, "clone", "--quiet", "--template=", cForkURL, plain)
	worktree := filepath.Join(l.tmp, "worktree")
	git(t, l.main, "worktree", "add", "--quiet", "--detach", worktree)
	// Even a full set of our marks does not make the main checkout a clone.
	plantMarker(t, l.main, cForkURL)
	if err := CheckClone(ctx, l.main); err != nil {
		t.Fatalf("the marks are not complete: %v", err)
	}
	for name, tc := range map[string]struct{ dir, id string }{
		"another advisory":          {l.dir, "GHSA-zzzz-zzzz-zzzz"},
		"no advisory":               {l.dir, ""},
		"no id":                     {l.dir, "main"},
		"a plain clone of the fork": {plain, cGHSA},
		"the main checkout":         {l.main, cGHSA},
		"a worktree of it":          {worktree, cGHSA},
		"a link to the clone":       {symlink(t, l.dir, filepath.Join(l.tmp, "link")), cGHSA},
		"no directory":              {"", cGHSA},
		"missing":                   {filepath.Join(l.tmp, "none"), cGHSA},
	} {
		if got, err := c.Base(ctx, tc.dir, tc.id); err == nil || got != "" {
			t.Errorf("%s: Base = %q, %v", name, got, err)
		}
	}
	if after := tree(t, l.dir); after != before {
		t.Error("Base changed the clone")
	}
	l.appendTo(t, "config", "[core]\n\tfsmonitor = SECRET\n")
	if got, err := c.Base(ctx, l.dir, cGHSA); err == nil || got != "" || strings.Contains(err.Error(), "SECRET") {
		t.Errorf("a planted program: Base = %q, %v", got, err)
	}
}

// A directory that Clone would refuse is refused here, before anything is made
// on the forge for it.
func TestPlaceRefusesAnOccupiedDirectory(t *testing.T) {
	tmp, _ := filepath.EvalSymlinks(t.TempDir())
	main := filepath.Join(tmp, "main")
	git(t, tmp, "init", "-q", main)
	c := NewClones(main)
	put := func(parts ...string) string {
		p := filepath.Join(append([]string{tmp}, parts...)...)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("mine\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return p
	}
	file := put("file")
	full := filepath.Dir(put("full", "notes.txt"))
	put("busy.partial", "notes.txt")
	for dir, want := range map[string]string{
		file: "already exists",
		full: "already exists",
		symlink(t, full, filepath.Join(tmp, "to-full")): "already exists",
		filepath.Join(tmp, "busy"):                      "not a half-made clone",
	} {
		if got, err := c.Place(dir, directName); err == nil || got != "" || !strings.Contains(err.Error(), want) {
			t.Errorf("Place(%q) = %q, %v, want %q", dir, got, err, want)
		}
	}
	empty := filepath.Join(tmp, "empty")
	clone := filepath.Join(tmp, "clone")
	put("clone", ".git", cloneMarker)
	put("resumed.partial", ".git", partialMarker)
	if err := os.Mkdir(empty, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{empty, clone, filepath.Join(tmp, "resumed"), filepath.Join(tmp, "new")} {
		if got, err := c.Place(dir, directName); err != nil || got != dir {
			t.Errorf("Place(%q) = %q, %v", dir, got, err)
		}
	}
	if b, err := os.ReadFile(filepath.Join(full, "notes.txt")); err != nil || string(b) != "mine\n" {
		t.Errorf("the person's file: %q, %v", b, err)
	}
}
