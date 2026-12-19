package cli

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arxdsilva/ai-loops/internal/application/ticket"
)

type countingTickets struct {
	calls  int
	source string
}

func (c *countingTickets) Fetch(_ context.Context, source, ref, body string) (ticket.Ticket, error) {
	c.calls++
	c.source = source
	return ticket.Ticket{Source: source, Ref: ref, Title: "T", Body: body}, nil
}

func TestTicketFetchRefusedInAdvisoryLane(t *testing.T) {
	laneEnv := func(k string) string {
		if k == "LOOPS_ADVISORY_LANE" {
			return "1"
		}
		return ""
	}
	for _, args := range [][]string{
		{"ticket", "fetch", "42"},
		{"ticket", "fetch", "o/r#7"},
		{"ticket", "fetch", "https://github.com/o/r/issues/3"},
		{"ticket", "fetch", "--source", "github", "5"},
		{"ticket", "fetch", "--source", "gitlab", "5"},
		{"ticket", "fetch", "https://gitlab.com/o/r/-/issues/3"},
		{"ticket", "fetch", "--source", "github"},
		{"ticket", "fetch", "--source", "GitHub", "5"},
		{"ticket", "fetch", "--source", "GITLAB", "5"},
	} {
		tk := &countingTickets{}
		var out, errw bytes.Buffer
		a := &App{Tickets: tk, Tracker: noRunDir{}, Out: &out, Err: &errw, Getenv: laneEnv}
		if code := a.Run(context.Background(), args); code != 1 {
			t.Errorf("%v exit %d, want 1", args, code)
		}
		if tk.calls != 0 || out.Len() != 0 {
			t.Errorf("%v fetched or printed (calls %d)", args, tk.calls)
		}
		if !strings.Contains(errw.String(), "advisory lane") || !strings.Contains(errw.String(), "--source text --body-file") {
			t.Errorf("%v: the refusal says why and what to do instead: %q", args, errw.String())
		}
	}

	body := filepath.Join(t.TempDir(), "ticket.md")
	if err := os.WriteFile(body, []byte("the ticket"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"ticket", "fetch", "--source", "text", "--body-file", body},
		{"ticket", "fetch", "--body-file", body},
		{"ticket", "fetch", "--source", "jira", "ABC-1", "--body-file", body},
	} {
		tk := &countingTickets{}
		var out, errw bytes.Buffer
		a := &App{Tickets: tk, Tracker: noRunDir{}, Out: &out, Err: &errw, Getenv: laneEnv}
		if code := a.Run(context.Background(), args); code != 0 || tk.calls != 1 || !strings.Contains(out.String(), "the ticket") {
			t.Errorf("%v: exit %d calls %d out %q err %q", args, code, tk.calls, out.String(), errw.String())
		}
	}

	tk := &countingTickets{}
	var out, errw bytes.Buffer
	a := &App{Tickets: tk, Tracker: noRunDir{}, Out: &out, Err: &errw, Getenv: func(string) string { return "" }}
	if code := a.Run(context.Background(), []string{"ticket", "fetch", "--source", "github", "5"}); code != 0 || tk.calls != 1 || tk.source != "github" {
		t.Fatalf("without the marker a forge ticket is fetched as before: %d %d", code, tk.calls)
	}
}

type noRunDir struct{ Tracker }

func (noRunDir) Dir(context.Context, string) (string, error) { return "", os.ErrNotExist }
