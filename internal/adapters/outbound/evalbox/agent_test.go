package evalbox

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/arxdsilva/ai-loops/internal/application/evalrun"
)

func writeFiles(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for rel, body := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

func walk(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, p)
		if rel != "." {
			out = append(out, filepath.ToSlash(rel))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestPluginCopy_HoldsOnlyTheAllowList: the plugin copy the agent loads has
// no hidden test, no recording and no patch, because it is built from a list
// of names and not from the checkout minus a deny list.
func TestPluginCopy_HoldsOnlyTheAllowList(t *testing.T) {
	root := t.TempDir()
	writeFiles(t, root, map[string]string{
		".claude-plugin/plugin.json":             "{}",
		"agents/a.md":                            "a",
		"skills/s/SKILL.md":                      "s",
		"specs/WORKFLOW.md":                      "w",
		"templates/T.md":                         "t",
		"hooks/hooks.json":                       "{}",
		"mod/register.js":                        "m",
		"bin/loops":                              "#!/bin/sh\n",
		"settings.json":                          "{}",
		"ROLES.md":                               "r",
		"evals/scenarios/x/hidden/y_test.go.txt": "secret",
		"evals/scenarios/x/overlay.patch":        "secret",
		"internal/adapters/outbound/evalbox/testdata/runs/x":  "secret",
		"internal/adapters/outbound/evalbox/testdata/patches": "secret",
		"README.md": "r",
	})
	dst := t.TempDir()
	if err := copyPlugin(root, dst); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(walk(t, dst), "\n")
	for _, want := range []string{".claude-plugin/plugin.json", "agents/a.md", "skills/s/SKILL.md", "specs/WORKFLOW.md", "templates/T.md", "hooks/hooks.json", "mod/register.js", "bin/loops", "settings.json", "ROLES.md"} {
		if !strings.Contains(got, want) {
			t.Errorf("copy lacks %s:\n%s", want, got)
		}
	}
	for _, bad := range []string{"evals", "internal", "hidden", "patch", "testdata", "README"} {
		if strings.Contains(got, bad) {
			t.Errorf("copy holds %q:\n%s", bad, got)
		}
	}
}

// TestPluginCopy_OfThisCheckout checks the real plugin tree: whatever the
// repo grows, the copy never holds a hidden test, a recording or a patch.
func TestPluginCopy_OfThisCheckout(t *testing.T) {
	dst := t.TempDir()
	if err := copyPlugin(filepath.Join(evalsDir, ".."), dst); err != nil {
		t.Fatal(err)
	}
	files := walk(t, dst)
	if len(files) < 10 {
		t.Fatalf("copy looks empty: %v", files)
	}
	for _, f := range files {
		for _, bad := range []string{"hidden", "testdata", ".patch", ".go.txt", "hidden.json", "scenarios", "overlay"} {
			if strings.Contains(f, bad) {
				t.Errorf("copy holds %s", f)
			}
		}
	}
}

func TestPluginCopy_RefusesLinksAndMissingRoots(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlinks")
	}
	outside := t.TempDir()
	writeFiles(t, outside, map[string]string{"secret.txt": "x"})
	inner := t.TempDir()
	writeFiles(t, inner, map[string]string{"agents/a.md": "a"})
	if err := os.Symlink(filepath.Join(outside, "secret.txt"), filepath.Join(inner, "agents", "link.md")); err != nil {
		t.Fatal(err)
	}
	top := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(top, "specs")); err != nil {
		t.Fatal(err)
	}
	for name, root := range map[string]string{"link inside": inner, "link at the top": top} {
		dst := t.TempDir()
		if err := copyPlugin(root, dst); err == nil || !strings.Contains(err.Error(), "link") {
			t.Errorf("%s: err = %v, want a refusal", name, err)
		}
	}
	if err := copyPlugin(filepath.Join(outside, "missing"), t.TempDir()); err == nil {
		t.Error("a missing plugin root: want an error")
	}
}

