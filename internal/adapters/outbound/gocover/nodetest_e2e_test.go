package gocover

import (
	"context"
	"os"
	"os/exec"
	"testing"

	"github.com/arxdsilva/ai-loops/internal/application/gate"
	"github.com/arxdsilva/ai-loops/internal/application/langpack"
	"github.com/arxdsilva/ai-loops/internal/domain/pack"
)

// TestNodeTestPackEndToEnd gates a project that tests with `node --test`
// (issue #37) through the real TypeScript pack: its test commands must run
// Node's own runner and write the lcov report the coverage check reads.
func TestNodeTestPackEndToEnd(t *testing.T) {
	needGit(t)
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("no node")
	}
	b, err := os.ReadFile("../../../../specs/languages/typescript/pack.json")
	if err != nil {
		t.Fatal(err)
	}
	base, err := pack.Parse(b)
	if err != nil {
		t.Fatal(err)
	}
	p, err := base.WithVariant("node-test")
	if err != nil {
		t.Fatal(err)
	}

	const (
		covered  = "exports.pick = (a) => {\n  const b = a;\n  return b;\n};\n"
		wrong    = "exports.pick = (a) => {\n  const b = a + 1;\n  return b;\n};\n"
		halfDone = "exports.pick = (a) => {\n  if (a === 2) {\n    a = 3;\n    a = 4;\n    a = 5;\n    a = 6;\n  }\n  return a;\n};\n"
	)
	for name, tc := range map[string]struct {
		files map[string]string
		red   []string
	}{
		"tested change":               {map[string]string{"src/pick.js": covered}, nil},
		"failing test":                {map[string]string{"src/pick.js": wrong}, []string{"test", "test-repeat"}},
		"half-tested change":          {map[string]string{"src/pick.js": halfDone}, []string{"coverage"}},
		"new file that no test loads": {map[string]string{"src/pick.js": covered, "src/extra.js": "exports.x = 1;\n"}, []string{"coverage"}},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			git(t, dir, "init", "-q")
			write(t, dir, "package.json", `{"name":"demo","version":"1.0.0","scripts":{"test":"node --test"}}`)
			write(t, dir, "src/pick.js", "exports.pick = (a) => a;\n")
			write(t, dir, "test/pick.test.js", "const test = require('node:test');\nconst assert = require('node:assert');\n"+
				"const { pick } = require('../src/pick.js');\ntest('returns its argument', () => assert.equal(pick(1), 1));\n")
			commitAll(t, dir, "base")
			git(t, dir, "checkout", "-q", "-b", "feature")
			for f, data := range tc.files {
				write(t, dir, f, data)
			}

			s := gate.New(shCmd{}, nil, &evRec{}, clock{}).WithCoverage(New(), gate.CoverageConfig{})
			res, err := s.Run(context.Background(), gate.Options{
				Root: dir, Base: "main", CoverDir: t.TempDir(), Only: []string{"test", "test-repeat", "coverage"},
				Packs: []langpack.Detected{{Pack: p, ID: p.ID, Name: p.Name, Root: "."}},
			})
			if err != nil {
				t.Fatal(err)
			}
			want := map[string]bool{"test": true, "test-repeat": true, "coverage": true}
			for _, n := range tc.red {
				want[n] = false
			}
			for _, c := range res.Checks {
				ok, judged := want[c.Name]
				if !judged {
					continue
				}
				if c.Skipped || c.OK != ok {
					t.Errorf("%s: ok=%v skipped=%v, want ok=%v\n%s", c.Name, c.OK, c.Skipped, ok, c.Output)
				}
				delete(want, c.Name)
			}
			if len(want) > 0 {
				t.Errorf("checks did not run: %v", want)
			}
		})
	}
}
