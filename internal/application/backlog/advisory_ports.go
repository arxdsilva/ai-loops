package backlog

import (
	"context"
	"errors"

	"github.com/arxdsilva/ai-loops/internal/domain/backlog"
)

// ErrLaneFile is what Lanes.Latest wraps in advisory mode when the lane left
// something the supervisor must not read: a link, a pipe, or a file over its
// size cap. Reading it again does not help, so the lane goes to the human.
var ErrLaneFile = errors.New("the lane left a file that cannot be read safely")

// The ports of advisory mode (specs/BACKLOG-ADVISORY.md). None of them can
// write to the base repository or to an advisory, beyond creating its
// private fork.

// AdvisorySource reads the repository and its security advisories. It only
// reads.
type AdvisorySource interface {
	Repo(ctx context.Context) (string, error) // owner/name of the current checkout
	DefaultBranch(ctx context.Context, repo string) (string, error)
	// Advisories lists the advisories in the given states. An empty list may
	// also mean that this login cannot see them.
	Advisories(ctx context.Context, repo string, states []string) ([]backlog.Advisory, error)
}

// PrivateFork is every remote write advisory mode can make: create an
// advisory's private fork, push to it, open a pull request inside it.
type PrivateFork interface {
	// Find returns the advisory's fork. exists says it was created, ready
	// that it can be used: creation is asynchronous.
	Find(ctx context.Context, repo, ghsa string) (f backlog.Fork, exists, ready bool, err error)
	// Create asks for the fork and does not wait for it. One that already
	// exists is an error, which the caller resolves with Find.
	Create(ctx context.Context, repo, ghsa string) error
	// Push pushes commit sha of the repository at dir to branch in the
	// fork, never forced.
	Push(ctx context.Context, f backlog.Fork, dir, sha, branch string) error
	// FindPR returns the URL of the fork's pull request for branch ("" = none).
	FindPR(ctx context.Context, f backlog.Fork, branch string) (url string, err error)
	// OpenPR opens a pull request inside the fork and returns its URL.
	OpenPR(ctx context.Context, f backlog.Fork, pr ForkPR) (url string, err error)
}

// ForkPR is a pull request to open inside a private fork. Head and Base are
// branches of the fork.
type ForkPR struct{ Title, Body, Head, Base string }

// PrivateClones manages the lanes' checkouts. Each one is a clone of the
// advisory's private fork: advisory mode makes no worktree and no branch in
// the main checkout (BACKLOG-ADVISORY §3).
type PrivateClones interface {
	// Clone clones the fork into dir, so that its origin is the fork, and
	// checks out the current base branch of repo, detached. It replaces a
	// half-made clone and refuses a dir that holds anything else.
	Clone(ctx context.Context, f backlog.Fork, repo, dir, base string) error
	// Remove deletes the clone at dir. It refuses one with uncommitted
	// files, or with commits that the pushed commit ("" = none) lacks.
	Remove(ctx context.Context, dir, pushed string) error
	Exists(dir string) bool
}

// LaneRepo is the local git work of an advisory lane. Nothing here is
// remote.
type LaneRepo interface {
	// Ignored says whether git ignores every path in the checkout at dir
	// ("" = the main checkout) and tracks no file in their directories.
	Ignored(ctx context.Context, dir string, paths ...string) (bool, error)
	// StartBranch creates branch at dir's HEAD, checks it out and returns
	// the commit it starts from.
	StartBranch(ctx context.Context, dir, branch string) (baseSHA string, err error)
	// Work reads everything on branch since baseSHA. It fails when baseSHA
	// is empty or branch is not checked out at dir.
	Work(ctx context.Context, dir, baseSHA, branch string) (backlog.BranchWork, error)
	// LatestTag is the highest local release tag ("" = none).
	LatestTag(ctx context.Context) (string, error)
}

