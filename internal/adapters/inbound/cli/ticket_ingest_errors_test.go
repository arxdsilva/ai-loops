package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arxdsilva/ai-loops/internal/application/ticket"
	"github.com/arxdsilva/ai-loops/internal/application/tracker"
	"github.com/arxdsilva/ai-loops/internal/domain/run"
)

// flakyLog fails the appends after the first okAppends once armed, and fails
// every load while loadErr is set.
type flakyLog struct {
	*rcLog
	armed     bool
	okAppends int
	loadErr   error
}

func (l *flakyLog) Append(ctx context.Context, id string, e run.Event) error {
	if l.armed {
		if l.okAppends <= 0 {
			return errors.New("the log is full")
		}
		l.okAppends--
	}
	return l.rcLog.Append(ctx, id, e)
}

func (l *flakyLog) Load(ctx context.Context, id string) ([]run.Event, error) {
	if l.loadErr != nil {
		return nil, l.loadErr
	}
	return l.rcLog.Load(ctx, id)
}

func flakyEnv(t *testing.T) (*rcEnv, *flakyLog) {
	t.Helper()
	e := rcSetup(t, "")
	fl := &flakyLog{rcLog: e.log}
	e.app.Tracker = tracker.New(fl, e.ptr, rcClock{})
	e.mustDo(t, "run", "start", "--title", "x")
	return e, fl
}

type failingTickets struct{}

func (failingTickets) Fetch(context.Context, string, string, string) (ticket.Ticket, error) {
	return ticket.Ticket{}, errors.New("the source is down")
}

type brokenReader struct{}

func (brokenReader) Read([]byte) (int, error) { return 0, errors.New("stdin is closed") }

func TestTicketFetchFailures(t *testing.T) {
	t.Run("a flag that does not exist", func(t *testing.T) {
		e := rcSetup(t, "")
		if code := e.do("ticket", "fetch", "--nope"); code != 2 {
			t.Fatalf("exit %d", code)
		}
	})
	t.Run("two refs", func(t *testing.T) {
		e := rcSetup(t, "")
		if code := e.do("ticket", "fetch", "1", "2"); code != 2 || !strings.Contains(e.err.String(), "usage") {
			t.Fatalf("exit %d %q", code, e.err)
		}
	})
	t.Run("no subcommand", func(t *testing.T) {
		e := rcSetup(t, "")
		if code := e.do("ticket"); code != 2 || !strings.Contains(e.err.String(), "usage") {
			t.Fatalf("exit %d %q", code, e.err)
		}
	})
	t.Run("stdin cannot be read", func(t *testing.T) {
		e := rcSetup(t, "")
		e.app.In = brokenReader{}
		if code := e.do("ticket", "fetch", "--source", "text", "--body-file", "-"); code != 1 || !strings.Contains(e.err.String(), "read stdin: stdin is closed") {
			t.Fatalf("exit %d %q", code, e.err)
		}
	})
	t.Run("the body file is not there", func(t *testing.T) {
		e := rcSetup(t, "")
		missing := filepath.Join(t.TempDir(), "none.md")
		if code := e.do("ticket", "fetch", "--source", "text", "--body-file", missing); code != 1 || !strings.Contains(e.err.String(), "loops ticket:") || e.out.Len() != 0 {
			t.Fatalf("exit %d %q %q", code, e.err, e.out)
		}
	})
	t.Run("the source fails", func(t *testing.T) {
		e := rcSetup(t, "")
		e.app.Tickets = failingTickets{}
		if code := e.do("ticket", "fetch", "5"); code != 1 || !strings.Contains(e.err.String(), "the source is down") || e.out.Len() != 0 {
			t.Fatalf("exit %d %q %q", code, e.err, e.out)
		}
	})
	t.Run("ticket.md cannot be written", func(t *testing.T) {
		e := rcSetup(t, "")
		e.mustDo(t, "run", "start", "--title", "x")
		if err := os.MkdirAll(e.runPath("ticket.md"), 0o755); err != nil {
			t.Fatal(err)
		}
		e.tickets.t = ticket.Ticket{Source: ticket.SourceText, Title: "T", Body: "B"}
		if code := e.do("ticket", "fetch", "--source", "text", "--body-file", "-"); code != 1 || !strings.Contains(e.err.String(), "write ticket.md") || e.out.Len() != 0 {
			t.Fatalf("exit %d %q %q", code, e.err, e.out)
		}
	})
	t.Run("the advisory mark cannot be recorded", func(t *testing.T) {
		e, fl := flakyEnv(t)
		e.tickets.t = ticket.Ticket{Source: ticket.SourceAdvisory, Ref: advID, Title: "T", Body: "B"}
		fl.armed, fl.okAppends = true, 1
		if code := e.do("ticket", "fetch", advURL); code != 1 || !strings.Contains(e.err.String(), "the log is full") || e.out.Len() != 0 {
			t.Fatalf("exit %d %q %q", code, e.err, e.out)
		}
	})
}

