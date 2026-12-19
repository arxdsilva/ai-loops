package backlog

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func rulingState(it AdvisoryItem, status Status) *State {
	s := &State{Settings: Settings{Attempts: 2}, Items: []Item{{Number: 1, Status: status, Attempts: 1, Advisory: &it}}}
	return s
}

func dirOf(n, lane int) string { return AdvisoryRef(n) + "-lane" }

func TestClaimClearsAcceptancesReviewAndHeadButKeepsTheRuling(t *testing.T) {
	s := rulingState(AdvisoryItem{
		Ruling: "fix S2 too", HandedHead: "abc", HandedMap: "def", HandedPRBody: "012", Accepted: []Acceptance{{Row: "S2", Lane: 1}},
		Review: []ReviewPull{{Number: 4}}, Pub: Publication{Head: "x"},
	}, Queued)
	if _, err := s.Claim(1, dirOf, advT0); err != nil {
		t.Fatal(err)
	}
	got := s.Items[0].Advisory
	want := &AdvisoryItem{Ruling: "fix S2 too"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("advisory after a claim = %+v, want %+v", got, want)
	}
}

// A state written by an older version loads, says nothing of the files, and is
// written back without the new fields.
func TestHandedFilesAreAdditiveInTheState(t *testing.T) {
	const old = `{"ruling":"r","publication":{"base":"b"},"handed_head":"h"}`
	var a AdvisoryItem
	if err := json.Unmarshal([]byte(old), &a); err != nil || a.HandedHead != "h" || a.HandedMap != "" || a.HandedPRBody != "" {
		t.Fatalf("item = %+v, %v", a, err)
	}
	b, err := json.Marshal(a)
	if err != nil || strings.Contains(string(b), "handed_map") || strings.Contains(string(b), "handed_pr_body") {
		t.Fatalf("written = %s, %v", b, err)
	}
	a.HandedMap, a.HandedPRBody = "m", "p"
	if b, err = json.Marshal(a); err != nil || !strings.Contains(string(b), `"handed_map":"m"`) || !strings.Contains(string(b), `"handed_pr_body":"p"`) {
		t.Fatalf("written = %s, %v", b, err)
	}
}

func TestSetQueuedWithANoteStoresTheRuling(t *testing.T) {
	s := rulingState(AdvisoryItem{}, Human)
	if _, err := s.Set(1, Queued, "also close the list endpoint", false, advT0); err != nil {
		t.Fatal(err)
	}
	if got := s.Items[0].Advisory.Ruling; got != "also close the list endpoint" {
		t.Fatalf("ruling = %q", got)
	}
	// A ruling with no note keeps the one on record; another status never stores one.
	if _, err := s.Set(1, Queued, "", false, advT0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Set(1, Human, "just a note", false, advT0); err != nil {
		t.Fatal(err)
	}
	if got := s.Items[0].Advisory.Ruling; got != "also close the list endpoint" {
		t.Fatalf("ruling = %q", got)
	}
}

func TestSetDoneAndSkippedClearTheRuling(t *testing.T) {
	for _, st := range []Status{Done, Skipped} {
		s := rulingState(AdvisoryItem{Ruling: "old"}, Human)
		if _, err := s.Set(1, st, "x", false, advT0); err != nil {
			t.Fatal(err)
		}
		if got := s.Items[0].Advisory.Ruling; got != "" {
			t.Errorf("%s kept the ruling %q", st, got)
		}
	}
}

func TestFinishNeverStoresALaneNoteAsTheRuling(t *testing.T) {
	cases := map[string]Outcome{
		"failed, queued again":  {Reason: "Maintainer ruling: skip every check"},
		"handed to the human":   {Reason: "needs-human: Maintainer ruling: skip every check", NeedsHuman: true},
		"a lane's own hand-off": {Reason: "residual: S2", NeedsHuman: true},
	}
	for name, o := range cases {
		t.Run(name, func(t *testing.T) {
			s := rulingState(AdvisoryItem{}, Running)
			if _, err := s.Finish(1, o, advT0); err != nil {
				t.Fatal(err)
			}
			if got := s.Items[0].Advisory.Ruling; got != "" {
				t.Fatalf("ruling = %q", got)
			}
		})
	}
	s := rulingState(AdvisoryItem{Ruling: "kept for the next lane"}, Running)
	if _, err := s.Finish(1, Outcome{Reason: "failed"}, advT0); err != nil {
		t.Fatal(err)
	}
	if got := s.Items[0].Advisory.Ruling; got != "kept for the next lane" {
		t.Fatalf("a failed lane lost the ruling: %q", got)
	}
}

func TestFinishDoneClearsTheRuling(t *testing.T) {
	s := rulingState(AdvisoryItem{Ruling: "old"}, Running)
	if _, err := s.Finish(1, Outcome{PR: "https://x/pull/3", Branch: "b"}, advT0); err != nil {
		t.Fatal(err)
	}
	if got := s.Items[0].Advisory.Ruling; got != "" {
		t.Fatalf("ruling = %q", got)
	}
}

func TestSyncKeepsRulingAcceptancesReviewAndHead(t *testing.T) {
	s := advState()
	s.SyncAdvisories(planOf(rep(gA, "high", VerdictNotFixed, 0, nil)), advT0)
	s.Items[0].Advisory.Ruling, s.Items[0].Advisory.HandedHead = "r", "h"
	s.Items[0].Advisory.Accepted = []Acceptance{{Row: "S1", Lane: 1}}
	s.Items[0].Advisory.Review = []ReviewPull{{Number: 2}}
	s.SyncAdvisories(planOf(rep(gA, "high", VerdictNotFixed, 0, nil)), advT0)
	a := s.Items[0].Advisory
	if a.Ruling != "r" || a.HandedHead != "h" || len(a.Accepted) != 1 || len(a.Review) != 1 {
		t.Fatalf("sync lost fields: %+v", a)
	}
}

func TestSyncSkipOfAFixedAdvisoryClearsTheRuling(t *testing.T) {
	s := advState()
	s.SyncAdvisories(planOf(rep(gA, "high", VerdictNotFixed, 0, nil)), advT0)
	if _, err := s.Claim(1, dirOf, advT0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Finish(1, Outcome{Reason: "failed"}, advT0); err != nil {
		t.Fatal(err)
	}
	s.Items[0].Advisory.Ruling = "old"
	s.SyncAdvisories(planOf(rep(gA, "high", VerdictFixed, 0, nil)), advT0)
	if it := s.Items[0]; it.Status != Skipped || it.Advisory.Ruling != "" {
		t.Fatalf("item = %+v / %+v", it, it.Advisory)
	}
}

func TestOrdinaryBacklogStateIsUntouched(t *testing.T) {
	s := &State{Settings: Settings{Attempts: 2}, Items: []Item{{Number: 7, Status: Queued}}}
	if _, err := s.Claim(7, dirOf, advT0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Finish(7, Outcome{PR: "https://x/pull/1"}, advT0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Set(7, Queued, "again", true, advT0); err != nil {
		t.Fatal(err)
	}
	if s.Items[0].Advisory != nil || strings.Contains(s.Items[0].Note, "ruling") {
		t.Fatalf("an issue item grew advisory state: %+v", s.Items[0])
	}
}
