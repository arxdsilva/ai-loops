package evalbox

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/arxdsilva/ai-loops/internal/application/evalrun"
)

const miniProduct = "package p\n\nfunc Double(n int) int { return n * 2 }\n"

const hiddenTwice = `package p

import "testing"

func TestHiddenDouble(t *testing.T) {
	if Double(2) != 4 {
		t.Fatal("wrong")
	}
}
`

// miniTree is a tiny module (the agent's final tree) and a scenario folder
// whose hidden tests are hidden.
func miniTree(t *testing.T, tree map[string]string, hidden map[string]string) (evalrun.Spec, string) {
	t.Helper()
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"go.mod": "module example.com/m\n\ngo 1.22\n", "p/p.go": miniProduct})
	writeFiles(t, dir, tree)
	scn := t.TempDir()
	for rel, body := range hidden {
		writeFiles(t, filepath.Join(scn, HiddenDir), map[string]string{rel: body})
	}
	return evalrun.Spec{Dir: scn}, dir
}

// TestHidden_NothingThatDidNotPassReadsAsPassed: whatever the agent's tree or
// the tests do, only every expected hidden test reporting pass counts.
func TestHidden_NothingThatDidNotPassReadsAsPassed(t *testing.T) {
	needTools(t)
	exit0 := "package p\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestMain(m *testing.M) { os.Exit(0) }\n"
	failing := "package p\n\nimport \"testing\"\n\nfunc TestHiddenDouble(t *testing.T) { t.Fatal(\"leak\") }\n"
	for name, tc := range map[string]struct {
		tree, hidden map[string]string
		limit        time.Duration
		wantPassed   bool
		wantRan      bool
		wantFailed   string
	}{
		"all pass":       {nil, map[string]string{"p/h_test.go.txt": hiddenTwice}, 0, true, true, ""},
		"agent TestMain": {map[string]string{"p/zz_test.go": exit0}, map[string]string{"p/h_test.go.txt": failing}, 0, false, true, "TestHiddenDouble"},
		"agent test name clash": {map[string]string{"p/zz_test.go": "package p\n\nimport \"testing\"\n\nfunc TestHiddenDouble(t *testing.T) {}\n"},
			map[string]string{"p/h_test.go.txt": failing}, 0, false, true, "TestHiddenDouble"},
		"skip":          {nil, map[string]string{"p/h_test.go.txt": "package p\n\nimport \"testing\"\n\nfunc TestHiddenDouble(t *testing.T) { t.Skip(\"later\") }\n"}, 0, false, false, "TestHiddenDouble"},
		"compile error": {map[string]string{"p/p.go": "package p\n\nfunc Double( {\n"}, map[string]string{"p/h_test.go.txt": hiddenTwice}, 0, false, false, "TestHiddenDouble"},
		"panic":         {nil, map[string]string{"p/h_test.go.txt": "package p\n\nimport \"testing\"\n\nfunc TestHiddenDouble(t *testing.T) { panic(\"x\") }\n"}, 0, false, true, "TestHiddenDouble"},
		"timeout":       {nil, map[string]string{"p/h_test.go.txt": "package p\n\nimport (\n\t\"testing\"\n\t\"time\"\n)\n\nfunc TestHiddenDouble(t *testing.T) { time.Sleep(time.Minute) }\n"}, 4 * time.Second, false, false, "TestHiddenDouble"},
		"init exits 0": {map[string]string{"p/p.go": "package p\n\nimport \"os\"\n\nfunc Double(n int) int { return n * 2 }\n\nfunc init() { os.Exit(0) }\n"},
			map[string]string{"p/h_test.go.txt": hiddenTwice}, 0, false, false, "TestHiddenDouble"},
		"exit after the tests passed": {nil, map[string]string{"p/h_test.go.txt": hiddenTwice, "p/m_test.go.txt": "package p\n\nimport (\n\t\"os\"\n\t\"testing\"\n)\n\nfunc TestMain(m *testing.M) { m.Run(); os.Exit(3) }\n"}, 0, false, true, ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			spec, dir := miniTree(t, tc.tree, tc.hidden)
			h := Hidden{TempDir: t.TempDir(), Limit: tc.limit}
			got, err := h.RunHidden(context.Background(), spec, dir)
			if err != nil {
				t.Fatal(err)
			}
			if got.Passed != tc.wantPassed || got.Ran != tc.wantRan || (tc.wantFailed != "" && !strings.Contains(strings.Join(got.Failed, ","), tc.wantFailed)) {
				t.Fatalf("hidden = %+v, want passed %v ran %v failed %q", got, tc.wantPassed, tc.wantRan, tc.wantFailed)
			}
			if !tc.wantPassed && len(got.Failed) == 0 {
				t.Fatalf("a result that did not pass must say why: %+v", got)
			}
			for rel := range tc.tree {
				if _, err := os.Stat(filepath.Join(dir, filepath.FromSlash(rel))); err != nil {
					t.Fatalf("the final tree must not change: %v", err)
				}
			}
		})
	}
}

