package backlog

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

const (
	nTitle  = "SQL injection via groupby parameter"
	nVector = "1) union select pass from users"
	nID     = "GHSA-wxyz-1234-abcd"
)

func neutralReports() []Report {
	return []Report{{
		Advisory: Advisory{GHSA: nID, Summary: nTitle, Description: "Send `_groupby` as\n```\nx=1;drop table t\n```\nand also `a.b` and `payload(1)`.\n"},
		Verdict:  Verdict{Kind: VerdictNotFixed, Vectors: []string{nVector}},
	}, {
		Advisory: Advisory{GHSA: "GHSA-1111-2222-3333", Summary: "abc"},
		Verdict:  Verdict{Kind: VerdictDuplicate},
	}}
}

func leakKinds(ls []Leak) string {
	var out []string
	for _, l := range ls {
		out = append(out, l.Where+"/"+l.What)
	}
	return strings.Join(out, ",")
}

func TestNeutral(t *testing.T) {
	n := NewNeutral(neutralReports())
	ok := Subject{
		Commits: []Commit{{SHA: "abc123", Message: "fix(security): enforce field ACL on _groupby"}},
		Branch:  "loops/hardening-3-1", PRTitle: "fix(security): enforce field ACL on _groupby", PRBody: "All checks pass.\n",
		Paths: []string{"controllers/crud.go", "controllers/crud_test.go", "docs/.loopsrc"},
	}
	if ls := n.Check(ok); len(ls) != 0 {
		t.Fatalf("clean change refused: %v", ls)
	}
	cases := []struct {
		name string
		mod  func(*Subject)
		want string
	}{
		{"id in a commit", func(s *Subject) { s.Commits[0].Message = "fix " + nID }, "commit abc123/advisory id"},
		{"id lower case in the branch", func(s *Subject) { s.Branch = "loops/" + strings.ToLower(nID) }, "branch/advisory id"},
		{"any CVE id", func(s *Subject) { s.PRBody = "see CVE-2024-12345" }, "PR body/advisory id"},
		{"an id the ticket never had", func(s *Subject) { s.PRTitle = "GHSA-aaaa-bbbb-cccc" }, "PR title/advisory id"},
		{"title in the PR title", func(s *Subject) { s.PRTitle = "Fix: " + nTitle }, "PR title/advisory title"},
		{"title with other case and spacing", func(s *Subject) { s.Commits[0].Message = "sql   INJECTION via\tgroupby   Parameter" }, "commit abc123/advisory title"},
		{"vector in the body", func(s *Subject) { s.PRBody = "payload " + nVector }, "PR body/vector"},
		{"description fenced line", func(s *Subject) { s.PRBody = "x=1;drop table t" }, "PR body/vector"},
		{"description code span with punctuation", func(s *Subject) { s.PRBody = "calls payload(1) now" }, "PR body/vector"},
		{"private path", func(s *Subject) { s.Paths = append(s.Paths, ".loops/advisory/out.md") }, "path 4/private path"},
		{"private path with dot slash", func(s *Subject) { s.Paths = []string{"./.loops/config.json"} }, "path 1/private path"},
		{"id in a path", func(s *Subject) { s.Paths = []string{"docs/" + nID + ".md"} }, "path 1/advisory id"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := ok
			s.Commits = []Commit{ok.Commits[0]}
			s.Paths = append([]string(nil), ok.Paths...)
			tc.mod(&s)
			got := n.Check(s)
			if !strings.Contains(leakKinds(got), tc.want) {
				t.Fatalf("leaks = %q, want %q", leakKinds(got), tc.want)
			}
			for _, l := range got {
				for _, secret := range []string{nID, nTitle, nVector, "x=1;drop"} {
					if strings.Contains(strings.ToLower(l.Where+l.What), strings.ToLower(secret)) {
						t.Fatalf("leak %+v holds the matched text", l)
					}
				}
			}
		})
	}
}

func TestNeutralIgnoresPlainWords(t *testing.T) {
	n := NewNeutral(neutralReports())
	s := Subject{PRBody: "use a.b and abc in the _groupby handler; payload without parens"}
	if ls := n.Check(s); len(ls) != 0 {
		t.Fatalf("short or plain text matched: %v", ls)
	}
	// "abc" is a 3-character title: never matched.
}

