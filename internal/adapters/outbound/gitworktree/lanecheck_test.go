package gitworktree

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The parts of the clone check, each on the smallest thing it reads.

// forgedClone is a repository that CheckClone takes for a clone of cForkURL.
func forgedClone(t *testing.T) string {
	t.Helper()
	isolate(t)
	dir := repo(t)
	plantMarker(t, dir, cForkURL)
	return dir
}

func TestCheckForkClone(t *testing.T) {
	dir := forgedClone(t)
	ctx := context.Background()
	other := strings.Replace(cForkURL, "abcd", "zzzz", 1)
	if other == cForkURL {
		t.Fatal("the other fork is the same one")
	}
	if err := CheckForkClone(ctx, dir, cForkURL); err != nil {
		t.Fatalf("its own fork: %v", err)
	}
	for _, url := range []string{other, "", "https://github.com/acme/widget.git"} {
		if err := CheckForkClone(ctx, dir, url); err == nil || !strings.Contains(err.Error(), "another fork") {
			t.Errorf("CheckForkClone(%q) = %v", url, err)
		}
	}
	if err := CheckForkClone(ctx, t.TempDir(), cForkURL); err == nil || !strings.Contains(err.Error(), "not a clone") {
		t.Errorf("no clone: %v", err)
	}
	// A path that depends on the working directory names no clone for sure.
	t.Chdir(filepath.Dir(dir))
	if err := CheckClone(ctx, filepath.Base(dir)); err == nil {
		t.Error("a relative path was accepted")
	}
}

func TestAllowedKeyByValue(t *testing.T) {
	for _, tc := range []struct {
		k, v string
		ok   bool
	}{
		{"branch.x.remote", "origin", true}, {"branch.x.remote", ".", true}, {"branch.a.b.merge", "refs/heads/x", true},
		{"branch.x.remote", "https://example.com/x", false}, {"branch.x.remote", "", false}, {"branch.x.remote", "./x", false},
		{"branch.merge", "refs/heads/x", false}, {"branch.rebase", "true", false}, {"branch.remote", "origin", false},
		// What VS Code writes about a branch, and only there and on one line.
		{"branch.x.vscode-merge-base", "origin/main", true}, {"branch.a.b.vscode-merge-base", "origin/größe", true},
		{"branch.x.github-pr-owner-number", "acme#widget#12", true}, {"branch.x.github-pr-owner-number", "", true},
		{"branch.vscode-merge-base", "origin/main", false}, {"branch.github-pr-owner-number", "a#b#1", false},
		{"remote.origin.vscode-merge-base", "origin/main", false}, {"remote.origin.github-pr-owner-number", "a#b#1", false},
		{"core.vscode-merge-base", "origin/main", false}, {"filter.x.vscode-merge-base", "x", false}, {"alias.github-pr-owner-number", "!x", false},
		{"branch.x.vscode-merge-bases", "x", false}, {"branch.x.vscode", "x", false}, {"branch.x.github-pr-owner", "x", false},
		{"branch.x.vscode-merge-base", "a\nb", false}, {"branch.x.vscode-merge-base", "a\x1b[31m", false}, {"branch.x.vscode-merge-base", "a\u0085", false},
		{"branch.x.github-pr-owner-number", "a\rb", false}, {"branch.x.github-pr-owner-number", "a\tb", false}, {"branch.x.github-pr-owner-number", "a\x7f", false},
	} {
		if got := allowedKey(tc.k, tc.v); got != tc.ok {
			t.Errorf("allowedKey(%q, %q) = %v", tc.k, tc.v, got)
		}
	}
}

// An error names the key, but never a middle part that can hold a login.
func TestKeyName(t *testing.T) {
	long := strings.Repeat("k", 61)
	for k, want := range map[string]string{
		"core.editor":                    "core.editor",
		"filter.x.clean":                 "filter.x.clean",
		"filter." + long[:60] + ".clean": "filter." + long[:60] + ".clean",
		"filter." + long + ".clean":      "filter.*.clean",
		"url.u@example.com.insteadof":    "url.*.insteadof",
		"url.https://example.insteadof":  "url.*.insteadof",
		"x." + strings.Repeat("n", 118):  "x." + strings.Repeat("n", 118),
		"x." + strings.Repeat("n", 119):  "x." + strings.Repeat("n", 118) + "...",
		"url.a@b." + long + ".insteadof": "url.*.insteadof",
	} {
		if got := keyName(k); got != want {
			t.Errorf("keyName(%q) = %q, want %q", k, got, want)
		}
	}
}

// What lies beyond the size cap would not be read, so such a file is refused.
func TestConfigSizeCap(t *testing.T) {
	isolate(t)
	p := filepath.Join(t.TempDir(), "config")
	text := "[remote \"origin\"]\n\turl = " + cForkURL + "\n#"
	for size, ok := range map[int]bool{maxConfig: true, maxConfig + 1: false, 2 * maxConfig: false} {
		write(t, p, text+strings.Repeat("x", size-len(text)))
		err := checkConfig(context.Background(), p, cForkURL)
		if (err == nil) != ok || !ok && !strings.Contains(err.Error(), "too large") {
			t.Errorf("%d bytes: %v", size, err)
		}
	}
}

