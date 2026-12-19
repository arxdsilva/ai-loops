package backlog

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/arxdsilva/ai-loops/internal/domain/backlog"
	"github.com/arxdsilva/ai-loops/internal/domain/surface"
)

// tidyTimeout bounds the bookkeeping after a lane ends (state, labels,
// hand-off, findings), which runs even when the lane was stopped.
const tidyTimeout = 2 * time.Minute

// LaneResult is how `loops backlog work` ended.
type LaneResult struct {
	Item     backlog.Item   // the issue after the lane
	Status   backlog.Status // done, queued (retry) or human
	Reason   string         // why it did not open a PR
	Findings []Filed
	Empty    bool         // nothing was queued: no lane ran
	Gated    bool         // the open-PR cap was reached: no lane ran
	Gate     backlog.Gate // the cap at the claim
	// Claimed is true once a lane took the issue, even when an error follows
	// (an error without it means no lane started).
	Claimed bool
	// Residuals are the rows an advisory lane left for the human, and Related
	// the other advisories that share files or a weakness with its own. Both
	// are for the main checkout only, never for a lane's clone.
	Residuals []surface.Row     `json:",omitempty"`
	Related   []backlog.Related `json:",omitempty"`
}

var (
	// errGated stops a claim at the open-PR cap.
	errGated = errors.New("open-PR cap reached")
	// errNotPending means another process already filed a pending finding.
	errNotPending = errors.New("no longer pending")
	// errRelist restarts a claim whose settings turned the open-PR cap on
	// after the open PRs were (not) listed.
	errRelist = errors.New("the open-PR cap changed")
)

// claimTries bounds the claims restarted by errRelist.
const claimTries = 3

// Filed is one finding filed (or matched to an earlier one).
type Filed struct {
	Title     string
	URL       string
	Duplicate bool
}

// Work runs one lane end to end (BACKLOG §3): claim issue n (0 = the next
// one), add its worktree, run the agent, record the outcome, hand off or
// re-queue a failure, and file the lane's findings.
func (s *Service) Work(ctx context.Context, n int) (LaneResult, error) {
	set, it, gate, lease, err := s.claim(ctx, n)
	switch {
	case errors.Is(err, backlog.ErrEmpty):
		return LaneResult{Empty: true}, nil
	case errors.Is(err, errGated):
		return LaneResult{Gated: true, Gate: gate}, nil
	case err != nil:
		return LaneResult{}, err
	}
	held := true
	defer func() {
		if held {
			lease.Release()
		}
	}()
	s.edit(ctx, set, it.Number, Edit{AddLabels: []string{set.ClaimLabel}})

	agentErr, started := "", false
	if err := s.wt.Add(ctx, it.Worktree, set.Base); err != nil {
		agentErr = "worktree: " + err.Error()
	} else {
		started = true
		agentErr = s.runAgent(ctx, set, it, Prompt(set, it.Number), lease)
	}
	// Record the outcome and tidy the forge even when the lane was stopped.
	ctx, cancelTidy := context.WithTimeout(context.WithoutCancel(ctx), tidyTimeout)
	defer cancelTidy()
	// The lane's own worktree is fresh, so its newest run is this lane's.
	// A run that cannot be read is left running, not recorded without its
	// PR and findings: the next sync recovers it and reads it again.
	var lane backlog.LaneRun
	if started {
		if lane, err = s.lanes.Latest(it.Worktree); err != nil {
			return LaneResult{Claimed: true, Item: it}, fmt.Errorf("read the run of issue %d's lane (the next loops backlog sync records it): %w", it.Number, err)
		}
	}
	out := lane.Outcome(agentErr)
	if agentErr != "" && lane.Dir == "" {
		out = backlog.Outcome{Reason: agentErr}
	}
	// The claim label goes while the issue is still running, so a lane that
	// claims it again once it is re-queued never loses its own label.
	s.edit(ctx, set, it.Number, Edit{RemoveLabels: []string{set.ClaimLabel}})
	// The findings are saved with the outcome: no crash between the two can
	// lose them (BACKLOG §5).
	pending := s.pending(it.Number, cmp.Or(out.PR, out.Opened), lane)
	res := LaneResult{Claimed: true}
	err = s.store.Update(ctx, func(st *backlog.State) error {
		status, err := st.Finish(it.Number, out, s.clock.Now())
		if err != nil {
			return err
		}
		st.AddPending(pending...)
		if cur, ok := st.Item(it.Number); ok {
			res.Item = *cur
		}
		res.Status, res.Reason = status, out.Reason
		return nil
	})
	// The outcome is recorded: free the lane now, so a refill can claim the
	// issue again while the forge calls below run. A hand-off keeps it
	// until done, so a sync meanwhile does not hand it off a second time.
	if err != nil || res.Status != backlog.Human {
		held = false
		lease.Release()
	}
	if err != nil {
		return res, err
	}
	if res.Status == backlog.Human {
		s.handoff(ctx, set, res.Item)
		held = false
		lease.Release()
	}
	res.Findings = s.flush(ctx, set, it.Number)
	return res, nil
}

