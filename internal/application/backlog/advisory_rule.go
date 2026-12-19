package backlog

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/arxdsilva/ai-loops/internal/domain/backlog"
	"github.com/arxdsilva/ai-loops/internal/domain/surface"
)

// Accept records the human's acceptance of residual rows of advisory n and
// settles its lane again, with every check repeated. It starts no agent and
// counts no attempt. A refusal leaves the state as it was. The acceptance and
// the running status are saved in one step, so the next sync finishes an
// accept that was stopped after it.
func (s *AdvisoryService) Accept(ctx context.Context, n int, rows []string, note string) (res LaneResult, err error) {
	defer hide(&err)
	if err = s.guard(ctx); err != nil {
		return res, err
	}
	if note = strings.TrimSpace(backlog.CleanLine(note)); note == "" {
		return res, errors.New("say why with a note: an accepted residual is a hole that stays open")
	}
	if rows = rowIDs(rows); len(rows) == 0 {
		return res, errors.New("name at least one residual row to accept")
	}
	if _, err = s.load(ctx); err != nil {
		return res, err
	}
	// As in a ruling, the lane lock makes this process the lane's only owner.
	// The state is read again under it.
	lease, err := s.store.HoldLane(n)
	if err != nil {
		return res, fmt.Errorf("%s has a live lane or is being handed off by another loops process; try again: %w", s.src.name(n), err)
	}
	defer lease.Release()
	st, err := s.load(ctx)
	if err != nil {
		return res, err
	}
	seen, err := s.acceptable(&st, n)
	if err != nil {
		return res, err
	}
	lane, given, err := s.acceptances(ctx, *seen, rows, note)
	if err != nil {
		return res, fmt.Errorf("%s: %w", s.src.name(n), err)
	}
	var it backlog.Item
	err = s.store.Update(ctx, func(now *backlog.State) error {
		cur, ok := now.Item(n)
		if !ok || cur.Status != seen.Status || cur.Lanes != seen.Lanes || cur.Worktree != seen.Worktree ||
			cur.Advisory.HandedHead != seen.Advisory.HandedHead || cur.Advisory.HandedMap != seen.Advisory.HandedMap || cur.Advisory.HandedPRBody != seen.Advisory.HandedPRBody {
			return fmt.Errorf("%s changed meanwhile; look at it again", s.src.name(n))
		}
		cur.Advisory.Accepted = append(slices.DeleteFunc(cur.Advisory.Accepted, func(a backlog.Acceptance) bool { return slices.Contains(rows, a.Row) }), given...)
		it, err = now.Set(n, backlog.Running, "", true, s.clock.Now())
		return err
	})
	if err != nil {
		return res, err
	}
	return s.settle(ctx, st.Settings, it, lane, "")
}

// rowIDs are the row ids given, without blanks and repeats.
func rowIDs(rows []string) []string {
	var out []string
	for _, r := range rows {
		if r = strings.TrimSpace(r); r != "" && !slices.Contains(out, r) {
			out = append(out, r)
		}
	}
	return out
}

// acceptable is advisory n when its lane ended with the human in a way that an
// acceptance can finish.
func (s *AdvisoryService) acceptable(st *backlog.State, n int) (*backlog.Item, error) {
	name := s.src.name(n)
	it, ok := st.Item(n)
	switch {
	case !ok || it.Advisory == nil:
		return nil, fmt.Errorf("%s is not in the backlog", name)
	case it.Status != backlog.Human:
		return nil, fmt.Errorf("%s is %s: only a lane handed to the human has rows to accept", name, it.Status)
	case len(it.Advisory.Review) > 0:
		return nil, fmt.Errorf("%s had a review lane, which publishes nothing: merge, improve or close the reporter's pull request", name)
	}
	return it, nil
}

// acceptances checks the clone and the rows as they are now, and returns the
// lane's run with an acceptance of each row, bound to this lane and to what the
// row says.
func (s *AdvisoryService) acceptances(ctx context.Context, it backlog.Item, rows []string, note string) (backlog.LaneRun, []backlog.Acceptance, error) {
	lane, err := s.leftBehind(it)
	if err != nil {
		return lane, nil, fmt.Errorf("read its lane: %w", err)
	}
	m, err := readMap(lane)
	if err != nil {
		return lane, nil, err
	}
	work, err := s.repo.Work(ctx, it.Worktree, it.Advisory.Pub.Base, it.Advisory.Pub.Branch)
	if err = sinceHandOver(it, lane, work, err); err != nil {
		return lane, nil, err
	}
	out := make([]backlog.Acceptance, 0, len(rows))
	for _, id := range rows {
		r, ok := m.Row(id)
		if !ok || r.State != surface.StateResidual {
			return lane, nil, fmt.Errorf("%s is not a residual row of its surface map", id)
		}
		out = append(out, backlog.Acceptance{Row: id, Text: backlog.ResidualText(r), Note: note, Lane: it.Lanes, At: s.clock.Now()})
	}
	return lane, out, nil
}

// missing stands in for a required dependency that was not given.
type missing struct{}

func (missing) err(name string) error {
	return fmt.Errorf("the advisory service was built without %s: refused", name)
}

func (m missing) OpenPulls(context.Context, backlog.Fork) ([]backlog.ForkPull, error) {
	return nil, m.err("Pulls")
}

func (m missing) FileAt(context.Context, string, string, string) (string, bool, error) {
	return "", false, m.err("Commits")
}

func (m missing) Has(context.Context, string, string) (bool, error) { return false, m.err("Commits") }

func (m missing) PutReview(string, string) error { return m.err("Notes") }

func (m missing) Place(string, string) (string, error) { return "", m.err("Direct") }

func (m missing) Base(context.Context, string, string) (string, error) { return "", m.err("Direct") }

// required replaces every nil dependency that a check relies on by one that
// fails.
func (d AdvisoryDeps) required() AdvisoryDeps {
	if d.Pulls == nil {
		d.Pulls = missing{}
	}
	if d.Commits == nil {
		d.Commits = missing{}
	}
	if d.Notes == nil {
		d.Notes = missing{}
	}
	if d.Direct == nil {
		d.Direct = missing{}
	}
	return d
}
