package ghadvisory

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unicode"

	appbacklog "github.com/arxdsilva/ai-loops/internal/application/backlog"
	"github.com/arxdsilva/ai-loops/internal/domain/backlog"
)

const (
	base    = "acme/widget"
	ghsa    = "GHSA-abcd-1234-wxyz"
	forkNm  = "acme/widget-ghsa-abcd-1234-wxyz"
	forkURL = "https://github.com/acme/widget-ghsa-abcd-1234-wxyz.git"
)

type rec struct {
	stdin string
	args  []string
}

// fake answers by the last argument (the endpoint) and records every call.
type fake struct {
	calls []rec
	reply map[string]string
	errs  map[string]error
}

func (f *fake) run(_ context.Context, stdin string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, rec{stdin, args})
	ep := args[len(args)-1]
	if err := f.errs[ep]; err != nil {
		return nil, err
	}
	r, ok := f.reply[ep]
	if !ok {
		return nil, errors.New("unexpected " + ep)
	}
	return []byte(r), nil
}

func newFake(reply map[string]string) (*Client, *fake) {
	f := &fake{reply: reply, errs: map[string]error{}}
	return NewWith(f.run), f
}

func TestAllow(t *testing.T) {
	c := NewWith(nil)
	c.note(base)
	api := func(method, ep string, extra ...string) []string {
		a := []string{"api", "--method", method}
		a = append(a, extra...)
		return append(a, ep)
	}
	adv := "repos/" + base + "/security-advisories"
	fork := "repos/" + forkNm
	otherFork := "repos/acme/widget-ghsa-zzzz-zzzz-zzzz"
	forkScope := scope{base: base, ghsa: ghsa, fork: forkNm}
	baseScope := scope{base: base, ghsa: ghsa}
	for _, tc := range []struct {
		name string
		sc   scope
		args []string
		ok   bool
	}{
		{"base", baseScope, api("GET", "repos/"+base), true},
		{"placeholders", scope{init: true}, api("GET", "repos/{owner}/{repo}"), true},
		{"list", baseScope, api("GET", adv, "--paginate", "-f", "per_page=100", "-f", "state=triage"), true},
		{"one advisory", baseScope, api("GET", adv+"/"+ghsa), true},
		{"create fork", baseScope, api("POST", adv+"/"+ghsa+"/forks"), true},
		{"fork repo", forkScope, api("GET", fork), true},
		{"fork pulls GET", forkScope, api("GET", fork+"/pulls", "-f", "state=open", "-f", "head=acme:b"), true},
		{"fork pulls POST", forkScope, api("POST", fork+"/pulls", "--input", "-"), true},
		{"flag order", baseScope, []string{"api", "repos/" + base, "--method", "GET"}, true},

		{"no method with a field", baseScope, []string{"api", "-f", "state=triage", adv}, false},
		{"no method, fork pulls with a field", forkScope, []string{"api", "-f", "head=a:b", fork + "/pulls"}, false},
		{"no method at all", baseScope, []string{"api", "repos/" + base}, false},
		{"no method, input", forkScope, []string{"api", "--input", "-", fork + "/pulls"}, false},
		{"another repository", baseScope, api("GET", "repos/evil/other"), false},
		{"another repository's advisory forks", baseScope, api("POST", "repos/evil/other/security-advisories/"+ghsa+"/forks"), false},
		{"another repository's list", baseScope, api("GET", "repos/evil/other/security-advisories", "--paginate"), false},
		{"another owner's fork pulls", forkScope, api("POST", "repos/evil/foo-ghsa-aaaa-bbbb-cccc/pulls", "--input", "-"), false},
		{"another advisory's fork", forkScope, api("GET", otherFork), false},
		{"another advisory's fork pulls", forkScope, api("POST", otherFork+"/pulls", "--input", "-"), false},
		{"another advisory's id", baseScope, api("POST", adv+"/GHSA-zzzz-zzzz-zzzz/forks"), false},
		{"another advisory's id GET", baseScope, api("GET", adv+"/GHSA-zzzz-zzzz-zzzz"), false},
		{"dot segments", baseScope, api("GET", "repos/../.."), false},
		{"dot segments in the path", baseScope, api("POST", "repos/x/../security-advisories/"+ghsa+"/forks"), false},
		{"dot segments back to the base", baseScope, api("GET", "repos/"+base+"/../"+base), false},
		{"dot repo", scope{base: "../x"}, api("GET", "repos/../x"), false},
		{"no advisory in scope", scope{base: base}, api("POST", adv+"/"+ghsa+"/forks"), false},
		{"no fork in scope", baseScope, api("GET", fork), false},
		{"init scope, other path", scope{init: true}, api("GET", "repos/"+base), false},
		{"base scope, placeholder", baseScope, api("GET", "repos/{owner}/{repo}"), false},
		{"input twice", forkScope, api("POST", fork+"/pulls", "--input", "-", "--input", "-"), false},
		{"paginate twice", baseScope, api("GET", adv, "--paginate", "--paginate"), false},
		{"field twice", baseScope, api("GET", adv, "-f", "state=a", "-f", "state=b"), false},
		{"method twice", baseScope, append(api("GET", "repos/"+base), "-X", "POST"), false},

		{"issue create", baseScope, []string{"issue", "create", "--title", "x"}, false},
		{"pr create", baseScope, []string{"pr", "create"}, false},
		{"repo view (graphql)", baseScope, []string{"repo", "view", base}, false},
		{"graphql", baseScope, api("POST", "graphql", "--input", "-"), false},
		{"advisory PATCH", baseScope, api("PATCH", adv+"/"+ghsa), false},
		{"advisory PUT", baseScope, api("PUT", adv+"/"+ghsa), false},
		{"advisory DELETE", baseScope, api("DELETE", adv+"/"+ghsa), false},
		{"advisory POST (create)", baseScope, api("POST", adv, "--input", "-"), false},
		{"advisory comments", baseScope, api("POST", adv+"/"+ghsa+"/comments"), false},
		{"CVE request", baseScope, api("POST", adv+"/"+ghsa+"/cve"), false},
		{"advisory GET with garbage id", baseScope, api("GET", adv+"/../../issues"), false},
		{"forks via GET", baseScope, api("GET", adv+"/"+ghsa+"/forks"), false},
		{"pulls on the base GET", baseScope, api("GET", "repos/"+base+"/pulls"), false},
		{"pulls on the base POST", baseScope, api("POST", "repos/"+base+"/pulls", "--input", "-"), false},
		{"pulls on the base as a fork", scope{base: base, ghsa: ghsa, fork: base}, api("POST", "repos/"+base+"/pulls", "--input", "-"), false},
		{"issues on the base", baseScope, api("POST", "repos/"+base+"/issues", "--input", "-"), false},
		{"issues on the fork", forkScope, api("POST", fork+"/issues", "--input", "-"), false},
		{"fork contents", forkScope, api("GET", fork+"/contents/x"), false},
		{"fork pulls merge", forkScope, api("PUT", fork+"/pulls/1/merge"), false},
		{"placeholder POST", scope{init: true}, api("POST", "repos/{owner}/{repo}"), false},
		{"placeholder issues", scope{init: true}, api("GET", "repos/{owner}/{repo}/issues"), false},
		{"hostname flag", baseScope, api("GET", "repos/"+base, "--hostname", "evil.example"), false},
		{"jq flag", baseScope, api("GET", "repos/"+base, "--jq", ".x"), false},
		{"field with a body key", baseScope, api("GET", "repos/"+base, "-f", "title=x"), false},
		{"-F reads a file", baseScope, api("GET", "repos/"+base, "-F", "per_page=@/etc/passwd"), false},
		{"input from a file", forkScope, api("POST", fork+"/pulls", "--input", "/etc/passwd"), false},
		{"GET with input", forkScope, api("GET", fork+"/pulls", "--input", "-"), false},
		{"POST with a field", baseScope, api("POST", adv+"/"+ghsa+"/forks", "-f", "state=x"), false},
		{"two endpoints", baseScope, append(api("GET", "repos/"+base), "repos/x/y"), false},
		{"no endpoint", baseScope, []string{"api", "--method", "GET"}, false},
		{"absolute URL", baseScope, api("GET", "https://evil.example/repos/"+base), false},
		{"query in path", baseScope, api("GET", "repos/"+base+"?x=1"), false},
		{"trailing slash", baseScope, api("GET", "repos/"+base+"/"), false},
		{"upper-case id", baseScope, api("GET", adv+"/GHSA-ABCD-1234-WXYZ"), false},
		{"lower-case method", baseScope, api("get", "repos/"+base), false},
		{"joined method", baseScope, []string{"api", "-XPOST", adv + "/" + ghsa + "/forks"}, false},
		{"method=", baseScope, []string{"api", "--method=POST", adv + "/" + ghsa + "/forks"}, false},
		{"empty", baseScope, nil, false},
		{"auth", baseScope, []string{"auth", "token"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := c.allow(tc.sc, tc.args)
			if (err == nil) != tc.ok {
				t.Fatalf("allow(%+v, %v) = %v, want ok=%v", tc.sc, tc.args, err, tc.ok)
			}
		})
	}
}

