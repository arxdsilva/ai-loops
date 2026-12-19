package backlog

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/arxdsilva/ai-loops/internal/domain/backlog"
)

var errPipe = fmt.Errorf("%w: pr.md is not a regular file in %s", ErrLaneFile, gA)

// A lane that left a file the supervisor must not read is handed to the human,
// done or not, with what could be read; a lane whose process died too.
func TestAdvisoryRefusedFileHandsOver(t *testing.T) {
	for name, lane := range map[string]backlog.LaneRun{
		"done":        {Dir: "/run", Events: events("done", ""), PRBody: "Field access is now enforced."},
		"abandoned":   {Dir: "/run", Events: events("abandoned", "")},
		"nothing":     {},
		"with no end": {Dir: "/run", Events: events("done", "")[:1]},
	} {
		check := func(t *testing.T, r *advRig) {
			t.Helper()
			it := r.item(t, 1)
			if it.Status != backlog.Human || !strings.Contains(it.Note, "pr.md is not a regular file") || len(r.writes()) != 0 && r.fork.pushes != 0 {
				t.Fatalf("item = %+v, calls %v", it, r.forkCalls())
			}
			noSecret(t, "note", it.Note)
			out := r.files.outs[gA]
			if !strings.Contains(out.body, "handed to the human") || !strings.Contains(out.body, "pr.md is not a regular file") || out.pr != lane.PRBody {
				t.Fatalf("out = %+v", out)
			}
			if r.store.LaneHeld(1) {
				t.Fatal("the lane is still held")
			}
		}
		t.Run(name+", work", func(t *testing.T) {
			r := readyAdv(t)
			r.agent.outcome = func(string) (backlog.LaneRun, error) { return lane, nil }
			r.lanes.failLatest = errPipe
			if res := r.work(t); res.Status != backlog.Human || r.fork.pushes != 0 {
				t.Fatalf("res = %+v", res)
			}
			check(t, r)
		})
		t.Run(name+", recovered", func(t *testing.T) {
			r := readyAdv(t)
			r.agent.outcome = func(string) (backlog.LaneRun, error) { return lane, nil }
			r.lanes.failLatest = errors.New("input/output error")
			if _, err := r.svc.Work(context.Background(), 0); err == nil {
				t.Fatal("no error")
			}
			r.lanes.failLatest = errPipe
			if got := r.sync(t); got.Recovered != 1 {
				t.Fatalf("sync = %+v", got)
			}
			check(t, r)
		})
	}
}

// Ruling on an advisory after its run became unreadable keeps the files.
func TestAdvisoryRefusedFileKeepsTheOutput(t *testing.T) {
	r := readyAdv(t)
	r.work(t)
	before := r.files.outs[gA]
	r.lanes.failLatest = errPipe
	if _, err := r.svc.Finish(context.Background(), 1, backlog.Human, "look", false); err != nil {
		t.Fatal(err)
	}
	if before.pr == "" || r.files.outs[gA] != before || len(r.warns) == 0 || !strings.Contains(r.warns[len(r.warns)-1], "keeps what the last lane wrote") {
		t.Fatalf("out = %+v, warnings %v", r.files.outs[gA], r.warns)
	}
	noSecret(t, "warning", strings.Join(r.warns, "\n"))
}

// One refused lane does not stop the loop for the others.
func TestAdvisoryRefusedFileDoesNotStopTheRun(t *testing.T) {
	r := newAdvRig(t)
	r.init(t)
	mixed(r)
	r.svc.lanes = refuseFirst{r.svc.lanes.(handOver).Lanes}
	r.svc.lanes = handOver{r.svc.lanes}
	var out bytes.Buffer
	sum, err := r.svc.Run(context.Background(), RunInput{Out: &out})
	if err != nil || sum.Human != 1 || sum.Done != 1 || sum.Errors != 0 {
		t.Fatalf("run = %+v, %v\n%s", sum, err, out.String())
	}
}

type refuseFirst struct{ Lanes }

func (l refuseFirst) Latest(wt string) (backlog.LaneRun, error) {
	lane, err := l.Lanes.Latest(wt)
	if strings.Contains(wt, "adv-1-") {
		return backlog.LaneRun{}, errPipe
	}
	return lane, err
}

// What a lane writes ends up in the state on one line, without the characters
// that move a terminal.
func TestAdvisoryReasonIsClean(t *testing.T) {
	r := readyAdv(t)
	r.repo.work.Dirty = []string{"a\x1b[2J\r\nadv-2 done\u009b1m\u202eb.txt"}
	res := r.work(t)
	for where, s := range map[string]string{"reason": res.Reason, "note": r.item(t, 1).Note} {
		if !strings.Contains(s, "uncommitted files") || strings.ContainsAny(s, "\x1b\r\n\u009b\u202e") {
			t.Errorf("%s = %q", where, s)
		}
	}
}
