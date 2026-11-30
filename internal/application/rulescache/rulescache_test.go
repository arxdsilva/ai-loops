package rulescache

import (
	"errors"
	"io/fs"
	"path"
	"strings"
	"testing"
)

// memFiles is a project tree in memory.
type memFiles map[string]string

func (m memFiles) ReadFile(rel string) ([]byte, error) {
	if s, ok := m[rel]; ok {
		return []byte(s), nil
	}
	return nil, fs.ErrNotExist
}

func (m memFiles) Glob(pattern string) ([]string, error) {
	var out []string
	for p := range m {
		if ok, _ := path.Match(pattern, p); ok {
			out = append(out, p)
		}
	}
	return out, nil
}

func (m memFiles) Find(names []string) ([]string, error) {
	var out []string
	for p := range m {
		for _, n := range names {
			if path.Base(p) == n {
				out = append(out, p)
			}
		}
	}
	return out, nil
}

type memStore map[string][]byte

func (m memStore) Get(key string) ([]byte, bool, error) { b, ok := m[key]; return b, ok, nil }
func (m memStore) Put(key string, data []byte) error {
	if _, ok := m[key]; !ok {
		m[key] = data
	}
	return nil
}

const brief = `# Practices

- rule - why - spec

## Project rules that supersede loops

- loops rule - tabs win - AGENTS.md:3

## Open questions

none
`

func TestKeyFollowsTheRuleFiles(t *testing.T) {
	files := memFiles{"AGENTS.md": "a", "pkg/x/AGENTS.md": "b", ".golangci.yml": "c", "main.go": "package main"}
	c := Cache{Files: files, Store: memStore{}, Version: "1.0.0"}
	k1, err := c.Key([]string{".golangci.yml", "./.editorconfig"})
	if err != nil || len(k1) != 24 {
		t.Fatalf("key %q, %v", k1, err)
	}
	same, _ := c.Key([]string{".golangci.yml", ".editorconfig"})
	if same != k1 {
		t.Errorf("a missing pack file or ./ prefix changed the key")
	}
	files["main.go"] = "package main // edited"
	if k, _ := c.Key([]string{".golangci.yml"}); k != k1 {
		t.Errorf("a source edit changed the key")
	}
	for name, change := range map[string]func(){
		"package AGENTS.md": func() { files["pkg/x/AGENTS.md"] = "b2" },
		"pack config":       func() { files[".golangci.yml"] = "c2" },
		"new CONTRIBUTING":  func() { files["CONTRIBUTING.md"] = "d" },
		"loops version":     func() { c.Version = "1.1.0" },
	} {
		before, _ := c.Key([]string{".golangci.yml"})
		change()
		if after, _ := c.Key([]string{".golangci.yml"}); after == before {
			t.Errorf("%s did not change the key", name)
		}
	}
}

func TestSaveAndLookup(t *testing.T) {
	st := memStore{}
	c := Cache{Files: memFiles{}, Store: st, Version: "1.0.0"}
	if _, ok, err := c.Lookup("k"); ok || err != nil {
		t.Fatalf("empty cache hit: %v %v", ok, err)
	}
	if ok, err := c.Save("k", "run-1", []byte("# Practices\n\nno section\n")); ok || err != nil {
		t.Errorf("saved a brief with no section: %v %v", ok, err)
	}
	if ok, err := c.Save("k", "run-1", []byte(brief)); !ok || err != nil {
		t.Fatalf("save: %v %v", ok, err)
	}
	e, ok, err := c.Lookup("k")
	if !ok || err != nil || e.Run != "run-1" || e.Key != "k" {
		t.Fatalf("lookup %+v %v %v", e, ok, err)
	}
	if !strings.HasPrefix(e.Section, Heading) || !strings.Contains(e.Section, "tabs win") || strings.Contains(e.Section, "Open questions") {
		t.Errorf("section %q", e.Section)
	}
	b := Brief(e)
	if !strings.Contains(b, "tabs win") || !strings.Contains(b, "## Open questions") || !strings.Contains(b, "since run run-1") {
		t.Errorf("brief %q", b)
	}
	// A brief copied from the cache is never saved back.
	if ok, _ := c.Save("k2", "run-2", []byte(b)); ok {
		t.Errorf("saved a cached brief")
	}
	if ok, _ := c.Save("k", "run-3", []byte(brief)); !ok {
		t.Errorf("second save of a key")
	} else if e, _, _ := c.Lookup("k"); e.Run != "run-1" {
		t.Errorf("an existing entry was replaced: %+v", e)
	}
}

func TestLookupRejectsAForeignFile(t *testing.T) {
	c := Cache{Store: memStore{"k": []byte("hello\n")}}
	if _, ok, err := c.Lookup("k"); ok || err != nil {
		t.Errorf("foreign file: %v %v", ok, err)
	}
}

type failFiles struct{ memFiles }

func (failFiles) Find([]string) ([]string, error) { return nil, errors.New("walk failed") }

func TestKeyReportsAWalkError(t *testing.T) {
	c := Cache{Files: failFiles{memFiles{}}}
	if _, err := c.Key(nil); err == nil || !strings.Contains(err.Error(), "walk failed") {
		t.Errorf("err = %v", err)
	}
}