// loopsStub is a stand-in for the running binary.
func loopsStub(t *testing.T) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "loops")
	if err := os.WriteFile(p, []byte("#!/bin/sh\necho stub\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

func isolatedAgent(t *testing.T, script string, out *bytes.Buffer) (Agent, string) {
	t.Helper()
	plugin := t.TempDir()
	writeFiles(t, plugin, map[string]string{
		".claude-plugin/plugin.json":             "{}",
		"evals/scenarios/x/hidden/y_test.go.txt": "secret",
		"evals/scenarios/x/overlay.patch":        "secret",
		"bin/loops":                              "#!/bin/sh\n",
	})
	tmp := t.TempDir()
	return Agent{Template: script + " {plugin} {prompt}", Plugin: plugin, Loops: loopsStub(t), TempDir: tmp, Out: out}, tmp
}

func TestAgent_IsolatedRunLoadsACopyAndFindsTheRunningBinary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	script := filepath.Join(t.TempDir(), "probe.sh")
	body := `#!/bin/sh
echo "plugin=$1"
find "$1" -type f | sort
echo "loops=$(command -v loops)"
loops
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	a, tmp := isolatedAgent(t, script, &out)
	if err := a.Run(evalrun.WithIsolated(context.Background()), t.TempDir(), "go", time.Minute); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	log := out.String()
	if strings.Contains(log, "plugin="+a.Plugin) || !strings.Contains(log, "plugin.json") {
		t.Fatalf("the agent must load a copy:\n%s", log)
	}
	for _, bad := range []string{"hidden", "overlay.patch", "evals"} {
		if strings.Contains(log, bad) {
			t.Fatalf("the copy holds %q:\n%s", bad, log)
		}
	}
	if !strings.Contains(log, "stub") || !strings.Contains(log, "loops=") || strings.Contains(log, "loops="+a.Plugin) {
		t.Fatalf("loops must resolve to the running binary:\n%s", log)
	}
	if entries, _ := os.ReadDir(tmp); len(entries) != 0 {
		t.Fatalf("the copy was left behind: %v", entries)
	}
}

func TestAgent_PlainRunLoadsTheGivenPlugin(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	script := filepath.Join(t.TempDir(), "p.sh")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho \"plugin=$1\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	a, tmp := isolatedAgent(t, script, &out)
	if err := a.Run(context.Background(), t.TempDir(), "go", time.Minute); err != nil {
		t.Fatal(err)
	}
	if got := strings.TrimSpace(out.String()); got != "plugin="+a.Plugin {
		t.Fatalf("got %q", got)
	}
	if entries, _ := os.ReadDir(tmp); len(entries) != 0 {
		t.Fatalf("a plain run must copy nothing: %v", entries)
	}
}

func TestAgent_RunPrivateSetsTheLaneEnvironment(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("uses sh")
	}
	t.Setenv("GH_TOKEN", "secret")
	t.Setenv("GITHUB_TOKEN", "secret")
	script := filepath.Join(t.TempDir(), "env.sh")
	body := `#!/bin/sh
echo "lane=${LOOPS_ADVISORY_LANE:-unset} gh=${GH_TOKEN:-unset} github=${GITHUB_TOKEN:-unset} push=${GIT_ALLOW_PROTOCOL}"
echo "plugin=$1"
`
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	a, tmp := isolatedAgent(t, script, &out)
	if err := a.RunPrivate(evalrun.WithIsolated(context.Background()), t.TempDir(), "go", time.Minute); err != nil {
		t.Fatalf("%v\n%s", err, out.String())
	}
	log := out.String()
	if !strings.Contains(log, "lane=1 gh=unset github=unset push=none") || strings.Contains(log, "plugin="+a.Plugin) {
		t.Fatalf("got:\n%s", log)
	}
	if entries, _ := os.ReadDir(tmp); len(entries) != 0 {
		t.Fatalf("left behind: %v", entries)
	}
}

func TestAgent_IsolatedRunFailsCleanly(t *testing.T) {
	var out bytes.Buffer
	a, tmp := isolatedAgent(t, "/bin/true", &out)
	a.Plugin = filepath.Join(t.TempDir(), "missing")
	ctx := evalrun.WithIsolated(context.Background())
	for name, run := range map[string]func() error{
		"run":     func() error { return a.Run(ctx, t.TempDir(), "x", time.Minute) },
		"private": func() error { return a.RunPrivate(ctx, t.TempDir(), "x", time.Minute) },
	} {
		if err := run(); err == nil || !strings.Contains(err.Error(), "plugin copy") {
			t.Errorf("%s: err = %v, want a plugin copy error", name, err)
		}
	}
	if entries, _ := os.ReadDir(tmp); len(entries) != 0 {
		t.Fatalf("left behind: %v", entries)
	}
}
