package backlog

import (
	"encoding/json"
	"reflect"
	"testing"
	"time"

	"github.com/arxdsilva/ai-loops/internal/domain/run"
)

// A state.json written before these fields existed must read and write back
// the same.
func TestNewAdvisoryFieldsAreOmittedWhenUnset(t *testing.T) {
	for name, tc := range map[string]struct {
		v    any
		want string
	}{
		"item":     {AdvisoryItem{}, `{}`},
		"settings": {AdvisorySettings{}, `{}`},
	} {
		b, err := json.Marshal(tc.v)
		if err != nil {
			t.Fatal(err)
		}
		if string(b) != tc.want {
			t.Errorf("%s = %s, want %s", name, b, tc.want)
		}
	}
}

func TestNewAdvisoryFieldsRoundTrip(t *testing.T) {
	want := AdvisoryItem{Ruling: "r", HandedHead: "h", Review: []ReviewPull{{Number: 3, URL: "https://x/pull/3", HeadSHA: "ab"}},
		Accepted: []Acceptance{{Row: "S2", Text: "t", Note: "n", Lane: 1, At: time.Date(2026, 1, 2, 0, 0, 0, 0, time.UTC)}}}
	b, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	var got AdvisoryItem
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("read back %+v, want %+v", got, want)
	}
}

// A dry run plans on a clone: changing it must not reach the real state.
func TestCloneCopiesAcceptancesAndReview(t *testing.T) {
	st := State{Items: []Item{{Number: 1, Advisory: &AdvisoryItem{Accepted: []Acceptance{{Row: "S1"}}, Review: []ReviewPull{{Number: 1}}}}}}
	c := st.Clone()
	c.Items[0].Advisory.Accepted[0].Row, c.Items[0].Advisory.Review[0].Number = "S9", 9
	if a := st.Items[0].Advisory; a.Accepted[0].Row != "S1" || a.Review[0].Number != 1 {
		t.Fatalf("the clone shares its lists: %+v", a)
	}
}

// A review lane that ended done with a commit has nothing to publish.
func TestReviewLaneIsNeverDone(t *testing.T) {
	lane := LaneRun{Dir: "/r", Events: []run.Event{{Kind: run.KindRun, Run: "r1"}, {Kind: run.KindEnd, Status: run.OutcomeDone}}}
	o := lane.AdvisoryOutcome(JudgeInput{Branch: "b", Review: true, Work: BranchWork{Head: "h", Commits: []Commit{{SHA: "h", Message: "fix"}}}})
	if o.Branch != "" || !o.NeedsHuman || o.Reason == "" {
		t.Fatalf("outcome = %+v", o)
	}
}
