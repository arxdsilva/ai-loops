package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/arxdsilva/ai-loops/internal/platform/saferead"
)

const (
	markerName = "loops-clone"
	maxGitFile = 4096
)

// notThere says an error means the path is not there (a parent that is a file
// counts), which is not an error to a search.
func notThere(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

// findMarker looks for the marker of a clone of a private fork the way git
// finds a repository, without running it: from root up to the first .git. A
// directory holds the marker itself; a file (a linked worktree, a submodule)
// names the git directory, and its commondir. It returns the clone's own root.
// A checkout with no marker is found "not there" with no error; an error is
// returned only when it could hide a marker.
func findMarker(root string) (clone string, found bool, err error) {
	dir := root
	for {
		gitPath := filepath.Join(dir, ".git")
		fi, err := os.Lstat(gitPath)
		switch {
		case err == nil:
			return markerAt(dir, gitPath, fi)
		case !notThere(err):
			return "", false, fmt.Errorf("look for %s: %w", gitPath, err)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false, nil
		}
		dir = parent
	}
}

// markerAt reads the .git of dir.
func markerAt(dir, gitPath string, fi fs.FileInfo) (string, bool, error) {
	if fi.Mode()&fs.ModeSymlink != 0 {
		real, err := filepath.EvalSymlinks(gitPath)
		if err != nil {
			return "", false, fmt.Errorf("resolve %s: %w", gitPath, err)
		}
		if fi, err = os.Stat(real); err != nil {
			return "", false, fmt.Errorf("look at %s: %w", real, err)
		}
		gitPath = real
	}
	if fi.IsDir() {
		return hasMarker(gitPath, dir)
	}
	common, ok, err := commonDir(dir)
	if err != nil || !ok {
		return "", false, err
	}
	owner := filepath.Dir(common)
	if filepath.Base(common) != ".git" {
		owner = common
	}
	return hasMarker(common, owner)
}

// hasMarker looks for the marker in a git directory; owner is the clone's root.
func hasMarker(gitDir, owner string) (string, bool, error) {
	_, err := os.Lstat(filepath.Join(gitDir, markerName))
	switch {
	case err == nil:
		if real, e := filepath.EvalSymlinks(owner); e == nil {
			owner = real
		}
		return owner, true, nil
	case notThere(err):
		return "", false, nil
	}
	return "", false, fmt.Errorf("look for the marker in %s: %w", gitDir, err)
}

// commonDir follows the .git file of dir to the git directory that holds the
// repository's own files. ok is false when that leads nowhere.
func commonDir(dir string) (string, bool, error) {
	b, err := saferead.File(dir, ".git", maxGitFile)
	if err != nil {
		return "", false, fmt.Errorf("read the .git file of %s: %w", dir, err)
	}
	rest, isGitdir := strings.CutPrefix(strings.TrimSpace(string(b)), "gitdir:")
	rest = strings.TrimSpace(rest)
	if !isGitdir || rest == "" || strings.ContainsAny(rest, "\r\n\x00") {
		return "", false, fmt.Errorf("the .git file of %s is not a `gitdir:` line", dir)
	}
	gitDir := resolveFrom(dir, rest)
	if _, err := os.Lstat(gitDir); err != nil {
		if notThere(err) {
			return "", false, nil
		}
		return "", false, fmt.Errorf("look at %s: %w", gitDir, err)
	}
	cb, err := saferead.File(gitDir, "commondir", maxGitFile)
	switch {
	case notThere(err):
		return gitDir, true, nil
	case err != nil:
		return "", false, fmt.Errorf("read the commondir of %s: %w", gitDir, err)
	}
	common := strings.TrimSpace(string(cb))
	if common == "" || strings.ContainsAny(common, "\r\n\x00") {
		return "", false, fmt.Errorf("the commondir of %s is not a path", gitDir)
	}
	return resolveFrom(gitDir, common), true, nil
}

func resolveFrom(dir, p string) string {
	if !filepath.IsAbs(p) {
		p = filepath.Join(dir, p)
	}
	return filepath.Clean(p)
}
