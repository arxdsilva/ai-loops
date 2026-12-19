package backlog

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/arxdsilva/ai-loops/internal/domain/backlog"
)

// RunInput is `loops backlog run`.
type RunInput struct {
	Max int       // lanes to start in all (0 = until the queue is empty)
	Out io.Writer // one line per lane start and end
	// Wait, when positive, keeps the loop watching: at the open-PR cap, or
	// with nothing queued, it syncs again after Wait instead of stopping.
	Wait time.Duration
}

// RunSummary is what the loop did.
type RunSummary struct {
	Started, Done, Retried, Human, Errors, Findings int
	// Gated is true when the loop stopped at the open-PR cap with issues
	// still queued; Gate is the cap it hit.
	Gated bool
	Gate  backlog.Gate
}

type laneDone struct {
	res LaneResult
	err error
}

// Run is the supervisor without an agent (BACKLOG §8): sync, keep the
// configured lanes busy until the queue is empty (or Max lanes started),
// then sync once more and stop when nothing new was queued. Failures follow
// the lane's own policy (BACKLOG §3 step 6). At the open-PR cap it stops.
// With Wait it keeps watching instead: at the cap or with nothing queued it
// syncs again after Wait, until Max lanes started or ctx ends. ctx ends it:
// running lanes are stopped and recorded as failed attempts.
func (s *Service) Run(ctx context.Context, in RunInput) (RunSummary, error) {
	return s.run(ctx, in, func(ctx context.Context) (int, int, error) {
		res, err := s.Sync(ctx)
		return res.Open, res.Queued, err
	}, s.Work)
}

// run is Run for any source: sync rebuilds the queue and returns how many
// items it listed and how many are queued, and work runs one lane on the next
// queued item.
func (c *core) run(ctx context.Context, in RunInput, sync func(context.Context) (listed, queued int, err error), work func(context.Context, int) (LaneResult, error)) (RunSummary, error) {
	out := in.Out
	if out == nil {
		out = io.Discard
	}
	var sum RunSummary
	for {
		listed, queued, err := sync(ctx)
		if err != nil {
			return sum, err
		}
		fmt.Fprintf(out, "sync: %d %s, %d queued\n", listed, c.src.listed, queued)
		if (in.Max > 0 && sum.Started >= in.Max) || ctx.Err() != nil {
			return sum, ctx.Err()
		}
		if queued == 0 {
			if in.Wait <= 0 {
				return sum, nil
			}
			fmt.Fprintf(out, "idle: nothing queued; checking again in %s\n", in.Wait)
			if err := c.clock.Sleep(ctx, in.Wait); err != nil {
				return sum, err
			}
			continue
		}
		sum.Gated = false
		d, err := c.drain(ctx, in.Max, out, &sum, work)
		if err != nil {
			return sum, err
		}
		switch {
		case ctx.Err() != nil:
			return sum, ctx.Err()
		case sum.Gated && d.ran == 0:
			if in.Wait <= 0 {
				fmt.Fprintf(out, "paused: %d of %d lane PRs open (--max-prs); merge or close some, then run again\n", sum.Gate.Open, sum.Gate.Cap)
				return sum, nil
			}
			fmt.Fprintf(out, "paused: %d of %d lane PRs open (--max-prs); checking again in %s\n", sum.Gate.Open, sum.Gate.Cap, in.Wait)
			if err := c.clock.Sleep(ctx, in.Wait); err != nil {
				return sum, err
			}
		case d.ran == 0 && d.failed > 0:
			return sum, errors.New(c.src.items + " are queued but no lane could start (see the errors above)")
		case d.ran == 0:
			// Another process claimed what the sync saw queued.
			if in.Wait <= 0 {
				return sum, nil
			}
			fmt.Fprintf(out, "idle: nothing left to claim; checking again in %s\n", in.Wait)
			if err := c.clock.Sleep(ctx, in.Wait); err != nil {
				return sum, err
			}
		}
	}
}

// drained is how one drain went: lanes that took an issue (a lane whose
// outcome could not be saved counts: it ran), and lanes that failed before
// claiming one. Neither with nothing gated means the queue ran out.
type drained struct{ ran, failed int }

// drain runs lanes until no item is left to claim or Max is reached.
func (c *core) drain(ctx context.Context, maxLanes int, out io.Writer, sum *RunSummary, work func(context.Context, int) (LaneResult, error)) (drained, error) {
	st, err := c.load(ctx)
	if err != nil {
		return drained{}, err
	}
	lanes := max(1, st.Settings.Lanes)
	done := make(chan laneDone)
	var res drained
	active, empty := 0, false
	for {
		for !empty && active < lanes && (maxLanes == 0 || sum.Started < maxLanes) && ctx.Err() == nil {
			active++
			sum.Started++
			go func() {
				res, err := work(ctx, 0)
				done <- laneDone{res: res, err: err}
			}()
		}
		if active == 0 {
			return res, nil
		}
		d := <-done
		active--
		switch {
		case d.err != nil:
			// Only a lane that took its issue counts against Max, and as run.
			if d.res.Claimed {
				res.ran++
			} else {
				sum.Started--
				res.failed++
			}
			sum.Errors++
			empty = true // do not spin on a lane that cannot start
			fmt.Fprintf(out, "lane error: %v\n", d.err)
		case d.res.Empty:
			sum.Started--
			empty = true
		case d.res.Gated:
			sum.Started--
			sum.Gated, sum.Gate = true, d.res.Gate
			empty = true
		default:
			res.ran++
			c.report(out, d.res, sum)
		}
	}
}

func (c *core) report(out io.Writer, r LaneResult, sum *RunSummary) {
	sum.Findings += len(r.Findings)
	name := c.src.ref(r.Item.Number)
	switch r.Status {
	case backlog.Done:
		sum.Done++
		fmt.Fprintf(out, "%s done: %s\n", name, r.Item.PR)
	case backlog.Queued:
		sum.Retried++
		fmt.Fprintf(out, "%s failed (attempt %d), queued again: %s\n", name, r.Item.Attempts, r.Reason)
	default:
		sum.Human++
		fmt.Fprintf(out, "%s handed to the human: %s\n", name, r.Reason)
	}
	for _, f := range r.Findings {
		switch {
		case c.src.advisories:
			fmt.Fprintf(out, "  finding kept private in %s\n", f.URL)
		case f.Duplicate:
			fmt.Fprintf(out, "  finding (already tracked): %s %s\n", f.Title, f.URL)
		default:
			fmt.Fprintf(out, "  finding filed: %s %s\n", f.Title, f.URL)
		}
	}
}
