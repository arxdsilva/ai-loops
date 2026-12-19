package backlog

import (
	"context"
	"errors"
	"fmt"
	"regexp"

	"github.com/arxdsilva/ai-loops/internal/domain/backlog"
)

// ErrNoAdvisoryState means `loops backlog --source advisories init` has not
// run.
var ErrNoAdvisoryState = errors.New("no advisory backlog here: run `loops backlog --source advisories init --human <login>` first")

// ErrNotIgnored means git could publish the private files (BACKLOG-ADVISORY
// §7).
var ErrNotIgnored = errors.New("git does not ignore the private files under .loops, or tracks one of them: run `loops init`, or fix .loops/.gitignore, first")

// privatePaths is a file in each directory advisory mode writes to in the main
// checkout. Each is asked for by itself: a .gitignore may name only some.
var privatePaths = []string{
	".loops/advisories/state.json", ".loops/advisories/out/x.md", ".loops/advisories/findings/x.md",
	".loops/advisories/logs/x.log", ".loops/advisories/lanes/x.lock", ".loops/advisories/env/x", ".loops/runs/x",
}

var (
	advisoryIDs = regexp.MustCompile(`(?i)ghsa-[a-z0-9]{4}-[a-z0-9]{4}-[a-z0-9]{4}|cve-\d{4}-\d{4,}`)
	// logins is the user and password part of an address.
	logins = regexp.MustCompile(`://[^\s/@]*@`)
)

// AdvisoryService runs the backlog use cases on the repository's unpublished
// security advisories (specs/BACKLOG-ADVISORY.md). It has no Forge, no
// PullRequests and no Worktrees: a lane works in a clone of its advisory's
// private fork, and PrivateFork is the only way out.
type AdvisoryService struct {
	core
	source AdvisorySource
	fork   PrivateFork
	clones PrivateClones
	repo   LaneRepo
	files  AdvisoryFiles
	// runs is Deps.Lanes itself; core.lanes hands a refused file over.
	runs    Lanes
	pulls   ForkPulls
	commits LaneCommits
	notes   ReviewFiles
	direct  DirectDirs
	gateOff bool
}

// NewAdvisory wires the advisory service.
func NewAdvisory(d AdvisoryDeps) *AdvisoryService {
	d = d.required()
	return &AdvisoryService{core: core{store: d.Store, agent: d.Agent, lanes: handOver{d.Lanes}, clock: d.Clock, src: source{
		advisories: true, items: "advisories", listed: "listed",
		name:    backlog.AdvisoryRef,
		ref:     backlog.AdvisoryRef,
		lane:    func(n, lane int) string { return fmt.Sprintf("%s-%d", backlog.AdvisoryRef(n), lane) },
		noState: ErrNoAdvisoryState,
	}}, source: d.Source, fork: d.Fork, clones: d.Clones, repo: d.Repo, files: d.Files, runs: d.Lanes,
		pulls: d.Pulls, commits: d.Commits, notes: d.Notes, direct: d.Direct, gateOff: d.GateOff}
}

// withhold drops advisory ids, and the login in an address, from a message.
// The errors of gh, of git and of the private files name them, and a terminal
// or a log is not a private place.
func withhold(s string) string {
	return advisoryIDs.ReplaceAllString(logins.ReplaceAllString(s, "://"), "[id withheld]")
}

// privateError is an error whose text holds no advisory id.
type privateError struct{ err error }

func (e privateError) Error() string { return withhold(e.err.Error()) }
func (e privateError) Unwrap() error { return e.err }

// hide is deferred by every use case that can return an adapter's error.
func hide(err *error) {
	if *err != nil {
		*err = privateError{*err}
	}
}

// checkIgnored refuses to go on unless git ignores paths in the checkout at
// dir ("" = the main one).
func (s *AdvisoryService) checkIgnored(ctx context.Context, dir string, paths ...string) error {
	ok, err := s.repo.Ignored(ctx, dir, paths...)
	switch {
	case err != nil:
		return fmt.Errorf("check that git ignores the private files: %w", err)
	case !ok:
		return ErrNotIgnored
	}
	return nil
}

// guard comes before anything a use case reads or writes.
func (s *AdvisoryService) guard(ctx context.Context) error {
	return s.checkIgnored(ctx, "", privatePaths...)
}

