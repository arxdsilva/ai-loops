package ghadvisory

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	appbacklog "github.com/arxdsilva/ai-loops/internal/application/backlog"
	"github.com/arxdsilva/ai-loops/internal/application/ticket"
	"github.com/arxdsilva/ai-loops/internal/domain/backlog"
)

var (
	_ appbacklog.ForkPulls = (*Client)(nil)
	_ ticket.Advisories    = (*Client)(nil)
)

// fullPage is the most pull requests GitHub lists at once.
const fullPage = 100

// maxRef is the longest branch name taken, in bytes.
const maxRef = 255

var (
	commitRE = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)
	// readRefRE is a branch name someone else chose: more than branchRE, which
	// is for the names loops writes, but nothing that is an option or that a
	// shell would act on.
	readRefRE = regexp.MustCompile(`^[\p{L}\p{N}_][\p{L}\p{N}\p{M}._/#+@=,%-]*$`)
)

type ghPull struct {
	Number int     `json:"number"`
	URL    string  `json:"html_url"`
	Title  string  `json:"title"`
	Body   *string `json:"body"`
	Head   struct {
		Ref  string `json:"ref"`
		SHA  string `json:"sha"`
		Repo *struct {
			FullName string `json:"full_name"`
		} `json:"repo"` // null when that repository was deleted
	} `json:"head"`
	Base struct {
		Ref string `json:"ref"`
	} `json:"base"`
}

// OpenPulls lists the fork's open pull requests, by number. A full page is an
// error, since there may be more, and so is one entry that cannot be read:
// the caller must not miss a pull request it did not make.
func (c *Client) OpenPulls(ctx context.Context, f backlog.Fork) ([]backlog.ForkPull, error) {
	sc, err := c.forkScope(f)
	if err != nil {
		return nil, err
	}
	out, err := c.call(ctx, sc, "", get("repos/"+sc.fork+"/pulls", "state=open", fmt.Sprintf("per_page=%d", fullPage))...)
	if err != nil {
		return nil, err
	}
	var list []ghPull
	if err := json.Unmarshal(out, &list); err != nil {
		return nil, fmt.Errorf("pull request list is not JSON: %w", err)
	}
	if list == nil {
		return nil, errors.New("the pull request answer is not a list")
	}
	if len(list) >= fullPage {
		return nil, fmt.Errorf("the private fork has %d or more open pull requests: too many to read", fullPage)
	}
	pulls := make([]backlog.ForkPull, 0, len(list))
	for _, g := range list {
		p, err := g.pull(f)
		if err != nil {
			return nil, err
		}
		pulls = append(pulls, p)
	}
	slices.SortFunc(pulls, func(a, b backlog.ForkPull) int { return cmp.Compare(a.Number, b.Number) })
	return pulls, nil
}

// pull checks one entry. A stranger chose its text and its branch, so an error
// names the part that is wrong and never repeats it.
func (g ghPull) pull(f backlog.Fork) (backlog.ForkPull, error) {
	if g.Number <= 0 {
		return backlog.ForkPull{}, errors.New("a pull request has no number")
	}
	bad := func(what string) (backlog.ForkPull, error) {
		return backlog.ForkPull{}, fmt.Errorf("pull request %d of the private fork has %s that is not allowed", g.Number, what)
	}
	// The address is built, never taken over: the listed one only has to agree.
	address := fmt.Sprintf("https://github.com/%s/pull/%d", f.Name(), g.Number)
	p := backlog.ForkPull{Number: g.Number, URL: address, Title: strings.TrimSpace(backlog.CleanLine(g.Title)), HeadRef: g.Head.Ref, HeadSHA: g.Head.SHA, Base: g.Base.Ref}
	if g.Body != nil {
		p.Body = backlog.CleanText(*g.Body)
	}
	if g.Head.Repo != nil {
		if checkRepo(g.Head.Repo.FullName) != nil {
			return bad("a head repository")
		}
		p.HeadRepo = g.Head.Repo.FullName
	}
	switch {
	case asciiLower(g.URL) != asciiLower(address):
		return bad("an address")
	case !commitRE.MatchString(g.Head.SHA):
		return bad("a head commit")
	case !readableRef(g.Head.Ref):
		return bad("a head branch")
	case !readableRef(g.Base.Ref):
		return bad("a base branch")
	}
	return p, nil
}

// asciiLower lowers A to Z only. strings.EqualFold also takes letters that
// merely look like ASCII ones for equal, such as the long s.
func asciiLower(s string) string {
	return strings.Map(func(r rune) rune {
		if 'A' <= r && r <= 'Z' {
			return r + 'a' - 'A'
		}
		return r
	}, s)
}

func readableRef(ref string) bool {
	return len(ref) <= maxRef && readRefRE.MatchString(ref) && !strings.Contains(ref, "..") && !strings.Contains(ref, "//") &&
		!strings.HasSuffix(ref, "/") && !strings.HasSuffix(ref, ".") && !strings.HasSuffix(ref, ".lock")
}

// Advisory reads one advisory of repo. An answer about another one is an
// error.
func (c *Client) Advisory(ctx context.Context, repo, ghsa string) (ticket.AdvisoryText, error) {
	id, err := backlog.ParseGHSA(ghsa)
	if err != nil {
		return ticket.AdvisoryText{}, err
	}
	if err := checkRepo(repo); err != nil {
		return ticket.AdvisoryText{}, err
	}
	c.note(repo)
	out, err := c.call(ctx, scope{base: repo, ghsa: id}, "", get("repos/"+repo+"/security-advisories/"+id)...)
	if err != nil {
		return ticket.AdvisoryText{}, err
	}
	a, err := decodeAdvisory(out)
	if err != nil {
		return ticket.AdvisoryText{}, err
	}
	if a.GHSA != id {
		return ticket.AdvisoryText{}, fmt.Errorf("the answer is about another advisory than %s", id)
	}
	return ticket.AdvisoryText{GHSA: a.GHSA, Title: a.Summary, Severity: a.Severity, Body: a.Description, URL: a.URL, CWEs: a.CWEs}, nil
}
