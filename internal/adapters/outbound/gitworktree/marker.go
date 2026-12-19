package gitworktree

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// cloneMark is what Clone records in a clone's .git/loops-clone: the base
// commit it fetched and the fork it cloned. A repository is a lane's clone
// only when its origin and its refs/loops/base still say the same, so a file
// of that name alone proves nothing.
type cloneMark struct{ base, fork string }

// The URL of a private fork: https, no login, and a name that ends in an
// advisory's id, which the base repository's does not. The host is
// checkForkHost's. No (?i): it also takes letters that only fold to ASCII.
const forkURLPattern = `https://[^\s/@?#]+/[A-Za-z0-9._-]+/[A-Za-z0-9._-]*[Gg][Hh][Ss][Aa](?:-[0-9A-Za-z]{4}){3}(?:\.[Gg][Ii][Tt])?`

// forkHost is where GitHub makes private forks: advisory mode knows no other
// host.
const forkHost = "github.com"

// maxMarker is above the length of any marker.
const maxMarker = 4096

var (
	forkURLRE = regexp.MustCompile(`^` + forkURLPattern + `$`)
	markerRE  = regexp.MustCompile(`^base ([0-9a-f]{40,64})\nfork (` + forkURLPattern + `)\n$`)
	// hostRE is a host name and port that an error may show: anything else
	// in their place can be a login.
	hostRE = regexp.MustCompile(`^[A-Za-z0-9.-]{1,253}(:[0-9]{1,5})?$`)
)

// checkForkHost refuses a fork URL, one that forkURLPattern takes, whose host
// is not exactly forkHost.
func checkForkHost(forkURL string) error {
	host, _, _ := strings.Cut(strings.TrimPrefix(forkURL, "https://"), "/")
	if host == forkHost {
		return nil
	}
	at := "another host"
	if hostRE.MatchString(host) {
		at = strconv.Quote(host)
	}
	return fmt.Errorf("the fork is at %s, and an advisory's private fork is at %s: git is not run on it", at, forkHost)
}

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
