package cli

import (
	"errors"
	"strings"
	"testing"

	appbacklog "github.com/arxdsilva/ai-loops/internal/application/backlog"
	"github.com/arxdsilva/ai-loops/internal/domain/backlog"
	"github.com/arxdsilva/ai-loops/internal/domain/surface"
)

func TestAdvisoryFinishAcceptPassesRowsAndNote(t *testing.T) {
	r := &fakeRuler{res: appbacklog.LaneResult{Status: backlog.Done, Item: advItemWithPR(3, "https://fork/pull/9", "")}}
	f := &fakeAdvisor{}
	a, out, _ := rulerApp(f, r)
	if code := runAdv(a, "finish", "adv-3", "--accept", "S2,S3", "--note", "the header is stripped upstream"); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if !r.accepted || r.acceptN != 3 || strings.Join(r.rows, ",") != "S2,S3" || r.note != "the header is stripped upstream" {
		t.Fatalf("Accept(%d, %v, %q)", r.acceptN, r.rows, r.note)
	}
	if len(f.calls) != 0 {
		t.Errorf("an acceptance is no finish: %v", f.calls)
	}
	if !strings.Contains(out.String(), "adv-3 done: https://fork/pull/9") {
		t.Errorf("output: %q", out)
	}

	r = &fakeRuler{res: appbacklog.LaneResult{Status: backlog.Human, Reason: "S3 is still a residual nobody accepted", Item: advItemWithPR(3, "", "/wt/adv-3"),
		Residuals: []surface.Row{{ID: "S3", Kind: "entry", Where: "a.go:1", Form: "list", State: surface.StateResidual, Evidence: "still open"}}}}
	a, out, _ = rulerApp(&fakeAdvisor{}, r)
	if code := runAdv(a, "finish", "adv-3", "--accept", "S2", "--note", "why"); code != 1 {
		t.Fatalf("a lane that is human again: exit %d", code)
	}
	for _, want := range []string{"handed to the human", "S3", "--accept S3", "--status queued"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output misses %q:\n%s", want, out)
		}
	}
}

func TestAdvisoryFinishAcceptRefusals(t *testing.T) {
	cases := map[string][]string{
		"no note":         {"finish", "adv-3", "--accept", "S2"},
		"a blank note":    {"finish", "adv-3", "--accept", "S2", "--note", "  "},
		"with a status":   {"finish", "adv-3", "--accept", "S2", "--note", "x", "--status", "done"},
		"with force":      {"finish", "adv-3", "--accept", "S2", "--note", "x", "--force"},
		"not a row":       {"finish", "adv-3", "--accept", "residual", "--note", "x"},
		"a blank row":     {"finish", "adv-3", "--accept", ",", "--note", "x"},
		"not an advisory": {"finish", "3", "--accept", "S2", "--note", "x"},
	}
	for name, args := range cases {
		t.Run(name, func(t *testing.T) {
			r := &fakeRuler{}
			a, _, errw := rulerApp(&fakeAdvisor{}, r)
			if code := runAdv(a, args...); code != 2 {
				t.Fatalf("exit %d: %q", code, errw)
			}
			if r.accepted || errw.Len() == 0 {
				t.Errorf("accepted=%v stderr %q", r.accepted, errw)
			}
		})
	}
	a, _, errw, _ := advisoryApp(&fakeAdvisor{})
	if code := runAdv(a, "finish", "adv-3", "--accept", "S2", "--note", "x"); code != 2 || !strings.Contains(errw.String(), "not available") {
		t.Errorf("no ruler: %d %q", code, errw)
	}
	r := &fakeRuler{err: errors.New("adv-3 is queued: only a lane handed to the human has rows to accept")}
	a, _, errw = rulerApp(&fakeAdvisor{}, r)
	if code := runAdv(a, "finish", "adv-3", "--accept", "S2", "--note", "x"); code != 1 || !strings.Contains(errw.String(), "only a lane handed") {
		t.Errorf("service error: %d %q", code, errw)
	}
}

