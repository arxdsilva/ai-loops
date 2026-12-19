package backlog

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/arxdsilva/ai-loops/internal/domain/backlog"
)

// ErrNoState means `loops backlog init` has not run.
var ErrNoState = errors.New("no backlog here: run `loops backlog init --human <login>` first")

// Service runs the backlog use cases on the forge's issues.
type Service struct {
	core
	forge Forge
	prs   PullRequests
	wt    Worktrees
}

// New wires the service.
func New(store Store, forge Forge, prs PullRequests, wt Worktrees, agent Agent, lanes Lanes, clock Clock) *Service {
	return &Service{core: core{store: store, agent: agent, lanes: lanes, clock: clock, src: source{
		items: "issues", listed: "open",
		name:    func(n int) string { return fmt.Sprintf("issue %d", n) },
		ref:     func(n int) string { return fmt.Sprintf("#%d", n) },
		lane:    func(n, lane int) string { return fmt.Sprintf("issue-%d-%d", n, lane) },
		noState: ErrNoState,
	}}, forge: forge, prs: prs, wt: wt}
}

// InitInput is `loops backlog init`: zero fields keep the current setting
// (or take the default on a first init).
type InitInput struct {
	Settings   backlog.Settings
	AnyAuthor  bool   // --authors any: lift the author filter
	MachineCap int    // `loops hw`'s parallel agent cap, split between lanes
	Worktrees  string // default worktrees dir
}

// Init writes the settings, keeping the queue, and makes sure the forge has
// the backlog's labels.
func (s *Service) Init(ctx context.Context, in InitInput) (backlog.Settings, error) {
	var cur backlog.Settings
	if s.store.Exists() {
		st, err := s.load(ctx)
		if err != nil {
			return cur, err
		}
		cur = st.Settings
	}
	set := merge(cur, in.Settings)
	if in.AnyAuthor {
		set.Authors = nil
	}
	var err error
	if set.Repo == "" {
		if set.Repo, err = s.forge.Repo(ctx); err != nil {
			return set, fmt.Errorf("repo: %w (pass --repo owner/name)", err)
		}
	}
	if set.Base == "" {
		if set.Base, err = s.forge.DefaultBranch(ctx, set.Repo); err != nil {
			return set, fmt.Errorf("base branch: %w (pass --base)", err)
		}
	}
	if len(set.Authors) == 0 && !in.AnyAuthor && cur.Repo == "" {
		u, err := s.forge.User(ctx)
		if err != nil {
			return set, fmt.Errorf("forge user: %w (pass --authors a,b or --authors any)", err)
		}
		set.Authors = []string{u}
	}
	if set.Exclude == nil {
		set.Exclude = slices.Clone(backlog.DefaultExclude)
	}
	if set.Worktrees == "" {
		set.Worktrees = in.Worktrees
	}
	set = splitAgents(set, cur, in.Settings, in.MachineCap)
	if set, err = set.Normalize(); err != nil {
		return set, err
	}
	if set, err = s.fitMachine(set, in.Settings, in.MachineCap, cur.Repo == ""); err != nil {
		return set, err
	}
	for _, l := range [][2]string{
		{set.FindingLabel, "Found by a loops backlog lane; for a human to triage"},
		{set.HumanLabel, "A loops backlog lane could not finish it; a human decides"},
		{set.ClaimLabel, "A loops backlog lane is working on it"},
	} {
		if err := s.forge.EnsureLabel(ctx, set.Repo, l[0], l[1]); err != nil {
			s.warn("label %s: %v", l[0], err)
		}
	}
	err = s.store.Update(ctx, func(st *backlog.State) error {
		st.Version, st.Settings = backlog.Version, set
		return nil
	})
	return set, err
}

// merge returns cur with every non-zero field of next applied.
func merge(cur, next backlog.Settings) backlog.Settings {
	str := func(dst *string, v string) {
		if v != "" {
			*dst = v
		}
	}
	num := func(dst *int, v int) {
		if v != 0 {
			*dst = v
		}
	}
	list := func(dst *[]string, v []string) {
		if v != nil {
			*dst = v
		}
	}
	str(&cur.Repo, next.Repo)
	str(&cur.Human, next.Human)
	str(&cur.Base, next.Base)
	str(&cur.Timeout, next.Timeout)
	str(&cur.Agent, next.Agent)
	str(&cur.Budget, next.Budget)
	str(&cur.Worktrees, next.Worktrees)
	str(&cur.FindingLabel, next.FindingLabel)
	str(&cur.HumanLabel, next.HumanLabel)
	str(&cur.ClaimLabel, next.ClaimLabel)
	num(&cur.Lanes, next.Lanes)
	num(&cur.MaxAgents, next.MaxAgents)
	num(&cur.Attempts, next.Attempts)
	num(&cur.MaxPRs, next.MaxPRs)
	list(&cur.Labels, next.Labels)
	list(&cur.Exclude, next.Exclude)
	list(&cur.Authors, next.Authors)
	return cur
}

