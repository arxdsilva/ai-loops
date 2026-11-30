// Package rulescache keeps the practices-researcher's project-rules section
// (`## Project rules that supersede loops`, WORKFLOW §1) per project, keyed
// on the files it is read from, so a run whose rule files are unchanged
// reuses it instead of spawning the researcher (WORKFLOW §2.8).
package rulescache

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path"
	"slices"
	"strings"
)

// Heading is the practices brief's project-rules section.
const Heading = "## Project rules that supersede loops"

// Marker starts a cache entry and a brief written from one, so a brief
// copied from the cache is never saved back.
const Marker = "<!-- loops rules cache"

// RuleFiles are the project files the practices-researcher scans first
// (agents/practices-researcher.md step 0): slash patterns relative to the
// project root. AgentDocs adds every AGENTS.md and CLAUDE.md below it.
var RuleFiles = []string{
	"AGENTS.md", "CLAUDE.md", ".cursorrules", ".cursor/rules/*", ".cursor/rules/*/*",
	"CONTRIBUTING*", ".github/CONTRIBUTING*", "docs/CONTRIBUTING*", ".loops/config.json",
}

// AgentDocs are the per-package rule files, found anywhere in the tree.
var AgentDocs = []string{"AGENTS.md", "CLAUDE.md"}

// Files reads the project tree. Paths are slash paths relative to the root.
type Files interface {
	ReadFile(rel string) ([]byte, error)
	Glob(pattern string) ([]string, error)
	// Find lists the files below the root named one of names, skipping
	// hidden, vendored and dependency directories.
	Find(names []string) ([]string, error)
}

// Store holds the cache entries by key. Put is atomic and keeps an existing
// entry (the first run to see a key writes it).
type Store interface {
	Get(key string) ([]byte, bool, error)
	Put(key string, data []byte) error
}

// Cache is the use case.
type Cache struct {
	Files   Files
	Store   Store
	Version string // the loops version: its rules are half of every conflict
}

// Entry is a cached section and where it came from.
type Entry struct {
	Key     string
	Run     string // the run whose practices-researcher wrote it
	Section string // the section, heading included
}

// Key hashes the loops version and every rule file that exists, plus the
// language packs' config files (packFiles, relative to the root).
func (c Cache) Key(packFiles []string) (string, error) {
	var files []string
	for _, p := range RuleFiles {
		m, err := c.Files.Glob(p)
		if err != nil {
			return "", fmt.Errorf("rules: %s: %w", p, err)
		}
		files = append(files, m...)
	}
	docs, err := c.Files.Find(AgentDocs)
	if err != nil {
		return "", fmt.Errorf("rules: %w", err)
	}
	files = append(files, docs...)
	for _, f := range packFiles {
		if f = path.Clean(strings.TrimPrefix(f, "./")); f != "." && !strings.HasPrefix(f, "../") {
			files = append(files, f)
		}
	}
	slices.Sort(files)
	files = slices.Compact(files)
	h := sha256.New()
	fmt.Fprintf(h, "loops %s\n", c.Version)
	for _, f := range files {
		b, err := c.Files.ReadFile(f)
		if err != nil {
			continue // a pack config file the project does not have
		}
		fmt.Fprintf(h, "%s %d\n", f, len(b))
		h.Write(b)
	}
	return hex.EncodeToString(h.Sum(nil))[:24], nil
}

// Lookup returns the entry for key, if cached.
func (c Cache) Lookup(key string) (Entry, bool, error) {
	b, ok, err := c.Store.Get(key)
	if err != nil || !ok {
		return Entry{}, false, err
	}
	e, ok := parseEntry(key, string(b))
	return e, ok, nil
}

// Save caches the project-rules section of a practices brief written by the
// researcher of run runID. It reports false, with no error, when the brief
// came from the cache or has no such section.
func (c Cache) Save(key, runID string, brief []byte) (bool, error) {
	text := string(brief)
	if strings.Contains(text, Marker) {
		return false, nil
	}
	sec, ok := Section(text)
	if !ok {
		return false, nil
	}
	data := fmt.Sprintf("%s key=%s run=%s loops=%s -->\n%s\n", Marker, key, runID, c.Version, sec)
	if err := c.Store.Put(key, []byte(data)); err != nil {
		return false, err
	}
	return true, nil
}

// Brief renders a practices brief from a cache entry, for a run whose
// triage skipped the practices-researcher.
func Brief(e Entry) string {
	return fmt.Sprintf("%s key=%s run=%s -->\n# Practices (from the rules cache)\n\n"+
		"Triage skipped the practices-researcher: the project's rule files are unchanged since run %s, "+
		"so this brief holds only that run's project-rules section. Take the other practices from the specs and the pack's rule book (WORKFLOW §2.8).\n\n"+
		"%s\n\n## Open questions\n\nnone\n", Marker, e.Key, e.Run, e.Run, e.Section)
}

// Section extracts the project-rules section (heading included, up to the
// next level-2 heading), trimmed.
func Section(md string) (string, bool) {
	_, rest, ok := strings.Cut(md, Heading)
	if !ok {
		return "", false
	}
	rest, _, _ = strings.Cut(rest, "\n## ")
	return strings.TrimSpace(Heading + rest), true
}

func parseEntry(key, data string) (Entry, bool) {
	first, rest, _ := strings.Cut(data, "\n")
	if !strings.HasPrefix(first, Marker) {
		return Entry{}, false
	}
	e := Entry{Key: key}
	for f := range strings.FieldsSeq(first) {
		if v, ok := strings.CutPrefix(f, "run="); ok {
			e.Run = v
		}
	}
	sec, ok := Section(rest)
	if !ok {
		return Entry{}, false
	}
	e.Section = sec
	return e, true
}
