package gitworktree

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/arxdsilva/ai-loops/internal/domain/backlog"
	"github.com/arxdsilva/ai-loops/internal/platform/loopsdir"
	"github.com/arxdsilva/ai-loops/internal/platform/saferead"
)

var shaRE = regexp.MustCompile(`^[0-9a-f]{40,64}$`)

var tagRE = regexp.MustCompile(`^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)$`)

const initConfigPath = loopsdir.Name + "/" + loopsdir.ConfigFile

// maxInitConfig is far above the length of loops init's own file.
const maxInitConfig = 64 << 10

// errMain refuses a branch in the main checkout: advisory mode makes none.
var errMain = errors.New("advisory mode makes no branch in the main checkout")

var errNotIgnored = errors.New("not ignored")

// Private is the local git work of advisory mode (BACKLOG-ADVISORY section
// 3). It only reads the main checkout, and makes branches in lanes' clones
// alone: it has no way to add a worktree. Nothing here talks to a remote.
type Private struct{ root string }

// NewPrivate returns a Private whose main checkout is root.
func NewPrivate(root string) *Private { return &Private{root: root} }

// isMain says dir is the main checkout ("" included), under any path.
func (g *Private) isMain(dir string) bool {
	return dir == "" || sameFile(dir, g.root)
}

// laneOnly refuses a dir that is the main checkout or shares its .git, even
// one that a marker was planted in. CheckClone refuses the rest.
func (g *Private) laneOnly(dir string) error {
	if g.isMain(dir) || sameFile(filepath.Join(dir, ".git"), filepath.Join(g.root, ".git")) {
		return errMain
	}
	return nil
}

func sameFile(a, b string) bool {
	fa, errA := os.Stat(a)
	fb, errB := os.Stat(b)
	return errA == nil && errB == nil && os.SameFile(fa, fb)
}

// read runs git in the main checkout or, checked, in a lane's clone.
func (g *Private) read(ctx context.Context, dir string, args ...string) (string, error) {
	if g.isMain(dir) {
		return localGit(ctx, g.root, nil, nil, args...)
	}
	return laneGit(ctx, dir, args...)
}

// laneLine is laneGit with the output trimmed.
func laneLine(ctx context.Context, dir string, args ...string) (string, error) {
	out, err := laneGit(ctx, dir, args...)
	return strings.TrimSpace(out), err
}

// Ignored is true when git ignores every path and tracks no file in the
// directory of any of them. dir is the main checkout ("") or a lane's clone.
func (g *Private) Ignored(ctx context.Context, dir string, paths ...string) (bool, error) {
	if len(paths) == 0 {
		return false, errors.New("no path to check")
	}
	if dir == "" {
		dir = g.root
	}
	for _, p := range paths {
		if p == "" || strings.HasPrefix(p, ":") {
			return false, fmt.Errorf("path %q is not allowed", p)
		}
		if err := g.checkIgnore(ctx, dir, p); err != nil {
			if errors.Is(err, errNotIgnored) {
				return false, nil
			}
			return false, err
		}
		d := p
		if !strings.HasSuffix(p, "/") {
			if fi, err := os.Stat(filepath.Join(dir, p)); err != nil || !fi.IsDir() {
				d = filepath.Dir(p)
			}
		}
		if d == "." || d == "" {
			d = p
		}
		out, err := g.read(ctx, dir, "--literal-pathspecs", "ls-files", "-z", "--", d)
		if err != nil {
			return false, err
		}
		if out != "" {
			return false, nil
		}
	}
	return true, nil
}

func (g *Private) checkIgnore(ctx context.Context, dir, p string) error {
	_, err := g.read(ctx, dir, "check-ignore", "-q", "--", p)
	var ee *exec.ExitError
	if errors.As(err, &ee) && ee.ExitCode() == 1 {
		return errNotIgnored
	}
	return err
}

// StartBranch creates branch at dir's HEAD, checks it out and returns the
// commit it starts from. dir must be a lane's clone.
func (g *Private) StartBranch(ctx context.Context, dir, branch string) (string, error) {
	if err := g.laneOnly(dir); err != nil {
		return "", err
	}
	if branch == "" || strings.HasPrefix(branch, "-") {
		return "", fmt.Errorf("branch name %q is not allowed", branch)
	}
	sha, err := laneLine(ctx, dir, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return "", err
	}
	if _, err := laneLine(ctx, dir, "switch", "--quiet", "-c", branch); err != nil {
		return "", err
	}
	return sha, nil
}

