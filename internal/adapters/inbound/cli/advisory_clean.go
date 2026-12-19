package cli

import (
	"context"
	"io"
	"strings"

	"github.com/arxdsilva/ai-loops/internal/domain/backlog"
	"github.com/arxdsilva/ai-loops/internal/domain/run"
)

// Advisory mode prints what strangers (advisories) and lanes (notes, file
// names, findings) wrote, and an older state file holds it as it came. So the
// commands clean all they print, whoever cleaned it before
// (specs/BACKLOG-ADVISORY.md §7).

// lineWriter takes each Write as one line of output, the way fmt's Fprint
// functions send it: a line break inside it came with the text, and becomes a
// space.
type lineWriter struct{ w io.Writer }

func (l lineWriter) Write(p []byte) (int, error) {
	line, ended := strings.CutSuffix(string(p), "\n")
	line = backlog.CleanLine(line)
	if ended {
		line += "\n"
	}
	return written(l.w, line, len(p))
}

// jsonWriter takes a JSON document and keeps it one. Its encoder has escaped
// the C0 controls and the line breaks inside strings, all but U+0085, and
// leaves C1 controls and format characters raw: those are dropped.
type jsonWriter struct{ w io.Writer }

func (j jsonWriter) Write(p []byte) (int, error) {
	doc := strings.ReplaceAll(string(p), "\u0085", `\u0085`)
	return written(j.w, backlog.CleanText(doc), len(p))
}

// lines is where a command prints its text.
func (a *App) lines() io.Writer { return lineWriter{a.Out} }

// written writes s for a caller that passed n bytes.
func written(w io.Writer, s string, n int) (int, error) {
	if _, err := io.WriteString(w, s); err != nil {
		return 0, err
	}
	return n, nil
}

// cleanError is an error whose text is one clean line.
type cleanError struct{ err error }

func (e cleanError) Error() string { return backlog.CleanLine(e.err.Error()) }
func (e cleanError) Unwrap() error { return e.err }

func (a *App) failClean(cmd string, err error) int { return a.fail(cmd, cleanError{err}) }

func (a *App) printCleanJSON(v any) int {
	b := *a
	b.Out = jsonWriter{a.Out}
	return b.printJSON(v)
}

// cleanBoard gives watch a board whose texts are clean. watch itself writes
// escape sequences (colour, clear), so its output cannot be cleaned instead.
type cleanBoard struct{ BacklogBoard }

func (c cleanBoard) Board(ctx context.Context) (backlog.Board, error) {
	b, err := c.BacklogBoard.Board(ctx)
	if err != nil {
		return b, cleanError{err}
	}
	clean(&b.Settings.Repo, &b.Settings.Base, &b.Settings.Human)
	b.Next, b.Recent = cleanItems(b.Next), cleanItems(b.Recent)
	running := make([]backlog.LaneView, len(b.Running))
	for i, l := range b.Running {
		l.Item = cleanItem(l.Item)
		clean(&l.Log)
		if l.Run != nil {
			p := *l.Run
			clean(&p.Outcome, &p.PR, &p.Last)
			p.Phase = run.Phase(backlog.CleanLine(string(p.Phase)))
			l.Run = &p
		}
		running[i] = l
	}
	b.Running = running
	return b, nil
}

func clean(fields ...*string) {
	for _, f := range fields {
		*f = backlog.CleanLine(*f)
	}
}

func cleanItems(items []backlog.Item) []backlog.Item {
	out := make([]backlog.Item, len(items))
	for i, it := range items {
		out[i] = cleanItem(it)
	}
	return out
}

func cleanItem(it backlog.Item) backlog.Item {
	clean(&it.Title, &it.Note, &it.PR, &it.Worktree)
	it.Status = backlog.Status(backlog.CleanLine(string(it.Status)))
	return it
}
