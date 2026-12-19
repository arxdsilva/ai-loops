package backlog

import (
	"context"
	"fmt"
	"strings"

	"github.com/arxdsilva/ai-loops/internal/domain/backlog"
)

// DirectClone is a clone of an advisory's private fork for a direct run, one
// that no lane works in. CloneFor returns what it knows of it with an error
// too.
type DirectClone struct {
	Dir     string             // "" = there is no clone
	Fork    string             // owner/name
	Base    string             // the commit the clone was made on
	Created bool               // the fork was created for it
	Pulls   []backlog.ForkPull // the reporter's
	// Absent are the numbers of the pulls whose head commit is not in the
	// clone: it is older than them, or they come from another repository.
	Absent []int
}

// CloneFor finds or creates the private fork of advisory ghsa and clones it
// into dir ("" = a directory of its own beside the lanes' clones). It trusts a
// fork as a lane does, needs no backlog and takes no lock. A clone that is
// there is returned as it is, and then no fork is created. An error after the
// clone is known comes with its directory: without the list of pull requests
// nobody may take it that there is none.
func (s *AdvisoryService) CloneFor(ctx context.Context, ghsa, dir string) (c DirectClone, err error) {
	defer hide(&err)
	id, err := backlog.ParseGHSA(ghsa)
	if err != nil {
		return c, err
	}
	// First of all: a refused directory must not leave a fork behind.
	if dir, err = s.direct.Place(dir, "direct-"+strings.ToLower(id)); err != nil {
		return c, fmt.Errorf("where to put the clone: %w", err)
	}
	repo, err := s.source.Repo(ctx)
	if err != nil {
		return c, fmt.Errorf("find the base repository: %w", err)
	}
	var fork backlog.Fork
	if s.clones.Exists(dir) {
		fork, err = s.keepClone(ctx, &c, repo, id, dir)
	} else {
		fork, err = s.makeClone(ctx, &c, repo, id, dir)
	}
	if err != nil {
		return c, err
	}
	pulls, err := s.reporterPulls(ctx, fork, s.workedOn(ctx, id))
	if err != nil {
		return c, fmt.Errorf("the clone is there, but the reporter's pull requests are not known: %w", err)
	}
	for _, p := range pulls {
		ok, err := s.commits.Has(ctx, dir, p.HeadSHA)
		if err != nil {
			return c, fmt.Errorf("the clone is there, but the commit of pull request #%d cannot be looked up in it: %w", p.Number, err)
		}
		if !ok {
			c.Absent = append(c.Absent, p.Number)
		}
	}
	c.Pulls = pulls
	return c, nil
}

// keepClone takes over the clone at dir, when it is one of this advisory's
// fork. The fork is looked at again: it may have been opened to others since.
func (s *AdvisoryService) keepClone(ctx context.Context, c *DirectClone, repo, id, dir string) (backlog.Fork, error) {
	base, err := s.direct.Base(ctx, dir, id)
	if err != nil {
		return backlog.Fork{}, fmt.Errorf("%s is left as it is: %w", dir, err)
	}
	c.Dir, c.Base = dir, base
	fork, _, ready, err := s.findFork(ctx, repo, id)
	if err != nil {
		return fork, fmt.Errorf("no usable private fork: %w", err)
	}
	if !ready {
		return fork, errForkGone
	}
	c.Fork = fork.Name()
	return fork, nil
}

func (s *AdvisoryService) makeClone(ctx context.Context, c *DirectClone, repo, id, dir string) (backlog.Fork, error) {
	branch, err := s.source.DefaultBranch(ctx, repo)
	if err != nil {
		return backlog.Fork{}, fmt.Errorf("find the base branch: %w", err)
	}
	fork, made, err := s.getFork(ctx, repo, id)
	c.Created = made
	if err != nil {
		return fork, fmt.Errorf("no usable private fork: %w", err)
	}
	c.Fork = fork.Name()
	if err := s.clones.Clone(ctx, fork, repo, dir, branch); err != nil {
		return fork, fmt.Errorf("clone the private fork: %w", err)
	}
	c.Dir = dir
	if c.Base, err = s.direct.Base(ctx, dir, id); err != nil {
		return fork, fmt.Errorf("read the new clone: %w", err)
	}
	return fork, nil
}

// workedOn is the backlog's item for the advisory, whose lanes' pull requests
// are loops' own. Without a backlog, or with one that cannot be read, it is
// the zero Item: then every pull request is shown, which hides none.
func (s *AdvisoryService) workedOn(ctx context.Context, id string) backlog.Item {
	if !s.store.Exists() {
		return backlog.Item{}
	}
	st, err := s.store.Load(ctx)
	if err != nil {
		s.warn("the advisory backlog cannot be read, so the pull requests of its lanes are listed too: %v", err)
		return backlog.Item{}
	}
	for _, it := range st.Items {
		if a := it.Advisory; a != nil && len(a.Reports) > 0 && strings.EqualFold(a.Reports[0].GHSA, id) {
			return it
		}
	}
	return backlog.Item{}
}