func TestAdvisoryInitRunReporterCode(t *testing.T) {
	cases := []struct {
		args []string
		want *bool
	}{
		{[]string{"init", "--human", "h"}, nil},
		{[]string{"init", "--human", "h", "--run-reporter-code"}, boolPtr(true)},
		{[]string{"init", "--human", "h", "--run-reporter-code=false"}, boolPtr(false)},
		{[]string{"init", "--human", "h", "--run-reporter-code=true"}, boolPtr(true)},
	}
	for _, tc := range cases {
		f := &fakeAdvisor{}
		a, _, _, _ := advisoryApp(f)
		if code := runAdv(a, tc.args...); code != 0 {
			t.Fatalf("%v: exit %d", tc.args, code)
		}
		got := f.init.RunReporterCode
		if (got == nil) != (tc.want == nil) || got != nil && *got != *tc.want {
			t.Errorf("%v: RunReporterCode = %v, want %v", tc.args, got, tc.want)
		}
		if f.init.Advisories.RunReporterCode {
			t.Errorf("%v: the settings' own field must stay unset", tc.args)
		}
	}
	f := &fakeAdvisor{}
	a, _, _, _ := advisoryApp(f)
	if runAdv(a, "init", "--human", "h", "--run-reporter-code=maybe") != 2 {
		t.Error("a bad value")
	}
}

func boolPtr(b bool) *bool { return &b }

func TestAdvisoryInitShowsAnOnReporterCodeSetting(t *testing.T) {
	f := &fakeAdvisor{}
	a, out, _, _ := advisoryApp(f)
	runAdv(a, "init", "--human", "h")
	if strings.Contains(out.String(), "reporter") {
		t.Errorf("the default output is unchanged: %q", out)
	}
}

func TestAdvisorySyncPrintsRelatedAdvisories(t *testing.T) {
	f := &fakeAdvisor{sync: appbacklog.AdvisorySync{Listed: 2, Queued: 2,
		Queue: []backlog.Item{advItem(1, "high", "GHSA-aaaa-bbbb-cccc", "T1"), advItem(2, "high", "GHSA-dddd-eeee-ffff", "T2")},
		Related: map[int][]backlog.Related{
			1: {{Number: 2, GHSA: "GHSA-dddd-eeee-ffff", Files: []string{"a/b.go", "c.go\x1b[31m"}, CWEs: []string{"CWE-79"}}},
			2: {{Number: 1, GHSA: "GHSA-aaaa-bbbb-cccc", CWEs: []string{"CWE-79"}}},
		}}}
	a, out, _, _ := advisoryApp(f)
	if runAdv(a, "sync") != 0 {
		t.Fatal("sync")
	}
	got := out.String()
	for _, want := range []string{"related", "adv-1", "adv-2", "GHSA-dddd-eeee-ffff", "a/b.go", "CWE-79"} {
		if !strings.Contains(got, want) {
			t.Errorf("output misses %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "\x1b") {
		t.Errorf("an escape in the output: %q", got)
	}
	f.sync.Related = nil
	out.Reset()
	runAdv(a, "sync")
	if strings.Contains(out.String(), "related") {
		t.Errorf("no related advisory, no line: %q", out)
	}
}

func TestAdvisoryHandOffPrintsResidualsAndCommands(t *testing.T) {
	res := appbacklog.LaneResult{Status: backlog.Human, Reason: "a residual row needs a human", Item: advItemWithPR(4, "", "/wt/adv-4"),
		Residuals: []surface.Row{
			{ID: "S2", Kind: "exemption", Where: "internal/httpapi/auth.go:12", Form: "internal header", State: surface.StateResidual, Evidence: "a caller who sets the header\x1b[2J still reads any order"},
			{ID: "S5", Kind: "entry", Where: "cmd/x.go:3", Form: "flag", State: surface.StateResidual, Evidence: "flag skips the check"},
		},
		Related: []backlog.Related{{Number: 6, GHSA: "GHSA-dddd-eeee-ffff", Files: []string{"a.go"}}},
	}
	f := &fakeAdvisor{work: res}
	a, out, _, _ := advisoryApp(f)
	if code := runAdv(a, "work", "adv-4"); code != 1 {
		t.Fatalf("exit %d", code)
	}
	got := out.String()
	for _, want := range []string{
		"S2", "internal/httpapi/auth.go:12", "a caller who sets the header", "S5", "flag skips the check",
		"loops backlog --source advisories finish adv-4 --status queued --note",
		"loops backlog --source advisories finish adv-4 --accept S2,S5 --note",
		"another private advisory", "related", "adv-6", "GHSA-dddd-eeee-ffff",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("output misses %q:\n%s", want, got)
		}
	}
	if strings.Contains(got, "\x1b") {
		t.Errorf("an escape in the output: %q", got)
	}
	f.work = appbacklog.LaneResult{Status: backlog.Human, Reason: "needs a call", Item: advItemWithPR(4, "", "")}
	out.Reset()
	runAdv(a, "work", "adv-4")
	if strings.Contains(out.String(), "--accept") {
		t.Errorf("no residual, no accept command: %q", out)
	}
}
