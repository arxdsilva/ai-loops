package gitworktree

import (
	"bufio"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// cloneMark is what Clone records in a clone's .git/loops-clone: the base
// commit it fetched and the fork it cloned. A repository is a lane's clone
// only when its origin and its refs/loops/base still say the same, so a file
// of that name alone proves nothing.
type cloneMark struct{ base, fork string }

// The URL of a private fork: https, no login, and a name that ends in an
// advisory's id, which the base repository's does not.
const forkURLPattern = `https://[^\s/@?#]+/[^\s/?#]+/[^\s/?#]*ghsa(?:-[0-9a-z]{4}){3}(?:\.git)?`

var (
	forkURLRE = regexp.MustCompile(`(?i)^` + forkURLPattern + `$`)
	markerRE  = regexp.MustCompile(`^base ([0-9a-f]{40,64})\nfork ((?i:` + forkURLPattern + `))\n$`)
)

// maxMarker is above the length of any marker.
const maxMarker = 4096

func (m cloneMark) text() string { return "base " + m.base + "\nfork " + m.fork + "\n" }

// readMark reads the marker in gitDir; ok says it is exactly one that Clone
// writes.
func readMark(gitDir string) (m cloneMark, ok bool) {
	p := filepath.Join(gitDir, cloneMarker)
	fi, err := os.Lstat(p)
	if err != nil || !fi.Mode().IsRegular() || fi.Size() > maxMarker {
		return m, false
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return m, false
	}
	f := markerRE.FindStringSubmatch(string(b))
	if f == nil {
		return m, false
	}
	return cloneMark{base: f[1], fork: f[2]}, true
}

// checkBase refuses a gitDir whose refs/loops/base is not the marker's
// commit. It reads the ref as git does, from its own file or else from
// packed-refs, without running git.
func (m cloneMark) checkBase(gitDir string) error {
	errBase := errors.New("the clone's " + baseRef + " is not the commit that was fetched: git is not run on it")
	b, err := os.ReadFile(filepath.Join(gitDir, filepath.FromSlash(baseRef)))
	if err == nil {
		if strings.TrimSpace(string(b)) != m.base {
			return errBase
		}
		return nil
	}
	if !errors.Is(err, fs.ErrNotExist) {
		return errBase
	}
	f, err := os.Open(filepath.Join(gitDir, "packed-refs"))
	if err != nil {
		return errBase
	}
	defer f.Close()
	for lines := bufio.NewScanner(f); lines.Scan(); {
		if sha, name, _ := strings.Cut(lines.Text(), " "); name == baseRef && sha == m.base {
			return nil
		}
	}
	return errBase
}
