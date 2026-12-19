package loops

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	ailoops "github.com/arxdsilva/ai-loops"
	"github.com/arxdsilva/ai-loops/internal/adapters/inbound/cli"
	"github.com/arxdsilva/ai-loops/internal/adapters/outbound/goparse"
	"github.com/arxdsilva/ai-loops/internal/adapters/outbound/packfs"
	"github.com/arxdsilva/ai-loops/internal/application/archcheck"
	"github.com/arxdsilva/ai-loops/internal/application/langpack"
)

func TestQuiet(t *testing.T) {
	for args, want := range map[string]bool{"hook": true, "status": true, "init": false} {
		if got := quiet([]string{args}); got != want {
			t.Errorf("quiet(%q) = %v", args, got)
		}
	}
	if quiet(nil) {
		t.Error("quiet(nil)")
	}
}

func TestEvaluatorResolvesItsDirectories(t *testing.T) {
	proj, plug := t.TempDir(), t.TempDir()
	e := evaluator{root: proj, pluginRoot: plug}
	if got := e.dir(cli.EvalOptions{Dir: "/x"}); got != "/x" {
		t.Errorf("flag: %s", got)
	}
	if got := e.dir(cli.EvalOptions{}); got != filepath.Join(proj, "evals") {
		t.Errorf("default: %s", got)
	}
	if err := os.MkdirAll(filepath.Join(plug, "evals", "scenarios"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := e.dir(cli.EvalOptions{}); got != filepath.Join(plug, "evals") {
		t.Errorf("plugin: %s", got)
	}
	if err := os.MkdirAll(filepath.Join(proj, "evals", "scenarios"), 0o755); err != nil {
		t.Fatal(err)
	}
	if got := e.dir(cli.EvalOptions{}); got != filepath.Join(proj, "evals") {
		t.Errorf("project first: %s", got)
	}
	if got := e.plugin(filepath.Join(proj, "evals")); got != plug {
		t.Errorf("plugin without a plugin.json beside the evals: %s", got)
	}
	if err := os.MkdirAll(filepath.Join(proj, ".claude-plugin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(proj, ".claude-plugin", "plugin.json"), []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := e.plugin(filepath.Join(proj, "evals")); got != proj {
		t.Errorf("checkout holding the evals: %s", got)
	}
}

func TestEvaluatorNamesAndMissingScenario(t *testing.T) {
	proj := t.TempDir()
	if err := os.MkdirAll(filepath.Join(proj, "evals", "scenarios"), 0o755); err != nil {
		t.Fatal(err)
	}
	e := evaluator{root: proj}
	names, err := e.Names(cli.EvalOptions{})
	if err != nil || len(names) != 0 {
		t.Errorf("names = %v, %v", names, err)
	}
	if _, err := e.Recorded(cli.EvalOptions{}, "nope", t.TempDir()); err == nil {
		t.Error("a missing scenario was accepted")
	}
	if _, err := e.Live(context.Background(), cli.EvalOptions{Agent: "true {prompt}"}, "nope"); err == nil {
		t.Error("a missing scenario ran")
	}
}

func TestDetectorAndArchGate(t *testing.T) {
	proj, other := t.TempDir(), t.TempDir()
	for _, d := range []string{proj, other} {
		if err := os.WriteFile(filepath.Join(d, "go.mod"), []byte("module x\n\ngo 1.22\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	svc := langpack.New(packfs.Embedded{FS: ailoops.Source}, packfs.OS{})
	d := &detector{svc: svc, root: proj}
	same, err := d.Detect("")
	if err != nil || len(same) == 0 {
		t.Fatalf("own root: %v, %v", same, err)
	}
	if got, err := d.Detect(other); err != nil || len(got) == 0 {
		t.Fatalf("another root: %v, %v", got, err)
	}
	g := archGate{svc: archcheck.New(goparse.New()), langs: d}
	if _, _, err := g.Check(context.Background(), proj); err != nil {
		t.Errorf("arch gate: %v", err)
	}
}