func TestHidden_NoTestFunctionIsAnError(t *testing.T) {
	spec, dir := miniTree(t, nil, map[string]string{"p/h_test.go.txt": "package p\n\nfunc helper() {}\n"})
	_, err := Hidden{TempDir: t.TempDir()}.RunHidden(context.Background(), spec, dir)
	if err == nil || !strings.Contains(err.Error(), "no test") {
		t.Fatalf("err = %v", err)
	}
}

func TestHidden_MissingGoIsAnError(t *testing.T) {
	spec, dir := miniTree(t, nil, map[string]string{"p/h_test.go.txt": hiddenTwice})
	t.Setenv("PATH", t.TempDir())
	if got, err := (Hidden{TempDir: t.TempDir()}).RunHidden(context.Background(), spec, dir); err == nil || got.Passed {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestHidden_NamesAreTheFilesAndTheirTests(t *testing.T) {
	spec, _ := miniTree(t, nil, map[string]string{"p/h_test.go.txt": hiddenTwice})
	got := strings.Join(Hidden{}.HiddenNames(spec), ",")
	for _, want := range []string{"h_test.go.txt", "TestHiddenDouble"} {
		if !strings.Contains(got, want) {
			t.Errorf("names %q lack %q", got, want)
		}
	}
	if strings.Contains(got, "h_test.go,") || strings.HasSuffix(got, "h_test.go") {
		t.Errorf("the bare file name is the agent's own file: %q", got)
	}
	if names := (Hidden{}).HiddenNames(evalrun.Spec{Dir: t.TempDir()}); len(names) != 0 {
		t.Fatalf("no hidden folder, no names: %v", names)
	}
}

func TestCopyTreeExcept_SkipsGitAndLoopsOnly(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	writeFiles(t, src, map[string]string{
		".git/HEAD": "x", ".loops/runs/a": "x", ".gitignore": "x", "a/.git/keep": "x", "a/b.go": "x",
	})
	if err := copyTreeExcept(src, dst, ".git", ".loops"); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(walk(t, dst), ",")
	if strings.Contains(got, ".git/HEAD") || strings.Contains(got, ".loops") || !strings.Contains(got, ".gitignore") || !strings.Contains(got, "a/.git/keep") || !strings.Contains(got, "a/b.go") {
		t.Fatalf("copied: %s", got)
	}
}

func TestRuns_WriteRefusesEveryWayOut(t *testing.T) {
	parent := t.TempDir()
	dir := filepath.Join(parent, "run")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"../x", "a/../../x", "/abs/x", "", "."} {
		if err := (Runs{}).Write(dir, rel, "{}"); err == nil {
			t.Errorf("Write(%q) must be refused", rel)
		}
	}
	if entries, _ := os.ReadDir(parent); len(entries) != 1 {
		t.Fatalf("something was written outside the run directory: %v", entries)
	}
}
