package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"

	"github.com/arxdsilva/ai-loops/internal/application/rulescache"
	"github.com/arxdsilva/ai-loops/internal/domain/run"
)

// The rules cache (WORKFLOW §2.8): `loops run triage` looks up the project
// rules the practices-researcher found for the current rule files, and
// leaving research saves a fresh brief's section for the next run.

// RulesCache is the project-rules cache.
type RulesCache interface {
	Key(packFiles []string, loopsRules []byte) (string, error)
	Lookup(key string) (rulescache.Entry, bool, error)
	Save(key, runID string, brief []byte) (bool, error)
}

// rulesCheck is one lookup: ran is false when the cache is off.
type rulesCheck struct {
	ran, hit bool
	key      string
	entry    rulescache.Entry
	err      error
}

// loopsRuleSpecs are the loops rules a project-rule conflict is measured
// against, besides each detected pack's specs/languages/<id>/RULES.md.
var loopsRuleSpecs = []string{"specs/ARCHITECTURE.md", "specs/SOLID.md", "specs/TESTING.md", "specs/REPO_PRACTICES.md", "specs/ENGINEERING.md"}

// rulesInputs lists each detected pack's config files, relative to the
// project root, and the text of the loops rules they are compared with: the
// practices-researcher reads both, so both key the cache.
func (a *App) rulesInputs() ([]string, []byte) {
	var specs []byte
	read := func(p string) {
		if a.Source == nil {
			return
		}
		if b, err := fs.ReadFile(a.Source, p); err == nil {
			specs = append(specs, b...)
		}
	}
	for _, p := range loopsRuleSpecs {
		read(p)
	}
	if a.Langs == nil {
		return nil, specs
	}
	ds, err := a.Langs.Detect(a.Root, a.Languages)
	if err != nil {
		return nil, specs
	}
	var out []string
	for _, d := range ds {
		read("specs/languages/" + d.ID + "/RULES.md")
		rel := d.Root
		if filepath.IsAbs(rel) {
			if r, err := filepath.Rel(a.Root, rel); err == nil {
				rel = r
			}
		}
		for _, f := range d.Pack.ConfigFiles {
			out = append(out, path.Join(filepath.ToSlash(rel), f))
		}
	}
	return out, specs
}

func (a *App) checkRules() rulesCheck {
	if a.Rules == nil {
		return rulesCheck{}
	}
	key, err := a.Rules.Key(a.rulesInputs())
	if err != nil {
		return rulesCheck{ran: true, err: err}
	}
	e, ok, err := a.Rules.Lookup(key)
	return rulesCheck{ran: true, hit: ok && err == nil, key: key, entry: e, err: err}
}

// applyRules prints the cache's part of the triage and, when triage skipped
// the practices-researcher on a hit, writes research/practices.md from the
// cache (never over an existing brief).
func (l leadCmd) applyRules(ctx context.Context, rc rulesCheck, st run.State) {
	if !rc.ran {
		return
	}
	skipped := run.Skips(st, run.StepResearchPractices)
	switch {
	case rc.err != nil:
		fmt.Fprintf(l.a.Out, "rules: cache unavailable (%v)\n", rc.err)
	case rc.hit && skipped:
		msg, err := l.writeCachedBrief(ctx, rc.entry)
		if err != nil {
			fmt.Fprintf(l.a.Out, "rules: cached from run %s, but research/practices.md was not written (%v)\n", rc.entry.Run, err)
			return
		}
		fmt.Fprintf(l.a.Out, "rules: unchanged since run %s: %s\n", rc.entry.Run, msg)
	case rc.hit:
		fmt.Fprintf(l.a.Out, "rules: cached from run %s; research-practices runs for its touches\n", rc.entry.Run)
	case skipped:
		fmt.Fprintln(l.a.Out, "rules: not cached for these rule files")
	default:
		fmt.Fprintln(l.a.Out, "rules: not cached for these rule files: research-practices runs and refreshes the cache")
	}
}

func (l leadCmd) writeCachedBrief(ctx context.Context, e rulescache.Entry) (string, error) {
	dir, err := l.a.Tracker.Dir(ctx, "")
	if err != nil {
		return "", err
	}
	p := filepath.Join(dir, "research", "practices.md")
	if _, err := os.Stat(p); err == nil {
		return "research/practices.md already exists, kept", nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(p, []byte(rulescache.Brief(e)), 0o644); err != nil {
		return "", err
	}
	return "research/practices.md written from the cache", nil
}

// saveRules caches the run's practices brief when its researcher wrote one.
// Best effort: a failure is a warning, never a failed phase change.
func (a *App) saveRules(ctx context.Context, runID string) {
	if a.Rules == nil {
		return
	}
	dir, err := a.Tracker.Dir(ctx, "")
	if err != nil {
		return
	}
	brief, err := os.ReadFile(filepath.Join(dir, "research", "practices.md"))
	if err != nil {
		return
	}
	key, err := a.Rules.Key(a.rulesInputs())
	if err == nil {
		var saved bool
		if saved, err = a.Rules.Save(key, runID, brief); err == nil && saved {
			fmt.Fprintf(a.Out, "rules: cached the project-rules section for the next run (key %s)\n", key)
		}
	}
	if err != nil {
		fmt.Fprintf(a.Err, "loops run phase: rules cache not saved: %v\n", err)
	}
}