func TestReadMark(t *testing.T) {
	sha := strings.Repeat("a", 40)
	// fork is a well-formed URL that makes the whole marker size bytes long.
	fork := func(size int) string {
		const head, tail = "https://example.com/acme/", "-ghsa-abcd-1234-wxyz"
		return head + strings.Repeat("w", size-len(markerText(sha, head+tail))) + tail
	}
	for name, tc := range map[string]struct {
		put func(t *testing.T, p string)
		ok  bool
	}{
		"as Clone writes it": {func(t *testing.T, p string) { write(t, p, markerText(sha, cForkURL)) }, true},
		"at the cap":         {func(t *testing.T, p string) { write(t, p, markerText(sha, fork(maxMarker))) }, true},
		"over the cap":       {func(t *testing.T, p string) { write(t, p, markerText(sha, fork(maxMarker+1))) }, false},
		"a link to a good one": {func(t *testing.T, p string) {
			at := filepath.Join(t.TempDir(), "mark")
			write(t, at, markerText(sha, cForkURL))
			if err := os.Symlink(at, p); err != nil {
				t.Fatal(err)
			}
		}, false},
		"a directory": {func(t *testing.T, p string) { os.Mkdir(p, 0o700) }, false},
		"missing":     {func(*testing.T, string) {}, false},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			p := filepath.Join(dir, cloneMarker)
			tc.put(t, p)
			m, ok := readMark(dir)
			if ok != tc.ok || ok && m.base != sha || !ok && m != (cloneMark{}) {
				t.Fatalf("readMark = %+v, %v", m, ok)
			}
		})
	}
}

// git pack-refs moves refs/loops/base into packed-refs: it must still be the
// marker's commit there.
func TestCheckBasePackedRef(t *testing.T) {
	m := cloneMark{base: strings.Repeat("a", 40), fork: cForkURL}
	other := strings.Repeat("b", 40)
	for name, tc := range map[string]struct {
		refs string
		ok   bool
	}{
		"the marker's commit":      {other + " refs/heads/main\n" + m.base + " " + baseRef + "\n", true},
		"another commit":           {m.base + " refs/heads/main\n" + other + " " + baseRef + "\n", false},
		"missing":                  {m.base + " refs/heads/main\n", false},
		"a ref with a longer name": {m.base + " " + baseRef + "2\n", false},
	} {
		dir := t.TempDir()
		write(t, filepath.Join(dir, "packed-refs"), "# pack-refs with: peeled fully-peeled sorted\n"+tc.refs)
		err := m.checkBase(dir)
		if (err == nil) != tc.ok || err != nil && !strings.Contains(err.Error(), baseRef) {
			t.Errorf("%s: %v, want accepted %v", name, err, tc.ok)
		}
	}
}

// Only a ref file that is not there sends the check to packed-refs: one that
// cannot be read may say something else.
func TestCheckBaseUnreadableRef(t *testing.T) {
	m := cloneMark{base: strings.Repeat("a", 40), fork: cForkURL}
	dir := t.TempDir()
	write(t, filepath.Join(dir, "packed-refs"), "# pack-refs with: peeled\n"+m.base+" "+baseRef+"\n")
	if err := m.checkBase(dir); err != nil {
		t.Fatalf("control: packed: %v", err)
	}
	ref := filepath.Join(dir, filepath.FromSlash(baseRef))
	if err := os.MkdirAll(ref, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := m.checkBase(dir); err == nil || !strings.Contains(err.Error(), baseRef) {
		t.Fatalf("a directory for a ref: %v", err)
	}
	if err := os.Remove(ref); err != nil {
		t.Fatal(err)
	}
	write(t, ref, strings.Repeat("b", 40)+"\n")
	if err := m.checkBase(dir); err == nil {
		t.Fatal("the packed ref was believed over the ref's own file")
	}
}

// The question is about the directory of the very path that was given: not
// what its characters match, not the working directory, not the top directory.
func TestIgnoredLooksOnlyWherePathIs(t *testing.T) {
	isolate(t)
	root := repo(t)
	write(t, filepath.Join(root, ".gitignore"), "*.log\n/docs/private/\n")
	commitFile(t, root, "docs/t.txt", "t", "docs")
	git(t, root, "add", ".gitignore")
	git(t, root, "commit", "--quiet", "-m", "ignore")
	if err := os.MkdirAll(filepath.Join(root, "docs", "private"), 0o700); err != nil {
		t.Fatal(err)
	}
	g := NewPrivate(root)
	for p, want := range map[string]bool{
		"top.log":       true, // beside tracked files at the top
		"docs/private":  true, // a directory beside a tracked file
		"d*/x.log":      true, // as a pattern it would match docs/t.txt
		"[d]ocs/x.log":  true,
		"docs/x.log":    false, // docs has a tracked file
		"docs/t.txt":    false,
		"docs/private/": true,
	} {
		if ok, err := g.Ignored(context.Background(), "", p); err != nil || ok != want {
			t.Errorf("Ignored(%q) = %v, %v, want %v", p, ok, err, want)
		}
	}
}
