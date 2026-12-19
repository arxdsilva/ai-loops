package backlog

import (
	"encoding/json"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
)

var advT0 = time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)

const (
	gA = "GHSA-aaaa-aaaa-aaaa"
	gB = "GHSA-bbbb-bbbb-bbbb"
	gC = "GHSA-cccc-cccc-cccc"
	gD = "GHSA-dddd-dddd-dddd"
)

func rep(ghsa, sev string, kind VerdictKind, created int, mod func(*Report)) Report {
	r := Report{
		Advisory: Advisory{GHSA: ghsa, Summary: "title " + ghsa, Severity: sev, State: "triage", Created: advT0.AddDate(0, 0, created)},
		Verdict:  Verdict{Kind: kind},
	}
	if mod != nil {
		mod(&r)
	}
	return r
}

func ghsas(p []Planned) []string {
	var out []string
	for _, q := range p {
		out = append(out, q.Lead.GHSA)
	}
	return out
}

func skipOf(p Plan, ghsa string) (Skip, bool) {
	for _, s := range p.Skips {
		if s.GHSA == ghsa {
			return s, true
		}
	}
	return Skip{}, false
}

func TestParseGHSA(t *testing.T) {
	good := map[string]string{
		"GHSA-abcd-1234-wxyz":    "GHSA-abcd-1234-wxyz",
		"ghsa-ABCD-1234-WXYZ":    "GHSA-abcd-1234-wxyz",
		"  GhSa-abcd-1234-wxyz ": "GHSA-abcd-1234-wxyz",
	}
	for in, want := range good {
		if got, err := ParseGHSA(in); err != nil || got != want {
			t.Errorf("ParseGHSA(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "GHSA-abcd-1234", "GHSA-abcd-1234-wxy", "CVE-2024-1234", "GHSA-abcd-1234-wxyz-x", "GHSA-ab d-1234-wxyz", "3"} {
		if _, err := ParseGHSA(in); err == nil {
			t.Errorf("ParseGHSA(%q) accepted", in)
		}
	}
}

// The long s and the Kelvin sign fold to "s" and "k" but are no letters of an
// id: wherever they stand the id is refused, never cut by its bytes.
func TestParseGHSARefusesLettersThatOnlyFoldToASCII(t *testing.T) {
	const id = "GHSA-abcd-1234-wxyz"
	for i := range id {
		for _, r := range []string{"\u017f", "\u212a"} {
			in := id[:i] + r + id[i+1:]
			if got, err := ParseGHSA(in); err == nil {
				t.Errorf("ParseGHSA(%q) = %q", in, got)
			}
			if got, ok := CanonicalGHSA(in); ok || got != "" {
				t.Errorf("CanonicalGHSA(%q) = %q, %v", in, got, ok)
			}
		}
	}
}

func TestCanonicalGHSA(t *testing.T) {
	if got, ok := CanonicalGHSA("gHsA-ABcd-12X4-wxYZ"); !ok || got != "GHSA-abcd-12x4-wxyz" {
		t.Fatalf("%q %v", got, ok)
	}
	for _, in := range []string{"", " GHSA-abcd-1234-wxyz", "GHSA-abcd-1234-wxyz ", "GHSA-abcd-1234-wxyz\n", "xGHSA-abcd-1234-wxyz"} {
		if got, ok := CanonicalGHSA(in); ok || got != "" {
			t.Errorf("CanonicalGHSA(%q) = %q, %v: only ParseGHSA trims", in, got, ok)
		}
	}
}

func TestAdvisoryRef(t *testing.T) {
	if AdvisoryRef(7) != "adv-7" {
		t.Fatal(AdvisoryRef(7))
	}
	if n, err := ParseAdvisoryRef("adv-12"); err != nil || n != 12 {
		t.Fatalf("adv-12: %d %v", n, err)
	}
	for _, in := range []string{"3", "#3", "adv-0", "adv--1", "adv-", "ADV-3", "adv-3x", gA, "", "adv-3 ", " adv-3", "adv-03"} {
		if _, err := ParseAdvisoryRef(in); err == nil {
			t.Errorf("ParseAdvisoryRef(%q) accepted", in)
		}
	}
	adv := func() State {
		s := State{Settings: Settings{Attempts: 2, Advisories: &AdvisorySettings{}}, Items: []Item{{Number: 3, Status: Running}}}
		return s
	}
	iss := State{Settings: Settings{Attempts: 2}, Items: []Item{{Number: 3, Status: Running}}}
	errs := func(s State) []string {
		var out []string
		_, err := s.Claim(9, at("/w"), advT0)
		out = append(out, err.Error())
		_, err = s.Claim(3, at("/w"), advT0)
		out = append(out, err.Error())
		_, err = s.Finish(9, Outcome{}, advT0)
		out = append(out, err.Error())
		_, err = s.Set(9, Queued, "", false, advT0)
		out = append(out, err.Error())
		s.Items[0].Attempts = 5
		_, err = s.Set(3, Queued, "", false, advT0)
		out = append(out, err.Error())
		return out
	}
	for i, e := range errs(adv()) {
		if !strings.Contains(e, "adv-") || strings.Contains(e, "issue") {
			t.Errorf("advisory error %d = %q", i, e)
		}
	}
	for i, e := range errs(iss) {
		if !strings.Contains(e, "issue ") || strings.Contains(e, "adv-") {
			t.Errorf("issue error %d = %q", i, e)
		}
	}
}

func TestPlanQueue(t *testing.T) {
	reports := []Report{
		rep(gA, "low", VerdictNotFixed, 0, nil),
		rep(gB, "critical", VerdictPartial, 5, nil),
		rep(gC, "high", VerdictUnverified, 2, nil),
		rep(gD, "high", VerdictUnverified, 1, nil),
		rep("GHSA-eeee-eeee-eeee", "", VerdictNotFixed, 0, nil),
		rep("GHSA-ffff-ffff-ffff", "medium", VerdictFixed, 0, nil),
		rep("GHSA-gggg-gggg-gggg", "medium", VerdictInvalid, 0, nil),
		rep("GHSA-hhhh-hhhh-hhhh", "medium", VerdictUnreadable, 0, nil),
		rep("GHSA-iiii-iiii-iiii", "high", VerdictUnverified, 1, nil),
	}
	p := PlanQueue(reports, AdvisorySettings{})
	want := []string{gB, gD, "GHSA-iiii-iiii-iiii", gC, gA, "GHSA-eeee-eeee-eeee"}
	if got := ghsas(p.Queue); !reflect.DeepEqual(got, want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
	kinds := map[string]string{"GHSA-ffff-ffff-ffff": "fixed", "GHSA-gggg-gggg-gggg": "invalid", "GHSA-hhhh-hhhh-hhhh": "unreadable"}
	for g, k := range kinds {
		s, ok := skipOf(p, g)
		if !ok || s.Kind != k {
			t.Errorf("skip %s = %+v, %v; want kind %s", g, s, ok, k)
		}
	}
	if s, _ := skipOf(p, "GHSA-hhhh-hhhh-hhhh"); !strings.Contains(s.Reason, "unreadable verdict") {
		t.Errorf("unreadable reason = %q", s.Reason)
	}
	if len(p.Skips) != 3 {
		t.Errorf("skips = %d", len(p.Skips))
	}
}

func TestPlanQueueFilters(t *testing.T) {
	reports := []Report{
		rep(gA, "low", VerdictNotFixed, 0, nil),
		rep(gB, "high", VerdictNotFixed, 0, nil),
		rep(gC, "", VerdictNotFixed, 0, nil),
		rep(gD, "high", VerdictNotFixed, 0, nil),
	}
	cases := []struct {
		name string
		set  AdvisorySettings
		want []string
	}{
		{"only", AdvisorySettings{Only: []string{gA, gB}}, []string{gB, gA}},
		{"skip", AdvisorySettings{Skip: []string{gB}}, []string{gD, gA, gC}},
		{"severity includes none excluded", AdvisorySettings{Severities: []string{"high"}}, []string{gB, gD}},
		{"combined", AdvisorySettings{Only: []string{gB, gC}, Severities: []string{"high", "low"}}, []string{gB}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p := PlanQueue(reports, tc.set)
			if got := ghsas(p.Queue); !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("queue = %v, want %v", got, tc.want)
			}
			if len(p.Skips)+len(p.Queue) != len(reports) {
				t.Fatalf("skips %d + queue %d != %d", len(p.Skips), len(p.Queue), len(reports))
			}
			for _, s := range p.Skips {
				if s.Kind != "filtered" || s.Reason == "" {
					t.Errorf("skip %+v", s)
				}
			}
		})
	}
	p := PlanQueue(reports, AdvisorySettings{Severities: []string{"high"}})
	if s, _ := skipOf(p, gC); !strings.Contains(s.Reason, "severity") {
		t.Errorf("no-severity reason = %q", s.Reason)
	}
}

func TestPlanQueueTies(t *testing.T) {
	reports := []Report{
		rep(gC, "high", VerdictNotFixed, 1, nil),
		rep(gB, "high", VerdictNotFixed, 1, nil),
		rep(gA, "high", VerdictNotFixed, 3, nil),
		rep(gD, "high", VerdictNotFixed, 0, nil),
	}
	got := ghsas(PlanQueue(reports, AdvisorySettings{}).Queue)
	if want := []string{gD, gB, gC, gA}; !reflect.DeepEqual(got, want) {
		t.Fatalf("order = %v, want %v", got, want)
	}
}

func dup(of string) func(*Report) {
	return func(r *Report) { r.DuplicateOf = of }
}

func TestPlanQueueDuplicates(t *testing.T) {
	t.Run("chain rides with the end", func(t *testing.T) {
		p := PlanQueue([]Report{
			rep(gA, "high", VerdictNotFixed, 0, nil),
			rep(gB, "high", VerdictDuplicate, 0, dup(gA)),
			rep(gC, "high", VerdictDuplicate, 0, dup(gB)),
		}, AdvisorySettings{})
		if len(p.Queue) != 1 || p.Queue[0].Lead.GHSA != gA {
			t.Fatalf("queue = %v", ghsas(p.Queue))
		}
		if got := []string{p.Queue[0].Riders[0].GHSA, p.Queue[0].Riders[1].GHSA}; !reflect.DeepEqual(got, []string{gB, gC}) {
			t.Fatalf("riders = %v", got)
		}
		for _, g := range []string{gB, gC} {
			s, ok := skipOf(p, g)
			if !ok || s.Kind != "duplicate" || s.Canonical != gA || !strings.Contains(s.Reason, "rides with") {
				t.Errorf("skip %s = %+v", g, s)
			}
		}
	})
	t.Run("cycle", func(t *testing.T) {
		p := PlanQueue([]Report{
			rep(gA, "high", VerdictDuplicate, 0, dup(gB)),
			rep(gB, "high", VerdictDuplicate, 0, dup(gA)),
			rep(gC, "high", VerdictDuplicate, 0, dup(gC)),
		}, AdvisorySettings{})
		if len(p.Queue) != 0 || len(p.Skips) != 3 {
			t.Fatalf("plan = %+v", p)
		}
		for _, s := range p.Skips {
			if s.Kind != "duplicate" || !strings.Contains(s.Reason, "cycle") {
				t.Errorf("skip %+v", s)
			}
		}
	})
	t.Run("unknown, fixed, filtered and unreadable canonicals", func(t *testing.T) {
		p := PlanQueue([]Report{
			rep(gA, "high", VerdictFixed, 0, nil),
			rep(gB, "high", VerdictDuplicate, 0, dup(gA)),
			rep(gC, "high", VerdictDuplicate, 0, dup("GHSA-zzzz-zzzz-zzzz")),
			rep(gD, "high", VerdictDuplicate, 0, dup("GHSA-hhhh-hhhh-hhhh")),
			rep("GHSA-hhhh-hhhh-hhhh", "high", VerdictNotFixed, 0, nil),
			rep("GHSA-iiii-iiii-iiii", "high", VerdictDuplicate, 0, dup("GHSA-jjjj-jjjj-jjjj")),
			rep("GHSA-jjjj-jjjj-jjjj", "high", VerdictUnreadable, 0, nil),
		}, AdvisorySettings{Skip: []string{"GHSA-hhhh-hhhh-hhhh"}})
		if len(p.Queue) != 0 {
			t.Fatalf("queue = %v", ghsas(p.Queue))
		}
		for g, canon := range map[string]string{gB: gA, gC: "GHSA-zzzz-zzzz-zzzz", gD: "GHSA-hhhh-hhhh-hhhh", "GHSA-iiii-iiii-iiii": "GHSA-jjjj-jjjj-jjjj"} {
			s, ok := skipOf(p, g)
			if !ok || s.Kind != "duplicate" || s.Canonical != canon || strings.Contains(s.Reason, "rides with") {
				t.Errorf("skip %s = %+v", g, s)
			}
		}
	})
	t.Run("evidence and CWE group", func(t *testing.T) {
		mk := func(g, sev string, created int, ev []string, cwes ...string) Report {
			return rep(g, sev, VerdictNotFixed, created, func(r *Report) { r.Evidence = ev; r.CWEs = cwes })
		}
		p := PlanQueue([]Report{
			mk(gA, "medium", 0, []string{"a/x.go:10", "b/y.go:3"}, "CWE-89"),
			mk(gB, "high", 5, []string{"b/y.go:99", "a/x.go:12"}, "CWE-89"),
			mk(gC, "high", 1, []string{"b/y.go:1", "a/x.go:2"}, "CWE-89"),
			mk(gD, "high", 0, []string{"a/x.go:1"}, "CWE-89"),
		}, AdvisorySettings{})
		if got := ghsas(p.Queue); !reflect.DeepEqual(got, []string{gD, gC}) {
			t.Fatalf("queue = %v", got)
		}
		if got := []string{p.Queue[1].Riders[0].GHSA, p.Queue[1].Riders[1].GHSA}; !reflect.DeepEqual(got, []string{gB, gA}) && !reflect.DeepEqual(got, []string{gA, gB}) {
			t.Fatalf("riders = %v", got)
		}
		if len(p.Skips) != 0 {
			t.Fatalf("grouped riders are not skipped: %+v", p.Skips)
		}
	})
	t.Run("no group without evidence, CWEs or a verdict", func(t *testing.T) {
		mk := func(g string, ev []string, cwes ...string) Report {
			return rep(g, "high", VerdictNotFixed, 0, func(r *Report) { r.Evidence = ev; r.CWEs = cwes })
		}
		p := PlanQueue([]Report{
			mk(gA, nil, "CWE-1"), mk(gB, nil, "CWE-1"),
			mk(gC, []string{"a.go:1"}), mk(gD, []string{"a.go:2"}),
			mk("GHSA-eeee-eeee-eeee", []string{"a.go:1"}, "CWE-1"), mk("GHSA-ffff-ffff-ffff", []string{"a.go:1"}, "CWE-2"),
		}, AdvisorySettings{})
		if len(p.Queue) != 6 {
			t.Fatalf("queue = %v", ghsas(p.Queue))
		}
	})
	t.Run("a duplicate of a group rider rides with the group lead", func(t *testing.T) {
		mk := func(g string, sev string) Report {
			return rep(g, sev, VerdictNotFixed, 0, func(r *Report) { r.Evidence = []string{"a.go:1"}; r.CWEs = []string{"CWE-1"} })
		}
		p := PlanQueue([]Report{mk(gA, "high"), mk(gB, "low"), rep(gC, "low", VerdictDuplicate, 0, dup(gB))}, AdvisorySettings{})
		s, _ := skipOf(p, gC)
		if len(p.Queue) != 1 || s.Canonical != gB || !strings.Contains(s.Reason, "rides with") || len(p.Queue[0].Riders) != 2 {
			t.Fatalf("plan = %+v, skip %+v", p, s)
		}
	})
	t.Run("duplicate filtered out is a filtered skip", func(t *testing.T) {
		p := PlanQueue([]Report{rep(gA, "high", VerdictNotFixed, 0, nil), rep(gB, "high", VerdictDuplicate, 0, dup(gA))}, AdvisorySettings{Skip: []string{gB}})
		s, _ := skipOf(p, gB)
		if s.Kind != "filtered" || len(p.Queue[0].Riders) != 0 {
			t.Fatalf("plan = %+v", p)
		}
	})
}

func advState() State {
	return State{Version: Version, Settings: Settings{Repo: "o/r", Attempts: 2, Advisories: &AdvisorySettings{}}}
}

func planOf(reports ...Report) Plan { return PlanQueue(reports, AdvisorySettings{}) }

func itemOf(s State, ghsa string) *Item {
	for i := range s.Items {
		if len(s.Items[i].Advisory.reportsOrNil()) > 0 && s.Items[i].Advisory.Reports[0].GHSA == ghsa {
			return &s.Items[i]
		}
	}
	return nil
}

func TestSyncAdvisoriesNumbers(t *testing.T) {
	s := advState()
	res := s.SyncAdvisories(planOf(rep(gA, "high", VerdictNotFixed, 0, nil), rep(gB, "low", VerdictNotFixed, 0, nil)), advT0)
	if res.Added != 2 || res.Queued != 2 || s.Numbers[gA] != 1 || s.Numbers[gB] != 2 {
		t.Fatalf("res %+v numbers %v", res, s.Numbers)
	}
	// gA drops; a new advisory never reuses its number.
	res = s.SyncAdvisories(planOf(rep(gB, "low", VerdictNotFixed, 0, nil), rep(gC, "low", VerdictNotFixed, 1, nil)), advT0)
	if res.Dropped != 1 || res.Added != 1 || s.Numbers[gC] != 3 || s.Numbers[gA] != 1 {
		t.Fatalf("res %+v numbers %v", res, s.Numbers)
	}
	// gA comes back with its old number.
	s.SyncAdvisories(planOf(rep(gA, "high", VerdictNotFixed, 0, nil)), advT0)
	if it := itemOf(s, gA); it == nil || it.Number != 1 || it.Priority != 1 || it.Status != Queued {
		t.Fatalf("item = %+v", it)
	}
}

func TestSyncAdvisoriesRefreshAndKeep(t *testing.T) {
	s := advState()
	s.SyncAdvisories(planOf(rep(gA, "high", VerdictNotFixed, 0, nil), rep(gB, "high", VerdictNotFixed, 1, nil)), advT0)
	s.Items[1].Status = Running
	s.Items[1].Advisory.Pub.Branch = "loops/hardening-2-1"
	updated := rep(gA, "critical", VerdictPartial, 0, func(r *Report) { r.Summary = "new title" })
	s.SyncAdvisories(planOf(updated, rep(gB, "low", VerdictNotFixed, 1, nil)), advT0.Add(time.Hour))
	a, b := itemOf(s, gA), itemOf(s, gB)
	if a.Title != "new title" || a.Priority != 0 || a.Advisory.Reports[0].Kind != VerdictPartial {
		t.Fatalf("refresh: %+v", a)
	}
	if b.Status != Running || b.Priority != 1 || b.Advisory.Pub.Branch != "loops/hardening-2-1" {
		t.Fatalf("running item changed: %+v", b)
	}
	if !s.Synced.Equal(advT0.Add(time.Hour)) {
		t.Fatalf("synced = %v", s.Synced)
	}
}

func TestSyncAdvisoriesSkipsReplacedAndRiders(t *testing.T) {
	s := advState()
	p := planOf(rep(gA, "high", VerdictNotFixed, 0, nil), rep(gB, "high", VerdictDuplicate, 0, dup(gA)), rep(gC, "low", VerdictFixed, 0, nil))
	s.SyncAdvisories(p, advT0)
	if len(s.Skips) != 2 || len(s.Items) != 1 || len(s.Items[0].Advisory.Reports) != 2 || s.Items[0].Advisory.Reports[1].GHSA != gB {
		t.Fatalf("state = %+v", s)
	}
	s.SyncAdvisories(planOf(rep(gA, "high", VerdictNotFixed, 0, nil)), advT0)
	if len(s.Skips) != 0 {
		t.Fatalf("skips not replaced: %+v", s.Skips)
	}
}

func TestAdvisoryStateCompat(t *testing.T) {
	raw, err := os.ReadFile("testdata/state_v0.23.5.json")
	if err != nil {
		t.Fatal(err)
	}
	var st State
	if err := json.Unmarshal(raw, &st); err != nil {
		t.Fatal(err)
	}
	if st.Settings.Advisories != nil || st.Numbers != nil || st.Skips != nil || st.Items[0].Advisory != nil {
		t.Fatalf("advisory fields appeared: %+v", st)
	}
	if _, err := st.Settings.Normalize(); err != nil {
		t.Fatal(err)
	}
	out, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	var a, b any
	_ = json.Unmarshal(raw, &a)
	_ = json.Unmarshal(out, &b)
	if !reflect.DeepEqual(a, b) {
		t.Fatalf("round trip changed the document:\n%s\n%s", raw, out)
	}
	// Issue mode is unchanged by the new queue tie-break.
	if q := st.Queue(); len(q) != 1 || q[0].Number != 15 {
		t.Fatalf("queue = %+v", q)
	}
	if _, err := st.Finish(15, Outcome{PR: "https://x/pull/1"}, advT0); err != nil || st.Items[1].Status != Done {
		t.Fatalf("finish: %v %+v", err, st.Items[1])
	}
}

func TestAdvisoryStateFixedAfterLane(t *testing.T) {
	s := advState()
	s.SyncAdvisories(planOf(rep(gA, "high", VerdictNotFixed, 0, nil), rep(gB, "high", VerdictNotFixed, 0, nil)), advT0)
	if _, err := s.Claim(1, at("/w"), advT0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Finish(1, Outcome{Reason: "failed"}, advT0); err != nil { // back to queued, Lanes 1
		t.Fatal(err)
	}
	if it, _ := s.Item(1); it.Status != Queued || it.Lanes != 1 {
		t.Fatalf("item = %+v", it)
	}
	// gA turns FIXED, gB (no lane) turns FIXED too.
	res := s.SyncAdvisories(planOf(rep(gA, "high", VerdictFixed, 0, nil), rep(gB, "high", VerdictFixed, 0, nil)), advT0)
	a, _ := s.Item(1)
	if a == nil || a.Status != Skipped || a.Lanes != 1 || !strings.Contains(a.Note, "fixed") {
		t.Fatalf("lane item = %+v", a)
	}
	if _, ok := s.Item(2); ok || res.Dropped != 1 {
		t.Fatalf("item without a lane is dropped: res %+v", res)
	}
	// NOT-FIXED again: stays skipped, the skip list says eligible again.
	s.SyncAdvisories(planOf(rep(gA, "high", VerdictNotFixed, 0, nil)), advT0)
	a, _ = s.Item(1)
	if a.Status != Skipped {
		t.Fatalf("re-queued: %+v", a)
	}
	sk, ok := skipOf(Plan{Skips: s.Skips}, gA)
	if !ok || !strings.Contains(sk.Reason, "eligible again") || !strings.Contains(sk.Reason, "finish adv-1 --status queued") {
		t.Fatalf("skip = %+v", sk)
	}
	if s.Numbers[gA] != 1 || s.Numbers[gB] != 2 {
		t.Fatalf("numbers = %v", s.Numbers)
	}
	// The human's ruling brings it back; the next claim is the second lane.
	if _, err := s.Set(1, Queued, "", true, advT0); err != nil {
		t.Fatal(err)
	}
	it, err := s.Claim(1, func(n, lane int) string { return AdvisoryRef(n) + "-" + string(rune('0'+lane)) }, advT0)
	if err != nil || it.Lanes != 2 || it.Worktree != "adv-1-2" {
		t.Fatalf("claim = %+v %v", it, err)
	}
}

func TestAdvisoryQueueTieBreak(t *testing.T) {
	mk := func(n, prio int, created int) Item {
		it := Item{Number: n, Priority: prio, Status: Queued}
		if created != 0 {
			it.Advisory = &AdvisoryItem{Reports: []Report{{Advisory: Advisory{Created: advT0.AddDate(0, 0, created)}}}}
		}
		return it
	}
	s := State{Items: []Item{mk(1, 1, 5), mk(2, 1, 2), mk(3, 0, 9), mk(4, 1, 0), mk(5, 1, 0)}}
	var got []int
	for _, it := range s.Queue() {
		got = append(got, it.Number)
	}
	if want := []int{3, 2, 1, 4, 5}; !reflect.DeepEqual(got, want) {
		t.Fatalf("queue = %v, want %v", got, want)
	}
}

func TestClaimStartsFreshPublication(t *testing.T) {
	s := advState()
	s.SyncAdvisories(planOf(rep(gA, "high", VerdictNotFixed, 0, nil)), advT0)
	s.Items[0].Advisory.Pub = Publication{Base: "x", Branch: "b", Stage: StagePushing}
	it, err := s.Claim(0, at("/w"), advT0)
	if err != nil || it.Advisory.Pub != (Publication{}) {
		t.Fatalf("claim = %+v %v", it, err)
	}
}

func TestFinishBranch(t *testing.T) {
	s := advState()
	s.SyncAdvisories(planOf(rep(gA, "high", VerdictNotFixed, 0, nil)), advT0)
	_, _ = s.Claim(1, at("/w"), advT0)
	if st, err := s.Clone().Finish(1, Outcome{Branch: "loops/hardening-1-1"}, advT0); err != nil || st == Done {
		t.Fatalf("a branch without a pull request in the private fork ended %q, %v", st, err)
	}
	st, err := s.Finish(1, Outcome{Branch: "loops/hardening-1-1", PR: "https://github.com/o/r-ghsa-x/pull/1"}, advT0)
	if err != nil || st != Done || s.Items[0].PR == "" || s.Items[0].Advisory.Pub.Branch != "loops/hardening-1-1" {
		t.Fatalf("finish = %v %v %+v", st, err, s.Items[0])
	}
}

func TestSettingsAdvisoryNormalize(t *testing.T) {
	base := Settings{Repo: "o/r", Human: "h", Base: "main", Worktrees: "/w", Advisories: &AdvisorySettings{}}
	got, err := base.Normalize()
	if err != nil {
		t.Fatal(err)
	}
	a := got.Advisories
	if got.MaxPRs != -1 || got.FindingLabel != "" || got.HumanLabel != "" || got.ClaimLabel != "" ||
		!reflect.DeepEqual(a.States, []string{"triage", "draft"}) || a.TriageDir != ".loops/advisories" {
		t.Fatalf("normalized = %+v %+v", got, a)
	}
	again, err := got.Normalize()
	if err != nil || !reflect.DeepEqual(again, got) {
		t.Fatalf("not idempotent: %v %+v", err, again)
	}
	if got.PRCap() != 0 {
		t.Fatal("advisory mode has no cap")
	}
	set := base
	set.Advisories = &AdvisorySettings{States: []string{"Draft", "draft"}, Severities: []string{"HIGH", "critical"}, Only: []string{"ghsa-AAAA-aaaa-aaaa"}, Skip: []string{gB}, TriageDir: "/t"}
	got, err = set.Normalize()
	if err != nil {
		t.Fatal(err)
	}
	a = got.Advisories
	if !reflect.DeepEqual(a.States, []string{"draft"}) || !reflect.DeepEqual(a.Severities, []string{"high", "critical"}) || !reflect.DeepEqual(a.Only, []string{gA}) || a.TriageDir != "/t" {
		t.Fatalf("normalized = %+v", a)
	}
	for name, mod := range map[string]func(*AdvisorySettings){
		"published": func(a *AdvisorySettings) { a.States = []string{"published"} },
		"severity":  func(a *AdvisorySettings) { a.Severities = []string{"urgent"} },
		"only":      func(a *AdvisorySettings) { a.Only = []string{"nope"} },
		"skip":      func(a *AdvisorySettings) { a.Skip = []string{"GHSA-1"} },
	} {
		bad := base
		bad.Advisories = &AdvisorySettings{}
		mod(bad.Advisories)
		if _, err := bad.Normalize(); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	// A state must not be shared between a settings copy and its original.
	if base.Advisories.States != nil {
		t.Fatal("Normalize mutated its receiver")
	}
}

func TestSeverityRank(t *testing.T) {
	for i, s := range []string{"critical", "high", "medium", "low", "unknown", "", "weird"} {
		want := min(i, 4)
		if got := SeverityRank(s); got != want {
			t.Errorf("SeverityRank(%q) = %d, want %d", s, got, want)
		}
	}
}

func TestStateClone(t *testing.T) {
	s := advState()
	s.SyncAdvisories(planOf(rep(gA, "high", VerdictNotFixed, 0, nil)), advT0)
	c := s.Clone()
	c.SyncAdvisories(planOf(rep(gB, "high", VerdictNotFixed, 0, nil)), advT0)
	if len(s.Items) != 1 || s.Numbers[gB] != 0 || len(s.Numbers) != 1 {
		t.Fatalf("clone shares state: %+v", s)
	}
}