// claim takes issue n (0 = the next queued) for a lane: under the state
// lock it checks the open-PR cap (BACKLOG §7), marks the issue running and
// takes its lane lock. It returns the settings the claim was made under.
func (s *Service) claim(ctx context.Context, n int) (set backlog.Settings, it backlog.Item, gate backlog.Gate, lease Lease, err error) {
	for range claimTries {
		var st backlog.State
		if st, err = s.load(ctx); err != nil {
			return
		}
		// The cap fails closed: without the forge's list of open PRs no
		// lane starts.
		since := s.clock.Now()
		var prs []string
		listed, repo := st.Settings.PRCap() > 0, st.Settings.Repo
		if listed {
			if prs, err = s.prs.OpenPRs(ctx, st.Settings.Repo); err != nil {
				err = fmt.Errorf("list the open PRs for the --max-prs cap: %w", err)
				return
			}
		}
		set, it, lease, err = s.core.claim(ctx, n, func(st *backlog.State) error {
			// An init turned the cap on, or changed the repo, after the
			// load: list the PRs again.
			if st.Settings.PRCap() > 0 && (!listed || st.Settings.Repo != repo) {
				return errRelist
			}
			if n == 0 && st.Count(backlog.Queued) == 0 {
				return backlog.ErrEmpty
			}
			// Running lanes count, so parallel claims never pass the cap.
			if gate = st.Gate(prs, since); gate.Closed() {
				return errGated
			}
			return nil
		})
		if !errors.Is(err, errRelist) {
			return
		}
	}
	err = errors.New("the backlog settings kept changing during the claim; run it again")
	return
}

// edit applies a best-effort label or assignee change.
func (s *Service) edit(ctx context.Context, set backlog.Settings, n int, e Edit) {
	if err := s.forge.Edit(ctx, set.Repo, n, e); err != nil {
		s.warn("issue %d: %v", n, err)
	}
}

// flush files the pending findings of issue from (0 = every issue). A
// finding that fails stays pending for the next sync.
func (s *Service) flush(ctx context.Context, set backlog.Settings, from int) []Filed {
	st, err := s.store.Load(ctx)
	if err != nil {
		s.warn("pending findings: %v", err)
		return nil
	}
	var out []Filed
	for _, p := range st.Pending {
		if from != 0 && p.From != from {
			continue
		}
		filed, err := s.file(ctx, set, p.Title, p.Body, p.From, true)
		switch {
		case errors.Is(err, errNotPending):
		case err != nil:
			s.warn("finding %q stays pending: %v", p.Title, err)
		default:
			out = append(out, filed)
		}
	}
	return out
}

// File files one finding by hand (`loops backlog file`).
func (s *Service) File(ctx context.Context, title, body string, from int) (Filed, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return Filed{}, errors.New("a finding needs a title")
	}
	st, err := s.load(ctx)
	if err != nil {
		return Filed{}, err
	}
	return s.file(ctx, st.Settings, title, body, from, false)
}

