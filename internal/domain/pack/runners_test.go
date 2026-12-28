package pack

import (
	"os"
	"slices"
	"strings"
	"testing"
)

func tsPack(t *testing.T) Pack {
	t.Helper()
	b, err := os.ReadFile("../../../specs/languages/typescript/pack.json")
	if err != nil {
		t.Fatal(err)
	}
	p, err := Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// The TypeScript pack picks the test runner apart from the package manager:
// node:test applies on top of any lockfile's variant, and never to a project
// that has vitest or jest.
func TestTypeScriptRunnerDetection(t *testing.T) {
	const nodeTest = `{"scripts":{"test":"node --test"}}`
	for name, tc := range map[string]struct {
		files map[string]string
		want  string
		test0 string
		deps0 string
	}{
		"npm":             {map[string]string{"package.json": nodeTest}, "node-test", "node", "npm"},
		"pnpm":            {map[string]string{"package.json": nodeTest, "pnpm-lock.yaml": ""}, "pnpm+node-test", "node", "pnpm"},
		"yarn":            {map[string]string{"package.json": nodeTest, "yarn.lock": ""}, "yarn+node-test", "node", "yarn"},
		"bun":             {map[string]string{"package.json": nodeTest, "bun.lock": ""}, "bun+node-test", "node", "bun"},
		"vite app":        {map[string]string{"package.json": nodeTest, "vite.config.ts": ""}, "node-test", "node", "npm"},
		"no test script":  {map[string]string{"package.json": `{}`}, "", "npx", "npm"},
		"pnpm no runner":  {map[string]string{"package.json": `{}`, "pnpm-lock.yaml": ""}, "pnpm", "npx", "pnpm"},
		"vitest dep":      {map[string]string{"package.json": `{"scripts":{"t":"node --test"},"devDependencies":{"vitest":"5"}}`}, "", "npx", "npm"},
		"vitest config":   {map[string]string{"package.json": nodeTest, "vitest.config.mts": ""}, "", "npx", "npm"},
		"vitest projects": {map[string]string{"package.json": nodeTest, "vitest.workspace.ts": ""}, "", "npx", "npm"},
		"jest dep":        {map[string]string{"package.json": `{"scripts":{"t":"node --test"},"devDependencies":{"jest":"30"}}`}, "", "npx", "npm"},
		"jest config":     {map[string]string{"package.json": nodeTest, "jest.config.js": ""}, "", "npx", "npm"},
		"pnpm vitest":     {map[string]string{"package.json": nodeTest, "pnpm-lock.yaml": "", "vitest.config.ts": ""}, "pnpm", "npx", "pnpm"},
	} {
		t.Run(name, func(t *testing.T) {
			r := tsPack(t).Resolve(view{files: tc.files})
			test, _ := r.CheckByName("test")
			repeat, _ := r.CheckByName("test-repeat")
			deps, _ := r.CheckByName("deps")
			if r.Variant != tc.want || test.Argv[0] != tc.test0 || repeat.Argv[0] != tc.test0 || deps.Argv[0] != tc.deps0 {
				t.Fatalf("variant %q test %v repeat %v deps %v", r.Variant, test.Argv, repeat.Argv, deps.Argv)
			}
			if !test.Required || !repeat.Required || test.Kind != "test" || repeat.Kind != "test" {
				t.Fatalf("test checks lost required or kind: %+v %+v", test, repeat)
			}
		})
	}
}

func TestTypeScriptNodeTestCommands(t *testing.T) {
	p, err := tsPack(t).WithVariant("node-test")
	if err != nil {
		t.Fatal(err)
	}
	test, _ := p.CheckByName("test")
	if !slices.Contains(test.Argv, "{coverage_args}") ||
		!slices.Contains(test.CoverageArgs, "--experimental-test-coverage") ||
		!slices.Contains(test.CoverageArgs, "--test-reporter-destination={coverage_dir}/lcov.info") {
		t.Fatalf("test writes no lcov report: %v %v", test.Argv, test.CoverageArgs)
	}
	if slices.ContainsFunc(test.CoverageArgs, func(a string) bool { return strings.Contains(a, "vitest") || strings.HasPrefix(a, "--coverage") }) {
		t.Fatalf("vitest flags reached node: %v", test.CoverageArgs)
	}
	repeat, _ := p.CheckByName("test-repeat")
	if repeat.Repeat != 2 {
		t.Fatalf("repeat = %d", repeat.Repeat)
	}
	if p.Race.Mode != RaceNone || !slices.Equal(p.Race.Checks, []string{"test", "test-repeat"}) || strings.Contains(p.Race.Substitute, "vitest") {
		t.Fatalf("race: %+v", p.Race)
	}
	if !p.IsTestCommand([]string{"node", "--test"}) {
		t.Fatal("node --test is not a test command")
	}
}

func runnerPack() Pack {
	return Pack{Schema: Schema, ID: "x", Name: "X", Versions: Versions{AsOf: "2026-11"},
		Detect:       []Marker{{File: "x.toml"}},
		SourceGlobs:  []string{"*.x"},
		TestGlobs:    []string{"*_test.x"},
		TestCommands: []TestCommand{{ArgvPrefix: []string{"x", "test"}}},
		Checks: []Check{{Name: "deps", Kind: "deps", Argv: []string{"x", "get"}},
			{Name: "test", Kind: "test", Argv: []string{"x", "test"}, Required: true}},
		Race:     Race{Mode: RaceNone, Checks: []string{"test"}, Substitute: "s"},
		Coverage: Coverage{Format: FormatLCOV, Path: "{coverage}", ProducedBy: []string{"test"}},
		Arch:     Arch{Parser: ParserNone},
		Variants: []Variant{{Name: "a", Detect: []Marker{{File: "a.lock"}}, Checks: []Check{{Name: "deps", Argv: []string{"a", "get"}}}}},
		Runners: []Variant{{Name: "r1", Detect: []Marker{{File: "r1.cfg"}}, DetectNot: []Marker{{File: "no1"}, {File: "no2"}},
			Checks: []Check{{Name: "test", Argv: []string{"r1"}}}},
			{Name: "r2", Detect: []Marker{{Glob: "r*.cfg"}}, Checks: []Check{{Name: "test", Argv: []string{"r2"}}}}},
	}
}

func TestWithVariantNamesARunner(t *testing.T) {
	p := runnerPack()
	for name, want := range map[string]string{"a": "a x", "r1": "x r1", "a+r2": "a r2"} {
		r, err := p.WithVariant(name)
		if err != nil || r.Variant != name || r.Checks[0].Argv[0]+" "+r.Checks[1].Argv[0] != want {
			t.Errorf("%s: %+v %v", name, r.Checks, err)
		}
	}
	for _, name := range []string{"", "nope", "a+nope", "nope+r1", "r1+a", "r1+r2", "a+a", "a+", "+r1", "a+r1+r2"} {
		if _, err := p.WithVariant(name); err == nil {
			t.Errorf("%q accepted", name)
		}
	}
}

func TestResolveRunners(t *testing.T) {
	p := runnerPack()
	for _, tc := range []struct {
		files []string
		want  string
	}{
		{nil, ""}, {[]string{"a.lock"}, "a"}, {[]string{"r1.cfg"}, "r1"}, {[]string{"a.lock", "r1.cfg"}, "a+r1"},
		{[]string{"r1.cfg", "no2"}, "r2"}, {[]string{"r9.cfg", "no1"}, "r2"},
	} {
		v := view{files: map[string]string{}}
		for _, f := range tc.files {
			v.files[f] = ""
		}
		if r := p.Resolve(v); r.Variant != tc.want {
			t.Errorf("%v: %q, want %q", tc.files, r.Variant, tc.want)
		}
	}
	if p.Checks[1].Argv[0] != "x" {
		t.Fatal("Resolve mutated the base pack")
	}
}

func TestDetectNotOnVariant(t *testing.T) {
	p := runnerPack()
	p.Variants[0].DetectNot = []Marker{{File: "old"}}
	if r := p.Resolve(view{files: map[string]string{"a.lock": "", "old": ""}}); r.Variant != "" {
		t.Fatalf("variant %q applied despite detect_not", r.Variant)
	}
}

func TestValidateRunners(t *testing.T) {
	if err := Validate(runnerPack()); err != nil {
		t.Fatal(err)
	}
	p := runnerPack()
	p.Variants = append(p.Variants, Variant{Name: "p+q", Detect: []Marker{{File: "x"}}})
	p.Runners = []Variant{{Name: "a", Detect: []Marker{{File: "x"}}}, {Name: "r"},
		{Name: "s", Detect: []Marker{{File: "x"}}, DetectNot: []Marker{{Contains: "y"}},
			Checks: []Check{{Name: "test", Argv: []string{"{ghost}"}, FailRegex: "("}}}}
	err := Validate(p)
	for _, want := range []string{`variants: name "p+q" contains +`, `runners: empty or duplicate name "a"`, "runners.r.detect is empty",
		"runners.s.detect_not[0] needs exactly one", "runners.s.checks.test.fail_regex", "unknown placeholder {ghost}"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("missing %q in %v", want, err)
		}
	}
}