// Sync re-queues lanes whose process is gone, retries unconfirmed
// hand-offs, rebuilds the queue from the forge's open issues (BACKLOG §2),
// and files the findings still pending (BACKLOG §5).
func (s *Service) Sync(ctx context.Context) (backlog.SyncResult, error) {
	st, err := s.load(ctx)
	if err != nil {
		return backlog.SyncResult{}, err
	}
	set := st.Settings
	// Recover first: a dead lane's hand-off changes the issue's labels.
	handed, err := s.recover(ctx, set)
	if err != nil {
		return backlog.SyncResult{}, err
	}
	open, err := s.forge.OpenIssues(ctx, set.Repo)
	if err != nil {
		return backlog.SyncResult{}, err
	}
	since := s.clock.Now()
	var prs []string
	counted := false
	if set.PRCap() > 0 {
		if prs, err = s.prs.OpenPRs(ctx, set.Repo); err != nil {
			s.warn("open PRs not counted: %v", err)
		} else {
			counted = true
		}
	}
	var res backlog.SyncResult
	err = s.store.Update(ctx, func(st *backlog.State) error {
		res = st.Sync(open, s.clock.Now())
		if counted {
			res.Gate = st.Gate(prs, since)
		}
		return nil
	})
	if err != nil {
		return res, err
	}
	res.Handed = handed
	res.Filed = len(s.flush(ctx, set, 0))
	return res, nil
}

// recover finishes running lanes whose process died (no lane lock held),
// keeping their findings, then retries every hand-off the forge has not
// confirmed. It returns the hand-offs confirmed.
func (s *Service) recover(ctx context.Context, set backlog.Settings) (int, error) {
	st, err := s.store.Load(ctx)
	if err != nil {
		return 0, err
	}
	for _, n := range st.Stale(func(it backlog.Item) bool { return s.store.LaneHeld(it.Number) }) {
		it, _ := st.Item(n)
		if err := s.recoverLane(ctx, set, *it); err != nil {
			return 0, err
		}
	}
	if st, err = s.store.Load(ctx); err != nil {
		return 0, err
	}
	handed := 0
	for _, it := range st.Unconfirmed() {
		if s.retryHandoff(ctx, set, it.Number) {
			handed++
		}
	}
	return handed, nil
}

// recoverLane records the outcome of seen, a running lane whose process is
// gone (takeDead). The claim label goes while the issue is still running, so
// a lane that claims it once it is re-queued never loses its own label; the
// outcome and the lane's findings are saved together (BACKLOG §5).
func (s *Service) recoverLane(ctx context.Context, set backlog.Settings, seen backlog.Item) error {
	_, lane, lease, err := s.takeDead(ctx, seen)
	if err != nil || lease == nil {
		return err
	}
	defer lease.Release()
	s.edit(ctx, set, seen.Number, Edit{RemoveLabels: []string{set.ClaimLabel}})
	out := lane.Outcome("the lane process is gone")
	pending := s.pending(seen.Number, cmp.Or(out.PR, out.Opened), lane)
	return s.store.Update(ctx, func(st *backlog.State) error {
		if _, ok := sameLane(st, seen); !ok {
			return nil
		}
		if _, err := st.Finish(seen.Number, out, s.clock.Now()); err == nil {
			st.AddPending(pending...)
		}
		return nil
	})
}

// retryHandoff retries issue n's unconfirmed hand-off under its lane lock,
// so it has one owner: a live lane, a `loops backlog finish` or another
// sync handing it off holds the lock, and this sync leaves it to them. The
// item is read again under the lock, so a hand-off confirmed meanwhile is
// not repeated. It reports whether the hand-off was confirmed.
func (s *Service) retryHandoff(ctx context.Context, set backlog.Settings, n int) bool {
	lease, err := s.store.HoldLane(n)
	if err != nil {
		return false
	}
	defer lease.Release()
	st, err := s.store.Load(ctx)
	if err != nil {
		return false
	}
	it, ok := st.Item(n)
	if !ok || it.Status != backlog.Human || it.HandedOff {
		return false
	}
	return s.handoff(ctx, set, *it)
}

// Prompt is the lane agent's prompt (BACKLOG §4).
func Prompt(set backlog.Settings, n int) string {
	return fmt.Sprintf(`/loops:work %s#%d --max-agents %d

This is an unattended backlog lane (specs/BACKLOG.md §4). Nobody will answer: never ask the user, never wait for one.
- Skip step 0 (the update): the supervisor owns it.
- At step 6 record loops run ask none, whatever the config says. Every checkpoint is auto; decide every open point and record it.
- When loops run triage prints a "short: offer" line, do not ask and do not pass --short: keep the tier it chose (short mode runs only under config "short": "always").
- If the ticket cannot be worked without a human (missing information, a product decision, a contradiction, an unauthenticated connector), record loops run decide --topic needs-human --note "<what is missing>", then end with loops run end --outcome abandoned.
- Record every finding outside the charter the moment you find it: loops run event --kind note --name finding --note "<one-line title>" (details in a run-dir file passed as --ref), and list it under pr.md Open follow-ups. Never create or comment on issues yourself.
- Put the line "Backlog lane: yes" in every spawn prompt, the reflector's included: it records harness issues as findings instead of filing them.
- Open the PR; never merge it.
- Write repository files with the Edit and Write tools, not through Bash, so the run log records them; tell every agent you spawn the same.`,
		set.Repo, n, set.MaxAgents)
}
