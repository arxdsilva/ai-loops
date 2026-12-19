package gitworktree

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/arxdsilva/ai-loops/internal/domain/backlog"
)

// Clones are the lanes' checkouts (specs/BACKLOG-ADVISORY.md section 3): each
// is a clone of an advisory's private fork. Advisory mode makes no worktree,
// branch or commit in the main checkout.
type Clones struct{ main string }

// Markers kept in a clone's .git: a clone is made in <dir>.partial, which
// holds loops-partial until the clone is complete, and is renamed to dir
// only then, holding loops-clone. So dir exists only as a good clone. The
// text of loops-clone is a marker (marker.go).
const (
	partialMarker = "loops-partial"
	cloneMarker   = "loops-clone"
	baseRef       = "refs/loops/base"
)

var (
	repoRE   = regexp.MustCompile(`^[A-Za-z0-9._-]+/[A-Za-z0-9._-]+$`)
	branchRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]*$`)
)

// The git calls of a clone: no hooks, no monitor, no replace refs, no
// submodules, no LFS, no prompts, and the user's GitHub login for https.
var cloneFlags = []string{
	"--no-replace-objects",
	"-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false",
	"-c", "submodule.recurse=false", "-c", "fetch.recurseSubmodules=false",
	"-c", "filter.lfs.smudge=", "-c", "filter.lfs.process=", "-c", "filter.lfs.required=false",
	"-c", "advice.detachedHead=false", "-c", "gc.auto=0",
	"-c", "credential.helper=", "-c", "credential.helper=!gh auth git-credential",
}

// envDrop are the variables that would point git at another repository or
// add configuration.
var envDrop = []string{"GIT_DIR=", "GIT_WORK_TREE=", "GIT_INDEX_FILE=", "GIT_OBJECT_DIRECTORY=",
	"GIT_ALTERNATE_OBJECT_DIRECTORIES=", "GIT_CONFIG_PARAMETERS=", "GIT_CONFIG_COUNT=", "GIT_NAMESPACE=",
	"GIT_COMMON_DIR=", "GIT_CONFIG_KEY_", "GIT_CONFIG_VALUE_"}

// freshFiles are the files of a git init without commits, remotes or an
// index. Those under .git/hooks come from the user's template.
var freshFiles = map[string]bool{".git/HEAD": true, ".git/HEAD.lock": true, ".git/config": true, ".git/config.lock": true,
	".git/description": true, ".git/info/exclude": true}

var errNotFresh = errors.New("not a fresh git init")

// NewClones returns the clone manager. main is the main checkout, which it
// never removes.
func NewClones(main string) *Clones { return &Clones{main: main} }

func cloneGit(ctx context.Context, dir string, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append(append([]string{}, cloneFlags...), args...)...)
	cmd.Dir = dir
	var env []string
next:
	for _, e := range os.Environ() {
		for _, d := range envDrop {
			if strings.HasPrefix(e, d) {
				continue next
			}
		}
		env = append(env, e)
	}
	// The formats are pinned: another default of the user's would add an
	// extension to the clone's configuration, which CheckClone refuses.
	cmd.Env = append(env, "GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=never", "GIT_DEFAULT_REF_FORMAT=files", "GIT_DEFAULT_HASH=sha1")
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("git %s: %w: %s", subcommand(args), err, firstLine(errb.String()))
	}
	return out.String(), nil
}

// real says p exists and is a directory that is not a symbolic link.
func real(p string) bool {
	fi, err := os.Lstat(p)
	return err == nil && fi.IsDir()
}

func regular(p string) bool {
	fi, err := os.Lstat(p)
	return err == nil && fi.Mode().IsRegular()
}

// Exists says dir is a clone made here: a real directory (never a link)
// holding the marker of a complete clone.
func (c *Clones) Exists(dir string) bool {
	return real(dir) && regular(filepath.Join(dir, ".git", cloneMarker))
}

// isPartial says dir, a <dir>.partial, is a half-made clone: it holds one of
// the markers, whatever their text (a crash can cut it, or come just before
// the rename), or nothing beyond a fresh git init.
func isPartial(dir string) bool {
	return real(dir) && (regular(filepath.Join(dir, ".git", partialMarker)) || regular(filepath.Join(dir, ".git", cloneMarker)) || isFresh(dir))
}

// isFresh says dir holds no file but freshFiles. Directories count only
// inside .git.
func isFresh(dir string) bool {
	return filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		rel = filepath.ToSlash(rel)
		inGit := rel == "." || rel == ".git" || strings.HasPrefix(rel, ".git/")
		if d.IsDir() && inGit || d.Type().IsRegular() && (freshFiles[rel] || strings.HasPrefix(rel, ".git/hooks/")) {
			return nil
		}
		return errNotFresh
	}) == nil
}

// vacant says a clone can be made at dir: nothing is there but an empty
// directory, and its <dir>.partial is free or a half-made clone.
func vacant(dir string) error {
	if _, err := os.Lstat(dir); err == nil {
		ents, rerr := os.ReadDir(dir)
		if !real(dir) || rerr != nil || len(ents) > 0 {
			return fmt.Errorf("%s already exists", dir)
		}
	}
	staging := dir + ".partial"
	if _, err := os.Lstat(staging); err == nil && !isPartial(staging) {
		return fmt.Errorf("%s exists and is not a half-made clone", staging)
	}
	return nil
}

// checkCloneArgs refuses what Clone must not put in a git argument or a path,
// and returns the fork's URL.
func checkCloneArgs(f backlog.Fork, repo, dir, base string) (*url.URL, error) {
	u, err := url.Parse(f.URL())
	if f.Name() == "" || err != nil || u.Scheme != "https" || u.Host == "" || !forkURLRE.MatchString(f.URL()) {
		return nil, errors.New("no fork to clone")
	}
	if !repoRE.MatchString(repo) || strings.Contains(repo, "..") || strings.EqualFold(repo, f.Name()) {
		return nil, fmt.Errorf("repository %q is not the base owner/name", repo)
	}
	if !branchRE.MatchString(base) || strings.Contains(base, "..") || strings.HasSuffix(base, "/") {
		return nil, fmt.Errorf("base branch %q is not allowed", base)
	}
	if !filepath.IsAbs(dir) || filepath.Clean(dir) != dir {
		return nil, fmt.Errorf("clone directory %q is not a clean absolute path", dir)
	}
	return u, nil
}

// Clone clones the fork f into dir, so that its origin is the fork, then
// fetches base of repo by URL (adding no remote) and checks it out detached.
// It builds the clone in <dir>.partial, which it replaces when an earlier
// call left it half made, and refuses a dir that holds anything.
func (c *Clones) Clone(ctx context.Context, f backlog.Fork, repo, dir, base string) error {
	u, err := checkCloneArgs(f, repo, dir, base)
	if err != nil {
		return err
	}
	if err := vacant(dir); err != nil {
		return err
	}
	if err := os.Remove(dir); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	staging := dir + ".partial"
	if err := os.RemoveAll(staging); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(dir), 0o700); err != nil {
		return err
	}
	if err := os.Mkdir(staging, 0o700); err != nil {
		return err
	}
	done := false
	defer func() {
		if !done {
			_ = os.RemoveAll(staging)
		}
	}()
	marker := filepath.Join(staging, ".git", partialMarker)
	if err := os.Mkdir(filepath.Dir(marker), 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(marker, []byte("half made\n"), 0o600); err != nil {
		return err
	}
	if _, err := cloneGit(ctx, staging, "init", "--quiet", "--template=", "."); err != nil {
		return err
	}
	repoURL := "https://" + u.Host + "/" + repo + ".git"
	steps := [][]string{
		{"remote", "add", "origin", f.URL()},
		{"fetch", "--quiet", "--no-tags", "--no-recurse-submodules", "origin"},
		{"fetch", "--quiet", "--no-tags", "--no-recurse-submodules", repoURL, "+refs/heads/" + base + ":" + baseRef},
		{"checkout", "--quiet", "--detach", "--no-recurse-submodules", baseRef},
	}
	for _, s := range steps {
		if _, err := cloneGit(ctx, staging, s...); err != nil {
			return err
		}
	}
	sha, err := cloneGit(ctx, staging, "rev-parse", "--verify", baseRef)
	if err != nil {
		return err
	}
	if err := os.Chmod(staging, 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(staging, ".git", cloneMarker), []byte(cloneMark{base: strings.TrimSpace(sha), fork: f.URL()}.text()), 0o600); err != nil {
		return err
	}
	if err := os.Remove(marker); err != nil {
		return err
	}
	if err := os.Rename(staging, dir); err != nil {
		return err
	}
	done = true
	return nil
}

// notMain refuses a dir that is the main checkout or holds it, whatever its
// .git says. A main checkout that cannot be found refuses every dir.
func (c *Clones) notMain(dir string) error {
	if c.main == "" {
		return errors.New("the main checkout is not known")
	}
	p, err := filepath.EvalSymlinks(c.main)
	if err != nil {
		return fmt.Errorf("the main checkout is not known: %w", err)
	}
	for ; ; p = filepath.Dir(p) {
		if sameFile(dir, p) {
			return errors.New("it is the main checkout, or holds it")
		}
		if p == filepath.Dir(p) {
			return nil
		}
	}
}

// Remove deletes the clone at dir, which must be one made here and never a
// link. It refuses one with uncommitted files (an untracked .loops/config.json
// that is `loops init`'s own does not count), and one with a commit on any
// local ref that is not in pushed ("" = none), in the base commit Clone
// fetched, or in the remote-tracking refs.
func (c *Clones) Remove(ctx context.Context, dir, pushed string) error {
	if _, err := os.Lstat(dir); errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if pushed != "" && !shaRE.MatchString(pushed) {
		return errors.New("the pushed commit is not a full commit id")
	}
	if err := c.notMain(dir); err != nil {
		return fmt.Errorf("not removed: %w", err)
	}
	// The base commit comes from the marker that the check accepted.
	mark, err := checkClone(ctx, dir)
	if err != nil {
		return fmt.Errorf("not removed: %w", err)
	}
	out, err := laneStatus(ctx, dir)
	if err != nil {
		return fmt.Errorf("not removed: %w", err)
	}
	if files := parseDirty(out, dir, true); len(files) > 0 {
		return fmt.Errorf("the clone has uncommitted files: %s", strings.Join(files, ", "))
	}
	args := []string{"rev-list", "--count", "--exclude=refs/remotes/*", "--all", "HEAD", "--not", "--remotes", mark.base}
	if pushed != "" {
		args = append(args, pushed)
	}
	n, err := laneLine(ctx, dir, args...)
	if err != nil {
		return fmt.Errorf("not removed: %w", err)
	}
	if n != "0" {
		return errors.New("the clone has commits that are neither pushed nor fetched: not removed")
	}
	return os.RemoveAll(dir)
}