// Work reads everything on branch since baseSHA: every commit's message and
// paths (merges included, renames off so that an add followed by a removal
// still lists the path), the head, and the files git would not ignore that
// are uncommitted. It never looks at origin/<base>.
func (g *Private) Work(ctx context.Context, dir, baseSHA, branch string) (backlog.BranchWork, error) {
	var w backlog.BranchWork
	if err := g.laneOnly(dir); err != nil {
		return w, err
	}
	if !shaRE.MatchString(baseSHA) {
		return w, errors.New("the lane has no base commit recorded")
	}
	if err := CheckClone(ctx, dir); err != nil {
		return w, err
	}
	cur, err := laneLine(ctx, dir, "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil || cur != branch {
		return w, fmt.Errorf("the worktree is not on branch %s", branch)
	}
	if w.Head, err = laneLine(ctx, dir, "rev-parse", "--verify", "HEAD"); err != nil {
		return w, err
	}
	list, err := laneLine(ctx, dir, "rev-list", "--reverse", "--topo-order", baseSHA+".."+w.Head)
	if err != nil {
		return w, err
	}
	seen := map[string]bool{}
	for _, sha := range strings.Fields(list) {
		msg, err := laneLine(ctx, dir, "log", "-1", "--format=%B", sha)
		if err != nil {
			return w, err
		}
		w.Commits = append(w.Commits, backlog.Commit{SHA: sha, Message: msg})
		names, err := laneGit(ctx, dir, "diff-tree", "--root", "-r", "-m", "--no-renames", "--no-commit-id", "--name-only", "-z", sha)
		if err != nil {
			return w, err
		}
		for _, n := range strings.Split(names, "\x00") {
			if n != "" && !seen[n] {
				seen[n] = true
				w.Paths = append(w.Paths, n)
			}
		}
	}
	status, err := laneStatus(ctx, dir)
	if err != nil {
		return w, err
	}
	w.Dirty = parseDirty(status, dir, false)
	return w, nil
}

// parseDirty lists the uncommitted or untracked files of a laneStatus that
// are not ignored, except an untracked .loops/config.json (an edited one
// counts when editedCounts is set).
func parseDirty(out, dir string, editedCounts bool) []string {
	var files []string
	parts := strings.Split(out, "\x00")
	for i := 0; i < len(parts); i++ {
		e := parts[i]
		if len(e) < 4 {
			continue
		}
		code, name := e[:2], e[3:]
		if code == "??" && name == initConfigPath && !(editedCounts && editedConfig(dir)) {
			continue
		}
		files = append(files, name)
		if code[0] == 'R' || code[0] == 'C' || code[1] == 'R' || code[1] == 'C' {
			i++
			if i < len(parts) && parts[i] != "" {
				files = append(files, parts[i])
			}
		}
	}
	return files
}

// editedConfig says the .loops/config.json at dir is not `loops init`'s own.
// A lane may have left anything there, so one that cannot be read safely
// counts as edited.
func editedConfig(dir string) bool {
	b, err := saferead.File(dir, initConfigPath, maxInitConfig)
	if errors.Is(err, fs.ErrNotExist) {
		return false
	}
	return err != nil || string(b) != loopsdir.InitConfig
}

// LatestTag is the highest local v<major>.<minor>.<patch> tag ("" = none).
func (g *Private) LatestTag(ctx context.Context) (string, error) {
	out, err := g.read(ctx, "", "tag", "--list", "v*")
	if err != nil {
		return "", err
	}
	best, bestV := "", [3]int{-1}
	for _, t := range strings.Fields(out) {
		m := tagRE.FindStringSubmatch(t)
		if m == nil {
			continue
		}
		var v [3]int
		for i := range v {
			v[i], _ = strconv.Atoi(m[i+1])
		}
		if best == "" || v[0] > bestV[0] || v[0] == bestV[0] && (v[1] > bestV[1] || v[1] == bestV[1] && v[2] > bestV[2]) {
			best, bestV = t, v
		}
	}
	return best, nil
}