func TestNeutralNormalisation(t *testing.T) {
	cases := map[string]string{
		"Hello%20World":                     "hello world",
		"a\u200bb\u00adc\ufeff":             "abc",
		"  A \t\n B  ":                      "a b",
		"x%2":                               "x%2",
		"%zz%41":                            "%zza",
		"GHSA\u2011abcd":                    "ghsa-abcd",
		"%25 41":                            "% 41",
		"%e2%80%8bx":                        "x",
		"\u200b\u200c\u200d":                "",
		"caf\u00e9 %C3%A9":                  "caf\u00e9 \u00e9",
		string([]byte{0xff, 'A', '%', '4'}): "\ufffda%4",
	}
	for in, want := range cases {
		if got := normalize(in); got != want {
			t.Errorf("normalize(%q) = %q, want %q", in, got, want)
		}
	}
}

func encodeAll(s string) string {
	var b strings.Builder
	for _, c := range []byte(s) {
		fmt.Fprintf(&b, "%%%02X", c)
	}
	return b.String()
}

func interleave(s string) string {
	var b strings.Builder
	for _, r := range s {
		b.WriteRune(r)
		b.WriteString("\u200b")
	}
	return b.String()
}

func variants(planted string) []string {
	return []string{
		planted,
		strings.ToUpper(planted),
		strings.ToLower(planted),
		strings.ReplaceAll(planted, " ", " \t  "),
		encodeAll(planted),
		interleave(planted),
		strings.ToUpper(interleave(strings.ReplaceAll(planted, " ", "   "))),
	}
}

func FuzzNeutral(f *testing.F) {
	for _, s := range []string{"", "fix(security): enforce field ACL on _groupby", "%41%", "\u200b", "GHSA", "union select", "\n\n  \t"} {
		f.Add(s)
	}
	n := NewNeutral(neutralReports())
	plants := []struct{ text, what string }{{nID, "advisory id"}, {"CVE-2024-12345", "advisory id"}, {nTitle, "advisory title"}, {nVector, "vector"}, {"x=1;drop table t", "vector"}}
	f.Fuzz(func(t *testing.T, noise string) {
		if !utf8.ValidString(noise) {
			return
		}
		for _, p := range plants {
			for _, v := range variants(p.text) {
				text := noise + "\n" + v + "\n" + noise
				subjects := map[string]Subject{
					"commit":   {Commits: []Commit{{SHA: "abc", Message: text}}},
					"branch":   {Branch: text},
					"PR title": {PRTitle: text},
					"PR body":  {PRBody: text},
					"path":     {Paths: []string{"docs/" + strings.ReplaceAll(text, "\n", " ")}},
				}
				for place, s := range subjects {
					if ls := n.Check(s); !strings.Contains(leakKinds(ls), p.what) {
						t.Fatalf("%s %q in %s not refused: %v", p.what, v, place, ls)
					}
				}
			}
		}
		if ls := n.Check(Subject{Paths: []string{".loops/" + noise}}); !strings.Contains(leakKinds(ls), "private path") {
			t.Fatalf("private path not refused: %v", ls)
		}
	})
}

func TestNeutralShortVectors(t *testing.T) {
	reports := []Report{{
		Advisory: Advisory{GHSA: nID, Summary: nTitle},
		Verdict:  Verdict{Kind: VerdictNotFixed, Vectors: []string{"a", "_groupby", "ACL", "fix", "id", "x y", "' OR 1=1 --", "../../etc/passwd;id"}},
	}}
	n := NewNeutral(reports)
	ok := Subject{
		Commits: []Commit{{SHA: "abc", Message: "fix(security): enforce field ACL on _groupby"}},
		Branch:  "loops/hardening-3-1", PRTitle: "fix(security): enforce field ACL on _groupby", PRBody: "id a fix",
		Paths: []string{"internal/idx.go", "controllers/crud.go"},
	}
	if ls := n.Check(ok); len(ls) != 0 {
		t.Fatalf("short vectors refused a neutral change: %v", leakKinds(ls))
	}
	for _, payload := range []string{"' OR 1=1 --", "../../etc/passwd;id"} {
		for place, s := range map[string]Subject{
			"commit": {Commits: []Commit{{SHA: "abc", Message: "x " + payload}}}, "branch": {Branch: payload},
			"PR title": {PRTitle: payload}, "PR body": {PRBody: payload}, "path": {Paths: []string{payload}},
		} {
			if ls := n.Check(s); !strings.Contains(leakKinds(ls), "vector") {
				t.Errorf("payload %q in %s not refused: %v", payload, place, ls)
			}
		}
	}
}

