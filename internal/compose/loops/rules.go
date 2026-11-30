package loops

import (
	"context"
	"path/filepath"
	"sync"

	"github.com/arxdsilva/ai-loops/internal/adapters/outbound/gitworktree"
	"github.com/arxdsilva/ai-loops/internal/adapters/outbound/rulestore"
	"github.com/arxdsilva/ai-loops/internal/application/rulescache"
)

// rulesCache wires the project-rules cache (WORKFLOW §2.8). Its entries live
// in the main checkout's .loops/cache/rules, so every backlog worktree
// shares them; the git lookup runs only when the cache is used.
func rulesCache(ctx context.Context, root, version string) rulescache.Cache {
	dir := sync.OnceValue(func() string {
		return filepath.Join(gitworktree.MainRoot(ctx, root), ".loops", "cache", "rules")
	})
	return rulescache.Cache{Files: rulestore.Tree{Root: root}, Store: rulestore.Dir{Path: dir}, Version: version}
}
