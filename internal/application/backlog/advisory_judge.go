package backlog

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/arxdsilva/ai-loops/internal/domain/backlog"
	"github.com/arxdsilva/ai-loops/internal/domain/run"
	"github.com/arxdsilva/ai-loops/internal/domain/surface"
)

// judged is how the supervisor found an ended lane: the outcome, how far
// publishing got, and the commit it looked at ("" = it could not be read).
type judged struct {
	out  backlog.Outcome
	pub  backlog.Publication
	head string
}

// judge decides how a lane ended, in the order of BACKLOG-ADVISORY §3
// "Settling". It reads the lane's files itself and trusts no event of the lane
// for them. Any doubt hands the advisory over with the work left in the lane's
// clone.
func (s *AdvisoryService) judge(ctx context.Context, set backlog.Settings, it backlog.Item, lane backlog.LaneRun, agentErr string) judged {
	j := judged{pub: it.Advisory.Pub}
	human := func(format string, args ...any) judged {
		j.out = backlog.Outcome{RunDir: lane.Dir, NeedsHuman: true, Reason: fmt.Sprintf(format, args...) + workIn + it.Worktree}
		return j
	}
	work, workErr := s.repo.Work(ctx, it.Worktree, j.pub.Base, j.pub.Branch)
	if workErr == nil {
		j.head = work.Head
	}
	accepted := len(it.Advisory.Accepted) > 0
	if accepted {
		if err := sinceHandOver(it, lane, work, workErr); err != nil {
			return human("%v", err)
		}
	}
	in, unread := s.evidence(ctx, it, lane, work, workErr)
	in.AgentErr = agentErr
	j.out = lane.AdvisoryOutcome(in)
	ended := j.out.Reason == ""
	switch {
	case len(unread) > 0 && (ended || j.out.NeedsHuman):
		return human("%s", strings.TrimPrefix(j.out.Reason+"; "+strings.Join(unread, "; "), "; "))
	case j.out.NeedsHuman:
		return j
	case j.pub.Head != "" && !ended:
		// A dead lane had begun to publish, so another lane could publish
		// the same fix twice.
		return human("publishing had started, but now %s", j.out.Reason)
	case accepted && !ended:
		return human("rows were accepted, but %s", j.out.Reason)
	case !ended:
		return j
	case work.Head == "":
		return human("the commit at the head of the branch is not known")
	case j.pub.Head != "" && work.Head != j.pub.Head:
		return human("the branch moved after it was checked")
	case len(work.Dirty) > 0:
		return human("uncommitted files: %s", shorten(work.Dirty, dirtyShown))
	}
	title, _, _ := strings.Cut(strings.TrimSpace(work.Commits[0].Message), "\n")
	leaks := backlog.NewNeutral(it.Advisory.Reports).Check(backlog.Subject{
		Commits: work.Commits, Branch: j.pub.Branch, PRTitle: title, PRBody: lane.PRBody, Paths: work.Paths})
	if len(leaks) > 0 {
		places := make([]string, len(leaks))
		for i, l := range leaks {
			places[i] = l.Where + " (" + l.What + ")"
		}
		return human("not neutral: %s", shorten(places, dirtyShown))
	}
	j.pub.Head = work.Head
	url, err := s.publish(ctx, set, it, &j.pub, ForkPR{Title: title, Body: lane.PRBody, Head: j.pub.Branch, Base: set.Base})
	if errors.Is(err, backlog.ErrForkRefused) {
		return human("not published: %s (cause: %v)", forkAdvice(set, it, err), err)
	}
	if err != nil {
		return human("not published: %v", err)
	}
	j.pub.Stage = backlog.StageNone
	j.out = backlog.Outcome{RunDir: lane.Dir, Branch: j.pub.Branch, PR: url}
	return j
}

