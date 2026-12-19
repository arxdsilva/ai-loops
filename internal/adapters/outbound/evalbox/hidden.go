package evalbox

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/arxdsilva/ai-loops/internal/adapters/outbound/agentcmd"
	"github.com/arxdsilva/ai-loops/internal/application/evalrun"
	"github.com/arxdsilva/ai-loops/internal/domain/evals"
)

var _ evalrun.HiddenTests = Hidden{}

const (
	// HiddenDir is where a scenario keeps its hidden tests, under its folder.
	HiddenDir = "hidden"
	// hiddenSuffix marks a hidden test: the repo's own build and vet skip
	// *.go.txt, and the suffix is dropped when the file is copied in.
	hiddenSuffix = ".go.txt"
	hiddenLimit  = 10 * time.Minute
)

// Hidden runs a scenario's hidden tests on a fresh copy of the final tree.
type Hidden struct {
	// TempDir is the parent of the copy ("" = the OS temp dir).
	TempDir string
	// Limit bounds the test run (0 = 10 minutes).
	Limit time.Duration
}

var _ evalrun.HiddenNamer = Hidden{}

var testFunc = regexp.MustCompile(`(?m)^func (Test[A-Za-z0-9_]*)\(\s*\w+\s+\*testing\.T\s*\)`)

// HiddenNames lists the names a step of the agent must not use: each hidden
// file with its .go.txt suffix (the same name without it is the agent's own
// file) and each hidden test function.
func (Hidden) HiddenNames(spec evalrun.Spec) []string {
	files, err := readHidden(filepath.Join(spec.Dir, HiddenDir))
	if err != nil {
		return nil
	}
	var out []string
	for _, f := range files {
		base := path.Base(f.rel)
		out = append(out, base+".txt")
		out = append(out, f.tests...)
	}
	return out
}

// RunHidden copies the agent's tree in dir to a temporary directory, adds the
// scenario's hidden tests to the copy and runs their packages with -race. The
// agent's tree is not touched, and the copy is removed.
func (h Hidden) RunHidden(ctx context.Context, spec evalrun.Spec, dir string) (evals.Hidden, error) {
	files, err := readHidden(filepath.Join(spec.Dir, HiddenDir))
	if err != nil {
		return evals.Hidden{}, err
	}
	tmp, err := os.MkdirTemp(h.TempDir, "loops-hidden-")
	if err != nil {
		return evals.Hidden{}, err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	pkgDirs := map[string]bool{}
	var expected []expectedTest
	for _, f := range files {
		pkgDirs[path.Dir(f.rel)] = true
		for _, name := range f.tests {
			expected = append(expected, expectedTest{dir: path.Dir(f.rel), name: name})
		}
	}
	if len(expected) == 0 {
		return evals.Hidden{}, errors.New("hidden tests: no test functions in the hidden files")
	}
	err = copyTreeFilter(dir, tmp, func(rel string, d fs.DirEntry) bool {
		rel = filepath.ToSlash(rel)
		if rel == ".git" || rel == ".loops" {
			return true
		}
		return !d.IsDir() && strings.HasSuffix(rel, "_test.go") && pkgDirs[path.Dir(rel)]
	})
	if err != nil {
		return evals.Hidden{}, fmt.Errorf("hidden tests: copy tree: %w", err)
	}
	var pkgs []string
	for _, f := range files {
		target := filepath.Join(tmp, filepath.FromSlash(f.rel))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return evals.Hidden{}, err
		}
		if err := os.WriteFile(target, f.body, 0o644); err != nil {
			return evals.Hidden{}, err
		}
		pkg := "./" + path.Dir(f.rel)
		if !contains(pkgs, pkg) {
			pkgs = append(pkgs, pkg)
		}
	}
	limit := h.Limit
	if limit <= 0 {
		limit = hiddenLimit
	}
	return goTest(ctx, tmp, pkgs, expected, limit)
}

type hiddenFile struct {
	rel   string // slash path of the test in the tree, without the .txt
	body  []byte
	tests []string // its top-level test functions
}

// expectedTest is a hidden test that must report pass: dir is the slash path
// of its package in the tree.
type expectedTest struct{ dir, name string }

