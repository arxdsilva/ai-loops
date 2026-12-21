package run

import (
	"bufio"
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// The digests below were taken from the code before the advisory rules
// existed (AC-11). A change here means an ordinary run changed: its state,
// its skipped steps, its next step or its refusals. Fix the code, not the
// digest.
//
// The two triage digests were re-taken for the ui touch and the mockup step
// (a new skip-list entry and a ninth touch), and the triage digest again when
// ui began to keep product-proof (only ui signal sets change); the recorded-run digests
// were not, because Skipped leaves the mockup out of a run without ui.

const recordedRuns = "../../adapters/outbound/evalbox/testdata/runs"

func digest(parts ...any) string {
	h := sha256.New()
	enc := json.NewEncoder(h)
	for _, p := range parts {
		if err := enc.Encode(p); err != nil {
			panic(err)
		}
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// views is everything the domain derives from a run, at every prefix of its
// events.
func views(events []Event) []any {
	var out []any
	for i := range events {
		s := Fold(events[:i+1])
		out = append(out, s, Skipped(s), Next(s), Brief(s, "d"), StopReason(s), EndReason(s), OpenFailures(s))
		for _, p := range Phases {
			out = append(out, PhaseRefusal(s, p))
		}
	}
	return out
}

func readEvents(t *testing.T, file string) []Event {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var out []Event
	sc := bufio.NewScanner(bytes.NewReader(b))
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		if len(bytes.TrimSpace(sc.Bytes())) == 0 {
			continue
		}
		var e Event
		if err := json.Unmarshal(sc.Bytes(), &e); err != nil {
			t.Fatal(err)
		}
		out = append(out, e)
	}
	if len(out) == 0 {
		t.Fatalf("%s holds no event", file)
	}
	return out
}

func TestGolden_RecordedRunsAreUnchangedWithoutTheSignal(t *testing.T) {
	want := map[string]string{
		"gate/fail":        "9d78827161f90117",
		"gate/pass":        "cd99db68f9946f05",
		"planted-bug/fail": "3c0765fbf07f26e5",
		"planted-bug/pass": "17bedd7f0dfd0753",
		"scope/fail":       "53e92a3cbcbc97ac",
		"scope/pass":       "1a0c9522d47ebd0e",
		"test-first/fail":  "ab3ef3e3f9e7acfe",
		"test-first/pass":  "4cb108ddb9934262",
	}
	for name, w := range want {
		t.Run(name, func(t *testing.T) {
			got := digest(views(readEvents(t, filepath.Join(recordedRuns, name, "events.jsonl")))...)
			if got != w {
				t.Errorf("digest %s, want %s", got, w)
			}
		})
	}
}

// An ordinary run may hold a verdict or a decision that happens to use a word
// of the advisory rules: it must mean nothing there.
func TestGolden_OrdinaryRunWithAdvisoryWordsIsUnchanged(t *testing.T) {
	triage := func(sig Signals) Event {
		note, _ := json.Marshal(Decide(sig))
		return Event{Kind: KindTriage, Note: string(note)}
	}
	edit := Event{Kind: KindStep, Name: "Edit", Target: "a.go"}
	evs := []Event{
		{Kind: KindRun, Run: "r", Name: "T"}, phase(PhaseIntake), triage(Signals{Kind: TaskFeature, Files: 9}),
		phase(PhaseResearch), phase(PhasePlan),
		verdict("plan", StatusChanges, 1), verdict("plan", StatusApprove, 2), phase(PhaseImplement), edit, phase(PhaseQA),
		verdict("attack", StatusFailed, 1), verdict("attack:S1", StatusFailed, 1),
		phase(PhasePlan), verdict("plan", StatusChanges, 3), verdict("plan", StatusChanges, 4), phase(PhaseImplement), edit, phase(PhaseQA),
		verdict("attack", StatusVerified, 2), verdict("attack:S1", StatusVerified, 2), edit,
		{Kind: KindGate, Name: GateAll, OK: Bool(true)},
		{Kind: KindDecision, From: ByUser, Name: ResidualTopic + "S1", Note: "x"},
		phase(PhaseProduct), {Kind: KindPR, Ref: "u"}, phase(PhaseReflect), {Kind: KindEnd, Status: OutcomeDone},
	}
	for i := range evs {
		evs[i] = at(i, evs[i])
	}
	if got, want := digest(views(evs)...), "85cac8866c9a6e2c"; got != want {
		t.Errorf("digest %s, want %s", got, want)
	}
}

func TestGolden_TriageIsUnchangedWithoutTheSignal(t *testing.T) {
	var out []any
	var sigs []Signals
	for _, k := range append([]TaskKind{"", "odd"}, TaskKinds[:]...) {
		for _, files := range []int{1, 2, 4, 9} {
			for _, touch := range append([]Touch{""}, Touches[:]...) {
				for flags := range 8 {
					sig := Signals{Kind: k, Files: files, Short: flags&1 != 0, Unclear: flags&2 != 0, RulesCached: flags&4 != 0}
					if touch != "" {
						sig.Touches = []Touch{touch}
					}
					sigs = append(sigs, sig)
				}
			}
		}
	}
	grown := Signals{Kind: TaskFeature, Files: 9, Touches: []Touch{TouchSecurity}}
	for _, sig := range sigs {
		t0 := Decide(sig)
		out = append(out, t0, Full(sig), ShortBlock(t0.Tier, sig), ShortOffer(t0), sig.String(), t0.Label(),
			Recheck(t0, sig, PhaseImplement), Recheck(t0, grown, PhasePlan), Recheck(Full(sig), grown, PhaseQA),
			Adjust(t0, []Step{StepQuality}, []Step{StepPlanner, StepSecurity}))
	}
	if got, want := digest(out...), "27c3898cd16cd0bf"; got != want {
		t.Errorf("digest %s, want %s", got, want)
	}
	if n := fmt.Sprint(len(sigs)); n != "2880" {
		t.Errorf("%s signal sets", n)
	}
}
