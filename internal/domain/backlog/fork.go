package backlog

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"unicode"
)

var (
	// ErrForkRefused means the advisory has a fork that must not be used: it
	// fails the test of BACKLOG-ADVISORY §3.
	ErrForkRefused = errors.New("the fork is refused")
	// ErrForkNotPrivate is the refusal of a fork that others can see.
	ErrForkNotPrivate = fmt.Errorf("%w, others can see it", ErrForkRefused)
)

// NewFork accepts a repository as an advisory's private fork
// (BACKLOG-ADVISORY §3): private, not the base repository, the base's owner,
// a name ending in the advisory's lower-case id, and an https clone URL at
// github.com whose path is the name. It is the only way to make a Fork. What is wrong with the
// fork is an ErrForkRefused.
func NewFork(base, ghsa, fullName, cloneURL string, private bool) (Fork, error) {
	id, err := ParseGHSA(ghsa)
	if err != nil {
		return Fork{}, err
	}
	baseOwner, baseName, ok := splitRepo(base)
	if !ok {
		return Fork{}, fmt.Errorf("base repository %q is not owner/name", base)
	}
	owner, name, ok := splitRepo(fullName)
	if !ok {
		return Fork{}, fmt.Errorf("%w: fork %q is not owner/name", ErrForkRefused, fullName)
	}
	switch {
	case !private:
		return Fork{}, fmt.Errorf("%w: fork %s is not private", ErrForkNotPrivate, fullName)
	case strings.EqualFold(owner, baseOwner) && strings.EqualFold(name, baseName):
		return Fork{}, fmt.Errorf("%w: fork %s is the base repository", ErrForkRefused, fullName)
	case !strings.EqualFold(owner, baseOwner):
		return Fork{}, fmt.Errorf("%w: fork %s does not have the base repository's owner", ErrForkRefused, fullName)
	case !strings.HasSuffix(name, strings.ToLower(id)):
		return Fork{}, fmt.Errorf("%w: fork %s does not end in the advisory's id", ErrForkRefused, fullName)
	}
	u, err := url.Parse(cloneURL)
	switch {
	case err != nil || u.Scheme != "https":
		return Fork{}, fmt.Errorf("%w: fork URL must be https", ErrForkRefused)
	case u.User != nil:
		return Fork{}, fmt.Errorf("%w: fork URL must not carry user information", ErrForkRefused)
	case u.Host != "github.com":
		return Fork{}, fmt.Errorf("%w: fork URL's host is not github.com", ErrForkRefused)
	case strings.ContainsFunc(fullName+u.Path, func(r rune) bool { return r > unicode.MaxASCII }):
		return Fork{}, fmt.Errorf("%w: fork name or URL has a letter outside ASCII", ErrForkRefused)
	case u.RawQuery != "" || u.Fragment != "" || u.ForceQuery || !strings.EqualFold(strings.TrimSuffix(u.Path, ".git"), "/"+fullName):
		return Fork{}, fmt.Errorf("%w: fork URL path is not %s", ErrForkRefused, fullName)
	}
	return Fork{name: fullName, url: cloneURL}, nil
}

func splitRepo(s string) (owner, name string, ok bool) {
	owner, name, ok = strings.Cut(s, "/")
	return owner, name, ok && owner != "" && name != "" && !strings.ContainsAny(name, "/ \t\n")
}

// Name is the fork's owner/name.
func (f Fork) Name() string { return f.name }

// URL is the fork's https clone URL.
func (f Fork) URL() string { return f.url }