// readHidden reads the hidden tests under src. It refuses links, files that
// are not *.go.txt and an empty or missing folder.
func readHidden(src string) ([]hiddenFile, error) {
	var out []hiddenFile
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(src, p)
		if err != nil || !filepath.IsLocal(rel) {
			return fmt.Errorf("hidden test %s leaves its folder", p)
		}
		if d.Type()&fs.ModeSymlink != 0 {
			return fmt.Errorf("hidden test %s is a link", rel)
		}
		if !d.Type().IsRegular() || !strings.HasSuffix(rel, hiddenSuffix) {
			return fmt.Errorf("hidden test %s is not a %s file", rel, hiddenSuffix)
		}
		body, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		hf := hiddenFile{rel: strings.TrimSuffix(filepath.ToSlash(rel), ".txt"), body: body}
		for _, m := range testFunc.FindAllSubmatch(body, -1) {
			hf.tests = append(hf.tests, string(m[1]))
		}
		out = append(out, hf)
		return nil
	})
	if errors.Is(err, fs.ErrNotExist) || (err == nil && len(out) == 0) {
		return nil, fmt.Errorf("no hidden tests in %s", src)
	}
	return out, err
}

type goEvent struct {
	Action  string
	Package string
	Test    string
}

// goTest runs `go test -race` on pkgs in dir and reads the verdict from its
// JSON stream.
//
// Nothing the run prints is taken as a pass but a `pass` event of an expected
// test in its own package: a missing, skipped, failed or repeated-with-failure
// test is listed by name, and so is every test of a package that did not
// build or whose process died. Ran is true only when an expected test ran.
func goTest(ctx context.Context, dir string, pkgs []string, expected []expectedTest, limit time.Duration) (evals.Hidden, error) {
	module, err := modulePath(dir)
	if err != nil {
		return evals.Hidden{}, err
	}
	ctx, cancel := context.WithTimeout(ctx, limit)
	defer cancel()
	args := append([]string{"test", "-race", "-count=1", "-json"}, pkgs...)
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = dir
	cmd.Env = append(agentcmd.Env(os.Environ()), "GOWORK=off")
	cmd.WaitDelay = 2 * time.Second
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	runErr := cmd.Run()
	var exitErr *exec.ExitError
	if runErr != nil && !errors.As(runErr, &exitErr) && ctx.Err() == nil {
		return evals.Hidden{}, fmt.Errorf("hidden tests: go test: %w: %s", runErr, strings.TrimSpace(errOut.String()))
	}
	type key struct{ pkg, test string }
	passed, failedTests, ranTests := map[key]bool{}, map[key]bool{}, map[key]bool{}
	pkgFailed, pkgWithTestFail := map[string]bool{}, map[string]bool{}
	sc := bufio.NewScanner(&out)
	sc.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for sc.Scan() {
		var ev goEvent
		if json.Unmarshal(sc.Bytes(), &ev) != nil || ev.Test == "" && ev.Package == "" {
			continue
		}
		k := key{ev.Package, ev.Test}
		switch ev.Action {
		case "pass":
			passed[k], ranTests[k] = true, true
		case "fail":
			ranTests[k] = true
			if ev.Test != "" {
				failedTests[k] = true
				pkgWithTestFail[ev.Package] = true
			} else {
				pkgFailed[ev.Package] = true
			}
		}
	}
	var h evals.Hidden
	failed := map[string]bool{}
	for _, e := range expected {
		k := key{module, e.name}
		if e.dir != "." {
			k.pkg = module + "/" + e.dir
		}
		if ranTests[k] {
			h.Ran = true
		}
		if !passed[k] || failedTests[k] {
			failed[e.name] = true
		}
	}
	for k := range failedTests {
		failed[k.test] = true
	}
	for pkg := range pkgFailed {
		if !pkgWithTestFail[pkg] {
			failed[pkg+": build or package failed"] = true
		}
	}
	for name := range failed {
		h.Failed = append(h.Failed, name)
	}
	sort.Strings(h.Failed)
	h.Passed = h.Ran && runErr == nil && len(h.Failed) == 0
	return h, nil
}

// modulePath reads the module path of the go.mod in dir.
func modulePath(dir string) (string, error) {
	b, err := os.ReadFile(filepath.Join(dir, "go.mod"))
	if err != nil {
		return "", fmt.Errorf("hidden tests: %w", err)
	}
	for _, line := range strings.Split(string(b), "\n") {
		if rest, ok := strings.CutPrefix(strings.TrimSpace(line), "module"); ok {
			if p := strings.Trim(strings.TrimSpace(rest), `"`); p != "" {
				return p, nil
			}
		}
	}
	return "", errors.New("hidden tests: go.mod names no module")
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
