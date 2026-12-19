package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	appbacklog "github.com/arxdsilva/ai-loops/internal/application/backlog"
	"github.com/arxdsilva/ai-loops/internal/domain/backlog"
)

// esc clears the screen, writes the clipboard, uses C1 controls (as a rune and
// as a raw byte), goes back over the line, fakes lines of its own, and turns
// the text around.
const esc = "x\x1b[2J\x1b]52;c;eA==\x07\u009b1m\x9b1m\rFAKE\nFAKE a\r\nFAKE b\u2028FAKE c\u0085FAKE d\u202e\u2066\u200b\x7fy"

// hostileAdvisor is the fake with a run that reports as the service does.
type hostileAdvisor struct{ *fakeAdvisor }

func (h hostileAdvisor) Run(ctx context.Context, in appbacklog.RunInput) (appbacklog.RunSummary, error) {
	fmt.Fprintf(in.Out, "adv-1 handed to the human: %s\n", esc)
	fmt.Fprintf(in.Out, "lane error: %v\n", errors.New(esc))
	return h.fakeAdvisor.Run(ctx, in)
}

func wantClean(t *testing.T, cmd, out string) {
	t.Helper()
	if !utf8.ValidString(out) {
		t.Errorf("%s prints raw bytes: %q", cmd, out)
	}
	for _, r := range out {
		if r != '\n' && (unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp)) {
			t.Errorf("%s prints %U:\n%q", cmd, r, out)
			break
		}
	}
	for _, l := range strings.Split(out, "\n") {
		if strings.HasPrefix(strings.TrimSpace(l), "FAKE") {
			t.Errorf("%s prints a line the text made up:\n%s", cmd, out)
			break
		}
	}
}

func hostileItem(n int, st backlog.Status) backlog.Item {
	it := advItem(n, esc, "GHSA-aaaa-bbbb-cccc"+esc, esc, "GHSA-dddd-eeee-ffff"+esc)
	it.Status, it.Note, it.PR, it.Worktree = st, esc, esc, "/wt/"+esc
	it.Advisory.Reports[0].Verdict.Kind = backlog.VerdictKind(esc)
	it.Advisory.Reports[0].Description = esc
	return it
}

