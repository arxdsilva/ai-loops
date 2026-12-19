package backlog

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"github.com/arxdsilva/ai-loops/internal/domain/backlog"
)

// NextShown is how many queued items Status lists.
const NextShown = 5

// maxBody caps a finding's detail file in the finding's body.
const maxBody = 20000

// ErrOtherSource means the state belongs to the other kind of backlog: an
// issue backlog and an advisory backlog are never mixed (BACKLOG-ADVISORY §1).
var ErrOtherSource = errors.New("this state belongs to another backlog source")

// source is how one kind of backlog names and describes its items.
type source struct {
	advisories bool
	items      string           // what the queue holds, in the plural
	listed     string           // what a sync counted
	name       func(int) string // an item in a message
	ref        func(int) string // an item in a report
	lane       func(n, lane int) string
	noState    error
}

// core is what every backlog source shares: the state, the lanes' processes
// and the supervisor loop. It knows no forge and makes no checkout.
type core struct {
	store Store
	agent Agent
	lanes Lanes
	clock Clock
	src   source
	// Warn receives best-effort failures (a label the forge refused, a
	// worktree git kept); nil drops them.
	Warn func(format string, args ...any)
}

func (c *core) warn(format string, args ...any) {
	switch {
	case c.Warn == nil:
	case c.src.advisories:
		c.Warn("%s", withhold(fmt.Sprintf(format, args...)))
	default:
		c.Warn(format, args...)
	}
}

func (c *core) checkSource(set backlog.Settings) error {
	switch {
	case c.src.advisories && set.Advisories == nil:
		return fmt.Errorf("%w: it is an issue backlog (use loops backlog without --source advisories)", ErrOtherSource)
	case !c.src.advisories && set.Advisories != nil:
		return fmt.Errorf("%w: it is an advisory backlog (use loops backlog --source advisories)", ErrOtherSource)
	}
	return nil
}

func (c *core) load(ctx context.Context) (backlog.State, error) {
	if !c.store.Exists() {
		return backlog.State{}, c.src.noState
	}
	st, err := c.store.Load(ctx)
	if err != nil {
		return st, err
	}
	return st, c.checkSource(st.Settings)
}

// fitMachine keeps lanes × agents per lane within the machine's cap
// (BACKLOG §7): it lowers a lane count the user did not give, and refuses
// one they did. One lane always fits. A later init that changes neither
// keeps them: the cap is probed under the load of running lanes.
func (c *core) fitMachine(set, in backlog.Settings, machineCap int, first bool) (backlog.Settings, error) {
	given := in.Lanes != 0 || in.MaxAgents != 0
	if (!first && !given) || machineCap <= 0 || set.Lanes <= 1 || set.Lanes*set.MaxAgents <= machineCap {
		return set, nil
	}
	if given {
		return set, fmt.Errorf("%d lanes × %d agents = %d agents, over this machine's cap of %d (loops hw): lower --lanes or --max-agents",
			set.Lanes, set.MaxAgents, set.Lanes*set.MaxAgents, machineCap)
	}
	lanes := max(1, machineCap/set.MaxAgents)
	c.warn("lanes lowered from %d to %d: %d agents each fit this machine's cap of %d (loops hw)", set.Lanes, lanes, set.MaxAgents, machineCap)
	set.Lanes = lanes
	return set, nil
}

// splitAgents sets the agents per lane a user did not give: the machine's cap
// shared between the lanes.
func splitAgents(set, cur, in backlog.Settings, machineCap int) backlog.Settings {
	if in.MaxAgents == 0 && (cur.MaxAgents == 0 || in.Lanes != 0) {
		set.MaxAgents = backlog.LaneAgents(machineCap, cmp.Or(set.Lanes, backlog.DefaultLanes))
	}
	return set
}

// claim marks item n (0 = the next queued) running under the state lock and
// takes its lane lock. admit runs first, under the same lock, and may refuse.
// It returns the settings the claim was made under.
func (c *core) claim(ctx context.Context, n int, admit func(*backlog.State) error) (set backlog.Settings, it backlog.Item, lease Lease, err error) {
	err = c.store.Update(ctx, func(st *backlog.State) error {
		if err := admit(st); err != nil {
			return err
		}
		set = st.Settings
		var err error
		if it, err = st.Claim(n, func(n, lane int) string { return filepath.Join(set.Worktrees, c.src.lane(n, lane)) }, c.clock.Now()); err != nil {
			return err
		}
		lease, err = c.store.HoldLane(it.Number)
		return err
	})
	if err != nil && lease != nil {
		// The claim was not saved: give back the lane lock taken before the
		// save failed.
		lease.Release()
		lease = nil
	}
	return set, it, lease, err
}

