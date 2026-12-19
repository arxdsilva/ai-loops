package backlog

import (
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestPlanQueueTellsWhy(t *testing.T) {
	const gE = "GHSA-eeee-eeee-eeee"
	p := PlanQueue([]Report{
		rep(gE, "high", VerdictDuplicate, 0, nil),
		rep(gD, "high", VerdictDuplicate, 0, dup(gC)),
		rep(gC, "High", VerdictNotFixed, 0, nil),
		rep(gB, "low", VerdictDuplicate, 0, dup(gA)),
		rep(gA, "", VerdictNotFixed, 0, nil),
	}, AdvisorySettings{Severities: []string{"high"}, Skip: []string{}})
	want := []Skip{
		{GHSA: gA, Title: "title " + gA, Kind: "filtered", Reason: "no severity, and --severity is set"},
		{GHSA: gB, Title: "title " + gB, Severity: "low", Kind: "filtered", Reason: "severity low is not in --severity"},
		{GHSA: gD, Title: "title " + gD, Severity: "high", Kind: "duplicate", Reason: "rides with " + gC, Canonical: gC},
		{GHSA: gE, Title: "title " + gE, Severity: "high", Kind: "duplicate", Reason: "it names no canonical"},
	}
	if !reflect.DeepEqual(p.Skips, want) || !slices.Equal(ghsas(p.Queue), []string{gC}) {
		t.Fatalf("queue %v, skips %+v", ghsas(p.Queue), p.Skips)
	}
	p = PlanQueue([]Report{rep(gA, "low", VerdictNotFixed, 0, nil), rep(gB, "low", VerdictDuplicate, 0, dup(gA))}, AdvisorySettings{Skip: []string{gA}})
	if s, _ := skipOf(p, gB); s.Reason != "its canonical was filtered out (in --skip)" || s.Canonical != gA || len(p.Queue) != 0 {
		t.Fatalf("plan = %+v", p)
	}
}

// Two reports are one when their files and weaknesses are, however these are
// written; the riders come in lane order.
func TestPlanQueueGroupsHoweverWritten(t *testing.T) {
	mk := func(g, sev string, ev []string, cwes ...string) Report {
		return rep(g, sev, VerdictPartial, 0, func(r *Report) { r.Evidence, r.CWEs = ev, cwes })
	}
	reports := []Report{
		mk(gD, "low", []string{"a.go:1", "b.go:1"}, "CWE-1", "CWE-2"),
		mk(gB, "medium", []string{"b.go:1", "a.go:1", "a.go:9"}, "cwe-2", " CWE-1 "),
		mk(gA, "critical", []string{"a.go:3", "b.go:1"}, "CWE-2", "CWE-1", "CWE-2"),
		rep(gC, "high", VerdictDuplicate, 0, dup(gD)),
	}
	for range 2 {
		p := PlanQueue(reports, AdvisorySettings{})
		if len(p.Queue) != 1 {
			t.Fatalf("queue = %v", ghsas(p.Queue))
		}
		var got []string
		for _, r := range p.Queue[0].Reports() {
			got = append(got, r.GHSA)
		}
		if !slices.Equal(got, []string{gA, gC, gB, gD}) {
			t.Fatalf("lane works %v", got)
		}
		slices.Reverse(reports)
	}
}

// Sync touches only what is queued: a lane at work, or a result, is never
// dropped, skipped or offered again because the listing changed.
func TestSyncAdvisoriesKeepsEveryOtherStatus(t *testing.T) {
	later := advT0.Add(time.Hour)
	open := planOf(rep(gA, "high", VerdictNotFixed, 0, nil))
	for _, plan := range map[string]Plan{"listed": open, "fixed": planOf(rep(gA, "high", VerdictFixed, 0, nil)), "gone": {}} {
		for _, st := range []Status{Running, Done, Human, Failed, Skipped} {
			for lanes := range 2 {
				s := advState()
				s.SyncAdvisories(open, advT0)
				s.Items[0].Status, s.Items[0].Lanes, s.Items[0].Note = st, lanes, "kept"
				res := s.SyncAdvisories(plan, later)
				if len(s.Items) != 1 || s.Items[0].Status != st || s.Items[0].Note != "kept" || !s.Items[0].Updated.Equal(advT0) || res.Dropped+res.Added+res.Queued != 0 {
					t.Errorf("%s with %d lanes: %+v, %+v", st, lanes, s.Items, res)
				}
				again := slices.ContainsFunc(s.Skips, func(k Skip) bool { return k.Kind == SkipEligibleAgain })
				if want := st == Skipped && lanes > 0 && len(plan.Queue) > 0; again != want {
					t.Errorf("%s with %d lanes: eligible again = %v", st, lanes, again)
				}
			}
		}
	}
}

func TestSyncAdvisoriesQueuedItems(t *testing.T) {
	later := advT0.Add(time.Hour)
	s := advState()
	s.SyncAdvisories(planOf(rep(gA, "high", VerdictNotFixed, 0, func(r *Report) { r.URL = "https://a/1" })), advT0)
	if s.Items[0].URL != "https://a/1" {
		t.Errorf("item = %+v", s.Items[0])
	}
	s.Items[0].Lanes = 1
	s.SyncAdvisories(Plan{}, later)
	if it := s.Items[0]; it.Status != Skipped || !it.Updated.Equal(later) || !strings.HasSuffix(it.Note, "no longer listed") {
		t.Errorf("item = %+v", it)
	}
	// An item that names no advisory is left for the human to see.
	s = advState()
	s.Items = []Item{{Number: 7, Status: Queued}}
	if res := s.SyncAdvisories(Plan{}, later); len(s.Items) != 1 || res.Dropped != 0 {
		t.Errorf("items = %+v", s.Items)
	}
}

// The skip list tells the human what to correct, in one short, clean line.
func TestUnreadableSkipSaysWhy(t *testing.T) {
	for problem, want := range map[string]string{
		"": "unreadable verdict",
		"line 3 looks like a DUPLICATE-OF field and is not written as one": "unreadable verdict: line 3 looks like a DUPLICATE-OF field and is not written as one",
		"two\nlines \x1b[31mred": "unreadable verdict: two lines [31mred",
		strings.Repeat("x", 500): "unreadable verdict: " + strings.Repeat("x", maxProblem-1) + "…",
	} {
		r := rep(gA, "high", VerdictUnreadable, 0, nil)
		r.Problem = problem
		s, ok := skipOf(PlanQueue([]Report{r}, AdvisorySettings{}), gA)
		if !ok || s.Reason != want {
			t.Errorf("%q: reason = %q, want %q", problem, s.Reason, want)
		}
	}
}
