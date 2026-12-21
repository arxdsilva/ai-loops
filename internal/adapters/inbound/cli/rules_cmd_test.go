package cli

import (
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/arxdsilva/ai-loops/internal/application/rulescache"
	"github.com/arxdsilva/ai-loops/internal/domain/run"
)

type ruleTree map[string]string

func (m ruleTree) ReadFile(rel string) ([]byte, error) {
	if s, ok := m[rel]; ok {
		return []byte(s), nil
	}
	return nil, fs.ErrNotExist
}

func (m ruleTree) Glob(p string) ([]string, error) {
	var out []string
	for f := range m {
		if ok, _ := path.Match(p, f); ok {
			out = append(out, f)
		}
	}
	return out, nil
}

type ruleStore map[string][]byte

func (m ruleStore) Get(k string) ([]byte, bool, error) { b, ok := m[k]; return b, ok, nil }
func (m ruleStore) Put(k string, b []byte) error {
	if _, ok := m[k]; !ok {
		m[k] = b
	}
	return nil
}

func (e *rcEnv) runFile(t *testing.T, rel string) (string, bool) {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(e.log.Dir(e.ptr.id), rel))
	return string(b), err == nil
}

func TestTriageUsesTheRulesCache(t *testing.T) {
	e := rcSetup(t, "")
	tree := ruleTree{"AGENTS.md": "use tabs"}
	store := ruleStore{}
	e.app.Rules = rulescache.Cache{Files: tree, Store: store, Version: "1.0.0"}

	// First run: nothing cached, so the practices-researcher runs.
	e.do("run", "start", "--title", "one")
	if e.do("run", "triage", "--kind", "bugfix", "--files", "3") != 0 {
		t.Fatalf("triage: %q", e.err)
	}
	if !strings.Contains(e.out.String(), "rules: not cached for these rule files: research-practices runs") {
		t.Errorf("miss output:\n%s", e.out)
	}
	if tr := e.lastTriage(t); tr.Signals.RulesCached || slices.Contains(tr.Skip, run.StepResearchPractices) {
		t.Errorf("miss recorded %+v", tr)
	}
	dir := e.log.Dir(e.ptr.id)
	if err := os.MkdirAll(filepath.Join(dir, "research"), 0o755); err != nil {
		t.Fatal(err)
	}
	brief := "# Practices\n\n## Project rules that supersede loops\n\n- spaces - tabs - AGENTS.md:1\n\n## Open questions\n\nnone\n"
	if err := os.WriteFile(filepath.Join(dir, "research", "practices.md"), []byte(brief), 0o644); err != nil {
		t.Fatal(err)
	}
	e.do("run", "phase", "research")
	if e.do("run", "phase", "plan") != 0 || !strings.Contains(e.out.String(), "rules: cached the project-rules section") {
		t.Fatalf("leaving research did not cache: %q %q", e.out, e.err)
	}
	if len(store) != 1 {
		t.Fatalf("store = %v", store)
	}
	first := e.ptr.id
	e.do("run", "end", "--outcome", "abandoned")

	// Second run: same rule files, so triage skips the researcher and
	// writes the brief from the cache.
	e.do("run", "start", "--title", "two")
	e.do("run", "triage", "--kind", "bugfix", "--files", "3", "--clarify-research")
	if !strings.Contains(e.out.String(), "rules: unchanged since run "+first+": research/practices.md written from the cache") {
		t.Errorf("hit output:\n%s", e.out)
	}
	tr := e.lastTriage(t)
	if !tr.Signals.RulesCached || !tr.Signals.ClarifyResearch || !slices.Contains(tr.Skip, run.StepResearchPractices) || slices.Contains(tr.Skip, run.StepClarify) {
		t.Errorf("hit recorded %+v", tr)
	}
	if got, ok := e.runFile(t, "research/practices.md"); !ok || !strings.Contains(got, "spaces - tabs") || !strings.Contains(got, rulescache.Marker) {
		t.Errorf("cached brief %q", got)
	}
	// Leaving research does not save a cached brief back.
	e.do("run", "phase", "research")
	if e.do("run", "phase", "plan"); strings.Contains(e.out.String(), "rules: cached") {
		t.Errorf("a cached brief was saved again: %q", e.out)
	}
	e.do("run", "end", "--outcome", "abandoned")

	// Third run: a rule file changed, so the researcher runs again.
	tree["AGENTS.md"] = "use spaces"
	e.do("run", "start", "--title", "three")
	e.do("run", "triage", "--kind", "feature", "--files", "9")
	if tr := e.lastTriage(t); tr.Signals.RulesCached || len(tr.Skip) != 1 || tr.Skip[0] != run.StepMockup {
		t.Errorf("changed rules recorded %+v", tr)
	}
	if _, ok := e.runFile(t, "research/practices.md"); ok {
		t.Errorf("a miss wrote a brief")
	}
}

func TestRulesInputsReadTheLoopsRules(t *testing.T) {
	a := &App{Source: fstest.MapFS{
		"specs/SOLID.md":    {Data: []byte("solid")},
		"specs/TESTING.md":  {Data: []byte("testing")},
		"specs/WORKFLOW.md": {Data: []byte("not a rule book")},
	}}
	files, specs := a.rulesInputs()
	if files != nil || string(specs) != "solidtesting" {
		t.Errorf("rulesInputs = %v, %q", files, specs)
	}
}
