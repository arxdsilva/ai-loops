package loops

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"github.com/arxdsilva/ai-loops/internal/adapters/inbound/cli"
	"github.com/arxdsilva/ai-loops/internal/adapters/outbound/advisoryfs"
	"github.com/arxdsilva/ai-loops/internal/adapters/outbound/agentcmd"
	"github.com/arxdsilva/ai-loops/internal/adapters/outbound/backlogstore"
	"github.com/arxdsilva/ai-loops/internal/adapters/outbound/ghadvisory"
	"github.com/arxdsilva/ai-loops/internal/adapters/outbound/gitworktree"
	"github.com/arxdsilva/ai-loops/internal/adapters/outbound/lanefs"
	appbacklog "github.com/arxdsilva/ai-loops/internal/application/backlog"
)

var (
	_ cli.Advisor       = (*appbacklog.AdvisoryService)(nil)
	_ cli.AdvisoryRuler = (*appbacklog.AdvisoryService)(nil)
)

// advisoryEnv wires `loops backlog --source advisories` on the main checkout
// (specs/BACKLOG-ADVISORY.md §3, §7). The issue forge is never built here: the
// only remote writer is ghadvisory, which creates an advisory's private fork,
// pushes to it and opens a pull request in it, and nothing else. Lanes run in
// clones of that fork, never in the repository.
func advisoryEnv(root string, clock appbacklog.Clock) func(context.Context, func(string, ...any)) cli.AdvisoryEnv {
	return func(ctx context.Context, warn func(string, ...any)) cli.AdvisoryEnv {
		main := gitworktree.MainRoot(ctx, root)
		gh := ghadvisory.New(main)
		repo := gitworktree.NewPrivate(main)
		files := advisoryfs.New(main)
		svc := appbacklog.NewAdvisory(appbacklog.AdvisoryDeps{
			Store:   backlogstore.NewPrivate(main, "advisories", "adv"),
			Source:  gh,
			Fork:    gh,
			Clones:  gitworktree.NewClones(main),
			Direct:  gitworktree.NewClones(main),
			Repo:    repo,
			Files:   files,
			Agent:   agentcmd.NewPrivateLane(filepath.Join(main, ".loops", "advisories", "env")),
			Lanes:   lanefs.Private{},
			Clock:   clock,
			Pulls:   gh,
			Commits: repo,
			Notes:   files,
			// The supervisor's own environment, as `loops run end` reads it.
			GateOff: strings.EqualFold(os.Getenv("LOOPS_GATE"), "off"),
		})
		svc.Warn = warn
		return cli.AdvisoryEnv{Svc: svc, Board: svc, Worktrees: gitworktree.DefaultWorktrees(main), Rule: svc}
	}
}