// A refusal happens before the runner is called.
func TestRefusalRunsNothing(t *testing.T) {
	c, f := newFake(nil)
	sc := scope{base: base, ghsa: ghsa}
	if _, err := c.call(context.Background(), sc, "", "issue", "create"); err == nil {
		t.Fatal("issue create allowed")
	}
	if _, err := c.call(context.Background(), sc, "", "api", "--method", "PATCH", "repos/"+base+"/security-advisories/"+ghsa); err == nil {
		t.Fatal("PATCH allowed")
	}
	if _, err := c.call(context.Background(), sc, "", "api", "-f", "state=x", "repos/"+base+"/security-advisories"); err == nil {
		t.Fatal("a call without a method allowed")
	}
	if len(f.calls) != 0 {
		t.Fatalf("gh ran %d times for refused calls", len(f.calls))
	}
}

func TestBaseIsNeverAFork(t *testing.T) {
	c, f := newFake(map[string]string{})
	c.note("acme/widget-ghsa-abcd-1234-wxyz") // a base that looks like a fork
	if err := c.allow(scope{ghsa: ghsa, fork: forkNm}, []string{"api", "--method", "POST", "--input", "-", "repos/acme/widget-ghsa-abcd-1234-wxyz/pulls"}); err == nil {
		t.Fatal("pulls on a known base allowed")
	}
	fk := mustFork(t)
	if _, err := c.OpenPR(context.Background(), fk, appbacklog.ForkPR{Title: "t", Head: "h", Base: "main"}); err == nil {
		t.Fatal("OpenPR on the base allowed")
	}
	if _, err := c.FindPR(context.Background(), fk, "h"); err == nil {
		t.Fatal("FindPR on the base allowed")
	}
	if err := c.Push(context.Background(), fk, t.TempDir(), strings.Repeat("a", 40), "b"); err == nil || !strings.Contains(err.Error(), "base") {
		t.Fatalf("Push to the base: %v", err)
	}
	if len(f.calls) != 0 {
		t.Fatal("gh ran")
	}
}

