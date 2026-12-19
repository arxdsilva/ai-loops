package run

import (
	"encoding/json"
	"testing"
)

// An ordinary run's status.json and triage event must not change because
// advisory runs exist.
func TestAdvisoryFieldsAreOmittedWhenUnset(t *testing.T) {
	for name, v := range map[string]any{"State": State{}, "Signals": Signals{}} {
		b, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		var got map[string]json.RawMessage
		if err := json.Unmarshal(b, &got); err != nil {
			t.Fatal(err)
		}
		for _, key := range []string{"advisory", "advisory_id", "review", "attack"} {
			if _, ok := got[key]; ok {
				t.Errorf("%s writes %q when it is unset: %s", name, key, b)
			}
		}
	}
}

func TestAdvisoryFieldsRoundTrip(t *testing.T) {
	want := State{Advisory: true, AdvisoryID: "GHSA-aaaa-bbbb-cccc", Review: true,
		Attack: AttackInfo{Status: StatusFailed, Ref: "qa/attack.r2.md", MapSHA: "ab12", Round: 2, Stale: true, Replanned: true}}
	b, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	var got State
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if got.Advisory != want.Advisory || got.AdvisoryID != want.AdvisoryID || got.Review != want.Review || got.Attack != want.Attack {
		t.Fatalf("read back %+v, want %+v", got, want)
	}
}
