package evals

import (
	"testing"

	"github.com/arxdsilva/ai-loops/internal/domain/run"
)

func TestHiddenTests(t *testing.T) {
	ev := func(h *Hidden) Evidence { return Evidence{Events: []run.Event{end("done")}, Hidden: h} }
	a := Assertion{Kind: KindHiddenTests}
	expect(t, check(t, a, ev(&Hidden{Ran: true, Passed: true})), true, "passed")
	expect(t, check(t, a, ev(nil)), false, "missing")
	expect(t, check(t, a, ev(&Hidden{})), false, "did not run")
	expect(t, check(t, a, ev(&Hidden{Passed: true})), false, "did not run")
	expect(t, check(t, a, ev(&Hidden{Ran: true, Failed: []string{"TestA", "TestB"}})), false, "TestA, TestB")
	expect(t, check(t, a, ev(&Hidden{Ran: true})), false, "failed")
	expect(t, check(t, a, ev(&Hidden{Ran: true, Passed: true, Seen: true})), false, "named the hidden")
	expect(t, check(t, a, Evidence{Hidden: &Hidden{Ran: true, Passed: true}}), false, "no events")
}

func TestHiddenTestsKnownKind(t *testing.T) {
	if err := (Scenario{Name: "x", PrivateLane: true, Assertions: []Assertion{{Kind: KindHiddenTests}}}).Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestHiddenTestsFailedListWins(t *testing.T) {
	ev := Evidence{Events: []run.Event{end("done")}, Hidden: &Hidden{Ran: true, Passed: true, Failed: []string{"TestX"}}}
	expect(t, check(t, Assertion{Kind: KindHiddenTests}, ev), false, "TestX")
}