// runAgent runs the lane's agent until it ends, the lane's timeout passes or
// ctx ends. It returns why the agent failed ("" when it exited cleanly).
func (c *core) runAgent(ctx context.Context, set backlog.Settings, it backlog.Item, prompt string, lease Lease) string {
	runCtx, cancel := context.WithTimeout(ctx, set.TimeoutDuration())
	defer cancel()
	err := c.agent.Run(runCtx, it.Worktree, prompt, c.store.LogPath(it.Number), set, lease)
	switch {
	case err == nil:
		return ""
	case ctx.Err() != nil:
		return "lane stopped: " + ctx.Err().Error()
	case runCtx.Err() != nil:
		return "agent stopped after the " + set.Timeout + " timeout"
	}
	return "agent: " + err.Error()
}

// sameLane returns seen's item while it is still that running lane: another
// process may have finished it and a new lane started meanwhile.
func sameLane(st *backlog.State, seen backlog.Item) (*backlog.Item, bool) {
	it, ok := st.Item(seen.Number)
	return it, ok && it.Status == backlog.Running && it.Lanes == seen.Lanes && it.Worktree == seen.Worktree
}

// takeDead takes over seen, a running lane whose process is gone: it takes
// the lane lock, so one sync owns it, reads the item again under it, and
// reads the lane's run. A nil lease means there is nothing to recover: the
// lane is alive again, another process recorded it, or its run cannot be
// read, which leaves it running for the next sync to read again.
func (c *core) takeDead(ctx context.Context, seen backlog.Item) (it backlog.Item, lane backlog.LaneRun, lease Lease, err error) {
	held, err := c.store.HoldLane(seen.Number)
	if err != nil {
		return it, lane, nil, nil // alive again, or another sync is recovering it
	}
	defer func() {
		if lease == nil {
			held.Release()
		}
	}()
	st, err := c.store.Load(ctx)
	if err != nil {
		return it, lane, nil, err
	}
	cur, ok := sameLane(&st, seen)
	if !ok {
		return it, lane, nil, nil
	}
	if lane, err = c.lanes.Latest(seen.Worktree); err != nil {
		c.warn("%s: lane run not readable, left running for the next sync: %v", c.src.name(seen.Number), err)
		return it, lane, nil, nil
	}
	return *cur, lane, held, nil
}

// pending turns a lane's findings into pending findings (BACKLOG §5), to be
// saved with the lane's outcome so a failure or a crash before they are filed
// never loses one. result is where the lane's work is ("" = no PR).
func (c *core) pending(n int, result string, lane backlog.LaneRun) []backlog.Pending {
	found := lane.Findings()
	if len(found) == 0 {
		return nil
	}
	if result == "" {
		result = "no PR"
	}
	ps := make([]backlog.Pending, 0, len(found))
	for _, f := range found {
		body := fmt.Sprintf("Found by a loops backlog lane while working %s (%s).\n", c.src.ref(n), result)
		if f.Ref != "" {
			if text, ok := c.lanes.ReadRef(lane.Dir, f.Ref); ok {
				body += "\n" + truncate(text, maxBody) + "\n"
			}
		}
		ps = append(ps, backlog.Pending{Title: f.Title, Body: body, From: n})
	}
	return ps
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "\n\n…(truncated)"
}

// rule records the supervisor's ruling on item n. A ruling and what follows
// it have one owner, the item's lane lock: a live lane, a hand-off or another
// ruling holding it refuses this one. The caller releases the lease, which is
// nil on an error.
func (c *core) rule(ctx context.Context, n int, status backlog.Status, note string, force bool) (set backlog.Settings, it backlog.Item, lease Lease, err error) {
	st, err := c.load(ctx)
	if err != nil {
		return set, it, nil, err
	}
	if status == backlog.Running {
		return set, it, nil, errors.New("only a lane sets running (loops backlog work)")
	}
	err = c.store.Update(ctx, func(st *backlog.State) error {
		cur, ok := st.Item(n)
		if !ok {
			return fmt.Errorf("%s is not in the backlog", c.src.name(n))
		}
		var err error
		if lease, err = c.store.HoldLane(n); err != nil {
			if cur.Status == backlog.Running {
				return fmt.Errorf("%s has a live lane (or a process its agent started); wait for it to end: %w", c.src.name(n), err)
			}
			return fmt.Errorf("%s is being handed off by another loops process; try again: %w", c.src.name(n), err)
		}
		it, err = st.Set(n, status, note, force, c.clock.Now())
		return err
	})
	if err != nil && lease != nil {
		lease.Release()
		lease = nil
	}
	return st.Settings, it, lease, err
}

