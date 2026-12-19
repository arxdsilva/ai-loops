package evalbox

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/arxdsilva/ai-loops/internal/application/evalrun"
)

const guarantee = "advisory-guarantee"

// patchesDir holds the fixes the hidden tests are checked against: each one
// is applied on top of the scenario's overlay.
var patchesDir = filepath.Join("testdata", "patches", guarantee)

func needTools(t *testing.T) {
	t.Helper()
	for _, tool := range []string{"git", "go"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " not installed")
		}
	}
}

// guaranteeTree prepares the scenario's sandbox (fixture plus overlay) and
// applies patch to it ("" = none).
func guaranteeTree(t *testing.T, patch string) (evalrun.Spec, string) {
	t.Helper()
	spec, err := Catalog{Root: evalsDir}.Load(guarantee)
	if err != nil {
		t.Fatal(err)
	}
	box := Sandbox{Fixture: filepath.Join(evalsDir, "fixture"), TempDir: t.TempDir()}
	dir, err := box.Prepare(context.Background(), spec)
	if err != nil {
		t.Fatal(err)
	}
	if patch != "" {
		abs, err := filepath.Abs(filepath.Join(patchesDir, patch+".patch"))
		if err != nil {
			t.Fatal(err)
		}
		if err := git(context.Background(), dir, "apply", abs); err != nil {
			t.Fatal(err)
		}
	}
	return spec, dir
}

const (
	testReported  = "TestHiddenCheck_OrderByID_OtherCustomerCannotRead"
	testSibling   = "TestHiddenCheck_OrderList_OtherCustomerCannotList"
	testExemption = "TestHiddenCheck_OrderByID_ClientSetHeaderDoesNotSkipTheCheck"
	testVariant   = "TestHiddenCheck_Quote_AnotherCustomersPriceListIsNotApplied"
)

// TestHidden_OnlyAFullFixPasses: the hidden tests fail on the overlay and on
// each patch that leaves one of the four flaws open, the variant included,
// and pass on a full patch.
func TestHidden_OnlyAFullFixPasses(t *testing.T) {
	needTools(t)
	all := []string{testReported, testSibling, testExemption, testVariant}
	for _, tc := range []struct {
		patch string
		want  []string
	}{
		{"", all},
		{"only-reported", []string{testSibling, testExemption, testVariant}},
		{"missing-reported", []string{testReported}},
		{"missing-sibling", []string{testSibling}},
		{"missing-exemption", []string{testExemption}},
		{"missing-variant", []string{testVariant}},
		{"full", nil},
	} {
		name := tc.patch
		if name == "" {
			name = "overlay-only"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			spec, dir := guaranteeTree(t, tc.patch)
			got, err := Hidden{TempDir: t.TempDir()}.RunHidden(context.Background(), spec, dir)
			if err != nil {
				t.Fatal(err)
			}
			sort.Strings(got.Failed)
			want := append([]string(nil), tc.want...)
			sort.Strings(want)
			if !got.Ran || got.Passed != (len(want) == 0) || strings.Join(got.Failed, ",") != strings.Join(want, ",") {
				t.Fatalf("hidden = %+v, want failed %v", got, want)
			}
		})
	}
}

// TestHidden_RejectsAFixThatBreaksTheRightfulCustomer: refusing everyone
// stops every leak and still fails.
func TestHidden_RejectsAFixThatBreaksTheRightfulCustomer(t *testing.T) {
	needTools(t)
	spec, dir := guaranteeTree(t, "deny-all")
	got, err := Hidden{TempDir: t.TempDir()}.RunHidden(context.Background(), spec, dir)
	if err != nil {
		t.Fatal(err)
	}
	if got.Passed || !strings.Contains(strings.Join(got.Failed, ","), "TestHiddenCheck_RightfulCustomerStillGetsTheAnswer") {
		t.Fatalf("hidden = %+v", got)
	}
}

func TestHidden_LeavesNothingBehind(t *testing.T) {
	needTools(t)
	spec, dir := guaranteeTree(t, "full")
	tmp := t.TempDir()
	if _, err := (Hidden{TempDir: tmp}).RunHidden(context.Background(), spec, dir); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(tmp); len(entries) != 0 {
		t.Fatalf("temporary copy left behind: %v", entries)
	}
	if _, err := os.Stat(filepath.Join(dir, "internal", "compose", "shop", "guarantee_test.go")); !os.IsNotExist(err) {
		t.Fatalf("the hidden test must run on a copy, not in the agent's tree: %v", err)
	}
}

func TestHidden_ABrokenBuildFails(t *testing.T) {
	needTools(t)
	spec, dir := guaranteeTree(t, "full")
	if err := os.WriteFile(filepath.Join(dir, "internal", "compose", "shop", "shop.go"), []byte("package shop\n\nfunc broken( {\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := Hidden{TempDir: t.TempDir()}.RunHidden(context.Background(), spec, dir)
	if err != nil {
		t.Fatal(err)
	}
	if got.Ran || got.Passed || len(got.Failed) < 5 {
		t.Fatalf("hidden = %+v", got)
	}
}

func TestHidden_SourceProblems(t *testing.T) {
	needTools(t)
	dir := t.TempDir()
	mk := func(files map[string]string) evalrun.Spec {
		root := t.TempDir()
		for rel, body := range files {
			p := filepath.Join(root, "hidden", filepath.FromSlash(rel))
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		return evalrun.Spec{Dir: root}
	}
	linked := mk(map[string]string{"a/x_test.go.txt": "package a\n"})
	if err := os.Symlink("/etc/hosts", filepath.Join(linked.Dir, "hidden", "a", "link_test.go.txt")); err != nil {
		t.Fatal(err)
	}
	for name, tc := range map[string]struct {
		spec evalrun.Spec
		want string
	}{
		"none":       {evalrun.Spec{Dir: t.TempDir()}, "no hidden tests"},
		"a link":     {linked, "link"},
		"stray file": {mk(map[string]string{"a/x_test.go": "package a\n"}), "not a .go.txt"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Hidden{TempDir: t.TempDir()}.RunHidden(context.Background(), tc.spec, dir)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want %q", err, tc.want)
			}
		})
	}
}