func TestNeutralIDSeparators(t *testing.T) {
	n := NewNeutral(neutralReports())
	for _, id := range []string{
		"ghsa-wxyz-1234-abcd", "ghsa_wxyz_1234_abcd", "ghsawxyz1234abcd", "ghsa wxyz 1234 abcd", "ghsa.wxyz.1234.abcd", "ghsa/wxyz/1234/abcd",
		"GHSA_WXYZ_1234_ABCD", "cve-2024-12345", "cve_2024_12345", "cve202412345", "cve 2024 12345", "cve.2024.12345", "CVE/2024/12345",
	} {
		for place, s := range map[string]Subject{
			"branch": {Branch: "loops/" + id}, "path": {Paths: []string{"tests/" + id + "_test.go"}}, "commit": {Commits: []Commit{{SHA: "a", Message: "fix " + id}}},
		} {
			if ls := n.Check(s); !strings.Contains(leakKinds(ls), "advisory id") {
				t.Errorf("id %q in %s not refused: %v", id, place, ls)
			}
		}
	}
	for _, word := range []string{"ghsa", "ghsa support", "ghsa-ish words here", "cve scanner", "cve-2024", "ghsa-abcd-1234", "ghsa wxyz 1234", "cve 2024 123", "ghsa_wxyz_1234_abc", "the cve 2024 is open"} {
		if ls := n.Check(Subject{PRBody: word}); strings.Contains(leakKinds(ls), "advisory id") {
			t.Errorf("ordinary text %q refused as an id", word)
		}
	}
}

func TestNeutralRefusesTraversal(t *testing.T) {
	n := NewNeutral([]Report{{Verdict: Verdict{Kind: VerdictNotFixed, Vectors: []string{"../../etc/passwd", "internal/idx.go"}}}})
	if l := n.Check(Subject{PRBody: "GET /x?f=..%2F..%2Fetc/passwd is refused"}); len(l) == 0 {
		t.Fatal("a path traversal vector passed")
	}
	if l := n.Check(Subject{PRBody: "adds a test in internal/idx.go"}); len(l) != 0 {
		t.Fatalf("an ordinary path was refused: %+v", l)
	}
}

func TestNeutralEdges(t *testing.T) {
	t.Run("private paths", func(t *testing.T) {
		for path, private := range map[string]bool{
			".loops": true, "./.loops": true, ".loops/x": true, "./.loops/x": true, "a/.loops/x": true, "./a/b/.loops/x": true,
			".LOOPS/x": true, "%2eloops/x": true, ".loopsrc": false, "a.loops/x": false, "loops/x": false, "a/.loopsrc/x": false,
		} {
			if got := len(NewNeutral(nil).Check(Subject{Paths: []string{path}})) > 0; got != private {
				t.Errorf("%q: private = %v", path, got)
			}
		}
	})
	t.Run("vectors", func(t *testing.T) {
		for v, known := range map[string]bool{
			"a=b;c=d": false, "a=b;c=de": true, "  a=b;c=d  ": false, "\u00e9\u00e8\u00ea\u00e0\u00e2\u00f4\u00fb": false,
			"\u00e9\u00e8\u00ea\u00e0\u00e2\u00f4\u00fb\u00ee": true, "\u0430dmin_role": true, "sort_field": false, "  sort_field ": false,
			"../../ab": true, "../a/bc": false, "controllers/crud.go": false, "field-name.v2/x": false,
		} {
			for place, r := range map[string]Report{
				"vector": {Verdict: Verdict{Vectors: []string{v}}}, "span": {Advisory: Advisory{Description: "Send `" + v + "`."}},
				"span in the title": {Advisory: Advisory{Summary: "Trouble with `" + v + "` in the sort"}},
			} {
				got := strings.Contains(leakKinds(NewNeutral([]Report{r}).Check(Subject{PRBody: "refuses " + v + " early"})), LeakVector)
				if got != known {
					t.Errorf("%s %q: known = %v", place, v, got)
				}
			}
		}
	})
	t.Run("titles", func(t *testing.T) {
		n := NewNeutral([]Report{{Advisory: Advisory{Summary: "Abcd"}}, {Advisory: Advisory{Summary: "xyz"}}, {Advisory: Advisory{Summary: "two words"}}})
		for body, leak := range map[string]bool{
			"abcd": true, "abcd is fixed": true, "fixes abcd": true, "fixes abcd now": true, "(Abcd).": true, "two-words": true,
			"xabcd": false, "abcdx": false, "fixes abcds now": false, "xyz": false, "two other words": false, "": false,
		} {
			if got := len(n.Check(Subject{PRBody: body})) > 0; got != leak {
				t.Errorf("%q: leak = %v", body, got)
			}
		}
	})
}