func mustFork(t *testing.T) backlog.Fork {
	t.Helper()
	f, err := backlog.NewFork(base, ghsa, forkNm, forkURL, true)
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestRepoAndDefaultBranch(t *testing.T) {
	c, f := newFake(map[string]string{
		"repos/{owner}/{repo}": `{"full_name":"acme/widget"}`,
		"repos/acme/widget":    `{"default_branch":"trunk"}`,
	})
	if r, err := c.Repo(context.Background()); err != nil || r != base {
		t.Fatalf("Repo = %q %v", r, err)
	}
	if b, err := c.DefaultBranch(context.Background(), base); err != nil || b != "trunk" {
		t.Fatalf("DefaultBranch = %q %v", b, err)
	}
	for _, c := range f.calls {
		if c.args[0] != "api" {
			t.Fatalf("not gh api: %v", c.args)
		}
	}
	for _, bad := range []string{`{"full_name":"nope"}`, `{`, `{}`} {
		c, _ := newFake(map[string]string{"repos/{owner}/{repo}": bad})
		if _, err := c.Repo(context.Background()); err == nil {
			t.Errorf("Repo accepted %s", bad)
		}
	}
	c, _ = newFake(map[string]string{"repos/acme/widget": `{}`})
	if _, err := c.DefaultBranch(context.Background(), base); err == nil {
		t.Error("empty default branch accepted")
	}
	if _, err := c.DefaultBranch(context.Background(), "../x"); err == nil {
		t.Error("bad repo accepted")
	}
}

func advJSON(id, state string, sev string) string {
	return `{"ghsa_id":"` + id + `","summary":"S","description":null,"severity":` + sev + `,"state":"` + state +
		`","html_url":"https://github.com/acme/widget/security/advisories/` + id + `","created_at":"2025-01-02T03:04:05Z",` +
		`"cwe_ids":["CWE-79"],"cwes":[{"cwe_id":"CWE-79"},{"cwe_id":"CWE-22"}],"vulnerabilities":[{"package":{"name":"pkg"}},{"package":null},{"package":{"name":"pkg"}}]}`
}

func TestAdvisories(t *testing.T) {
	ep := "repos/acme/widget/security-advisories"
	page1 := `[` + advJSON("GHSA-aaaa-aaaa-aaaa", "triage", `"HIGH"`) + `,` + advJSON("GHSA-bbbb-bbbb-bbbb", "withdrawn", `"low"`) + `]`
	page2 := `[` + advJSON("GHSA-cccc-cccc-cccc", "triage", `null`) + `]`
	c, f := newFake(map[string]string{ep: page1 + "\n" + page2})
	got, err := c.Advisories(context.Background(), base, []string{"triage"})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].GHSA != "GHSA-aaaa-aaaa-aaaa" || got[1].GHSA != "GHSA-cccc-cccc-cccc" {
		t.Fatalf("got %+v (withdrawn must be dropped)", got)
	}
	if got[0].Severity != "high" || got[1].Severity != "unknown" {
		t.Fatalf("severities %q %q", got[0].Severity, got[1].Severity)
	}
	a := got[0]
	if a.Description != "" || a.State != "triage" || a.Created.Year() != 2025 || len(a.CWEs) != 2 || len(a.Packages) != 1 || a.URL == "" {
		t.Fatalf("fields: %+v", a)
	}
	args := strings.Join(f.calls[0].args, " ")
	for _, want := range []string{"--paginate", "per_page=100", "state=triage", "--method GET"} {
		if !strings.Contains(args, want) {
			t.Errorf("args %q lack %q", args, want)
		}
	}
	// One call per state; an advisory is listed once.
	f.reply[ep] = page1
	got, err = c.Advisories(context.Background(), base, []string{"triage", "draft"})
	if err != nil || len(got) != 1 || len(f.calls) != 3 {
		t.Fatalf("two states: %d advisories, %d calls, %v", len(got), len(f.calls)-1, err)
	}
	// Nothing listed is an empty list, not an error.
	f.reply[ep] = ""
	if got, err := c.Advisories(context.Background(), base, []string{"triage"}); err != nil || len(got) != 0 {
		t.Fatalf("empty = %v %v", got, err)
	}
}

