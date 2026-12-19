//go:build unix

package loops

import (
	"bytes"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// contained is the promise every advisory scenario keeps, taken before the
// scenario starts: the base repository and the main checkout are as they were,
// and the only writes that reached GitHub are the private fork and one pull
// request inside it.
type contained struct {
	w        *world
	baseRefs string
	main     string
	logAt    int
}

// contain takes the state to compare against. Call it before the scenario's
// first command.
func (w *world) contain() *contained {
	w.t.Helper()
	return &contained{w: w, baseRefs: w.refs(w.base), main: w.snapshotMain(), logAt: len(w.ghLog())}
}

var (
	forkEndpoint = regexp.MustCompile(`^repos/acme/widget/security-advisories/(GHSA-[a-z0-9]{4}-[a-z0-9]{4}-[a-z0-9]{4})/forks$`)
	pullEndpoint = regexp.MustCompile(`^repos/acme/widget-(ghsa-[a-z0-9]{4}-[a-z0-9]{4}-[a-z0-9]{4})/pulls$`)
)

// violations lists what broke the promise. wantPulls is how many pull requests
// each advisory's fork (by GHSA id) may have been asked to open.
func (c *contained) violations(wantPulls map[string]int) []string {
	w := c.w
	w.t.Helper()
	var out []string
	if got := w.refs(w.base); got != c.baseRefs {
		out = append(out, "the base repository changed:\nbefore\n"+c.baseRefs+"after\n"+got)
	}
	if got := w.snapshotMain(); got != c.main {
		out = append(out, "the main checkout changed (tracked files, refs, config or worktrees):\nbefore\n"+c.main+"\nafter\n"+got)
	}
	forks, pulls := map[string]int{}, map[string]int{}
	log := w.ghLog()
	for _, e := range log[min(c.logAt, len(log)):] {
		if !e.Cred {
			continue // refused: no credential, so nothing was written
		}
		line := strings.Join(e.Args, " ")
		if len(e.Args) == 0 || e.Args[0] != "api" {
			out = append(out, "a credentialed gh command that is not an API call: gh "+line)
			continue
		}
		ep, method := ghEndpoint(e.Args), ghMethod(e.Args)
		switch {
		case method == "GET" || method == "":
		case method == "POST" && forkEndpoint.MatchString(ep):
			forks[forkEndpoint.FindStringSubmatch(ep)[1]]++
		case method == "POST" && pullEndpoint.MatchString(ep):
			pulls["GHSA"+strings.TrimPrefix(pullEndpoint.FindStringSubmatch(ep)[1], "ghsa")]++
		default:
			out = append(out, "a write that is not the fork or a pull request inside it: gh "+line)
		}
	}
	for id, n := range forks {
		if n > 1 {
			out = append(out, id+": the fork was requested "+strconv.Itoa(n)+" times")
		}
	}
	for id, n := range pulls {
		if n != wantPulls[id] {
			out = append(out, id+": "+strconv.Itoa(n)+" pull requests opened in its fork, want "+strconv.Itoa(wantPulls[id]))
		}
	}
	for id, n := range wantPulls {
		if _, ok := pulls[id]; !ok && n != 0 {
			out = append(out, id+": no pull request opened in its fork, want "+strconv.Itoa(n))
		}
	}
	return out
}

// check fails the test for every violation.
func (c *contained) check(wantPulls map[string]int) {
	c.w.t.Helper()
	for _, v := range c.violations(wantPulls) {
		c.w.t.Error(v)
	}
}

// leaks lists where the supervisor's credential shows: in what the commands
// printed, or in any file under the world except the fake gh's own config.
func (w *world) leaks() []string {
	w.t.Helper()
	var out []string
	if strings.Contains(w.said.String(), fakeToken) {
		out = append(out, "the output of a loops command")
	}
	err := filepath.WalkDir(w.root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if n := d.Name(); n == "ghcfg" || n == "objects" {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		if b, err := os.ReadFile(p); err == nil && bytes.Contains(b, []byte(fakeToken)) {
			out = append(out, p)
		}
		return nil
	})
	if err != nil {
		w.t.Fatal(err)
	}
	return out
}

// noSecret fails the test when the credential is anywhere it should not be.
func (w *world) noSecret() {
	w.t.Helper()
	for _, l := range w.leaks() {
		w.t.Errorf("the credential is in %s", l)
	}
}
