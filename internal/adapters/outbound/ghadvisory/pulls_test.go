package ghadvisory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/arxdsilva/ai-loops/internal/domain/backlog"
)

const pullsEp = "repos/" + forkNm + "/pulls"

var headSHA = strings.Repeat("ab", 20)

// pull is an entry of GitHub's pull request list, with set merged over a
// valid one. A key with dots reaches into an object.
func pull(n int, set map[string]any) map[string]any {
	p := map[string]any{
		"number": n, "html_url": fmt.Sprintf("https://github.com/%s/pull/%d", forkNm, n), "title": "t", "body": "b", "state": "open",
		"head": map[string]any{"ref": "fix", "sha": headSHA, "repo": map[string]any{"full_name": forkNm}},
		"base": map[string]any{"ref": "main"},
	}
	for k, v := range set {
		at := p
		parts := strings.Split(k, ".")
		for _, part := range parts[:len(parts)-1] {
			at = at[part].(map[string]any)
		}
		at[parts[len(parts)-1]] = v
	}
	return p
}

func pullsJSON(t *testing.T, list ...map[string]any) string {
	t.Helper()
	b, err := json.Marshal(list)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestOpenPulls(t *testing.T) {
	c, f := newFake(map[string]string{pullsEp: pullsJSON(t,
		pull(7, map[string]any{"title": "Fix\x1b[31m it\nnow\u202e", "body": "line 1\nline\u200b 2\x07", "head.ref": "feat/größe#12", "head.repo.full_name": "Stranger/widget"}),
		pull(3, map[string]any{"body": nil, "head.repo": nil, "base.ref": "release/1.x"}),
	)})
	got, err := c.OpenPulls(context.Background(), mustFork(t))
	if err != nil {
		t.Fatal(err)
	}
	u := "https://github.com/" + forkNm + "/pull/"
	want := []backlog.ForkPull{
		{Number: 3, URL: u + "3", Title: "t", HeadRef: "fix", HeadSHA: headSHA, Base: "release/1.x"},
		{Number: 7, URL: u + "7", Title: "Fix[31m it now", Body: "line 1\nline 2", HeadRef: "feat/größe#12", HeadSHA: headSHA, HeadRepo: "Stranger/widget", Base: "main"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("OpenPulls =\n%+v\nwant\n%+v", got, want)
	}
	if len(f.calls) != 1 || f.calls[0].stdin != "" || !slices.Equal(f.calls[0].args, []string{"api", "--method", "GET", "-f", "state=open", "-f", "per_page=100", pullsEp}) {
		t.Errorf("calls = %+v", f.calls)
	}
	f.reply[pullsEp] = `[]`
	if got, err := c.OpenPulls(context.Background(), mustFork(t)); err != nil || len(got) != 0 {
		t.Errorf("no pull requests = %+v, %v", got, err)
	}
}

// The address kept is the one built from the fork and the number: what GitHub
// listed only has to agree with it, in any case.
func TestOpenPullsBuildsTheAddress(t *testing.T) {
	c, _ := newFake(map[string]string{pullsEp: pullsJSON(t, pull(4, map[string]any{"html_url": "https://GitHub.com/ACME/Widget-GHSA-abcd-1234-wxyz/pull/4"}))})
	got, err := c.OpenPulls(context.Background(), mustFork(t))
	if err != nil || len(got) != 1 || got[0].URL != "https://github.com/"+forkNm+"/pull/4" {
		t.Errorf("OpenPulls = %+v, %v", got, err)
	}
}

// A page of 100 may be followed by another, with the reporter's pull request
// on it: it is never taken for the whole list.
func TestOpenPullsRefusesAFullPage(t *testing.T) {
	var list []map[string]any
	for n := range 99 {
		list = append(list, pull(n+1, nil))
	}
	c, f := newFake(map[string]string{pullsEp: pullsJSON(t, list...)})
	if got, err := c.OpenPulls(context.Background(), mustFork(t)); err != nil || len(got) != 99 {
		t.Fatalf("99 = %d, %v", len(got), err)
	}
	f.reply[pullsEp] = pullsJSON(t, append(list, pull(100, nil))...)
	if got, err := c.OpenPulls(context.Background(), mustFork(t)); err == nil || !strings.Contains(err.Error(), "too many to read") || got != nil {
		t.Fatalf("100 = %d, %v", len(got), err)
	}
}

// One entry that cannot be read stops the whole list, so that a reporter's
// pull request never goes unseen, and the error does not repeat its text.
func TestOpenPullsRefusesBadEntries(t *testing.T) {
	for name, set := range map[string]map[string]any{
		"short sha":              {"head.sha": "abcdef1"},
		"upper-case sha":         {"head.sha": strings.Repeat("AB", 20)},
		"sha of no known length": {"head.sha": strings.Repeat("a", 50)},
		"sha as an option":       {"head.sha": "--output=EVIL"},
		"sha with a line":        {"head.sha": headSHA + "\n"},
		"no sha":                 {"head.sha": nil},
		"no ref":                 {"head.ref": nil},
		"ref as an option":       {"head.ref": "--EVIL"},
		"ref with a command":     {"head.ref": "x$(EVIL)"},
		"ref with a backtick":    {"head.ref": "x`EVIL`"},
		"ref with a quote":       {"head.ref": "x'EVIL"},
		"ref with a space":       {"head.ref": "x EVIL"},
		"ref with a line":        {"head.ref": "x\nEVIL"},
		"ref with a direction":   {"head.ref": "x\u202eEVIL"},
		"ref climbs":             {"head.ref": "x/../EVIL"},
		"ref of a reflog":        {"head.ref": "x@{EVIL"},
		"long ref":               {"head.ref": strings.Repeat("x", 300)},
		"bad base":               {"base.ref": "-EVIL"},
		"no base":                {"base.ref": ""},
		"head repo climbs":       {"head.repo.full_name": "../EVIL"},
		"head repo is a URL":     {"head.repo.full_name": "https://EVIL/a/b"},
		"head repo has no name":  {"head.repo": map[string]any{}},
		"no number":              {"number": 0},
		"negative number":        {"number": -1},
		"another pull's URL":     {"html_url": "https://github.com/" + forkNm + "/pull/2"},
		"another repository":     {"html_url": "https://github.com/acme/EVIL/pull/1"},
		"another host":           {"html_url": "https://EVIL/" + forkNm + "/pull/1"},
		"a login in the URL":     {"html_url": "https://u:EVIL@github.com/" + forkNm + "/pull/1"},
		"not https":              {"html_url": "javascript:EVIL"},
		// Letters that Unicode folds to s and k.
		"a long s in the scheme": {"html_url": "http\u017f://github.com/" + forkNm + "/pull/1"},
		"a long s in the name":   {"html_url": "https://github.com/" + strings.Replace(forkNm, "ghsa", "gh\u017fa", 1) + "/pull/1"},
		"more after the number":  {"html_url": "https://github.com/" + forkNm + "/pull/1?EVIL"},
		"no address":             {"html_url": ""},
	} {
		t.Run(name, func(t *testing.T) {
			c, _ := newFake(map[string]string{pullsEp: pullsJSON(t, pull(9, nil), pull(1, set))})
			got, err := c.OpenPulls(context.Background(), mustFork(t))
			if err == nil || got != nil {
				t.Fatalf("accepted: %+v", got)
			}
			if strings.Contains(err.Error(), "EVIL") {
				t.Errorf("the error repeats the text: %v", err)
			}
		})
	}
}

func TestOpenPullsErrors(t *testing.T) {
	for _, body := range []string{``, `null`, `{}`, `x`, `[null]`, `[1]`, `[] []`} {
		c, _ := newFake(map[string]string{pullsEp: body})
		if got, err := c.OpenPulls(context.Background(), mustFork(t)); err == nil {
			t.Errorf("answer %q = %+v", body, got)
		}
	}
	c, f := newFake(nil)
	f.errs[pullsEp] = errors.New("HTTP 500")
	if _, err := c.OpenPulls(context.Background(), mustFork(t)); err == nil || !strings.Contains(err.Error(), "500") {
		t.Errorf("500 = %v", err)
	}
	// No fork, and one that is a known base, are refused before gh runs.
	n := len(f.calls)
	if _, err := c.OpenPulls(context.Background(), backlog.Fork{}); err == nil {
		t.Error("the zero fork was listed")
	}
	c.note(forkNm)
	if _, err := c.OpenPulls(context.Background(), mustFork(t)); err == nil || !strings.Contains(err.Error(), "base") {
		t.Errorf("the base's pulls = %v", err)
	}
	if len(f.calls) != n {
		t.Error("gh ran for a refused fork")
	}
}

// Both new reads stop when the caller does, and after the time limit.
func TestReadsAreBounded(t *testing.T) {
	block := func(ctx context.Context, _ string, _ ...string) ([]byte, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	fk := mustFork(t)
	reads := map[string]func(*Client, context.Context) error{
		"OpenPulls": func(c *Client, ctx context.Context) error { _, err := c.OpenPulls(ctx, fk); return err },
		"Advisory":  func(c *Client, ctx context.Context) error { _, err := c.Advisory(ctx, base, ghsa); return err },
	}
	for _, name := range slices.Sorted(maps.Keys(reads)) {
		c := NewWith(block)
		c.timeout = 1
		if err := reads[name](c, context.Background()); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("%s: timeout = %v", name, err)
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		if err := reads[name](NewWith(block), ctx); !errors.Is(err, context.Canceled) {
			t.Errorf("%s: cancel = %v", name, err)
		}
	}
}