// AdvisoryFiles keeps the private files under .loops/advisories and in a
// lane's clone.
type AdvisoryFiles interface {
	// Verdict reads verify/<ghsa>.md under the triage directory dir. A
	// missing file is found = false, not an error.
	Verdict(dir, ghsa string) (text string, found bool, err error)
	// PutTicket writes the lane's ticket into its clone.
	PutTicket(clone, body string) error
	// LaneOut reads the out.md the lane wrote (false = none).
	LaneOut(clone string) (string, bool)
	// AddFinding adds a finding to the advisory's findings file. A title
	// already there is not added again.
	AddFinding(ghsa, title, body string) (path string, err error)
	// PutOut writes the advisory's output file, and the lane's pr.md beside
	// it.
	PutOut(ghsa, body, prBody string) (path string, err error)
}

// ForkPulls lists the open pull requests of a private fork. It only reads.
type ForkPulls interface {
	// OpenPulls returns every one, or an error when there may be more.
	OpenPulls(ctx context.Context, f backlog.Fork) ([]backlog.ForkPull, error)
}

// LaneCommits reads commits in a lane's clone, never its working tree.
type LaneCommits interface {
	// FileAt reads a regular file of commit sha; ok is false when there is none.
	FileAt(ctx context.Context, dir, sha, path string) (text string, ok bool, err error)
	// Has says whether commit sha is in the clone.
	Has(ctx context.Context, dir, sha string) (bool, error)
}

// ReviewFiles writes a review lane's note.
type ReviewFiles interface {
	// PutReview writes .loops/advisory/review.md into the clone.
	PutReview(clone, body string) error
}

// DirectDirs knows where a direct run's clone may be. It writes nothing.
type DirectDirs interface {
	// Place returns the directory for a direct clone, a clean absolute path
	// with every link resolved: dir, or name beside the lanes' clones when dir
	// is "". It refuses the main checkout, a directory inside it and one that
	// holds it, and a place that PrivateClones.Clone would refuse because
	// something else is there: after Place, a fork may be made on GitHub.
	Place(dir, name string) (string, error)
	// Base returns the commit that the clone at dir was made on. It refuses a
	// dir that is not a clone loops made of the private fork of advisory ghsa.
	Base(ctx context.Context, dir, ghsa string) (sha string, err error)
}

// AdvisoryDeps is what the advisory service is built from. It has no Forge
// and no PullRequests on purpose: no code path of advisory mode can write to
// the public tracker (BACKLOG-ADVISORY §7).
type AdvisoryDeps struct {
	Store  Store
	Source AdvisorySource
	Fork   PrivateFork
	Clones PrivateClones
	Repo   LaneRepo
	Files  AdvisoryFiles
	Agent  Agent
	Lanes  Lanes
	Clock  Clock
	// Pulls, Commits, Notes and Direct are required: a nil one is an error at
	// its first use, never a skipped check.
	Pulls   ForkPulls
	Commits LaneCommits
	Notes   ReviewFiles
	Direct  DirectDirs
	// GateOff says the supervisor itself runs with LOOPS_GATE=off. It never
	// comes from a clone, its config or its events.
	GateOff bool
}

// AdvisoryInit is `loops backlog --source advisories init`: zero fields keep
// the current setting (or take the default on a first init).
type AdvisoryInit struct {
	Settings   backlog.Settings
	Advisories backlog.AdvisorySettings
	MachineCap int    // `loops hw`'s parallel agent cap, split between lanes
	Worktrees  string // default directory for the lanes' clones
	// RunReporterCode is --run-reporter-code (nil = not given, which keeps the
	// current one). The bool in Advisories cannot say that and is not read.
	RunReporterCode *bool
}

// AdvisorySync is what a sync, or a dry run of one, found.
type AdvisorySync struct {
	Listed, Added, Dropped, Queued, Recovered int

	Queue []backlog.Item // in the order lanes take them
	Skips []backlog.Skip // left for the human
	// Related are, by the number of a queued advisory, the others that share
	// files or a weakness with it. It is for the main checkout only, never for
	// a lane's clone.
	Related map[int][]backlog.Related `json:",omitempty"`
}
