package backlog

import (
	"reflect"
	"testing"
	"time"

	"github.com/arxdsilva/ai-loops/internal/domain/surface"
)

func relItem(n int, status Status, lanes int, ghsa string, cwes []string, evidence ...string) Item {
	r := Report{Advisory: Advisory{GHSA: ghsa, CWEs: cwes}, Verdict: Verdict{Evidence: evidence}}
	return Item{Number: n, Status: status, Lanes: lanes, Advisory: &AdvisoryItem{Reports: []Report{r}}}
}

func TestRelatedToSharesAFileOrACWE(t *testing.T) {
	me := relItem(1, Running, 1, gA, []string{"CWE-639"}, "internal/httpapi/orders.go:40")
	all := []Item{
		me,
		relItem(2, Done, 1, gB, nil, "internal/httpapi/orders.go:12-20"),
		relItem(3, Human, 2, gC, []string{"cwe-639"}, "other/file.go:1"),
		relItem(4, Human, 1, gD, []string{"CWE-79"}, "other/file.go:1"),
	}
	got := RelatedTo(me, all)
	want := []Related{
		{Number: 2, GHSA: gB, Files: []string{"internal/httpapi/orders.go"}},
		{Number: 3, GHSA: gC, CWEs: []string{"CWE-639"}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("related = %+v, want %+v", got, want)
	}
}

func TestRelatedToOnlyNamesItemsALaneWorkedOrThatAreDone(t *testing.T) {
	me := relItem(1, Running, 1, gA, []string{"CWE-1"})
	all := []Item{
		relItem(2, Queued, 0, gB, []string{"CWE-1"}),
		relItem(3, Done, 0, gC, []string{"CWE-1"}),
		relItem(4, Failed, 1, gD, []string{"CWE-1"}),
		{Number: 5, Status: Done},
	}
	var got []int
	for _, r := range RelatedTo(me, all) {
		got = append(got, r.Number)
	}
	if !reflect.DeepEqual(got, []int{3, 4}) {
		t.Fatalf("related = %v, want [3 4]", got)
	}
}

func TestRelatedToLeavesOutItselfAndItsOwnRiders(t *testing.T) {
	me := relItem(1, Running, 1, gA, []string{"CWE-1"}, "a/b.go:1")
	me.Advisory.Reports = append(me.Advisory.Reports, Report{Advisory: Advisory{GHSA: gC, CWEs: []string{"CWE-1"}}})
	all := []Item{me, relItem(3, Done, 1, gC, []string{"CWE-1"}), relItem(2, Done, 1, gB, nil, "a/b.go:99")}
	got := RelatedTo(me, all)
	if len(got) != 1 || got[0].Number != 2 {
		t.Fatalf("related = %+v", got)
	}
}

func TestRelatedToUsesTheRidersEvidenceAndKeepsAStableOrder(t *testing.T) {
	me := relItem(5, Running, 1, gA, nil)
	me.Advisory.Reports = append(me.Advisory.Reports, Report{Advisory: Advisory{GHSA: gB}, Verdict: Verdict{Evidence: []string{"x/y.go:3", "x/z.go"}}})
	all := []Item{
		relItem(9, Done, 1, gD, nil, "x/z.go:7:2", "x/y.go:1", "x/y.go:2"),
		relItem(7, Done, 1, gC, nil, "x/y.go:44"),
	}
	got := RelatedTo(me, all)
	want := []Related{{Number: 7, GHSA: gC, Files: []string{"x/y.go"}}, {Number: 9, GHSA: gD, Files: []string{"x/y.go", "x/z.go"}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("related = %+v, want %+v", got, want)
	}
	if !reflect.DeepEqual(RelatedTo(me, all), got) {
		t.Fatal("the order changes between calls")
	}
}

func TestRelatedToWithNothingInCommon(t *testing.T) {
	me := relItem(1, Running, 1, gA, nil)
	if got := RelatedTo(me, []Item{me, relItem(2, Done, 1, gB, nil, "a.go:1")}); len(got) != 0 {
		t.Fatalf("related = %+v", got)
	}
	if got := RelatedTo(Item{Number: 1}, []Item{relItem(2, Done, 1, gB, []string{"CWE-1"})}); len(got) != 0 {
		t.Fatalf("an item with no advisory has none: %+v", got)
	}
}

func TestEvidencePath(t *testing.T) {
	for in, want := range map[string]string{
		"a/b.go:10": "a/b.go", "a/b.go:10-20": "a/b.go", "a/b.go:10:5": "a/b.go", "a/b.go": "a/b.go",
		"  a/b.go:3  ": "a/b.go", "": "", ":5": "", "dir:with/colon.go:4": "dir:with/colon.go",
	} {
		if got := evidencePath(in); got != want {
			t.Errorf("evidencePath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestResidualTextAndAcceptedRows(t *testing.T) {
	m := surface.Map{Rows: []surface.Row{
		{ID: "S1", State: surface.StateResidual, Where: "a.go:1", Form: "header", Evidence: "a caller can still   read\nany order"},
		{ID: "S2", State: surface.StateResidual, Where: "b.go:2", Form: "list", Evidence: "reads the list"},
		{ID: "S3", State: surface.StateSafe, Where: "c.go", Evidence: "safe"},
	}}
	text := ResidualText(m.Rows[0])
	if text != "a.go:1 | header | a caller can still read any order" {
		t.Fatalf("text = %q", text)
	}
	at := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	a := AdvisoryItem{Accepted: []Acceptance{
		{Row: "S1", Text: text, Lane: 2, At: at},
		{Row: "S2", Text: "an older text of S2", Lane: 2},
		{Row: "S3", Text: "safe", Lane: 2},
	}}
	if got := AcceptedRows(a, 2, m); !reflect.DeepEqual(got, map[string]bool{"S1": true}) {
		t.Fatalf("accepted for lane 2 = %v: a changed text and a row that is not residual count for nothing", got)
	}
	if got := AcceptedRows(a, 3, m); len(got) != 0 {
		t.Fatalf("accepted for lane 3 = %v: an acceptance counts only for its lane", got)
	}
}
