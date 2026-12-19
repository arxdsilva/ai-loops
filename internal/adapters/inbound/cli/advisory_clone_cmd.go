package cli

import (
	"context"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strings"

	appbacklog "github.com/arxdsilva/ai-loops/internal/application/backlog"
	"github.com/arxdsilva/ai-loops/internal/application/ticket"
	"github.com/arxdsilva/ai-loops/internal/domain/backlog"
)

// AdvisoryRuler is what a human asks of advisory mode beside the lanes: accept
// a residual, and clone a private fork for a direct run.
type AdvisoryRuler interface {
	Accept(ctx context.Context, n int, rows []string, note string) (appbacklog.LaneResult, error)
	CloneFor(ctx context.Context, ghsa, dir string) (appbacklog.DirectClone, error)
}

// Checkout tells a direct run's clone of a private fork from any other
// checkout.
type Checkout interface {
	// AdvisoryClone returns nil only for a clone loops made of a private fork; ghsa "" = any.
	AdvisoryClone(ctx context.Context, dir, ghsa string) error
}

const advisoryCloneUsage = "usage: loops advisory clone <url|GHSA> [--dir <path>]"

var commitRE = regexp.MustCompile(`^[0-9a-f]{7,64}$`)

// cmdAdvisory implements `loops advisory clone`: it clones the advisory's
// private fork for a direct run (the fork is made when it is missing) and
// prints the reporter's open pull requests (specs/ADVISORY.md §8, §12).
func cmdAdvisory(a *App, ctx context.Context, args []string) int {
	if len(args) == 0 || args[0] != "clone" {
		return a.usageErr(advisoryCloneUsage)
	}
	fs := a.newFlagSet("advisory clone")
	dir := fs.String("dir", "", "where the clone goes (default: beside the lanes' clones)")
	pos, err := parseFlagsAnywhere(fs, args[1:])
	if err != nil || len(pos) != 1 {
		return a.usageErr(advisoryCloneUsage)
	}
	if a.inLane() {
		return a.refuse("advisory clone", fmt.Sprintf("%s is set, so this is a private advisory lane, and a lane never clones a fork: it works in the clone it was given", advisoryLaneEnv))
	}
	ghsa, ok := advisoryArg(pos[0])
	if !ok {
		return a.usageErr("advisory clone: write the advisory's page, https://github.com/<owner>/<repo>/security/advisories/GHSA-xxxx-xxxx-xxxx, or its GHSA id (https, github.com, no port, login, query or fragment)")
	}
	if a.Advisories == nil {
		return a.usageErr("advisory clone: advisory mode is not available in this build")
	}
	env := a.Advisories(ctx, func(format string, v ...any) {
		fmt.Fprintf(lineWriter{a.Err}, "loops advisory clone: warning: "+format+"\n", v...)
	})
	if env.Rule == nil {
		return a.usageErr("advisory clone: advisory mode is not available in this build")
	}
	res, err := env.Rule.CloneFor(ctx, ghsa, *dir)
	if err != nil {
		if res.Dir != "" {
			printClone(a, res, false)
			fmt.Fprintln(a.Err, "loops advisory clone: the reporter's pull requests could not be read, so do not assume there are none; the cause follows")
		}
		return a.failClean("advisory clone", cleanError{scrubbed{err}})
	}
	printClone(a, res, true)
	return 0
}

// scrubbed is an error whose text hides a login and a token.
type scrubbed struct{ err error }

func (e scrubbed) Error() string { return scrub(e.err.Error()) }
func (e scrubbed) Unwrap() error { return e.err }

// advisoryArg reads the advisory a command is given: its page, or its id.
func advisoryArg(s string) (string, bool) {
	s = strings.TrimSpace(s)
	if _, ghsa, ok := ticket.ParseAdvisoryURL(s); ok {
		return ghsa, true
	}
	if strings.Contains(s, "/") {
		return "", false
	}
	ghsa, err := backlog.ParseGHSA(s)
	return ghsa, err == nil
}

// shellQuote makes s one word for a POSIX shell.
func shellQuote(s string) string { return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'" }

// printClone says where the clone is, whether its fork is new, and, when the
// list was read, every open pull request loops did not create with the command
// that reads it. The branch, title and address of a pull request are a
// stranger's text: they are cleaned, shown as quoted data, and no command holds
// them.
func printClone(a *App, c appbacklog.DirectClone, listed bool) {
	w := a.lines()
	fmt.Fprintf(w, "clone: %s\n", scrub(c.Dir))
	if c.Created {
		fmt.Fprintf(w, "fork: %s (created now)\n", scrub(c.Fork))
	} else {
		fmt.Fprintf(w, "fork: %s (already existed)\n", scrub(c.Fork))
	}
	base := ""
	if commitRE.MatchString(c.Base) {
		base = c.Base
		fmt.Fprintf(w, "base commit %s\n", base)
	} else {
		fmt.Fprintln(w, "base commit: not known, so no diff command can be given")
	}
	fmt.Fprintln(w, "the clone stays on the base commit: read a pull request with git diff and git show, never check it out")
	switch {
	case !listed:
		fmt.Fprintln(w, "reporter pull requests: not known, the list could not be read")
	case len(c.Pulls) == 0:
		fmt.Fprintln(w, "reporter pull requests: none")
	default:
		fmt.Fprintf(w, "reporter pull requests (%d): an open one makes the run a review run (specs/ADVISORY.md section 8)\n", len(c.Pulls))
	}
	listedNumber := map[int]bool{}
	for _, p := range c.Pulls {
		listedNumber[p.Number] = true
		fmt.Fprintf(w, "  #%d head %s\n", p.Number, shown(p.HeadSHA))
		fmt.Fprintf(w, "      branch (the author's text): %q\n", clip(backlog.CleanLine(scrub(p.HeadRef)), 80))
		fmt.Fprintf(w, "      title (the author's text): %q\n", clip(backlog.CleanLine(scrub(p.Title)), 80))
		switch {
		case !commitRE.MatchString(p.HeadSHA):
			fmt.Fprintln(w, "      its head commit is not known: ask for it before reviewing")
		case slices.Contains(c.Absent, p.Number):
			absent(w, p.Number)
		case base == "":
			fmt.Fprintln(w, "      read it with git diff <base commit>..."+p.HeadSHA)
		default:
			fmt.Fprintf(w, "      read it: git diff %s...%s\n", base, p.HeadSHA)
		}
	}
	for _, n := range c.Absent {
		if !listedNumber[n] {
			fmt.Fprintf(w, "  #%d\n", n)
			absent(w, n)
		}
	}
	if listed {
		fmt.Fprintf(w, "next: cd %s, start the run there (`loops run start --title <title> --ticket <advisory URL>`), then `loops ticket fetch <advisory URL>`\n", shellQuote(scrub(c.Dir)))
	}
}

// absent says what to do about a pull request whose head commit is not in the
// clone.
func absent(w io.Writer, n int) {
	fmt.Fprintf(w, "      its head commit is not in the clone, so its diff cannot be read yet: in the clone run `git fetch origin pull/%d/head` (nothing is checked out), then read git diff <base commit>...FETCH_HEAD; if it comes from another repository, hand it to the human\n", n)
}

// shown is a commit id as printed: the id, or a mark that it is none.
func shown(sha string) string {
	if commitRE.MatchString(sha) {
		return sha
	}
	return "(unknown)"
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "..."
}
