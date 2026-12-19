package gitworktree

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	appbacklog "github.com/arxdsilva/ai-loops/internal/application/backlog"
)

var _ appbacklog.LaneCommits = (*Private)(nil)

func (l lane) fileAt(sha, path string) (string, bool, error) {
	return NewPrivate(l.main).FileAt(context.Background(), l.dir, sha, path)
}

func TestFileAtReadsTheCommit(t *testing.T) {
	l := newLane(t)
	text := "a line\r\nand \x00 bytes\n\n"
	write(t, filepath.Join(l.dir, "sub", "x_test.go"), text)
	write(t, filepath.Join(l.dir, "run.sh"), "#!/bin/sh\n")
	os.Chmod(filepath.Join(l.dir, "run.sh"), 0o755)
	// Names that git could read as an option or a pattern, beside the files
	// the pattern would match.
	for _, n := range []string{"-p", "--help", ":(glob)*", "a*", "ab", "größe \"q\"\n"} {
		write(t, filepath.Join(l.dir, n), "is "+n)
	}
	git(t, l.dir, "add", "-A")
	git(t, l.dir, "commit", "--quiet", "-m", "files")
	sha := git(t, l.dir, "rev-parse", "HEAD")
	// The working tree and the index say something else.
	write(t, filepath.Join(l.dir, "sub", "x_test.go"), "changed")
	git(t, l.dir, "add", "-A")
	os.Remove(filepath.Join(l.dir, "run.sh"))
	write(t, filepath.Join(l.dir, "new.go"), "only here")

	want := map[string]string{"sub/x_test.go": text, "run.sh": "#!/bin/sh\n", "fix.txt": "fix", "a.txt": "a\n"}
	for _, n := range []string{"-p", "--help", ":(glob)*", "a*", "größe \"q\"\n"} {
		want[n] = "is " + n
	}
	for path, text := range want {
		if got, ok, err := l.fileAt(sha, path); err != nil || !ok || got != text {
			t.Errorf("FileAt(%q) = %q, %v, %v, want %q", path, got, ok, err, text)
		}
	}
	for _, path := range []string{"new.go", "sub", "sub/", "sub/none", "fix.txt/x", "b*", "SUB/x_test.go",
		"", ".", "/a.txt", "./a.txt", "sub//x_test.go", "sub/../a.txt", "../lanes/adv-1-1/a.txt", filepath.Join(l.dir, "a.txt"), ".git/config", "a.txt\x00", "\xff"} {
		if got, ok, err := l.fileAt(sha, path); err != nil || ok || got != "" {
			t.Errorf("FileAt(%q) = %q, %v, %v, want no file", path, got, ok, err)
		}
	}
	// An older commit has the files it had.
	if _, ok, err := l.fileAt(l.head, "run.sh"); err != nil || ok {
		t.Errorf("a file of a later commit = %v, %v", ok, err)
	}
}