// Report is `loops backlog status`.
type Report struct {
	Settings backlog.Settings
	Synced   string
	Counts   map[backlog.Status]int
	Running  []RunningLane
	Next     []backlog.Item // the first queued items, in lane order
	Findings int
}

// RunningLane is one lane in flight.
type RunningLane struct {
	Item  backlog.Item
	Phase string // its live run's phase ("" = no run yet)
	Log   string
	Alive bool // its process still holds the lane lock
}

// Status reads the state and the live lanes. It writes nothing.
func (c *core) Status(ctx context.Context) (Report, error) {
	st, err := c.load(ctx)
	if err != nil {
		return Report{}, err
	}
	r := Report{Settings: st.Settings, Counts: map[backlog.Status]int{}, Findings: len(st.Findings)}
	if !st.Synced.IsZero() {
		r.Synced = st.Synced.Format("2006-01-02 15:04 MST")
	}
	for _, it := range st.Items {
		r.Counts[it.Status]++
		if it.Status == backlog.Running {
			r.Running = append(r.Running, RunningLane{Item: it, Phase: c.lanes.Phase(it.Worktree),
				Log: c.store.LogPath(it.Number), Alive: c.store.LaneHeld(it.Number)})
		}
	}
	q := st.Queue()
	r.Next = q[:min(len(q), NextShown)]
	return r, nil
}

// Board is the live view `loops backlog watch` draws (BACKLOG §8): the
// state plus each running lane's liveness and run. Like Status, it takes no
// lock, writes nothing and never calls the forge, so it is cheap to redraw.
func (c *core) Board(ctx context.Context) (backlog.Board, error) {
	st, err := c.load(ctx)
	if err != nil {
		return backlog.Board{}, err
	}
	var running []backlog.LaneView
	for _, it := range st.Items {
		if it.Status != backlog.Running {
			continue
		}
		lv := backlog.LaneView{Item: it, Alive: c.store.LaneHeld(it.Number), Log: c.store.LogPath(it.Number)}
		if rs, ok := c.lanes.Run(it.Worktree); ok {
			p := backlog.NewProgress(rs)
			lv.Run = &p
		}
		running = append(running, lv)
	}
	return backlog.NewBoard(st, running), nil
}

// checkouts is how a source finds and removes its lanes' directories.
type checkouts struct {
	exists func(dir string) bool
	remove func(ctx context.Context, it backlog.Item, dir string) error
}

// clean removes the directories of finished lanes: every earlier lane of an
// item, and the last one of done and skipped items (plus failed and human
// with all). It returns the directories removed (or, with dryRun, that would
// be).
func (c *core) clean(ctx context.Context, all, dryRun bool, dirs checkouts) ([]string, error) {
	st, err := c.load(ctx)
	if err != nil {
		return nil, err
	}
	finished := []backlog.Status{backlog.Done, backlog.Skipped}
	if all {
		finished = append(finished, backlog.Failed, backlog.Human)
	}
	var removed []string
	for _, it := range st.Items {
		lanes := slices.Clone(it.Past)
		if it.Status != backlog.Running && it.Status != backlog.Queued && slices.Contains(finished, it.Status) {
			lanes = append(lanes, it.Worktree)
		}
		for _, d := range lanes {
			if d == "" || !dirs.exists(d) {
				continue
			}
			if !dryRun {
				if err := dirs.remove(ctx, it, d); err != nil {
					c.warn("keep %s: %v", d, err)
					continue
				}
			}
			removed = append(removed, d)
		}
	}
	if dryRun || len(removed) == 0 {
		return removed, nil
	}
	return removed, c.store.Update(ctx, func(st *backlog.State) error {
		for i := range st.Items {
			it := &st.Items[i]
			if slices.Contains(removed, it.Worktree) {
				it.Worktree = ""
			}
			it.Past = slices.DeleteFunc(it.Past, func(d string) bool { return slices.Contains(removed, d) })
		}
		return nil
	})
}