// file creates the finding's issue unless it duplicates one (BACKLOG §5).
// Everything runs under the state lock, the open issues are listed there,
// and the issue is recorded (and, when pending, leaves the pending list)
// in the same save, so two lanes ending together never file the same
// finding twice. A failure saves nothing: a pending finding stays pending.
func (s *Service) file(ctx context.Context, set backlog.Settings, title, body string, from int, pending bool) (Filed, error) {
	res := Filed{Title: title}
	err := s.store.Update(ctx, func(st *backlog.State) error {
		if pending && !st.IsPending(title, from) {
			return errNotPending
		}
		if pending {
			st.DropPending(title, from)
		}
		dup := st.Duplicate(title, nil)
		if dup == "" {
			open, err := s.forge.OpenIssues(ctx, set.Repo)
			if err != nil {
				return err
			}
			dup = st.Duplicate(title, open)
		}
		if dup != "" {
			res.URL, res.Duplicate = dup, true
			return nil
		}
		body += fmt.Sprintf("\n---\nFiled by `loops backlog` and assigned to @%s to triage. A lane takes it only after the `%s` label is removed and it is unassigned.\n",
			set.Human, set.FindingLabel)
		url, err := s.forge.Create(ctx, set.Repo, NewIssue{Title: title, Body: body,
			Labels: []string{set.FindingLabel}, Assignees: []string{set.Human}})
		if err != nil {
			return err
		}
		res.URL = url
		st.Findings = append(st.Findings, backlog.Finding{Key: backlog.FindingKey(title), Title: title, URL: url, From: from})
		return nil
	})
	if err == nil && res.Duplicate && from > 0 {
		if cerr := s.forge.Comment(ctx, set.Repo, from, fmt.Sprintf("A loops backlog lane found: %s. Already tracked in %s.", title, res.URL)); cerr != nil {
			s.warn("issue %d: %v", from, cerr)
		}
	}
	return res, err
}

// Finish records the supervisor's ruling on issue n (`loops backlog
// finish`): human hands it off (BACKLOG §6); queued also takes back an
// earlier hand-off's label and assignee so sync keeps it.
func (s *Service) Finish(ctx context.Context, n int, status backlog.Status, note string, force bool) (backlog.Item, error) {
	set, it, lease, err := s.rule(ctx, n, status, note, force)
	if err != nil {
		return it, err
	}
	defer lease.Release()
	switch status {
	case backlog.Human:
		s.handoff(ctx, set, it)
	case backlog.Queued:
		s.edit(ctx, set, n, Edit{RemoveLabels: []string{set.HumanLabel}, RemoveAssignees: []string{set.Human}})
	}
	return it, nil
}

// handoff comments on the issue, labels it and assigns the human (BACKLOG
// §6). It is confirmed (HandedOff) only once the comment is posted and the
// forge took the label and assignee; otherwise the next sync retries it,
// never posting the comment twice. It reports whether it was confirmed.
func (s *Service) handoff(ctx context.Context, set backlog.Settings, it backlog.Item) bool {
	commented := it.Commented
	if !commented {
		pr := it.PR
		if pr == "" && len(it.LanePRs) > 0 {
			pr = it.LanePRs[len(it.LanePRs)-1].URL
		}
		if pr == "" {
			pr = "none"
		}
		body := fmt.Sprintf("loops backlog handed this issue to @%s.\n\n- Reason: %s\n- Attempts: %d of %d\n- PR: %s\n- Lane log (supervisor's machine): %s\n- Last run: %s\n\nTo give it back to the lanes, unassign it and remove the `%s` label.\n",
			set.Human, orNone(it.Note), it.Attempts, set.Attempts, pr, s.store.LogPath(it.Number), orNone(it.RunDir), set.HumanLabel)
		if err := s.forge.Comment(ctx, set.Repo, it.Number, body); err != nil {
			s.warn("issue %d: hand-off comment: %v (the next sync retries)", it.Number, err)
		} else {
			commented = true
		}
	}
	edited := true
	if err := s.forge.Edit(ctx, set.Repo, it.Number, Edit{AddLabels: []string{set.HumanLabel}, AddAssignees: []string{set.Human}}); err != nil {
		s.warn("issue %d: hand-off: %v (the next sync retries)", it.Number, err)
		edited = false
	}
	confirmed := commented && edited
	err := s.store.Update(ctx, func(st *backlog.State) error {
		if cur, ok := st.Item(it.Number); ok && cur.Status == backlog.Human {
			cur.Commented = cur.Commented || commented
			cur.HandedOff = confirmed
		}
		return nil
	})
	if err != nil {
		s.warn("issue %d: %v", it.Number, err)
		return false
	}
	return confirmed
}

func orNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

// Clean removes the worktrees of finished lanes: every earlier lane of an
// issue, and the last one of done and skipped issues (plus failed and human
// with all). It returns the worktrees removed (or, with dryRun, that would
// be).
func (s *Service) Clean(ctx context.Context, all, dryRun bool) ([]string, error) {
	return s.clean(ctx, all, dryRun, checkouts{exists: s.wt.Exists,
		remove: func(ctx context.Context, _ backlog.Item, dir string) error { return s.wt.Remove(ctx, dir) }})
}