func TestFileAtRefusesWhatIsNoRegularFile(t *testing.T) {
	l := newLane(t)
	secret := filepath.Join(l.tmp, "id_ed25519")
	write(t, secret, "SECRET")
	for name, to := range map[string]string{"link": secret, "inner": "fix.txt", "dirlink": l.tmp} {
		if err := os.Symlink(to, filepath.Join(l.dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	git(t, l.dir, "add", "-A")
	git(t, l.dir, "update-index", "--add", "--cacheinfo", "160000,"+l.head+",module")
	git(t, l.dir, "commit", "--quiet", "-m", "links")
	sha := git(t, l.dir, "rev-parse", "HEAD")
	for _, path := range []string{"link", "inner", "dirlink", "dirlink/id_ed25519", "module"} {
		if got, ok, err := l.fileAt(sha, path); err != nil || ok || got != "" {
			t.Errorf("FileAt(%s) = %q, %v, %v, want no file", path, got, ok, err)
		}
	}
}

func TestFileAtSizeCap(t *testing.T) {
	l := newLane(t)
	write(t, filepath.Join(l.dir, "most"), strings.Repeat("x", maxBlob))
	write(t, filepath.Join(l.dir, "more"), strings.Repeat("x", maxBlob+1))
	git(t, l.dir, "add", "-A")
	git(t, l.dir, "commit", "--quiet", "-m", "big")
	sha := git(t, l.dir, "rev-parse", "HEAD")
	if got, ok, err := l.fileAt(sha, "most"); err != nil || !ok || len(got) != 1<<20 {
		t.Errorf("1 MiB = %d bytes, %v, %v", len(got), ok, err)
	}
	if got, ok, err := l.fileAt(sha, "more"); err != nil || ok || got != "" {
		t.Errorf("over 1 MiB = %d bytes, %v, %v", len(got), ok, err)
	}
}

// The size git lists is checked before the file is read into memory.
func TestRegularBlob(t *testing.T) {
	id := strings.Repeat("a", 40)
	for out, ok := range map[string]bool{
		"100644 blob " + id + " 1048576\tx\x00": true,
		"100755 blob " + id + "       3\tx\x00": true,
		"100644 blob " + id + " 1048577\tx\x00": false,
		"100644 blob " + id + "       -\tx\x00": false,
		"100644 blob " + id + "       3\ty\x00": false,
		"120000 blob " + id + "       3\tx\x00": false,
		"040000 tree " + id + "       -\tx\x00": false,
		"100644 blob --x 3\tx\x00":              false,
		"":                                      false,
	} {
		if blob, got := regularBlob(out, "x"); got != ok || ok && blob != id {
			t.Errorf("regularBlob(%q) = %q, %v", out, blob, got)
		}
	}
}

// A lane can name a branch or a tag anything, a commit id of another length
// included. Only the commit with exactly that id counts.
func TestHasAndFileAtTakeACommitIDOnly(t *testing.T) {
	l := newLane(t)
	ctx := context.Background()
	g := NewPrivate(l.main)
	git(t, l.dir, "tag", "-a", "-m", "x", "annotated")
	long := strings.Repeat("a", 64)
	git(t, l.dir, "update-ref", "refs/heads/"+long, l.head)
	gone := strings.Repeat("1", 40)
	for name, sha := range map[string]string{
		"a tree": git(t, l.dir, "rev-parse", "HEAD^{tree}"), "a blob": git(t, l.dir, "rev-parse", "HEAD:fix.txt"),
		"a tag": git(t, l.dir, "rev-parse", "refs/tags/annotated"), "an unknown id": gone, "a branch named like an id": long,
	} {
		if has, err := g.Has(ctx, l.dir, sha); err != nil || has {
			t.Errorf("Has(%s) = %v, %v", name, has, err)
		}
		if _, ok, err := l.fileAt(sha, "fix.txt"); err == nil || ok {
			t.Errorf("FileAt(%s) = %v, %v, want an error", name, ok, err)
		}
	}
	for _, sha := range []string{"", "HEAD", laneBranch, l.head[:12], strings.ToUpper(l.head), l.head + "^", l.head + "\n", "--batch-all-objects", strings.Repeat("a", 50)} {
		if has, err := g.Has(ctx, l.dir, sha); err == nil || has {
			t.Errorf("Has(%q) = %v, %v, want an error", sha, has, err)
		}
		if _, ok, err := l.fileAt(sha, "fix.txt"); err == nil || ok {
			t.Errorf("FileAt(%q) = %v, %v, want an error", sha, ok, err)
		}
	}
	for _, sha := range []string{l.head, l.base} {
		if has, err := g.Has(ctx, l.dir, sha); err != nil || !has {
			t.Errorf("Has(%s) = %v, %v", sha, has, err)
		}
	}
}

// The new reads go through the check that every git call in a clone does, so
// a program the lane planted does not run and a replaced commit is not read.
func TestCommitReadsCheckTheClone(t *testing.T) {
	l := newLane(t)
	ctx := context.Background()
	g := NewPrivate(l.main)
	// Even a full set of our marks does not make the main checkout a clone.
	plantMarker(t, l.main, cForkURL)
	if err := CheckClone(ctx, l.main); err != nil {
		t.Fatalf("the marks are not complete: %v", err)
	}
	for name, dir := range map[string]string{"the main checkout": l.main, "no directory": "", "a plain directory": t.TempDir()} {
		if _, err := g.Has(ctx, dir, l.base); err == nil {
			t.Errorf("Has in %s was accepted", name)
		}
		if _, _, err := g.FileAt(ctx, dir, l.base, "a.txt"); err == nil {
			t.Errorf("FileAt in %s was accepted", name)
		}
	}
	commitFile(t, l.dir, "fix.txt", "other", "other")
	git(t, l.dir, "replace", l.head, "HEAD")
	if got, ok, err := l.fileAt(l.head, "fix.txt"); err != nil || !ok || got != "fix" {
		t.Errorf("a replaced commit = %q, %v, %v", got, ok, err)
	}
	mark := filepath.Join(l.tmp, "ran")
	l.appendTo(t, "info/attributes", "* diff=pwn filter=pwn\n")
	l.appendTo(t, "config", "[diff \"pwn\"]\n\ttextconv = \"touch '"+mark+"'; cat\"\n")
	if _, err := g.Has(ctx, l.dir, l.head); err == nil || !strings.Contains(err.Error(), "diff.pwn.textconv") {
		t.Errorf("Has with a planted program = %v", err)
	}
	if _, _, err := l.fileAt(l.head, "fix.txt"); err == nil || !strings.Contains(err.Error(), "diff.pwn.textconv") {
		t.Errorf("FileAt with a planted program = %v", err)
	}
	if exists(mark) {
		t.Error("the planted program ran")
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := g.Has(canceled, newLane(t).dir, l.head); err == nil {
		t.Error("a cancelled read went on")
	}
}