// State files written earlier hold raw text, so no command trusts what it
// prints, whoever cleaned it before.
func TestAdvisoryOutputIsClean(t *testing.T) {
	set := advSettings
	set.Repo, set.Base, set.Human, set.Agent, set.Worktrees = esc, esc, esc, esc, esc
	set.Advisories = &backlog.AdvisorySettings{States: []string{esc}, Severities: []string{esc}, Only: []string{esc}, Skip: []string{esc}, TriageDir: esc}
	item := hostileItem(4, backlog.Running)
	f := &fakeAdvisor{
		sync: appbacklog.AdvisorySync{Listed: 2, Queued: 1, Queue: []backlog.Item{item},
			Skips: []backlog.Skip{{GHSA: esc, Title: esc, Severity: esc, Kind: esc, Reason: esc}}},
		status: appbacklog.Report{Settings: set, Synced: esc, Running: []appbacklog.RunningLane{{Item: item, Phase: esc, Log: esc}}, Next: []backlog.Item{item}},
		board: backlog.Board{Settings: set, Counts: map[backlog.Status]int{}, Next: []backlog.Item{item},
			Recent: []backlog.Item{hostileItem(5, backlog.Human), hostileItem(6, backlog.Done), hostileItem(7, backlog.Failed)},
			Running: []backlog.LaneView{{Item: item, Alive: true, Log: esc, Run: &backlog.Progress{Phase: esc, Last: esc, PR: esc}},
				{Item: item, Alive: true, Run: &backlog.Progress{Ended: true, Outcome: esc, PR: esc}},
				{Item: item, Alive: true, Run: &backlog.Progress{Updated: time.Now().Add(-time.Hour), Last: esc}}, {Item: item}}},
		removed: []string{"/wt/" + esc}, summary: []string{"handed to the human: " + esc}, finished: item,
	}
	before := fmt.Sprintf("%+v %+v", f.board, *f.board.Running[0].Run)
	app := func() (*App, *bytes.Buffer, *bytes.Buffer) {
		a, out, errw, _ := advisoryApp(f)
		a.Advisories = func(_ context.Context, warn func(string, ...any)) AdvisoryEnv {
			warn("keep %s: %v", esc, errors.New(esc))
			return AdvisoryEnv{Svc: hostileAdvisor{f}, Board: f, Worktrees: "/default-wt"}
		}
		return a, out, errw
	}
	works := []appbacklog.LaneResult{}
	for _, st := range []backlog.Status{backlog.Done, backlog.Queued, backlog.Human} {
		works = append(works, appbacklog.LaneResult{Claimed: true, Item: item, Status: st, Reason: esc,
			Findings: []appbacklog.Filed{{Title: esc, URL: esc}, {Title: esc, URL: esc, Duplicate: true}}})
	}
	type call struct {
		args []string
		work appbacklog.LaneResult
	}
	calls := []call{{args: []string{"init", "--human", "h"}}, {args: []string{"sync"}}, {args: []string{"sync", "--dry-run"}}, {args: []string{"status"}},
		{args: []string{"watch", "--once"}}, {args: []string{"run"}}, {args: []string{"finish", "adv-4", "--status", "human"}},
		{args: []string{"clean"}}, {args: []string{"clean", "--dry-run"}}, {args: []string{"summary"}}}
	for _, w := range works {
		calls = append(calls, call{args: []string{"work"}, work: w})
	}
	for _, c := range calls {
		name := strings.Join(c.args, " ") + " " + string(c.work.Status)
		f.work = c.work
		f.err, f.initErr = nil, nil
		a, out, errw := app()
		runAdv(a, c.args...)
		if out.Len() == 0 || !strings.Contains(errw.String(), "warning: keep x") {
			t.Errorf("%s printed nothing: %q, %q", name, out, errw)
		}
		wantClean(t, name, out.String())
		wantClean(t, name+" (stderr)", errw.String())

		f.err, f.initErr = errors.New(esc), errors.New(esc)
		a, out, errw = app()
		if code := runAdv(a, c.args...); code != 1 || !strings.Contains(errw.String(), "loops backlog") {
			t.Errorf("%s with an error: exit %d, %q", name, code, errw)
		}
		wantClean(t, name+" failing", out.String())
		wantClean(t, name+" failing (stderr)", errw.String())
	}
	if after := fmt.Sprintf("%+v %+v", f.board, *f.board.Running[0].Run); after != before {
		t.Error("watch changed the board it was given")
	}

	// JSON stays JSON, keeps its fields, and holds no character that a
	// terminal acts on.
	f.err, f.work = nil, works[2]
	for _, args := range [][]string{{"sync", "--json"}, {"status", "--json"}, {"work", "--json"}} {
		a, out, _ := app()
		runAdv(a, args...)
		var v map[string]any
		if err := json.Unmarshal(out.Bytes(), &v); err != nil || len(v) == 0 {
			t.Errorf("%v is not JSON: %v\n%s", args, err, out)
		}
		wantClean(t, strings.Join(args, " "), out.String())
		if !strings.Contains(out.String(), `\nFAKE a`) {
			t.Errorf("%v lost the text: %s", args, out)
		}
	}
}

// Columns and dashes of ordinary text come out as they went in.
func TestAdvisoryOutputKeepsPlainText(t *testing.T) {
	f := &fakeAdvisor{removed: []string{"/wt/a  b–c"}, summary: []string{"  adv-1: café × 2"}}
	a, out, _, _ := advisoryApp(f)
	if runAdv(a, "clean") != 0 || runAdv(a, "summary") != 0 || out.String() != "removed /wt/a  b–c\n  adv-1: café × 2\n" {
		t.Fatalf("out = %q", out.String())
	}
}

// Every text of the board is clean, the ones watch does not print today too.
func TestCleanBoardFields(t *testing.T) {
	it := hostileItem(4, backlog.Status(esc))
	f := &fakeAdvisor{board: backlog.Board{Settings: backlog.Settings{Repo: esc, Base: esc, Human: esc},
		Next: []backlog.Item{it}, Recent: []backlog.Item{it},
		Running: []backlog.LaneView{{Item: it, Log: "/logs/" + esc, Run: &backlog.Progress{Outcome: esc, PR: esc, Last: esc, Phase: esc}}}}}
	b, err := cleanBoard{f}.Board(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	lane := b.Running[0]
	fields := map[string]string{"repo": b.Settings.Repo, "base": b.Settings.Base, "human": b.Settings.Human, "lane log": lane.Log,
		"outcome": lane.Run.Outcome, "pr": lane.Run.PR, "last": lane.Run.Last, "phase": string(lane.Run.Phase)}
	for name, i := range map[string]backlog.Item{"next ": b.Next[0], "recent ": b.Recent[0], "running ": lane.Item} {
		fields[name+"status"], fields[name+"title"], fields[name+"note"] = string(i.Status), i.Title, i.Note
		fields[name+"pr"], fields[name+"worktree"] = i.PR, i.Worktree
	}
	for name, v := range fields {
		if !strings.Contains(v, "FAKE a") || strings.Contains(v, "\n") {
			t.Errorf("%s lost its text or is not one line: %q", name, v)
		}
		wantClean(t, name, v)
	}
}
