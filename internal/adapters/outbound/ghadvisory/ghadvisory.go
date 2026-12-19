// Package ghadvisory implements advisory mode's GitHub ports
// (specs/BACKLOG-ADVISORY.md): AdvisorySource, which reads, and PrivateFork,
// which makes the only three remote writes the mode has. Every gh call is
// checked by allow before it runs; arguments go to gh directly, never through
// a shell, and titles and bodies go on stdin.
package ghadvisory

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/arxdsilva/ai-loops/internal/adapters/outbound/gitworktree"
	appbacklog "github.com/arxdsilva/ai-loops/internal/application/backlog"
	"github.com/arxdsilva/ai-loops/internal/domain/backlog"
)

// Runner runs gh with args and stdin in the checkout, returning stdout.
type Runner func(ctx context.Context, stdin string, args ...string) ([]byte, error)

// callTimeout bounds one gh call.
const callTimeout = 2 * time.Minute

// Client talks to GitHub through gh.
type Client struct {
	gh      Runner
	timeout time.Duration
	mu      sync.Mutex
	bases   map[string]bool // lower-case repositories this client was asked about
}

var (
	_ appbacklog.AdvisorySource = (*Client)(nil)
	_ appbacklog.PrivateFork    = (*Client)(nil)
)

var tokenRE = regexp.MustCompile(`(gh[pousr]_|github_pat_)[A-Za-z0-9_]+`)

