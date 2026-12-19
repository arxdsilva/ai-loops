package advisoryfs

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const id = "GHSA-abcd-1234-wxyz"

func perm(t *testing.T, p string) os.FileMode {
	t.Helper()
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatalf("stat %s: %v", p, err)
	}
	return fi.Mode().Perm()
}

func TestVerdict(t *testing.T) {
	root := t.TempDir()
	f := New(root)
	dir := filepath.Join(root, "triage")
	os.MkdirAll(filepath.Join(dir, "verify"), 0o755)
	if _, found, err := f.Verdict(dir, id); found || err != nil {
		t.Fatalf("missing file = found %v, %v", found, err)
	}
	os.WriteFile(filepath.Join(dir, "verify", id+".md"), []byte("Verdict: FIXED\n"), 0o644)
	txt, found, err := f.Verdict(dir, strings.ToUpper(id))
	if err != nil || !found || txt != "Verdict: FIXED\n" {
		t.Fatalf("verdict = %q %v %v", txt, found, err)
	}
	// A relative triage dir is the main checkout's.
	rel := filepath.Join(root, ".loops", "advisories", "verify")
	os.MkdirAll(rel, 0o755)
	os.WriteFile(filepath.Join(rel, id+".md"), []byte("x"), 0o644)
	if txt, found, _ := f.Verdict(".loops/advisories", id); !found || txt != "x" {
		t.Fatalf("relative dir: %q %v", txt, found)
	}
	// A file that exists but cannot be read is an error, not "missing".
	os.MkdirAll(filepath.Join(dir, "verify", "GHSA-aaaa-bbbb-cccc.md"), 0o755)
	if _, found, err := f.Verdict(dir, "GHSA-aaaa-bbbb-cccc"); err == nil || found {
		t.Fatalf("unreadable verdict: found %v err %v", found, err)
	}
}

func TestPrivateModes(t *testing.T) {
	root := t.TempDir()
	f := New(root)
	p, err := f.AddFinding(id, "Title one", "body one")
	if err != nil {
		t.Fatal(err)
	}
	q, err := f.PutOut(id, "out body", "pr body")
	if err != nil {
		t.Fatal(err)
	}
	wt := filepath.Join(t.TempDir(), "wt")
	os.MkdirAll(wt, 0o755)
	if err := f.PutTicket(wt, "ticket"); err != nil {
		t.Fatal(err)
	}
	adv := filepath.Join(root, ".loops", "advisories")
	for _, d := range []string{adv, filepath.Join(adv, "findings"), filepath.Join(adv, "out"), wt, filepath.Join(wt, ".loops"), filepath.Join(wt, ".loops", "advisory")} {
		if m := perm(t, d); m != 0o700 {
			t.Errorf("dir %s mode %o, want 700", d, m)
		}
	}
	for _, fl := range []string{p, q, strings.TrimSuffix(q, ".md") + ".pr.md", filepath.Join(wt, ".loops", "advisory", "ticket.md")} {
		if m := perm(t, fl); m != 0o600 {
			t.Errorf("file %s mode %o, want 600", fl, m)
		}
	}
	if filepath.Base(q) != id+".md" {
		t.Errorf("out path %s", q)
	}
	if b, _ := os.ReadFile(strings.TrimSuffix(q, ".md") + ".pr.md"); string(b) != "pr body" {
		t.Errorf("pr.md = %q", b)
	}
	if b, _ := os.ReadFile(filepath.Join(wt, ".loops", ".gitignore")); !strings.Contains(string(b), "*") {
		t.Error("worktree .loops has no .gitignore")
	}
}

func TestIdsAreChecked(t *testing.T) {
	root := t.TempDir()
	f := New(root)
	for _, bad := range []string{"../../etc/passwd", "GHSA-abcd-1234-wxy/", "", "GHSA-ab", "GHSA-abcd-1234-wxyz/../x"} {
		if _, _, err := f.Verdict(root, bad); err == nil {
			t.Errorf("Verdict accepted %q", bad)
		}
		if _, err := f.AddFinding(bad, "t", "b"); err == nil {
			t.Errorf("AddFinding accepted %q", bad)
		}
		if _, err := f.PutOut(bad, "a", "b"); err == nil {
			t.Errorf("PutOut accepted %q", bad)
		}
	}
	if _, err := os.Stat(filepath.Join(root, ".loops")); err == nil {
		t.Error("a refused id still wrote files")
	}
}

