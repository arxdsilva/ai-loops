package ghadvisory

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/arxdsilva/ai-loops/internal/domain/backlog"
)

// The allow-list of specs/BACKLOG-ADVISORY.md section 7. Every gh call goes
// through allow before anything runs, and is pinned to the repository, the
// advisory and the fork the call is about; what it does not name is an error.

var (
	segRE  = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	forkRE = regexp.MustCompile(`^[A-Za-z0-9._-]+-ghsa(-[a-z0-9]{4}){3}$`)
)

const placeholder = "repos/{owner}/{repo}"

// scope is what one call is about. Only paths built from it are allowed.
type scope struct {
	init bool   // `init` finds the base: only the placeholder form
	base string // owner/name
	ghsa string // the advisory's id
	fork string // owner/name of the advisory's private fork
}

// A parsed gh invocation.
type call struct {
	method   string
	endpoint string
	paginate bool
	input    bool
	fields   map[string]string
}

var fieldKeys = map[string]bool{"per_page": true, "state": true, "head": true}

func parse(args []string) (call, error) {
	c := call{fields: map[string]string{}}
	if len(args) == 0 || args[0] != "api" {
		return c, fmt.Errorf("gh %s is not allowed: only gh api is", first(args))
	}
	for i := 1; i < len(args); i++ {
		a := args[i]
		next := func() (string, bool) {
			if i+1 < len(args) {
				i++
				return args[i], true
			}
			return "", false
		}
		switch a {
		case "--method", "-X":
			v, ok := next()
			if !ok || (v != "GET" && v != "POST") || c.method != "" {
				return c, fmt.Errorf("gh api method %q is not allowed", v)
			}
			c.method = v
		case "--paginate":
			if c.paginate {
				return c, fmt.Errorf("gh api --paginate twice")
			}
			c.paginate = true
		case "--input":
			v, ok := next()
			if !ok || v != "-" || c.input {
				return c, fmt.Errorf("gh api --input must read stdin, once")
			}
			c.input = true
		case "-f", "--raw-field":
			v, ok := next()
			k, val, found := strings.Cut(v, "=")
			if _, dup := c.fields[k]; !ok || !found || !fieldKeys[k] || dup {
				return c, fmt.Errorf("gh api field %q is not allowed", k)
			}
			c.fields[k] = val
		default:
			if strings.HasPrefix(a, "-") || c.endpoint != "" {
				return c, fmt.Errorf("gh api argument %q is not allowed", a)
			}
			c.endpoint = a
		}
	}
	switch {
	case c.endpoint == "":
		return c, fmt.Errorf("gh api has no endpoint")
	case c.method == "":
		// gh turns a call with a field into a POST unless told otherwise.
		return c, fmt.Errorf("gh api must name its method")
	}
	return c, nil
}

func first(args []string) string {
	if len(args) == 0 {
		return ""
	}
	return args[0]
}

// checkRepo accepts owner/name with plain segments (no "." or "..").
func checkRepo(repo string) error {
	o, n, ok := strings.Cut(repo, "/")
	if !ok || !plain(o) || !plain(n) {
		return fmt.Errorf("repository %q is not owner/name", repo)
	}
	return nil
}

func plain(s string) bool { return segRE.MatchString(s) && s != "." && s != ".." }

// allow says whether args may run for scope s.
func (c *Client) allow(s scope, args []string) error {
	k, err := parse(args)
	if err != nil {
		return err
	}
	deny := func() error {
		return fmt.Errorf("gh api %s %s is not allowed", k.method, short(k.endpoint))
	}
	get := k.method == "GET"
	post := k.method == "POST"
	if get && k.input || post && (k.paginate || len(k.fields) > 0) {
		return deny()
	}
	if s.init {
		if k.endpoint == placeholder && get && !k.paginate && len(k.fields) == 0 {
			return nil
		}
		return deny()
	}
	if s.base != "" {
		if err := checkRepo(s.base); err != nil {
			return deny()
		}
		adv := "repos/" + s.base + "/security-advisories"
		switch k.endpoint {
		case "repos/" + s.base:
			if get && !k.paginate && len(k.fields) == 0 {
				return nil
			}
		case adv:
			if get && onlyKeys(k, "per_page", "state") {
				return nil
			}
		}
		if s.ghsa != "" && validID(s.ghsa) {
			one := adv + "/" + s.ghsa
			switch {
			case k.endpoint == one && get && !k.paginate && len(k.fields) == 0:
				return nil
			case k.endpoint == one+"/forks" && post:
				return nil
			}
		}
	}
	if s.fork != "" && c.forkOK(s) {
		repo := "repos/" + s.fork
		switch {
		case k.endpoint == repo && get && !k.paginate && len(k.fields) == 0:
			return nil
		case k.endpoint == repo+"/pulls" && get && onlyKeys(k, "per_page", "state", "head"):
			return nil
		case k.endpoint == repo+"/pulls" && post && k.input:
			return nil
		}
	}
	return deny()
}

// forkOK says s.fork is a private-fork name of s.ghsa that is none of the
// repositories this client was asked about (the base included).
func (c *Client) forkOK(s scope) bool {
	if checkRepo(s.fork) != nil || !validID(s.ghsa) {
		return false
	}
	_, name, _ := strings.Cut(s.fork, "/")
	if !forkRE.MatchString(name) || !strings.HasSuffix(name, "-"+strings.ToLower(s.ghsa)) {
		return false
	}
	return !c.isBase(s.fork) && !strings.EqualFold(s.fork, s.base)
}

func onlyKeys(k call, keys ...string) bool {
	if k.input {
		return false
	}
	for f := range k.fields {
		found := false
		for _, key := range keys {
			found = found || f == key
		}
		if !found {
			return false
		}
	}
	return true
}

func validID(s string) bool {
	id, err := backlog.ParseGHSA(s)
	return err == nil && id == s
}

func short(s string) string {
	if len(s) > 80 {
		return s[:80] + "..."
	}
	return s
}