var (
	shaRE    = regexp.MustCompile(`^[0-9a-f]{40,64}$`)
	branchRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._/-]*$`)
)

// gitEnvDrop are the variables that would point git at another repository
// or add configuration.
var gitEnvDrop = []string{"GIT_DIR=", "GIT_WORK_TREE=", "GIT_INDEX_FILE=", "GIT_OBJECT_DIRECTORY=",
	"GIT_ALTERNATE_OBJECT_DIRECTORIES=", "GIT_CONFIG_PARAMETERS=", "GIT_CONFIG_COUNT=", "GIT_NAMESPACE=", "GIT_COMMON_DIR=",
	"GIT_CONFIG_KEY_", "GIT_CONFIG_VALUE_", "GIT_SHALLOW_FILE=", "GIT_GRAFT_FILE="}

// New returns a Client running gh in dir.
func New(dir string) *Client { return NewWith(execRunner(dir)) }

// NewWith returns a Client on a custom runner (tests).
func NewWith(r Runner) *Client {
	return &Client{gh: r, timeout: callTimeout, bases: map[string]bool{}}
}

// cleanErr keeps the first line of gh's message, cut and without tokens.
func cleanErr(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	s = tokenRE.ReplaceAllString(s, "[token]")
	if len(s) > 200 {
		s = s[:200] + "..."
	}
	return s
}

func execRunner(dir string) Runner {
	return func(ctx context.Context, stdin string, args ...string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, "gh", args...)
		cmd.Dir = dir
		cmd.Stdin = strings.NewReader(stdin)
		var out, errb bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &errb
		if err := cmd.Run(); err != nil {
			if ctx.Err() != nil {
				return nil, ctx.Err()
			}
			return nil, fmt.Errorf("gh api: %w: %s", err, cleanErr(errb.String()))
		}
		return out.Bytes(), nil
	}
}

// call checks args, then runs gh with a time limit.
func (c *Client) call(ctx context.Context, s scope, stdin string, args ...string) ([]byte, error) {
	if err := c.allow(s, args); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	out, err := c.gh(ctx, stdin, args...)
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("gh api %s: %w", last(args), ctx.Err())
		}
		return nil, err
	}
	return out, nil
}

func last(args []string) string { return args[len(args)-1] }

func (c *Client) isBase(repo string) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.bases[strings.ToLower(repo)]
}

func (c *Client) note(repo string) {
	c.mu.Lock()
	c.bases[strings.ToLower(repo)] = true
	c.mu.Unlock()
}

func get(endpoint string, fields ...string) []string {
	args := []string{"api", "--method", "GET"}
	for _, f := range fields {
		args = append(args, "-f", f)
	}
	return append(args, endpoint)
}

// Repo is the checkout's owner/name: GET repos/{owner}/{repo}, which gh fills
// in from the checkout.
func (c *Client) Repo(ctx context.Context) (string, error) {
	out, err := c.call(ctx, scope{init: true}, "", get(placeholder)...)
	if err != nil {
		return "", err
	}
	var r struct {
		FullName string `json:"full_name"`
	}
	if err := json.Unmarshal(out, &r); err != nil {
		return "", fmt.Errorf("repository answer is not JSON: %w", err)
	}
	if err := checkRepo(r.FullName); err != nil {
		return "", err
	}
	c.note(r.FullName)
	return r.FullName, nil
}

// DefaultBranch is the repository's default branch.
func (c *Client) DefaultBranch(ctx context.Context, repo string) (string, error) {
	if err := checkRepo(repo); err != nil {
		return "", err
	}
	c.note(repo)
	out, err := c.call(ctx, scope{base: repo}, "", get("repos/"+repo)...)
	if err != nil {
		return "", err
	}
	var r struct {
		DefaultBranch string `json:"default_branch"`
	}
	if err := json.Unmarshal(out, &r); err != nil {
		return "", fmt.Errorf("repository answer is not JSON: %w", err)
	}
	if r.DefaultBranch == "" {
		return "", errors.New("repository answer has no default branch")
	}
	return r.DefaultBranch, nil
}

type ghAdvisory struct {
	GHSA        string  `json:"ghsa_id"`
	Summary     string  `json:"summary"`
	Description *string `json:"description"`
	Severity    *string `json:"severity"`
	State       string  `json:"state"`
	URL         string  `json:"html_url"`
	CWEs        []struct {
		ID string `json:"cwe_id"`
	} `json:"cwes"`
	Vulns []struct {
		Package *struct {
			Name string `json:"name"`
		} `json:"package"`
	} `json:"vulnerabilities"`
	Created *time.Time `json:"created_at"`
}

// Advisories lists the advisories in the given states, one paginated call
// per state. An entry in a state that was not asked for (withdrawn) is
// dropped; a missing severity is "unknown".
func (c *Client) Advisories(ctx context.Context, repo string, states []string) ([]backlog.Advisory, error) {
	if err := checkRepo(repo); err != nil {
		return nil, err
	}
	c.note(repo)
	var list []backlog.Advisory
	seen := map[string]bool{}
	for _, st := range states {
		out, err := c.call(ctx, scope{base: repo}, "", append([]string{"api", "--method", "GET", "--paginate"}, "-f", "per_page=100", "-f", "state="+st, "repos/"+repo+"/security-advisories")...)
		if err != nil {
			return nil, err
		}
		dec := json.NewDecoder(bytes.NewReader(out))
		for {
			var page []json.RawMessage
			if err := dec.Decode(&page); errors.Is(err, io.EOF) {
				break
			} else if err != nil {
				return nil, fmt.Errorf("advisory list is not JSON: %w", err)
			}
			for _, raw := range page {
				a, err := decodeAdvisory(raw)
				if err != nil {
					return nil, err
				}
				if !strings.EqualFold(a.State, st) || seen[a.GHSA] {
					continue
				}
				seen[a.GHSA] = true
				list = append(list, a)
			}
		}
	}
	return list, nil
}

// decodeAdvisory reads one entry. A stranger wrote its text, so control and
// format characters are dropped here and never reach the state.
func decodeAdvisory(raw json.RawMessage) (backlog.Advisory, error) {
	var g ghAdvisory
	if err := json.Unmarshal(raw, &g); err != nil {
		return backlog.Advisory{}, fmt.Errorf("advisory entry is not JSON: %w", err)
	}
	var ids struct {
		CWEIDs []string `json:"cwe_ids"`
	}
	_ = json.Unmarshal(raw, &ids)
	id, err := backlog.ParseGHSA(g.GHSA)
	if err != nil {
		return backlog.Advisory{}, errors.New("an advisory has a malformed id")
	}
	line := func(s string) string { return strings.TrimSpace(backlog.CleanLine(s)) }
	a := backlog.Advisory{GHSA: id, Summary: line(g.Summary), State: strings.ToLower(line(g.State)), URL: line(g.URL), Severity: "unknown"}
	if g.Description != nil {
		a.Description = backlog.CleanText(*g.Description)
	}
	if g.Severity != nil && line(*g.Severity) != "" {
		a.Severity = strings.ToLower(line(*g.Severity))
	}
	if g.Created != nil {
		a.Created = *g.Created
	}
	for _, id := range ids.CWEIDs {
		a.CWEs = appendOnce(a.CWEs, line(id))
	}
	for _, w := range g.CWEs {
		a.CWEs = appendOnce(a.CWEs, line(w.ID))
	}
	for _, v := range g.Vulns {
		if v.Package != nil {
			a.Packages = appendOnce(a.Packages, line(v.Package.Name))
		}
	}
	return a, nil
}

func appendOnce(list []string, s string) []string {
	if s == "" {
		return list
	}
	for _, x := range list {
		if x == s {
			return list
		}
	}
	return append(list, s)
}

type ghRepo struct {
	FullName string `json:"full_name"`
	Private  bool   `json:"private"`
	CloneURL string `json:"clone_url"`
}

func isNotFound(err error) bool { return err != nil && strings.Contains(err.Error(), "HTTP 404") }

// Find returns the advisory's private fork. A fork that GitHub lists but
// that cannot be read yet (404) exists and is not ready. A fork that fails
// backlog.NewFork is an error, never a different target.
func (c *Client) Find(ctx context.Context, repo, ghsa string) (backlog.Fork, bool, bool, error) {
	id, err := backlog.ParseGHSA(ghsa)
	if err != nil {
		return backlog.Fork{}, false, false, err
	}
	if err := checkRepo(repo); err != nil {
		return backlog.Fork{}, false, false, err
	}
	c.note(repo)
	out, err := c.call(ctx, scope{base: repo, ghsa: id}, "", get("repos/"+repo+"/security-advisories/"+id)...)
	if err != nil {
		return backlog.Fork{}, false, false, err
	}
	var adv struct {
		PrivateFork *struct {
			FullName string `json:"full_name"`
		} `json:"private_fork"`
	}
	if err := json.Unmarshal(out, &adv); err != nil {
		return backlog.Fork{}, false, false, fmt.Errorf("advisory answer is not JSON: %w", err)
	}
	if adv.PrivateFork == nil || adv.PrivateFork.FullName == "" {
		return backlog.Fork{}, false, false, nil
	}
	name := adv.PrivateFork.FullName
	if _, err := backlog.NewFork(repo, id, name, "https://github.com/"+name+".git", true); err != nil {
		return backlog.Fork{}, true, false, err
	}
	out, err = c.call(ctx, scope{base: repo, ghsa: id, fork: name}, "", get("repos/"+name)...)
	if isNotFound(err) {
		return backlog.Fork{}, true, false, nil
	}
	if err != nil {
		return backlog.Fork{}, true, false, err
	}
	var r ghRepo
	if err := json.Unmarshal(out, &r); err != nil {
		return backlog.Fork{}, true, false, fmt.Errorf("fork answer is not JSON: %w", err)
	}
	if !strings.EqualFold(r.FullName, name) {
		refused := backlog.ErrForkRefused
		if !r.Private {
			refused = backlog.ErrForkNotPrivate
		}
		return backlog.Fork{}, true, false, fmt.Errorf("%w: its repository is not the advisory's fork", refused)
	}
	f, err := backlog.NewFork(repo, id, r.FullName, r.CloneURL, r.Private)
	if err != nil {
		return backlog.Fork{}, true, false, err
	}
	return f, true, true, nil
}

// Create asks GitHub for the advisory's private fork. It does not wait; a
// fork that already exists is GitHub's error, which the caller resolves with
// Find.
func (c *Client) Create(ctx context.Context, repo, ghsa string) error {
	id, err := backlog.ParseGHSA(ghsa)
	if err != nil {
		return err
	}
	if err := checkRepo(repo); err != nil {
		return err
	}
	c.note(repo)
	_, err = c.call(ctx, scope{base: repo, ghsa: id}, "", "api", "--method", "POST", "repos/"+repo+"/security-advisories/"+id+"/forks")
	return err
}

func checkBranch(b string) error {
	if !branchRE.MatchString(b) || strings.Contains(b, "..") || strings.Contains(b, "//") ||
		strings.HasSuffix(b, "/") || strings.HasSuffix(b, ".") || strings.HasSuffix(b, ".lock") {
		return fmt.Errorf("branch name %q is not allowed", b)
	}
	return nil
}

// forkScope is the scope of calls about f: its advisory is the id its name
// ends in. A fork that is a repository this client was asked about is refused.
func (c *Client) forkScope(f backlog.Fork) (scope, error) {
	if f.Name() == "" || f.URL() == "" {
		return scope{}, errors.New("no fork")
	}
	if c.isBase(f.Name()) {
		return scope{}, errors.New("the fork is the base repository")
	}
	_, n, _ := strings.Cut(f.Name(), "/")
	if len(n) < 19 {
		return scope{}, errors.New("the fork's name does not end in an advisory id")
	}
	id, err := backlog.ParseGHSA(n[len(n)-19:])
	if err != nil {
		return scope{}, errors.New("the fork's name does not end in an advisory id")
	}
	s := scope{ghsa: id, fork: f.Name()}
	if !c.forkOK(s) {
		return scope{}, errors.New("the fork's name is not an advisory fork")
	}
	return s, nil
}

// FindPR returns the URL of the fork's open pull request from branch.
func (c *Client) FindPR(ctx context.Context, f backlog.Fork, branch string) (string, error) {
	sc, err := c.forkScope(f)
	if err != nil {
		return "", err
	}
	name := sc.fork
	if err := checkBranch(branch); err != nil {
		return "", err
	}
	owner, _, _ := strings.Cut(name, "/")
	out, err := c.call(ctx, sc, "", get("repos/"+name+"/pulls", "state=open", "per_page=100", "head="+owner+":"+branch)...)
	if err != nil {
		return "", err
	}
	var prs []struct {
		URL  string `json:"html_url"`
		Head struct {
			Ref string `json:"ref"`
		} `json:"head"`
	}
	if err := json.Unmarshal(out, &prs); err != nil {
		return "", fmt.Errorf("pull request list is not JSON: %w", err)
	}
	for _, p := range prs {
		if p.Head.Ref == branch {
			return p.URL, nil
		}
	}
	return "", nil
}

// OpenPR opens a pull request inside the fork. The title and body go to gh
// on stdin, never on a command line.
func (c *Client) OpenPR(ctx context.Context, f backlog.Fork, pr appbacklog.ForkPR) (string, error) {
	sc, err := c.forkScope(f)
	if err != nil {
		return "", err
	}
	name := sc.fork
	if err := checkBranch(pr.Head); err != nil {
		return "", err
	}
	if err := checkBranch(pr.Base); err != nil {
		return "", err
	}
	if strings.TrimSpace(pr.Title) == "" {
		return "", errors.New("a pull request needs a title")
	}
	body, err := json.Marshal(map[string]string{"title": pr.Title, "body": pr.Body, "head": pr.Head, "base": pr.Base})
	if err != nil {
		return "", err
	}
	out, err := c.call(ctx, sc, string(body), "api", "--method", "POST", "--input", "-", "repos/"+name+"/pulls")
	if err != nil {
		return "", err
	}
	var r struct {
		URL string `json:"html_url"`
	}
	if err := json.Unmarshal(out, &r); err != nil || r.URL == "" {
		return "", errors.New("the pull request answer has no URL")
	}
	return r.URL, nil
}

// Push pushes commit sha of the lane's clone at dir to branch in the fork,
// never forced. It runs from a throwaway bare repository that borrows dir's
// objects, so hooks and settings planted in the clone do not apply. Git never
// runs in the clone, which is checked right before its objects are used and
// must be one of f, and only the push itself has the user's credentials.
func (c *Client) Push(ctx context.Context, f backlog.Fork, dir, sha, branch string) error {
	if _, err := c.forkScope(f); err != nil {
		return err
	}
	if !shaRE.MatchString(sha) {
		return errors.New("push needs a full commit id")
	}
	if err := checkBranch(branch); err != nil {
		return err
	}
	if strings.ContainsAny(dir, "\r\n") {
		return errors.New("the clone's path has a line break")
	}
	ctx, cancel := context.WithTimeout(ctx, callTimeout)
	defer cancel()
	tmp, err := os.MkdirTemp("", "loops-push-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	bare := filepath.Join(tmp, "push.git")
	if err := gitRun(ctx, tmp, gitworktree.LocalEnv(), "init", "--quiet", "--bare", "--template=", bare); err != nil {
		return err
	}
	alt := filepath.Join(bare, "objects", "info")
	if err := os.MkdirAll(alt, 0o700); err != nil {
		return err
	}
	if err := os.WriteFile(filepath.Join(alt, "alternates"), []byte(filepath.Join(dir, ".git", "objects")+"\n"), 0o600); err != nil {
		return err
	}
	if err := gitworktree.CheckForkClone(ctx, dir, f.URL()); err != nil {
		return err
	}
	err = gitRun(ctx, bare, pushEnv(),
		"-c", "core.hooksPath=/dev/null",
		"-c", "credential.helper=",
		"-c", "credential.helper=!gh auth git-credential",
		"push", "--quiet", f.URL(), sha+":refs/heads/"+branch)
	if err != nil {
		return fmt.Errorf("push to the private fork: %w", err)
	}
	return nil
}

// pushEnv is the user's environment, credentials included, without the
// variables in gitEnvDrop.
func pushEnv() []string {
	var env []string
next:
	for _, e := range os.Environ() {
		for _, d := range gitEnvDrop {
			if strings.HasPrefix(e, d) {
				continue next
			}
		}
		env = append(env, e)
	}
	return append(env, "GIT_TERMINAL_PROMPT=0", "GCM_INTERACTIVE=never")
}

func gitRun(ctx context.Context, dir string, env []string, args ...string) error {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir, cmd.Env = dir, env
	var errb bytes.Buffer
	cmd.Stderr = &errb
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return fmt.Errorf("git %s: %w: %s", firstArg(args), err, cleanErr(errb.String()))
	}
	return nil
}

func firstArg(args []string) string {
	for i := 0; i < len(args); i++ {
		if args[i] == "-c" {
			i++
			continue
		}
		return args[i]
	}
	return ""
}