func TestAddFindingIdempotent(t *testing.T) {
	f := New(t.TempDir())
	p, _ := f.AddFinding(id, "First", "one")
	f.AddFinding(id, "First", "again")
	f.AddFinding(id, "  First  ", "spaced")
	f.AddFinding(id, "Second\nline", "two")
	f.AddFinding(id, "Second line", "dup")
	b, _ := os.ReadFile(p)
	s := string(b)
	if strings.Count(s, "## First") != 1 || strings.Count(s, "## Second line") != 1 {
		t.Fatalf("not idempotent:\n%s", s)
	}
	if strings.Contains(s, "again") || !strings.Contains(s, "one") || !strings.Contains(s, "two") {
		t.Fatalf("content:\n%s", s)
	}
	if _, err := f.AddFinding(id, " \n", "x"); err == nil {
		t.Error("empty title accepted")
	}
}

// The human may have opened the file and changed the spacing of a heading.
func TestAddFindingKnowsAHeadingWhoseSpacingChanged(t *testing.T) {
	f := New(t.TempDir())
	p, err := f.AddFinding(id, "Third thing", "one")
	if err != nil {
		t.Fatal(err)
	}
	edited := "##  Third\tthing \r\n\none\n"
	if err := os.WriteFile(p, []byte(edited), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.AddFinding(id, "Third thing", "again"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(p); string(b) != edited {
		t.Fatalf("added twice:\n%s", b)
	}
}

func TestLaneOut(t *testing.T) {
	wt := t.TempDir()
	f := New(t.TempDir())
	if _, ok := f.LaneOut(wt); ok {
		t.Fatal("out.md before it exists")
	}
	os.MkdirAll(filepath.Join(wt, ".loops", "advisory"), 0o755)
	os.WriteFile(filepath.Join(wt, ".loops", "advisory", "out.md"), []byte("## Tests\n"), 0o644)
	if txt, ok := f.LaneOut(wt); !ok || txt != "## Tests\n" {
		t.Fatalf("LaneOut = %q %v", txt, ok)
	}
}

func TestPutTicketOverwritesAndFailsOnBadRoot(t *testing.T) {
	wt := t.TempDir()
	f := New(t.TempDir())
	f.PutTicket(wt, "one")
	if err := f.PutTicket(wt, "two"); err != nil {
		t.Fatal(err)
	}
	if b, _ := os.ReadFile(filepath.Join(wt, ".loops", "advisory", "ticket.md")); string(b) != "two" {
		t.Fatalf("ticket = %q", b)
	}
	file := filepath.Join(t.TempDir(), "f")
	os.WriteFile(file, nil, 0o600)
	if err := f.PutTicket(file, "x"); err == nil {
		t.Error("ticket into a file path")
	}
}

// outside makes a directory and a file that a planted symlink would lead to.
func outside(t *testing.T) (dir, file string) {
	t.Helper()
	dir = t.TempDir()
	os.Chmod(dir, 0o755)
	file = filepath.Join(dir, "target.md")
	os.WriteFile(file, []byte("untouched"), 0o644)
	return dir, file
}

func untouched(t *testing.T, dir, file string) {
	t.Helper()
	if m := perm(t, dir); m != 0o755 {
		t.Errorf("symlink target directory mode changed to %o", m)
	}
	if m := perm(t, file); m != 0o644 {
		t.Errorf("symlink target file mode changed to %o", m)
	}
	if b, _ := os.ReadFile(file); string(b) != "untouched" {
		t.Errorf("symlink target file changed: %q", b)
	}
	ents, _ := os.ReadDir(dir)
	if len(ents) != 1 {
		t.Errorf("something was written through the symlink: %v", ents)
	}
}

func TestSymlinksInTheClone(t *testing.T) {
	f := New(t.TempDir())
	for _, tc := range []struct {
		name string
		plan func(wt, dir, file string) // plants the link
	}{
		{".loops", func(wt, dir, _ string) { os.Symlink(dir, filepath.Join(wt, ".loops")) }},
		{".loops/advisory", func(wt, dir, _ string) {
			os.MkdirAll(filepath.Join(wt, ".loops"), 0o700)
			os.Symlink(dir, filepath.Join(wt, ".loops", "advisory"))
		}},
		{"ticket.md", func(wt, _, file string) {
			os.MkdirAll(filepath.Join(wt, ".loops", "advisory"), 0o700)
			os.Symlink(file, filepath.Join(wt, ".loops", "advisory", "ticket.md"))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, file := outside(t)
			wt := t.TempDir()
			tc.plan(wt, dir, file)
			if err := f.PutTicket(wt, "ticket"); err == nil || !strings.Contains(err.Error(), "symbolic link") {
				t.Fatalf("PutTicket through a link: %v", err)
			}
			untouched(t, dir, file)
		})
	}
}

// The review note goes beside the ticket, as private as it and by the same
// care for links.
func TestPutReview(t *testing.T) {
	f := New(t.TempDir())
	wt := filepath.Join(t.TempDir(), "wt")
	os.MkdirAll(wt, 0o755)
	if err := f.PutTicket(wt, "ticket"); err != nil {
		t.Fatal(err)
	}
	at := filepath.Join(wt, ".loops", "advisory")
	for _, body := range []string{"one", "two"} {
		if err := f.PutReview(wt, body); err != nil {
			t.Fatal(err)
		}
		if b, err := os.ReadFile(filepath.Join(at, "review.md")); string(b) != body {
			t.Errorf("review.md = %q, %v", b, err)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(at, "ticket.md")); string(b) != "ticket" {
		t.Errorf("ticket.md = %q", b)
	}
	if m := perm(t, filepath.Join(at, "review.md")); m != 0o600 {
		t.Errorf("review.md mode %o, want 600", m)
	}
	alone := filepath.Join(t.TempDir(), "alone")
	os.MkdirAll(alone, 0o755)
	if err := f.PutReview(alone, "x"); err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{alone, filepath.Join(alone, ".loops"), filepath.Join(alone, ".loops", "advisory")} {
		if m := perm(t, d); m != 0o700 {
			t.Errorf("dir %s mode %o, want 700", d, m)
		}
	}
	if b, _ := os.ReadFile(filepath.Join(alone, ".loops", ".gitignore")); !strings.Contains(string(b), "*") {
		t.Error("the clone's .loops has no .gitignore")
	}
	file := filepath.Join(t.TempDir(), "f")
	os.WriteFile(file, nil, 0o600)
	if err := f.PutReview(file, "x"); err == nil {
		t.Error("a note into a file path")
	}
	for _, part := range []string{".loops", ".loops/advisory", ".loops/advisory/review.md"} {
		dir, target := outside(t)
		wt := t.TempDir()
		p := filepath.Join(wt, filepath.FromSlash(part))
		os.MkdirAll(filepath.Dir(p), 0o700)
		to := dir
		if strings.HasSuffix(part, ".md") {
			to = target
		}
		if err := os.Symlink(to, p); err != nil {
			t.Fatal(err)
		}
		if err := f.PutReview(wt, "x"); err == nil || !strings.Contains(err.Error(), "symbolic link") {
			t.Errorf("through a link at %s: %v", part, err)
		}
		untouched(t, dir, target)
	}
}

func TestLaneOutRefusesLinks(t *testing.T) {
	f := New(t.TempDir())
	dir, file := outside(t)
	os.WriteFile(filepath.Join(dir, "out.md"), []byte("secret"), 0o644)
	os.Chmod(dir, 0o755)
	// out.md is a link.
	wt := t.TempDir()
	os.MkdirAll(filepath.Join(wt, ".loops", "advisory"), 0o700)
	os.Symlink(file, filepath.Join(wt, ".loops", "advisory", "out.md"))
	if txt, ok := f.LaneOut(wt); ok || txt != "" {
		t.Fatalf("LaneOut read through a link: %q %v", txt, ok)
	}
	// .loops/advisory is a link to a directory holding out.md.
	wt2 := t.TempDir()
	os.MkdirAll(filepath.Join(wt2, ".loops"), 0o700)
	os.Symlink(dir, filepath.Join(wt2, ".loops", "advisory"))
	if txt, ok := f.LaneOut(wt2); ok || txt != "" {
		t.Fatalf("LaneOut read through a directory link: %q %v", txt, ok)
	}
	// .loops is a link.
	wt3 := t.TempDir()
	os.MkdirAll(filepath.Join(dir, "advisory"), 0o700)
	os.WriteFile(filepath.Join(dir, "advisory", "out.md"), []byte("secret"), 0o600)
	os.Symlink(dir, filepath.Join(wt3, ".loops"))
	if _, ok := f.LaneOut(wt3); ok {
		t.Fatal("LaneOut read through a linked .loops")
	}
}

func TestSymlinksInAdvisories(t *testing.T) {
	for _, tc := range []struct {
		name string
		plan func(root, dir, file string)
		do   func(f *Files) error
	}{
		{"advisories", func(root, dir, _ string) {
			os.MkdirAll(filepath.Join(root, ".loops"), 0o700)
			os.Symlink(dir, filepath.Join(root, ".loops", "advisories"))
		}, func(f *Files) error { _, err := f.AddFinding(id, "t", "b"); return err }},
		{"findings dir", func(root, dir, _ string) {
			os.MkdirAll(filepath.Join(root, ".loops", "advisories"), 0o700)
			os.Symlink(dir, filepath.Join(root, ".loops", "advisories", "findings"))
		}, func(f *Files) error { _, err := f.AddFinding(id, "t", "b"); return err }},
		{"findings file", func(root, _, file string) {
			os.MkdirAll(filepath.Join(root, ".loops", "advisories", "findings"), 0o700)
			os.Symlink(file, filepath.Join(root, ".loops", "advisories", "findings", id+".md"))
		}, func(f *Files) error { _, err := f.AddFinding(id, "t", "b"); return err }},
		{"out dir", func(root, dir, _ string) {
			os.MkdirAll(filepath.Join(root, ".loops", "advisories"), 0o700)
			os.Symlink(dir, filepath.Join(root, ".loops", "advisories", "out"))
		}, func(f *Files) error { _, err := f.PutOut(id, "a", "b"); return err }},
		{"out file", func(root, _, file string) {
			os.MkdirAll(filepath.Join(root, ".loops", "advisories", "out"), 0o700)
			os.Symlink(file, filepath.Join(root, ".loops", "advisories", "out", id+".md"))
		}, func(f *Files) error { _, err := f.PutOut(id, "a", "b"); return err }},
		{"pr file", func(root, _, file string) {
			os.MkdirAll(filepath.Join(root, ".loops", "advisories", "out"), 0o700)
			os.Symlink(file, filepath.Join(root, ".loops", "advisories", "out", id+".pr.md"))
		}, func(f *Files) error { _, err := f.PutOut(id, "a", "b"); return err }},
		{"verdict file", func(root, _, file string) {
			os.MkdirAll(filepath.Join(root, ".loops", "advisories", "verify"), 0o700)
			os.Symlink(file, filepath.Join(root, ".loops", "advisories", "verify", id+".md"))
		}, func(f *Files) error { _, _, err := f.Verdict(".loops/advisories", id); return err }},
		{"verdict dir", func(root, dir, _ string) {
			os.MkdirAll(filepath.Join(root, ".loops", "advisories"), 0o700)
			os.Symlink(dir, filepath.Join(root, ".loops", "advisories", "verify"))
		}, func(f *Files) error { _, _, err := f.Verdict(".loops/advisories", id); return err }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir, file := outside(t)
			root := t.TempDir()
			tc.plan(root, dir, file)
			if err := tc.do(New(root)); err == nil || !strings.Contains(err.Error(), "symbolic link") {
				t.Fatalf("operation through a link: %v", err)
			}
			untouched(t, dir, file)
		})
	}
}

// A triage directory outside .loops is the user's own: a link there is read.
func TestVerdictOutsideLoopsMayBeLinked(t *testing.T) {
	root := t.TempDir()
	real := filepath.Join(t.TempDir(), "triage")
	os.MkdirAll(filepath.Join(real, "verify"), 0o755)
	os.WriteFile(filepath.Join(real, "verify", id+".md"), []byte("Verdict: FIXED"), 0o644)
	link := filepath.Join(root, "triage")
	os.Symlink(real, link)
	if txt, found, err := New(root).Verdict(link, id); err != nil || !found || txt != "Verdict: FIXED" {
		t.Fatalf("linked triage dir: %q %v %v", txt, found, err)
	}
}
