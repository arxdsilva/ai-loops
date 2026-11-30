package rulestore

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func write(t *testing.T, root, rel, body string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestTree(t *testing.T) {
	root := t.TempDir()
	for _, f := range []string{"AGENTS.md", "pkg/a/AGENTS.md", "pkg/a/CLAUDE.md", "node_modules/x/AGENTS.md", ".git/AGENTS.md", "CONTRIBUTING.md"} {
		write(t, root, f, "x")
	}
	if err := os.MkdirAll(filepath.Join(root, "CONTRIBUTING.d"), 0o755); err != nil {
		t.Fatal(err)
	}
	tr := Tree{Root: root}
	got, err := tr.Find([]string{"AGENTS.md", "CLAUDE.md"})
	slices.Sort(got)
	if err != nil || !slices.Equal(got, []string{"AGENTS.md", "pkg/a/AGENTS.md", "pkg/a/CLAUDE.md"}) {
		t.Errorf("Find = %v, %v", got, err)
	}
	if g, err := tr.Glob("CONTRIBUTING*"); err != nil || !slices.Equal(g, []string{"CONTRIBUTING.md"}) {
		t.Errorf("Glob = %v, %v (directories are not files)", g, err)
	}
	if b, err := tr.ReadFile("pkg/a/AGENTS.md"); err != nil || string(b) != "x" {
		t.Errorf("ReadFile = %q, %v", b, err)
	}
	if _, err := (Tree{Root: filepath.Join(root, "missing")}).Find([]string{"AGENTS.md"}); err == nil {
		t.Errorf("a missing root found nothing without an error")
	}
}

func TestDir(t *testing.T) {
	base := filepath.Join(t.TempDir(), "cache", "rules")
	d := Dir{Path: func() string { return base }}
	if _, ok, err := d.Get("k"); ok || err != nil {
		t.Fatalf("empty Get: %v %v", ok, err)
	}
	if err := d.Put("k", []byte("one")); err != nil {
		t.Fatal(err)
	}
	if err := d.Put("k", []byte("two")); err != nil {
		t.Fatal(err)
	}
	if b, ok, err := d.Get("k"); !ok || err != nil || string(b) != "one" {
		t.Errorf("Get = %q %v %v, want the first entry kept", b, ok, err)
	}
	if left, _ := filepath.Glob(filepath.Join(base, ".rules-*")); len(left) > 0 {
		t.Errorf("temp files left: %v", left)
	}
	if err := d.Put("../escape", []byte("x")); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(base, "escape.md")); err != nil {
		t.Errorf("a key with a path stayed outside the cache dir: %v", err)
	}
}
