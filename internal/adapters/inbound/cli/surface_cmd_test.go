package cli

import (
	"strings"
	"testing"
)

func TestSurfaceCheckPassesAGoodMap(t *testing.T) {
	e := directRun(t)
	e.putRun(t, "surface.md", planMap())
	if code := e.do("surface", "check"); code != 0 {
		t.Fatalf("exit %d: %s", code, e.err)
	}
	for _, want := range []string{"surface.md", "ok", "5 passes", "2 rows", "fix 1", "safe 1"} {
		if !strings.Contains(e.out.String(), want) {
			t.Errorf("output misses %q: %q", want, e.out)
		}
	}
}

func TestSurfaceCheckSaysWhatIsWrong(t *testing.T) {
	cases := map[string]struct {
		text string
		want []string
	}{
		"no map":       {"", []string{"surface.md", "missing"}},
		"no passes":    {strings.Replace(planMap(), "## Passes", "## Searches", 1), []string{"Passes"}},
		"blank row":    {advMap("", "", "safe", "the header is stripped at the edge"), []string{"S1"}},
		"open at plan": {advMap("open", "", "safe", "the header is stripped at the edge"), []string{"S1"}},
		"last pass adds rows": {strings.Replace(planMap(), "| P5 | history | git log -S customer, earlier fixes and their tests | none |",
			"| P5 | history | git log -S customer, earlier fixes and their tests | S3 |", 1) +
			"| S3 | entry | a.go:1 | x | fix | internal/httpapi/orders_test.go::TestOrderOwnerOnly |\n", []string{"P5", "none"}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			e := directRun(t)
			if tc.text != "" {
				e.putRun(t, "surface.md", tc.text)
			}
			if code := e.do("surface", "check"); code != 1 {
				t.Fatalf("exit %d, want 1: %q %q", code, e.out, e.err)
			}
			e.errHas(t, tc.want...)
			if e.out.Len() != 0 {
				t.Errorf("a refusal prints nothing on stdout: %q", e.out)
			}
		})
	}
}

func TestSurfaceCheckReviewStageTakesOpenRows(t *testing.T) {
	e := advSetup(t)
	e.inLane()
	e.mustDo(t, "run", "start", "--title", "review")
	e.mustDo(t, "run", "triage", "--advisory", "--review", "--kind", "bugfix", "--files", "2")
	e.putRun(t, "surface.md", advMap("open", "the list endpoint skips the owner filter", "safe", "the header is stripped at the edge"))
	e.mustDo(t, "surface", "check")
	if !strings.Contains(e.out.String(), "open 1") {
		t.Errorf("output: %q", e.out)
	}
}

func TestSurfaceCheckUsageAndNoRun(t *testing.T) {
	e := advSetup(t)
	if code := e.do("surface"); code != 2 {
		t.Fatalf("no sub: exit %d", code)
	}
	if code := e.do("surface", "check", "x"); code != 2 {
		t.Fatalf("an argument: exit %d", code)
	}
	if code := e.do("surface", "check"); code != 1 || !strings.Contains(e.err.String(), "no active run") {
		t.Fatalf("no run: exit %d %q", code, e.err)
	}
}