// Init writes the settings, keeping the queue.
func (s *AdvisoryService) Init(ctx context.Context, in AdvisoryInit) (set backlog.Settings, err error) {
	defer hide(&err)
	if err = s.guard(ctx); err != nil {
		return set, err
	}
	var cur backlog.Settings
	var advisories backlog.AdvisorySettings
	if s.store.Exists() {
		st, err := s.load(ctx)
		if err != nil {
			return set, err
		}
		cur, advisories = st.Settings, *st.Settings.Advisories
	}
	set = merge(cur, in.Settings)
	runCode := advisories.RunReporterCode
	if in.RunReporterCode != nil {
		runCode = *in.RunReporterCode
	}
	advisories = mergeAdvisories(advisories, in.Advisories)
	advisories.RunReporterCode = runCode
	set.Advisories = &advisories
	if set.Repo == "" {
		if set.Repo, err = s.source.Repo(ctx); err != nil {
			return set, fmt.Errorf("repo: %w (pass --repo owner/name)", err)
		}
	}
	if set.Base == "" {
		if set.Base, err = s.source.DefaultBranch(ctx, set.Repo); err != nil {
			return set, fmt.Errorf("base branch: %w (pass --base)", err)
		}
	}
	if set.Worktrees == "" {
		set.Worktrees = in.Worktrees
	}
	if set, err = splitAgents(set, cur, in.Settings, in.MachineCap).Normalize(); err != nil {
		return set, err
	}
	if set, err = s.fitMachine(set, in.Settings, in.MachineCap, cur.Repo == ""); err != nil {
		return set, err
	}
	err = s.store.Update(ctx, func(st *backlog.State) error {
		st.Version, st.Settings = backlog.Version, set
		return nil
	})
	return set, err
}

// mergeAdvisories returns cur with every given field of next applied: a nil
// list keeps the current one, an empty one clears it.
func mergeAdvisories(cur, next backlog.AdvisorySettings) backlog.AdvisorySettings {
	for _, l := range []struct{ dst, src *[]string }{
		{&cur.States, &next.States}, {&cur.Severities, &next.Severities}, {&cur.Only, &next.Only}, {&cur.Skip, &next.Skip},
	} {
		if *l.src != nil {
			*l.dst = *l.src
		}
	}
	if next.TriageDir != "" {
		cur.TriageDir = next.TriageDir
	}
	return cur
}

// Sync finishes the lanes whose process is gone, rebuilds the queue from the
// repository's advisories and their verdict files (BACKLOG-ADVISORY §2), and
// writes the findings still pending. With dryRun it only lists, reads and
// plans: it recovers no lane, takes no lock and saves nothing.
func (s *AdvisoryService) Sync(ctx context.Context, dryRun bool) (res AdvisorySync, err error) {
	defer hide(&err)
	if err = s.guard(ctx); err != nil {
		return res, err
	}
	st, err := s.load(ctx)
	if err != nil {
		return res, err
	}
	if !dryRun {
		if res.Recovered, err = s.recover(ctx, st); err != nil {
			return res, err
		}
	}
	reports, err := s.reports(ctx, st.Settings)
	if err != nil {
		return res, err
	}
	res.Listed = len(reports)
	plan := func(st *backlog.State) error {
		if err := s.checkSource(st.Settings); err != nil {
			return err
		}
		r := st.SyncAdvisories(backlog.PlanQueue(reports, *st.Settings.Advisories), s.clock.Now())
		res.Added, res.Dropped, res.Queued = r.Added, r.Dropped, r.Queued
		res.Queue, res.Skips, res.Related = st.Queue(), st.Skips, nil
		for _, it := range res.Queue {
			if rel := backlog.RelatedTo(it, st.Items); len(rel) > 0 {
				if res.Related == nil {
					res.Related = map[int][]backlog.Related{}
				}
				res.Related[it.Number] = rel
			}
		}
		return nil
	}
	if dryRun {
		return res, plan(st.Clone())
	}
	if err = s.store.Update(ctx, plan); err != nil {
		return res, err
	}
	s.flush(ctx, 0)
	return res, nil
}

// reports lists the advisories with their verdicts. An advisory without a
// verdict file is unverified, one whose file makes no sense is unreadable,
// and a file that cannot be opened is an error: guessing either way could
// drop it from the queue or work it twice.
func (s *AdvisoryService) reports(ctx context.Context, set backlog.Settings) ([]backlog.Report, error) {
	list, err := s.source.Advisories(ctx, set.Repo, set.Advisories.States)
	if err != nil {
		return nil, fmt.Errorf("list the advisories: %w", err)
	}
	out := make([]backlog.Report, 0, len(list))
	for _, a := range list {
		text, found, err := s.files.Verdict(set.Advisories.TriageDir, a.GHSA)
		if err != nil {
			return nil, fmt.Errorf("read a verdict file: %w", err)
		}
		v := backlog.Verdict{Kind: backlog.VerdictUnverified}
		if found {
			if v, err = backlog.ParseVerdict(text); err != nil {
				v = backlog.Verdict{Kind: backlog.VerdictUnreadable, Problem: err.Error()}
			}
		}
		out = append(out, backlog.Report{Advisory: a, Verdict: v})
	}
	return out, nil
}