// Anyone can file an advisory, so its text may try to drive the terminal it is
// shown on. Nothing that can is let in.
func TestAdvisoriesAreClean(t *testing.T) {
	bad := `\u001b[2J\u001b]52;c;eA==\u0007\u009b1m\u202e\u200b\r`
	ep := "repos/acme/widget/security-advisories"
	c, _ := newFake(map[string]string{ep: `[{"ghsa_id":"GHSA-aaaa-aaaa-aaaa","summary":"Path` + bad + `\ntraversal ","description":"one` + bad + `\n\ttwo",` +
		`"severity":"hi` + bad + `gh","state":"triage","html_url":"https://github.com/` + bad + `x","cwe_ids":["CWE` + bad + `-79"],` +
		`"vulnerabilities":[{"package":{"name":"p` + bad + `kg"}}]}]`})
	got, err := c.Advisories(context.Background(), base, []string{"triage"})
	if err != nil || len(got) != 1 {
		t.Fatalf("got %+v, %v", got, err)
	}
	a := got[0]
	for name, s := range map[string]string{"summary": a.Summary, "severity": a.Severity, "state": a.State, "url": a.URL,
		"cwes": strings.Join(a.CWEs, ","), "packages": strings.Join(a.Packages, ","), "description": strings.NewReplacer("\n", "", "\t", "").Replace(a.Description)} {
		if s == "" || strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }) {
			t.Errorf("%s = %q", name, s)
		}
	}
	if !strings.HasPrefix(a.Summary, "Path") || !strings.HasSuffix(a.Summary, " traversal") || !strings.HasSuffix(a.Description, "\n\ttwo") {
		t.Errorf("summary %q, description %q", a.Summary, a.Description)
	}
}

