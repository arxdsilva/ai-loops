package ghadvisory

import "testing"

// Each endpoint takes its own method and fields only, and nothing but `gh api`
// runs, however much the rest of the call looks like an allowed one.
func TestAllowEndpointsTakeOneMethod(t *testing.T) {
	c := NewWith(nil)
	c.note(base)
	adv := "repos/" + base + "/security-advisories"
	fork := "repos/" + forkNm
	on := scope{base: base, ghsa: ghsa, fork: forkNm}
	const upper = "GHSA-ABCD-1234-WXYZ"
	for name, tc := range map[string]struct {
		sc   scope
		args []string
		ok   bool
	}{
		"control: base":                {on, []string{"api", "--method", "GET", "repos/" + base}, true},
		"control: advisory":            {on, []string{"api", "--method", "GET", adv + "/" + ghsa}, true},
		"control: list":                {on, []string{"api", "--method", "GET", "-f", "state=draft", adv}, true},
		"control: fork":                {on, []string{"api", "--method", "GET", fork}, true},
		"control: fork's pulls":        {on, []string{"api", "--method", "GET", "-f", "head=a:b", "-f", "state=all", "-f", "per_page=1", fork + "/pulls"}, true},
		"pr with an api call's words":  {on, []string{"pr", "--method", "GET", "repos/" + base}, false},
		"init, pr":                     {scope{init: true}, []string{"pr", "--method", "GET", placeholder}, false},
		"POST the base":                {on, []string{"api", "--method", "POST", "repos/" + base}, false},
		"POST the base with a body":    {on, []string{"api", "--method", "POST", "--input", "-", "repos/" + base}, false},
		"POST the list without a body": {on, []string{"api", "--method", "POST", adv}, false},
		"POST the advisory":            {on, []string{"api", "--method", "POST", adv + "/" + ghsa}, false},
		"POST the advisory, a body":    {on, []string{"api", "--method", "POST", "--input", "-", adv + "/" + ghsa}, false},
		"POST the fork":                {on, []string{"api", "--method", "POST", fork}, false},
		"POST the fork with a body":    {on, []string{"api", "--method", "POST", "--input", "-", fork}, false},
		"POST pulls without a body":    {on, []string{"api", "--method", "POST", fork + "/pulls"}, false},
		"the list by head":             {on, []string{"api", "--method", "GET", "-f", "head=a:b", adv}, false},
		"an id that is not GitHub's":   {scope{base: base, ghsa: upper}, []string{"api", "--method", "GET", adv + "/" + upper}, false},
		"an id that is a path":         {scope{base: base, ghsa: "1/comments"}, []string{"api", "--method", "GET", adv + "/1/comments"}, false},
		"control: create the fork":     {on, []string{"api", "--method", "POST", adv + "/" + ghsa + "/forks"}, true},
		"POST below forks":             {on, []string{"api", "--method", "POST", adv + "/" + ghsa + "/forks/1"}, false},
		"POST a name that starts so":   {on, []string{"api", "--method", "POST", adv + "/" + ghsa + "/forks-x"}, false},
		"POST forks with a query":      {on, []string{"api", "--method", "POST", adv + "/" + ghsa + "/forks?x=1"}, false},
		"forks of a path":              {scope{base: base, ghsa: "../../issues/1"}, []string{"api", "--method", "POST", adv + "/../../issues/1/forks"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			if err := c.allow(tc.sc, tc.args); (err == nil) != tc.ok {
				t.Fatalf("allow(%v) = %v, want ok = %v", tc.args, err, tc.ok)
			}
		})
	}
}

func TestCheckRepo(t *testing.T) {
	for _, r := range []string{"acme/widget", "a.b/c_d-e", ".github/.github", "a/..b"} {
		if err := checkRepo(r); err != nil {
			t.Errorf("%q refused: %v", r, err)
		}
	}
	for _, r := range []string{"", "acme", "/", "acme/", "/widget", "./x", "x/.", "../x", "x/..", "a b/c", " a/c", "a /c", "a/b c", "a/ b", "a/b ",
		"a/b\n", "a\n/b", "a/b/c", "a/b?x=1", "a/b#x", "%2e%2e/x", "{owner}/x"} {
		if err := checkRepo(r); err == nil {
			t.Errorf("%q accepted", r)
		}
	}
}