// evidence reads what the end rules are judged on: the tests of the fixed rows
// in the commit that would be pushed, and the attack file the run cites. unread
// says what could not be read, which a lane that ended is handed over for.
func (s *AdvisoryService) evidence(ctx context.Context, it backlog.Item, lane backlog.LaneRun, work backlog.BranchWork, workErr error) (in backlog.JudgeInput, unread []string) {
	a := it.Advisory
	in = backlog.JudgeInput{Branch: a.Pub.Branch, Base: a.Pub.Base, Work: work,
		Review: len(a.Review) > 0, ReviewPulls: a.Review, GateOff: s.gateOff}
	if in.Base == "" {
		unread = append(unread, "the commit the lane started from is not recorded")
	}
	if workErr != nil {
		unread = append(unread, fmt.Sprintf("the branch cannot be read: %v", workErr))
		// Judge the run alone: one that did not end done needs no branch.
		in.Work = backlog.BranchWork{Commits: make([]backlog.Commit, 1)}
		if in.Review {
			in.Work = backlog.BranchWork{Head: in.Base}
		}
	}
	if ref := run.Fold(lane.Events).Attack.Ref; ref != "" {
		in.AttackDoc, _ = s.lanes.ReadRef(lane.Dir, ref)
	}
	m, err := readMap(lane)
	if lane.SurfaceErr != "" {
		return in, unread // the outcome names a refused file itself
	}
	if err != nil {
		return in, append(unread, err.Error())
	}
	in.Accepted = backlog.AcceptedRows(*a, it.Lanes, m)
	if workErr != nil || in.Review {
		return in, unread
	}
	if in.MissingTests, err = s.missingTests(ctx, it.Worktree, work.Head, m); err != nil {
		return in, append(unread, fmt.Sprintf("the tests of the fixed rows cannot be read: %v", err))
	}
	in.TestsChecked = true
	return in, unread
}

// readMap reads the surface map a lane left.
func readMap(lane backlog.LaneRun) (surface.Map, error) {
	switch {
	case lane.SurfaceErr != "":
		return surface.Map{}, fmt.Errorf("surface.md was refused: %s", lane.SurfaceErr)
	case lane.Surface == "":
		return surface.Map{}, errors.New("surface.md is missing")
	}
	m, err := surface.Parse(lane.Surface)
	if err != nil {
		return surface.Map{}, fmt.Errorf("surface.md cannot be read: %s", strings.ReplaceAll(err.Error(), "\n", "; "))
	}
	return m, nil
}

// missingTests says, by row, why the test that a fixed row names is not in
// commit sha of the clone at dir. The clone's own files are never read. The
// first file that cannot be read ends the check: no later one is read.
func (s *AdvisoryService) missingTests(ctx context.Context, dir, sha string, m surface.Map) (map[string]string, error) {
	var failed error
	missing := surface.MissingTests(m, func(path string) (text string, ok bool, err error) {
		if failed == nil {
			text, ok, failed = s.commits.FileAt(ctx, dir, sha, path)
		}
		return text, ok, failed
	}, "the judged commit", " in the judged commit")
	if failed != nil {
		return nil, failed
	}
	return missing, nil
}

// handOverFiles records, from the read of the lane that the output file is
// written from, the two files a human decides on and git does not hold.
func handOverFiles(a *backlog.AdvisoryItem, lane backlog.LaneRun) {
	a.HandedMap, a.HandedPRBody = "", ""
	if lane.Surface != "" {
		a.HandedMap = backlog.SurfaceSHA(lane.Surface)
	}
	if lane.Dir != "" {
		a.HandedPRBody = backlog.SurfaceSHA(lane.PRBody)
	}
}

// filesSinceHandOver refuses a surface.md or pr.md that is not the one the
// human was shown: the first says what they accept, the second is published.
func filesSinceHandOver(a *backlog.AdvisoryItem, lane backlog.LaneRun) error {
	const changed = "%s changed since it was handed over: put the handed one back, which the output file still describes, or queue it again"
	switch {
	case a.HandedMap == "" || a.HandedPRBody == "":
		return errors.New("what the human was shown is not recorded, so no row can be accepted: queue it again")
	case backlog.SurfaceSHA(lane.Surface) != a.HandedMap:
		return fmt.Errorf(changed, "surface.md")
	case backlog.SurfaceSHA(lane.PRBody) != a.HandedPRBody:
		return fmt.Errorf(changed, "pr.md")
	}
	return nil
}

// sinceHandOver refuses a clone that is not as it was when the lane was handed
// over: an acceptance covers only the commit and the files the human was told
// about.
func sinceHandOver(it backlog.Item, lane backlog.LaneRun, work backlog.BranchWork, workErr error) error {
	handed := it.Advisory.HandedHead
	switch {
	case workErr != nil:
		return fmt.Errorf("the branch cannot be read: %w", workErr)
	case handed == "":
		return errors.New("the commit it was handed over with is not recorded, so no row can be accepted: queue it again")
	case work.Head != handed:
		return fmt.Errorf("the clone moved since it was handed over: restore branch %s to commit %s, or queue it again", it.Advisory.Pub.Branch, handed)
	}
	return filesSinceHandOver(it.Advisory, lane)
}
