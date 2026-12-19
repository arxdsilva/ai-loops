package ghadvisory

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/arxdsilva/ai-loops/internal/application/ticket"
)

const advEp = "repos/" + base + "/security-advisories/" + ghsa

func TestAdvisory(t *testing.T) {
	c, f := newFake(map[string]string{advEp: `{"ghsa_id":"` + ghsa + `","summary":"Leak\u001b[31m\nin x","description":"one\ntwo\u202e","severity":"HIGH","state":"triage",` +
		`"html_url":"https://github.com/acme/widget/security/advisories/` + ghsa + `","cwe_ids":["CWE-79"],"cwes":[{"cwe_id":"CWE-79"},{"cwe_id":"CWE-22"}]}`})
	// Any spelling of the id asks for, and returns, its canonical form.
	got, err := c.Advisory(context.Background(), base, "ghsa-ABCD-1234-wxyz")
	want := ticket.AdvisoryText{GHSA: ghsa, Title: "Leak[31m in x", Severity: "high", Body: "one\ntwo",
		URL: "https://github.com/acme/widget/security/advisories/" + ghsa, CWEs: []string{"CWE-79", "CWE-22"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("Advisory =\n%+v, %v\nwant\n%+v", got, err, want)
	}
	if len(f.calls) != 1 || f.calls[0].stdin != "" || !slices.Equal(f.calls[0].args, []string{"api", "--method", "GET", advEp}) {
		t.Errorf("calls = %+v", f.calls)
	}
}

func TestAdvisoryRefuses(t *testing.T) {
	for name, body := range map[string]string{
		"another advisory": advJSON("GHSA-zzzz-zzzz-zzzz", "triage", `"high"`),
		"no id":            `{"summary":"S"}`,
		"null":             `null`,
		"a list":           `[` + advJSON(ghsa, "triage", `"high"`) + `]`,
		"not JSON":         `x`,
		"nothing":          ``,
	} {
		c, _ := newFake(map[string]string{advEp: body})
		if got, err := c.Advisory(context.Background(), base, ghsa); err == nil || !reflect.DeepEqual(got, ticket.AdvisoryText{}) {
			t.Errorf("%s: %+v, %v", name, got, err)
		}
	}
	c, f := newFake(nil)
	f.errs[advEp] = errors.New("gh: Not Found (HTTP 404)")
	if _, err := c.Advisory(context.Background(), base, ghsa); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("404 = %v", err)
	}
	// What is no repository or no id is refused before gh runs.
	n := len(f.calls)
	for _, in := range [][2]string{{"../x", ghsa}, {"acme", ghsa}, {"acme/widget/x", ghsa}, {"--jq/x y", ghsa}, {base, "../x"}, {base, ""}, {base, ghsa + "/forks"}} {
		if _, err := c.Advisory(context.Background(), in[0], in[1]); err == nil {
			t.Errorf("Advisory(%q, %q) accepted", in[0], in[1])
		}
	}
	if len(f.calls) != n {
		t.Error("gh ran for a refused argument")
	}
}

// Reading a repository's advisory makes it a base: from then on it is no fork
// to write to.
func TestAdvisoryNotesTheBase(t *testing.T) {
	c, _ := newFake(map[string]string{"repos/" + forkNm + "/security-advisories/" + ghsa: advJSON(ghsa, "triage", `"high"`)})
	if _, err := c.Advisory(context.Background(), forkNm, ghsa); err != nil {
		t.Fatal(err)
	}
	if _, err := c.OpenPulls(context.Background(), mustFork(t)); err == nil || !strings.Contains(err.Error(), "base") {
		t.Errorf("OpenPulls = %v", err)
	}
}