// recover settles the running lanes whose process died and returns how many.
func (s *AdvisoryService) recover(ctx context.Context, st backlog.State) (int, error) {
	n := 0
	for _, num := range st.Stale(func(it backlog.Item) bool { return s.store.LaneHeld(it.Number) }) {
		// Settling outlives ctx, so a stopped sync must not begin another.
		if err := ctx.Err(); err != nil {
			return n, err
		}
		seen, _ := st.Item(num)
		ok, err := s.recoverLane(ctx, st.Settings, *seen)
		if err != nil {
			return n, err
		}
		if ok {
			n++
		}
	}
	return n, nil
}

func (s *AdvisoryService) recoverLane(ctx context.Context, set backlog.Settings, seen backlog.Item) (bool, error) {
	it, lane, lease, err := s.takeDead(ctx, seen)
	if err != nil || lease == nil {
		return false, err
	}
	defer lease.Release()
	_, err = s.settle(ctx, set, it, lane, "the lane process is gone")
	return err == nil, err
}

// Run is the supervisor without an agent, as in issue mode (BACKLOG §8).
func (s *AdvisoryService) Run(ctx context.Context, in RunInput) (sum RunSummary, err error) {
	defer hide(&err)
	return s.run(ctx, in, func(ctx context.Context) (int, int, error) {
		res, err := s.Sync(ctx, false)
		return res.Listed, res.Queued, err
	}, s.Work)
}

// Finish records the supervisor's ruling on advisory n. It changes the state
// and, for done and human, the output file; nothing on GitHub.
func (s *AdvisoryService) Finish(ctx context.Context, n int, status backlog.Status, note string, force bool) (it backlog.Item, err error) {
	defer hide(&err)
	if err = s.guard(ctx); err != nil {
		return it, err
	}
	_, it, lease, err := s.rule(ctx, n, status, note, force)
	if err != nil {
		return it, err
	}
	defer lease.Release()
	if status == backlog.Done || status == backlog.Human {
		s.rewriteOut(ctx, it)
	}
	return it, nil
}

// rewriteOut writes the output files again after a ruling. Once the lane's
// clone or its run cannot be read, the files hold the only copy of its proofs
// and are kept as they are. They are kept too when the lane's map or pr.md
// changed since the hand-over, which must not pass for what was handed over.
func (s *AdvisoryService) rewriteOut(ctx context.Context, it backlog.Item) {
	var lane backlog.LaneRun
	text := ""
	st, err := s.store.Load(context.WithoutCancel(ctx))
	if err == nil && it.Lanes > 0 {
		lane, err = s.leftBehind(it)
		text, _ = s.files.LaneOut(it.Worktree)
		if err == nil && it.Advisory.HandedMap != "" {
			err = filesSinceHandOver(it.Advisory, lane)
		}
	}
	if err != nil {
		s.keptOut(it, err)
		return
	}
	s.putOut(it, text, lane.PRBody, whatRemains(&st, it, lane))
}

// keptOut says that the output files were left as they were, and why.
func (s *AdvisoryService) keptOut(it backlog.Item, why error) {
	s.warn("%s: the output file keeps what the last lane wrote: %v", s.src.name(it.Number), why)
}

// leftBehind is the run in the clone of an ended lane. A refused file is an
// error here, and so is a clone that is gone.
func (s *AdvisoryService) leftBehind(it backlog.Item) (backlog.LaneRun, error) {
	if it.Worktree == "" || !s.clones.Exists(it.Worktree) {
		return backlog.LaneRun{}, errors.New("its clone is gone")
	}
	return s.runs.Latest(it.Worktree)
}

// Clean removes the clones of finished lanes, for the same items as in issue
// mode. A clone is told which of its commits is known to be in the private
// fork, and refuses to go when it holds others.
func (s *AdvisoryService) Clean(ctx context.Context, all, dryRun bool) (removed []string, err error) {
	defer hide(&err)
	if err = s.guard(ctx); err != nil {
		return nil, err
	}
	return s.clean(ctx, all, dryRun, checkouts{exists: s.clones.Exists,
		remove: func(ctx context.Context, it backlog.Item, dir string) error {
			pushed := ""
			if dir == it.Worktree {
				pushed = pushedHead(it.Advisory.Pub)
			}
			return s.clones.Remove(ctx, dir, pushed)
		}})
}

// pushedHead is the commit a publication is known to have pushed ("" = none):
// the stage after the push was saved, or the publication was completed.
func pushedHead(p backlog.Publication) string {
	if p.Stage == backlog.StageOpening || p.Stage == backlog.StageNone {
		return p.Head
	}
	return ""
}

// Summary is `summary`: what was fixed, handed over and left for the human,
// and the suggested release (BACKLOG-ADVISORY §8).
func (s *AdvisoryService) Summary(ctx context.Context) (lines []string, err error) {
	defer hide(&err)
	st, err := s.load(ctx)
	if err != nil {
		return nil, err
	}
	tag, err := s.repo.LatestTag(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the local release tags: %w", err)
	}
	return backlog.AdvisorySummary(st, tag), nil
}