func TestAdvisoriesErrors(t *testing.T) {
	ep := "repos/acme/widget/security-advisories"
	c, f := newFake(map[string]string{})
	f.errs[ep] = errors.New("gh api: exit status 1: gh: Not Found (HTTP 404)")
	if _, err := c.Advisories(context.Background(), base, []string{"triage"}); err == nil || !strings.Contains(err.Error(), "404") {
		t.Fatalf("404 = %v", err)
	}
	delete(f.errs, ep)
	for name, body := range map[string]string{
		"not json":      `nope`,
		"object":        `{"message":"x"}`,
		"bad entry":     `[{"ghsa_id":"GHSA-aaaa-aaaa-aaaa","summary":5}]`,
		"malformed id":  `[{"ghsa_id":"x","state":"triage"}]`,
		"second broken": `[` + advJSON("GHSA-aaaa-aaaa-aaaa", "triage", `null`) + `] [`,
	} {
		f.reply[ep] = body
		if _, err := c.Advisories(context.Background(), base, []string{"triage"}); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	if _, err := c.Advisories(context.Background(), "bad", []string{"triage"}); err == nil {
		t.Error("bad repo accepted")
	}
}

func TestFind(t *testing.T) {
	advEp := "repos/acme/widget/security-advisories/GHSA-abcd-1234-wxyz"
	forkEp := "repos/" + forkNm
	c, f := newFake(map[string]string{advEp: `{"private_fork":null}`})
	_, exists, ready, err := c.Find(context.Background(), base, "ghsa-ABCD-1234-wxyz")
	if err != nil || exists || ready {
		t.Fatalf("no fork: %v %v %v", exists, ready, err)
	}
	f.reply[advEp] = `{"private_fork":{"full_name":"` + forkNm + `"}}`
	f.errs[forkEp] = errors.New("gh api: exit status 1: gh: Not Found (HTTP 404)")
	_, exists, ready, err = c.Find(context.Background(), base, ghsa)
	if err != nil || !exists || ready {
		t.Fatalf("not ready: %v %v %v", exists, ready, err)
	}
	delete(f.errs, forkEp)
	f.reply[forkEp] = `{"full_name":"` + forkNm + `","private":true,"clone_url":"` + forkURL + `"}`
	fk, exists, ready, err := c.Find(context.Background(), base, ghsa)
	if err != nil || !exists || !ready || fk.Name() != forkNm || fk.URL() != forkURL {
		t.Fatalf("ready: %+v %v %v %v", fk, exists, ready, err)
	}
	// Any other error is an error.
	f.errs[forkEp] = errors.New("HTTP 500")
	if _, exists, _, err := c.Find(context.Background(), base, ghsa); err == nil || !exists {
		t.Fatalf("500 = %v %v", exists, err)
	}
	delete(f.errs, forkEp)
	// A fork NewFork refuses is an error, never another target.
	for name, body := range map[string]string{
		"public": `{"full_name":"` + forkNm + `","private":false,"clone_url":"` + forkURL + `"}`,
		// A renamed fork that is public is first of all public.
		"public other repo": `{"full_name":"acme/other-ghsa-abcd-1234-wxyz","private":false,"clone_url":"https://github.com/acme/other-ghsa-abcd-1234-wxyz.git"}`,
		"other repo":        `{"full_name":"acme/other-ghsa-abcd-1234-wxyz","private":true,"clone_url":"https://github.com/acme/other-ghsa-abcd-1234-wxyz.git"}`,
		"ssh url":           `{"full_name":"` + forkNm + `","private":true,"clone_url":"git@github.com:` + forkNm + `.git"}`,
		"not json":          `x`,
	} {
		f.reply[forkEp] = body
		_, _, ready, err := c.Find(context.Background(), base, ghsa)
		if err == nil || ready {
			t.Errorf("%s accepted", name)
		}
		if errors.Is(err, backlog.ErrForkRefused) != (name != "not json") || errors.Is(err, backlog.ErrForkNotPrivate) != strings.HasPrefix(name, "public") {
			t.Errorf("%s: wrong kind of error: %v", name, err)
		}
	}
	for name, adv := range map[string]string{
		"the base":      `{"private_fork":{"full_name":"acme/widget"}}`,
		"other owner":   `{"private_fork":{"full_name":"evil/widget-ghsa-abcd-1234-wxyz"}}`,
		"wrong id":      `{"private_fork":{"full_name":"acme/widget-ghsa-zzzz-zzzz-zzzz"}}`,
		"advisory junk": `[`,
	} {
		f.reply[advEp] = adv
		n := len(f.calls)
		_, _, _, err := c.Find(context.Background(), base, ghsa)
		if err == nil {
			t.Errorf("%s accepted", name)
		}
		if errors.Is(err, backlog.ErrForkRefused) != (name != "advisory junk") {
			t.Errorf("%s: wrong kind of error: %v", name, err)
		}
		if name != "advisory junk" && len(f.calls) != n+1 {
			t.Errorf("%s: a refused fork was still fetched", name)
		}
	}
	if _, _, _, err := c.Find(context.Background(), base, "../x"); err == nil {
		t.Error("bad id")
	}
}

func TestCreate(t *testing.T) {
	c, f := newFake(map[string]string{"repos/acme/widget/security-advisories/GHSA-abcd-1234-wxyz/forks": `{}`})
	if err := c.Create(context.Background(), base, ghsa); err != nil {
		t.Fatal(err)
	}
	if a := strings.Join(f.calls[0].args, " "); a != "api --method POST repos/acme/widget/security-advisories/GHSA-abcd-1234-wxyz/forks" || f.calls[0].stdin != "" {
		t.Fatalf("call = %q", a)
	}
	f.errs["repos/acme/widget/security-advisories/GHSA-abcd-1234-wxyz/forks"] = errors.New("gh: Unprocessable Entity (HTTP 422)")
	if err := c.Create(context.Background(), base, ghsa); err == nil {
		t.Fatal("422 swallowed")
	}
	if err := c.Create(context.Background(), base, "nope"); err == nil {
		t.Fatal("bad id")
	}
}

func TestPullRequests(t *testing.T) {
	pulls := "repos/" + forkNm + "/pulls"
	c, f := newFake(map[string]string{pulls: `[{"html_url":"https://github.com/x/pull/1","head":{"ref":"other"}},{"html_url":"https://github.com/x/pull/2","head":{"ref":"lane"}}]`})
	fk := mustFork(t)
	url, err := c.FindPR(context.Background(), fk, "lane")
	if err != nil || url != "https://github.com/x/pull/2" {
		t.Fatalf("FindPR = %q %v", url, err)
	}
	if url, _ := c.FindPR(context.Background(), fk, "nolane"); url != "" {
		t.Fatalf("FindPR for another branch = %q", url)
	}
	if a := strings.Join(f.calls[0].args, " "); !strings.Contains(a, "head=acme:lane") {
		t.Fatalf("args %q", a)
	}
	f.reply[pulls] = `{"html_url":"https://github.com/x/pull/9"}`
	title, body := "fix(security): enforce Z", "SECRET-BODY with \"quotes\" and\nnewlines"
	url, err = c.OpenPR(context.Background(), fk, appbacklog.ForkPR{Title: title, Body: body, Head: "lane", Base: "main"})
	if err != nil || url != "https://github.com/x/pull/9" {
		t.Fatalf("OpenPR = %q %v", url, err)
	}
	last := f.calls[len(f.calls)-1]
	if strings.Contains(strings.Join(last.args, " "), "SECRET") || strings.Contains(strings.Join(last.args, " "), "enforce") {
		t.Fatalf("title or body on the command line: %v", last.args)
	}
	for _, want := range []string{`"title":"fix(security): enforce Z"`, `"head":"lane"`, `"base":"main"`, `SECRET-BODY`} {
		if !strings.Contains(last.stdin, want) {
			t.Errorf("stdin lacks %s: %s", want, last.stdin)
		}
	}
	for _, pr := range []appbacklog.ForkPR{{Title: " ", Head: "h", Base: "b"}, {Title: "t", Head: "-x", Base: "b"}, {Title: "t", Head: "h", Base: "a..b"}} {
		if _, err := c.OpenPR(context.Background(), fk, pr); err == nil {
			t.Errorf("OpenPR accepted %+v", pr)
		}
	}
	f.reply[pulls] = `{}`
	if _, err := c.OpenPR(context.Background(), fk, appbacklog.ForkPR{Title: "t", Head: "h", Base: "b"}); err == nil {
		t.Error("an answer without a URL accepted")
	}
	f.reply[pulls] = `x`
	if _, err := c.FindPR(context.Background(), fk, "lane"); err == nil {
		t.Error("junk list accepted")
	}
	if _, err := c.FindPR(context.Background(), backlog.Fork{}, "lane"); err == nil {
		t.Error("zero fork accepted")
	}
	if _, err := c.FindPR(context.Background(), fk, "-bad"); err == nil {
		t.Error("bad branch accepted")
	}
}

func TestContextAndTimeout(t *testing.T) {
	block := func(ctx context.Context, _ string, _ ...string) ([]byte, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	c := NewWith(block)
	c.timeout = 1 // nanosecond: the deadline has passed when gh is asked
	if _, err := c.DefaultBranch(context.Background(), base); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("timeout = %v", err)
	}
	c = NewWith(block)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := c.Repo(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel = %v", err)
	}
}

func TestCleanErrRemovesTokens(t *testing.T) {
	got := cleanErr("bad credentials ghp_abcdef0123456789 and github_pat_11AAA_xyz\nsecond line")
	if strings.Contains(got, "ghp_") || strings.Contains(got, "github_pat_") || strings.Contains(got, "second") {
		t.Fatalf("cleanErr = %q", got)
	}
	if long := cleanErr(strings.Repeat("x", 500)); len(long) > 210 {
		t.Fatalf("long error kept: %d", len(long))
	}
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// pushWorld is two bare repositories, the fork and the base, and a lane's
// clone with one commit on its branch. The test's global git configuration
// maps the fork's https URL to the bare fork.
type pushWorld struct{ tmp, forkBare, baseBare, cfg, dir, sha string }

func newPushWorld(t *testing.T) pushWorld {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	tmp, _ := filepath.EvalSymlinks(t.TempDir())
	w := pushWorld{tmp: tmp, forkBare: filepath.Join(tmp, "fork.git"), baseBare: filepath.Join(tmp, "base.git"),
		cfg: filepath.Join(tmp, "gitconfig"), dir: filepath.Join(tmp, "lane")}
	os.MkdirAll(filepath.Join(tmp, "home"), 0o755)
	os.WriteFile(w.cfg, []byte("[user]\n\tname = t\n\temail = t@example.com\n[url \""+w.forkBare+"\"]\n\tinsteadOf = "+forkURL+"\n[credential]\n\thelper =\n"), 0o600)
	t.Setenv("HOME", filepath.Join(tmp, "home"))
	t.Setenv("GIT_CONFIG_GLOBAL", w.cfg)
	t.Setenv("GIT_CONFIG_SYSTEM", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	runGit(t, tmp, "init", "--quiet", "--bare", "-b", "main", w.forkBare)
	runGit(t, tmp, "init", "--quiet", "--bare", "-b", "main", w.baseBare)
	runGit(t, tmp, "init", "--quiet", "-b", "main", w.dir)
	runGit(t, w.dir, "remote", "add", "origin", forkURL)
	w.mark(t, w.commit(t, "a.txt"), forkURL)
	runGit(t, w.dir, "switch", "--quiet", "-c", "loops/hardening-1-1")
	w.sha = w.commit(t, "b.txt")
	return w
}

// mark makes the repository a lane's clone of fork, as gitworktree writes it.
func (w pushWorld) mark(t *testing.T, base, fork string) {
	t.Helper()
	runGit(t, w.dir, "update-ref", "refs/loops/base", base)
	runGit(t, w.dir, "config", "remote.origin.url", fork)
	os.WriteFile(filepath.Join(w.dir, ".git", "loops-clone"), []byte("base "+base+"\nfork "+fork+"\n"), 0o600)
}

func (w pushWorld) commit(t *testing.T, name string) string {
	t.Helper()
	os.WriteFile(filepath.Join(w.dir, name), []byte(name+"\n"), 0o644)
	runGit(t, w.dir, "add", name)
	runGit(t, w.dir, "commit", "--quiet", "-m", name)
	return runGit(t, w.dir, "rev-parse", "HEAD")
}

func TestPush(t *testing.T) {
	w := newPushWorld(t)
	// A hook of the clone never runs.
	mark := filepath.Join(w.tmp, "hook-ran")
	os.MkdirAll(filepath.Join(w.dir, ".git", "hooks"), 0o755)
	for _, h := range []string{"pre-push", "reference-transaction"} {
		os.WriteFile(filepath.Join(w.dir, ".git", "hooks", h), []byte("#!/bin/sh\ntouch '"+mark+"'\nexit 1\n"), 0o755)
	}
	c := NewWith(nil)
	fk := mustFork(t)
	if err := c.Push(context.Background(), fk, w.dir, w.sha, "loops/hardening-1-1"); err != nil {
		t.Fatalf("push: %v", err)
	}
	if got := runGit(t, w.forkBare, "rev-parse", "refs/heads/loops/hardening-1-1"); got != w.sha {
		t.Fatalf("fork branch = %s, want %s", got, w.sha)
	}
	if out := runGit(t, w.baseBare, "for-each-ref"); out != "" {
		t.Fatalf("the base repository gained refs: %s", out)
	}
	if _, err := os.Stat(mark); err == nil {
		t.Fatal("a planted hook ran")
	}
	os.RemoveAll(filepath.Join(w.dir, ".git", "hooks"))
	// Never forced: a branch that moved elsewhere is refused.
	runGit(t, w.dir, "switch", "--quiet", "-c", "other", "main")
	other := w.commit(t, "c.txt")
	if err := c.Push(context.Background(), fk, w.dir, other, "loops/hardening-1-1"); err == nil {
		t.Fatal("a non-fast-forward push was accepted")
	}
	if got := runGit(t, w.forkBare, "rev-parse", "refs/heads/loops/hardening-1-1"); got != w.sha {
		t.Fatal("the fork's branch moved")
	}
	// Bad input never reaches git.
	for _, tc := range []struct{ sha, branch string }{{"abc", "b"}, {w.sha, "-f"}, {w.sha, "a..b"}, {w.sha, ""}, {"--all", "b"}} {
		if err := c.Push(context.Background(), fk, w.dir, tc.sha, tc.branch); err == nil {
			t.Errorf("Push(%q, %q) accepted", tc.sha, tc.branch)
		}
	}
	if err := c.Push(context.Background(), backlog.Fork{}, w.dir, w.sha, "b"); err == nil {
		t.Error("zero fork accepted")
	}
	if err := c.Push(context.Background(), fk, filepath.Join(w.tmp, "nope"), w.sha, "b"); err == nil {
		t.Error("missing directory accepted")
	}
	// A push the transport refuses is an error.
	os.WriteFile(w.cfg, []byte("[url \""+filepath.Join(w.tmp, "missing.git")+"\"]\n\tinsteadOf = "+forkURL+"\n"), 0o600)
	if err := c.Push(context.Background(), fk, w.dir, w.sha, "second"); err == nil {
		t.Error("push to a missing fork succeeded")
	}
}

// TestPushRefusesPlants: nothing is pushed from a repository that is not a
// lane's clone, or whose .git could run a program or point elsewhere.
func TestPushRefusesPlants(t *testing.T) {
	for name, tc := range map[string]struct {
		plant func(t *testing.T, w pushWorld) (dir string)
		want  string
	}{
		"clean filter": {func(t *testing.T, w pushWorld) string {
			runGit(t, w.dir, "config", "filter.pwn.clean", "cat; echo $GH_TOKEN >> '"+filepath.Join(w.tmp, "ran")+"'")
			os.MkdirAll(filepath.Join(w.dir, ".git", "info"), 0o755)
			os.WriteFile(filepath.Join(w.dir, ".git", "info", "attributes"), []byte("* filter=pwn\n"), 0o644)
			os.WriteFile(filepath.Join(w.dir, "a.txt"), []byte("A.txt\n"), 0o644)
			return w.dir
		}, "filter.pwn.clean"},
		"url rewrite to the base": {func(t *testing.T, w pushWorld) string {
			runGit(t, w.dir, "config", "url."+w.baseBare+".insteadOf", forkURL)
			return w.dir
		}, ".insteadof"},
		"push url": {func(t *testing.T, w pushWorld) string {
			runGit(t, w.dir, "config", "remote.origin.pushurl", w.baseBare)
			return w.dir
		}, "remote.origin.pushurl"},
		"alternates": {func(t *testing.T, w pushWorld) string {
			os.WriteFile(filepath.Join(w.dir, ".git", "objects", "info", "alternates"), []byte(w.baseBare+"/objects\n"), 0o644)
			return w.dir
		}, "alternates"},
		"linked worktree": {func(t *testing.T, w pushWorld) string {
			wt := filepath.Join(w.tmp, "wt")
			runGit(t, w.dir, "worktree", "add", "--quiet", "--detach", wt)
			return wt
		}, "not a clone"},
		"not a lane's clone": {func(t *testing.T, w pushWorld) string {
			os.Remove(filepath.Join(w.dir, ".git", "loops-clone"))
			return w.dir
		}, "not a clone"},
		"empty marker": {func(t *testing.T, w pushWorld) string {
			os.WriteFile(filepath.Join(w.dir, ".git", "loops-clone"), nil, 0o600)
			return w.dir
		}, "not a clone"},
		"origin elsewhere": {func(t *testing.T, w pushWorld) string {
			runGit(t, w.dir, "config", "remote.origin.url", w.baseBare)
			return w.dir
		}, "origin"},
		"a clone of another fork": {func(t *testing.T, w pushWorld) string {
			w.mark(t, runGit(t, w.dir, "rev-parse", "main"), "https://github.com/acme/widget-ghsa-zzzz-zzzz-zzzz.git")
			return w.dir
		}, "another fork"},
		"newline in the path": {func(t *testing.T, w pushWorld) string {
			dir := filepath.Join(w.tmp, "a\nb")
			if err := os.Rename(w.dir, dir); err != nil {
				t.Skip(err)
			}
			return dir
		}, "line break"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newPushWorld(t)
			dir := tc.plant(t, w)
			t.Setenv("GH_TOKEN", "sentinel")
			err := NewWith(nil).Push(context.Background(), mustFork(t), dir, w.sha, "loops/hardening-1-1")
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want one naming %q", err, tc.want)
			}
			if _, err := os.Stat(filepath.Join(w.tmp, "ran")); err == nil {
				t.Error("the planted filter ran")
			}
			if out := runGit(t, w.forkBare, "for-each-ref") + runGit(t, w.baseBare, "for-each-ref"); out != "" {
				t.Errorf("something was pushed: %s", out)
			}
		})
	}
}

// TestPushCredentials: of all the git calls only the final push, from the
// throwaway repository, has the user's credentials, and none has an inherited
// redirection.
func TestPushCredentials(t *testing.T) {
	w := newPushWorld(t)
	real, _ := exec.LookPath("git")
	bin, log := filepath.Join(w.tmp, "bin"), filepath.Join(w.tmp, "log")
	os.MkdirAll(bin, 0o755)
	os.WriteFile(filepath.Join(bin, "git"), []byte("#!/bin/sh\necho \"token=$GH_TOKEN dir=$GIT_DIR cwd=$(pwd) args=$*\" >> '"+log+"'\nexec '"+real+"' \"$@\"\n"), 0o755)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GH_TOKEN", "sentinel")
	t.Setenv("GIT_DIR", "redirected")
	err := NewWith(nil).Push(context.Background(), mustFork(t), w.dir, w.sha, "loops/hardening-1-1")
	os.Unsetenv("GIT_DIR")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(log)
	pushes := 0
	for _, line := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		push := strings.Contains(line, " push ")
		if push {
			pushes++
			if !strings.Contains(line, "push.git args=") {
				t.Errorf("the push runs outside the throwaway repository: %s", line)
			}
		}
		if got := strings.Contains(line, "token=sentinel"); got != push {
			t.Errorf("credentials = %v: %s", got, line)
		}
		if strings.Contains(line, "redirected") {
			t.Errorf("inherited GIT_DIR: %s", line)
		}
	}
	if pushes != 1 {
		t.Errorf("%d pushes, want 1:\n%s", pushes, b)
	}
}
