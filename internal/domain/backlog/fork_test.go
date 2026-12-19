package backlog

import (
	"errors"
	"strings"
	"testing"
)

func TestNewFork(t *testing.T) {
	const (
		base = "Acme/Widgets"
		id   = "GHSA-abcd-1234-wxyz"
		name = "Acme/Widgets-ghsa-abcd-1234-wxyz"
		url  = "https://github.com/Acme/Widgets-ghsa-abcd-1234-wxyz"
	)
	f, err := NewFork(base, id, name, url, true)
	if err != nil || f.Name() != name || f.URL() != url {
		t.Fatalf("fork = %+v, %v", f, err)
	}
	if f, err := NewFork(base, "ghsa-ABCD-1234-wxyz", "acme/widgets-ghsa-abcd-1234-wxyz", url+".git", true); err != nil || f.URL() != url+".git" {
		t.Fatalf("case-insensitive owner, .git url: %+v, %v", f, err)
	}
	cases := []struct {
		name                  string
		base, ghsa, full, url string
		private               bool
		want                  string
	}{
		{"public", base, id, name, url, false, "private"},
		{"the base itself", base, id, base, "https://github.com/Acme/Widgets", true, "base"},
		{"the base in other case", base, id, "acme/WIDGETS", "https://github.com/acme/WIDGETS", true, "base"},
		{"another owner", base, id, "evil/Widgets-ghsa-abcd-1234-wxyz", "https://github.com/evil/Widgets-ghsa-abcd-1234-wxyz", true, "owner"},
		{"name without the id", base, id, "Acme/Widgets-fork", "https://github.com/Acme/Widgets-fork", true, "end"},
		{"another advisory's id", base, id, "Acme/Widgets-ghsa-aaaa-1234-wxyz", "https://github.com/Acme/Widgets-ghsa-aaaa-1234-wxyz", true, "end"},
		{"upper-case id in name", base, id, "Acme/Widgets-GHSA-ABCD-1234-WXYZ", "https://github.com/Acme/Widgets-GHSA-ABCD-1234-WXYZ", true, "end"},
		{"http", base, id, name, "http://github.com/Acme/Widgets-ghsa-abcd-1234-wxyz", true, "https"},
		{"ssh", base, id, name, "git@github.com:Acme/Widgets-ghsa-abcd-1234-wxyz.git", true, "https"},
		{"file", base, id, name, "file:///tmp/x", true, "https"},
		{"url path is another repo", base, id, name, "https://github.com/Acme/Widgets", true, "path"},
		{"url with user info", base, id, name, "https://tok@github.com/Acme/Widgets-ghsa-abcd-1234-wxyz", true, "user"},
		{"url with query", base, id, name, url + "?x=1", true, "path"},
		{"url without host", base, id, name, "https:///Acme/Widgets-ghsa-abcd-1234-wxyz", true, "host"},
		{"bad name", base, id, "Widgets", url, true, "owner/name"},
		{"bad base", "Widgets", id, name, url, true, "base"},
		{"bad id", base, "nope", name, url, true, "GHSA"},
		{"empty", "", "", "", "", false, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f, err := NewFork(tc.base, tc.ghsa, tc.full, tc.url, tc.private)
			if err == nil || (f != Fork{}) {
				t.Fatalf("accepted %+v", f)
			}
			// A bad base or id says nothing about the fork.
			if ours := tc.name == "bad base" || tc.name == "bad id" || tc.name == "empty"; errors.Is(err, ErrForkRefused) == ours {
				t.Errorf("refused = %v: %v", !ours, err)
			}
			if errors.Is(err, ErrForkNotPrivate) != (tc.name == "public") {
				t.Errorf("not private is wrong: %v", err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q lacks %q", err, tc.want)
			}
		})
	}
}

// Names and URLs that come close to the ones of the advisory's fork.
func TestNewForkRefusesLookalikes(t *testing.T) {
	const id = "ghsa-abcd-1234-wxyz"
	for name, tc := range map[string]struct{ base, full, url, want string }{
		"the id is not at the end":     {"Acme/Widgets", "Acme/Widgets-" + id + "-old", "https://github.com/Acme/Widgets-" + id + "-old", "end"},
		"a fragment":                   {"Acme/Widgets", "Acme/Widgets-" + id, "https://github.com/Acme/Widgets-" + id + "#x", "path"},
		"an empty query":               {"Acme/Widgets", "Acme/Widgets-" + id, "https://github.com/Acme/Widgets-" + id + "?", "path"},
		"three parts":                  {"Acme/Widgets", "Acme/Widgets/x-" + id, "https://github.com/Acme/Widgets/x-" + id, "owner/name"},
		"a space in the name":          {"Acme/Widgets", "Acme/a b-" + id, "https://github.com/Acme/a%20b-" + id, "owner/name"},
		"a tab in the name":            {"Acme/Widgets", "Acme/a\tb-" + id, "https://github.com/Acme/a%09b-" + id, "owner/name"},
		"a line break in the name":     {"Acme/Widgets", "Acme/a\nb-" + id, "https://github.com/Acme/a%0Ab-" + id, "owner/name"},
		"no name":                      {"Acme/Widgets", "Acme/", "https://github.com/Acme/", "owner/name"},
		"no owner":                     {"Acme/Widgets", "/Widgets-" + id, "https://github.com//Widgets-" + id, "owner/name"},
		"another host":                 {"Acme/Widgets", "Acme/Widgets-" + id, "https://evil.example/Acme/Widgets-" + id, "host"},
		"a host that ends the same":    {"Acme/Widgets", "Acme/Widgets-" + id, "https://notgithub.com/Acme/Widgets-" + id, "host"},
		"a host below another":         {"Acme/Widgets", "Acme/Widgets-" + id, "https://github.com.evil.example/Acme/Widgets-" + id, "host"},
		"a port":                       {"Acme/Widgets", "Acme/Widgets-" + id, "https://github.com:443/Acme/Widgets-" + id, "host"},
		"a letter like s in the owner": {"Acmes/Widgets", "Acme\u017f/Widgets-" + id, "https://github.com/Acme\u017f/Widgets-" + id, "ASCII"},
		"a letter like s in the URL":   {"Acme/Widgets", "Acme/Widgets-" + id, "https://github.com/Acme/Widget%C5%BF-" + id, "ASCII"},
		"a base repository of 3 parts": {"Acme/Widgets/x", "Acme/Widgets-" + id, "https://github.com/Acme/Widgets-" + id, "base"},
	} {
		t.Run(name, func(t *testing.T) {
			f, err := NewFork(tc.base, id, tc.full, tc.url, true)
			if err == nil || f != (Fork{}) || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("fork %+v, error %v, want one about %q", f, err, tc.want)
			}
		})
	}
}