func TestRunIngestFailures(t *testing.T) {
	t.Run("a flag that does not exist", func(t *testing.T) {
		e := rcSetup(t, "")
		if code := e.do("run", "ingest", "--nope", "x.md"); code != 2 {
			t.Fatalf("exit %d", code)
		}
	})
	t.Run("the file is not there", func(t *testing.T) {
		e, _ := flakyEnv(t)
		n := len(e.events())
		if code := e.do("run", "ingest", filepath.Join(t.TempDir(), "none.md")); code != 1 || !strings.Contains(e.err.String(), "loops run ingest:") {
			t.Fatalf("exit %d %q", code, e.err)
		}
		e.noNewEvent(t, n)
	})
	t.Run("the events cannot be read", func(t *testing.T) {
		e, fl := flakyEnv(t)
		f := writeQA(t, "W1-domain.r1.md", ingestLane)
		fl.loadErr = errors.New("the log is gone")
		n := len(e.events())
		if code := e.do("run", "ingest", f); code != 1 || !strings.Contains(e.err.String(), "the log is gone") {
			t.Fatalf("exit %d %q", code, e.err)
		}
		fl.loadErr = nil
		e.noNewEvent(t, n)
	})
	t.Run("a verdict cannot be recorded", func(t *testing.T) {
		e, fl := flakyEnv(t)
		f := writeQA(t, "W1-domain.r1.md", ingestLane)
		fl.armed = true
		n := len(e.events())
		if code := e.do("run", "ingest", f); code != 1 || !strings.Contains(e.err.String(), "the log is full") {
			t.Fatalf("exit %d %q", code, e.err)
		}
		e.noNewEvent(t, n)
	})
	t.Run("a loop-back cannot be recorded", func(t *testing.T) {
		e, fl := flakyEnv(t)
		f := writeQA(t, "W1-domain.r1.md", ingestLane)
		fl.armed, fl.okAppends = true, 7
		if code := e.do("run", "ingest", f); code != 1 || !strings.Contains(e.err.String(), "the log is full") {
			t.Fatalf("exit %d %q", code, e.err)
		}
		if got := len(eventsOf(e, run.KindVerdict)); got != 7 {
			t.Fatalf("%d verdicts recorded before the failure", got)
		}
		if got := len(eventsOf(e, run.KindLoopBack)); got != 0 {
			t.Fatalf("%d loop-backs recorded", got)
		}
	})
}

func TestRunIngestAttackNamedFileInRefusedCloneIsRefused(t *testing.T) {
	e, co := markerEnv(t)
	e.mark(t)
	e.app.Root = e.log.dir
	co.err = errors.New("the clone is not accepted")
	f := writeQA(t, "attack.r1.md", attackFile(1, false))
	n := len(e.events())
	if code := e.do("run", "ingest", f); code != 2 {
		t.Fatalf("exit %d %q", code, e.err)
	}
	e.noNewEvent(t, n)
}
