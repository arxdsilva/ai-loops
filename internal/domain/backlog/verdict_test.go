package backlog

import (
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestParseVerdict(t *testing.T) {
	cases := []struct {
		name     string
		in       string
		kind     VerdictKind
		dup      string
		brief    string
		vectors  []string
		evidence []string
		bad      string
	}{
		{name: "plain not-fixed", in: "Verdict: NOT-FIXED\nFix brief: validate the field\nVectors:\n- `_groupby=a`\n- _select=b\n\nSee controllers/crud.go:120 and crud.go:7-9.",
			kind: VerdictNotFixed, brief: "validate the field", vectors: []string{"_groupby=a", "_select=b"}, evidence: []string{"controllers/crud.go:120", "crud.go:7"}},
		{name: "case and bold", in: "- **verdict**: partial\n**Fix Brief:** do it\n", kind: VerdictPartial, brief: "do it"},
		{name: "bold colon inside", in: "**Verdict:** Not-Fixed\n", kind: VerdictNotFixed},
		{name: "fixed word", in: "verdict: FIXED", kind: VerdictFixed},
		{name: "fixed suffix", in: "Verdict: fixed-in-v1.2", kind: VerdictFixed},
		{name: "invalid", in: "Verdict: INVALID.", kind: VerdictInvalid},
		{name: "duplicate in verdict", in: "Verdict: DUPLICATE-OF ghsa-AAAA-aaaa-aaaa", kind: VerdictDuplicate, dup: "GHSA-aaaa-aaaa-aaaa"},
		{name: "duplicate field wins over verdict", in: "Verdict: NOT-FIXED\nDUPLICATE-OF: GHSA-bbbb-bbbb-bbbb", kind: VerdictDuplicate, dup: "GHSA-bbbb-bbbb-bbbb"},
		{name: "duplicate field, same id twice", in: "Verdict: DUPLICATE-OF GHSA-bbbb-bbbb-bbbb\nDuplicate-Of: GHSA-BBBB-bbbb-bbbb", kind: VerdictDuplicate, dup: "GHSA-bbbb-bbbb-bbbb"},
		{name: "duplicate none", in: "Verdict: NOT-FIXED\nDUPLICATE-OF: none", kind: VerdictNotFixed},
		{name: "duplicate dash", in: "Verdict: PARTIAL\nDUPLICATE-OF: -", kind: VerdictPartial},
		{name: "duplicate empty", in: "Verdict: PARTIAL\nDUPLICATE-OF:\n", kind: VerdictPartial},
		{name: "headings", in: "# Verdict\nNOT-FIXED\n\n## Fix brief\nline one\nline two\n\n## Vectors\n- a b\n- c d\n## Notes\nx.go:3\n", kind: VerdictNotFixed, brief: "line one\nline two", vectors: []string{"a b", "c d"}, evidence: []string{"x.go:3"}},
		{name: "fenced fields are ignored", in: "```\nVerdict: FIXED\n```\nVerdict: NOT-FIXED\n", kind: VerdictNotFixed},
		{name: "fenced heading does not end a section", in: "## Vectors\n```\n# not a heading\n```\n- v1\n## Verdict\nPARTIAL", kind: VerdictPartial, vectors: []string{"# not a heading", "v1"}},
		{name: "evidence in fence still counts", in: "Verdict: NOT-FIXED\n```\na/b.go:5\n```", kind: VerdictNotFixed, evidence: []string{"a/b.go:5"}},
		{name: "crlf", in: "Verdict: NOT-FIXED\r\nFix brief: x\r\n", kind: VerdictNotFixed, brief: "x"},
		{name: "missing verdict", in: "Fix brief: x", bad: "Verdict"},
		{name: "empty", in: "", bad: "Verdict"},
		{name: "repeated verdict", in: "Verdict: FIXED\nVerdict: FIXED", bad: "repeated"},
		{name: "repeated vectors", in: "Verdict: PARTIAL\nVectors: a\nVectors: b", bad: "repeated"},
		{name: "repeated via heading", in: "Verdict: PARTIAL\nFix brief: y\n\n## Fix brief\nx", bad: "repeated"},
		{name: "unknown word", in: "Verdict: MAYBE", bad: "unknown"},
		{name: "empty verdict", in: "Verdict:\n", bad: "Verdict"},
		{name: "not fixed with space", in: "Verdict: NOT FIXED", bad: "unknown"},
		{name: "fixed-", in: "Verdict: FIXED-", bad: "unknown"},
		{name: "duplicate without id", in: "Verdict: DUPLICATE-OF", bad: "GHSA"},
		{name: "duplicate malformed id", in: "Verdict: DUPLICATE-OF GHSA-12", bad: "GHSA"},
		{name: "field malformed id", in: "Verdict: NOT-FIXED\nDUPLICATE-OF: 12", bad: "GHSA"},
		{name: "two canonicals", in: "Verdict: DUPLICATE-OF GHSA-aaaa-aaaa-aaaa\nDUPLICATE-OF: GHSA-bbbb-bbbb-bbbb", bad: "canonical"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v, err := ParseVerdict(tc.in)
			if tc.bad != "" {
				if err == nil || v.Kind != VerdictUnreadable || !strings.Contains(err.Error(), tc.bad) {
					t.Fatalf("got %+v, %v; want unreadable mentioning %q", v, err, tc.bad)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if v.Kind != tc.kind || v.DuplicateOf != tc.dup || v.FixBrief != tc.brief ||
				!reflect.DeepEqual(v.Vectors, tc.vectors) || !reflect.DeepEqual(v.Evidence, tc.evidence) {
				t.Fatalf("got %+v", v)
			}
		})
	}
}

func TestParseVerdictNeverQueuesUnreadable(t *testing.T) {
	v, err := ParseVerdict("Verdict: NOT-FIXED\nVerdict: NOT-FIXED")
	r := Report{Advisory: Advisory{GHSA: gA}, Verdict: v}
	if err == nil {
		t.Fatal("accepted")
	}
	if p := PlanQueue([]Report{r}, AdvisorySettings{}); len(p.Queue) != 0 || len(p.Skips) != 1 || p.Skips[0].Kind != "unreadable" {
		t.Fatalf("plan = %+v", p)
	}
}

// fieldLayouts are verdict files where DUPLICATE-OF, or another field, is not
// where a plain list of fields has it (BACKLOG-ADVISORY §2).
var fieldLayouts = map[string]struct {
	in    string
	kind  VerdictKind // VerdictUnreadable = refused
	brief string
}{
	"control: no heading":               {"Verdict: NOT-FIXED\nDUPLICATE-OF: " + gA + "\n", VerdictDuplicate, ""},
	"control: own headings":             {"## Verdict\nNOT-FIXED\n\n## DUPLICATE-OF\n" + gA + "\n", VerdictDuplicate, ""},
	"next line":                         {"## Verdict\nNOT-FIXED\nDUPLICATE-OF: " + gA + "\n", VerdictDuplicate, ""},
	"after a blank line":                {"## Verdict\n\nNOT-FIXED\n\nDUPLICATE-OF: " + gA + "\n", VerdictDuplicate, ""},
	"crlf":                              {"## Verdict\r\n\r\nNOT-FIXED\r\n\r\nDUPLICATE-OF: " + gA + "\r\n", VerdictDuplicate, ""},
	"crlf without a colon":              {"## Verdict\r\nNOT-FIXED\r\nDUPLICATE-OF " + gA + "\r\n", VerdictDuplicate, ""},
	"list item":                         {"## Verdict\nNOT-FIXED\n- **Duplicate-Of:** " + gA + "\n", VerdictDuplicate, ""},
	"under the fix brief":               {"Verdict: NOT-FIXED\n\n## Fix brief\ncheck it\n\nDUPLICATE-OF: " + gA + "\n", VerdictDuplicate, "check it"},
	"a heading that holds its value":    {"## Verdict: NOT-FIXED\nbecause\nDUPLICATE-OF: " + gA + "\n", VerdictDuplicate, ""},
	"every field under one heading":     {"## Verdict\nNOT-FIXED\nDUPLICATE-OF: none\nFix brief: check it\nVectors:\n- a b\n", VerdictNotFixed, "check it"},
	"none under a heading":              {"## Verdict\nPARTIAL\n\nDUPLICATE-OF: none\n", VerdictPartial, ""},
	"malformed under a heading":         {"## Verdict\nPARTIAL\nDUPLICATE-OF: GHSA-12\n", VerdictUnreadable, ""},
	"a brief that quotes a field":       {"Verdict: NOT-FIXED\n## Fix brief\nthe file said\nVerdict: FIXED\n", VerdictUnreadable, ""},
	"in a fence under a heading":        {"## Verdict\nNOT-FIXED\n```\nDUPLICATE-OF: " + gA + "\nDUPLICATE-OF " + gA + "\n```\n", VerdictNotFixed, ""},
	"in a fence, then a real one":       {"## Verdict\nNOT-FIXED\n```\nDUPLICATE-OF: " + gC + "\n```\nDUPLICATE-OF: " + gA + "\n", VerdictDuplicate, ""},
	"in a fence under the brief":        {"Verdict: PARTIAL\n## Fix brief\nrefuse\n~~~\nVerdict: FIXED\n~~~\nand log\n", VerdictPartial, "refuse\nVerdict: FIXED\nand log"},
	"no colon, line":                    {"Verdict: NOT-FIXED\nDUPLICATE-OF " + gA + "\n", VerdictDuplicate, ""},
	"no colon, after a blank line":      {"Verdict: NOT-FIXED\n\nduplicate-of ghsa-AAAA-aaaa-aaaa\n", VerdictDuplicate, ""},
	"no colon, under a heading":         {"## Verdict\nNOT-FIXED\n\nDUPLICATE-OF " + gA + "\n", VerdictDuplicate, ""},
	"no colon, list item":               {"- Verdict: NOT-FIXED\n- DUPLICATE-OF " + gA + "\n", VerdictDuplicate, ""},
	"no colon, bold name":               {"Verdict: NOT-FIXED\n**DUPLICATE-OF** " + gA + "\n", VerdictDuplicate, ""},
	"no colon, all bold":                {"Verdict: NOT-FIXED\n**DUPLICATE-OF " + gA + "**\n", VerdictDuplicate, ""},
	"no colon, heading":                 {"Verdict: NOT-FIXED\n### DUPLICATE-OF " + gA + "\n", VerdictDuplicate, ""},
	"no colon, marks around the id":     {"Verdict: NOT-FIXED\nDUPLICATE-OF `" + gA + "`, see there\n", VerdictDuplicate, ""},
	"no colon, ends the brief":          {"Verdict: NOT-FIXED\nFix brief: check it\nDUPLICATE-OF " + gA + "\n", VerdictDuplicate, "check it"},
	"no colon and a colon":              {"Verdict: NOT-FIXED\nDUPLICATE-OF " + gA + "\nDUPLICATE-OF: " + gA + "\n", VerdictUnreadable, ""},
	"no colon, no id":                   {"Verdict: NOT-FIXED\nFix brief: check it\nduplicate-of handling stays\n", VerdictUnreadable, ""},
	"no colon, malformed id":            {"Verdict: NOT-FIXED\nFix brief: check it\nDUPLICATE-OF GHSA-12\n", VerdictUnreadable, ""},
	"no colon, the last word":           {"Verdict: NOT-FIXED\nFix brief: check it\nDUPLICATE-OF\n", VerdictNotFixed, "check it\nDUPLICATE-OF"},
	"no colon, no space":                {"Verdict: NOT-FIXED\nDUPLICATE-OF" + gA + "\n", VerdictUnreadable, ""},
	"prose that mentions a duplicate":   {"Verdict: NOT-FIXED\n## Fix brief\nIt looks like a duplicate of " + gA + ", and is not.\nNot a DUPLICATE-OF " + gA + ".\n", VerdictUnreadable, ""},
	"the verdict itself, next line":     {"Verdict:\nDUPLICATE-OF " + gA + "\n", VerdictDuplicate, ""},
	"the verdict itself, heading":       {"## Verdict\n\nDUPLICATE-OF " + gA + "\n", VerdictDuplicate, ""},
	"the verdict itself, then a colon":  {"Verdict:\nDUPLICATE-OF " + gA + ": the same flaw\n", VerdictDuplicate, ""},
	"prose, the words without a hyphen": {"Verdict: NOT-FIXED\n## Fix brief\nThis is not a duplicate of " + gA + ".\nIt looks like a duplicate of: " + gA + ", and is not.\n", VerdictNotFixed, "This is not a duplicate of " + gA + ".\nIt looks like a duplicate of: " + gA + ", and is not."},
	"no verdict word, only the field":   {"## Verdict\nDUPLICATE-OF: " + gA + "\n", VerdictUnreadable, ""},
	"no colon, a verdict in a heading":  {"## Verdict: NOT-FIXED\nDUPLICATE-OF " + gA + "\n", VerdictDuplicate, ""},
	"the verdict itself, lower case":    {"Verdict:\nduplicate-of ghsa-AAAA-aaaa-aaaa\n", VerdictDuplicate, ""},
	"no colon, under an empty brief":    {"Verdict: NOT-FIXED\n## Fix brief\nDUPLICATE-OF " + gA + "\n", VerdictDuplicate, ""},
	"another name before an id":         {"Verdict: NOT-FIXED\nVerdict " + gA + " is its neighbour\n", VerdictNotFixed, ""},
	"the verdict itself, then a field":  {"## Verdict\nDUPLICATE-OF " + gA + "\nDUPLICATE-OF: " + gC + "\n", VerdictUnreadable, ""},
}

func TestParseVerdictFieldLayouts(t *testing.T) {
	for name, tc := range fieldLayouts {
		t.Run(name, func(t *testing.T) {
			v, err := ParseVerdict(tc.in)
			if v.Kind != tc.kind || v.FixBrief != tc.brief || (err != nil) != (tc.kind == VerdictUnreadable) {
				t.Fatalf("got %+v, %v; want %s, brief %q", v, err, tc.kind, tc.brief)
			}
			if (v.DuplicateOf == gA) != (tc.kind == VerdictDuplicate) {
				t.Fatalf("duplicate of %q", v.DuplicateOf)
			}
			// What the queue makes of it: only a verdict that asks for work
			// gets a lane, and whatever does not is on the skip list.
			p := PlanQueue([]Report{rep(gA, "high", VerdictNotFixed, 0, nil), {Advisory: Advisory{GHSA: gB, Severity: "high"}, Verdict: v}}, AdvisorySettings{})
			worked := tc.kind == VerdictNotFixed || tc.kind == VerdictPartial
			if _, skipped := skipOf(p, gB); skipped == worked || slices.Contains(ghsas(p.Queue), gB) != worked {
				t.Fatalf("queue %v, skips %+v", ghsas(p.Queue), p.Skips)
			}
		})
	}
}

// hasToken is a folded line that holds DUPLICATE-OF; namesCanonical is one
// that starts as such a field, in any spelling, with an id.
var (
	hasToken       = regexp.MustCompile(`\bduplicate-of\b`)
	namesCanonical = regexp.MustCompile("^(?:[ >*#_`|~+-]|[0-9]+[.)]|</?[a-z]+>)*duplicate[ _-]of(?:[ :=|*_`]|</?[a-z]+>)*ghsa(-[a-z0-9]{4}){3}")
)

func FuzzParseVerdict(f *testing.F) {
	for _, s := range []string{
		"Verdict: NOT-FIXED\nVectors:\n- a\n", "# Verdict\nFIXED-x\n", "```\nVerdict: x\n```", "**Verdict:** DUPLICATE-OF GHSA-aaaa-aaaa-aaaa\nDUPLICATE-OF: GHSA-bbbb-bbbb-bbbb",
		"verdict: partial\r\nFix brief: a\r\n\r\n- b", "\x00## Vectors\n", "Verdict: PARTIAL\nDUPLICATE-OF: none\na/b.go:3",
	} {
		f.Add(s)
	}
	for _, tc := range fieldLayouts {
		f.Add(tc.in)
	}
	for _, tc := range unreadLines {
		f.Add("Verdict: NOT-FIXED\n" + tc.line)
	}
	f.Fuzz(func(t *testing.T, in string) {
		// A DUPLICATE-OF is never passed over, however and wherever it stands.
		if v, _ := ParseVerdict(in); queueable(v.Kind) {
			lines := strings.Split(strings.TrimSpace(newlines.Replace(in)), "\n")
			md, _ := readMarkdown(lines)
			for i, l := range lines {
				folded := foldLine(l, -1)
				if md[i].fence() || (i == len(lines)-1 && strings.EqualFold(strings.TrimSpace(l), "DUPLICATE-OF")) {
					continue
				}
				h, _ := headingText(l)
				name, _, _ := fieldOf(l)
				inHeading, _, _ := fieldOf(h)
				read := name == "DUPLICATE-OF" || inHeading == "DUPLICATE-OF" || headingName(h) == "DUPLICATE-OF"
				if (hasToken.MatchString(folded) && !read) || namesCanonical.MatchString(folded) {
					t.Fatalf("queued as %s with the line %q", v.Kind, l)
				}
			}
		}
		// Whatever the file says in between, a canonical named at its end is
		// not lost: the advisory never gets a lane of its own.
		if v, _ := ParseVerdict("Verdict: NOT-FIXED\n" + in + "\nDUPLICATE-OF: " + gA + "\n"); queueable(v.Kind) {
			t.Fatalf("queued as %s", v.Kind)
		}
		v, err := ParseVerdict(in)
		if err != nil {
			if v.Kind != VerdictUnreadable {
				t.Fatalf("error %v with kind %q", err, v.Kind)
			}
			r := Report{Advisory: Advisory{GHSA: gA}, Verdict: v}
			if p := PlanQueue([]Report{r}, AdvisorySettings{}); len(p.Queue) != 0 {
				t.Fatalf("unreadable verdict queued")
			}
			return
		}
		switch v.Kind {
		case VerdictNotFixed, VerdictPartial, VerdictFixed, VerdictInvalid:
			if v.DuplicateOf != "" {
				t.Fatalf("%+v", v)
			}
		case VerdictDuplicate:
			if g, err := ParseGHSA(v.DuplicateOf); err != nil || g != v.DuplicateOf {
				t.Fatalf("duplicate id %q", v.DuplicateOf)
			}
		default:
			t.Fatalf("kind %q without an error", v.Kind)
		}
	})
}

// The value of a DUPLICATE-OF line is found where a report may put it, so the
// duplicate is never queued as a report of its own.
func TestVerdictDuplicateValueBelowItsLine(t *testing.T) {
	for _, value := range []string{
		"\n" + gA, "\n\n" + gA, "\n- " + gA, "\n\n- `" + gA + "`", "\n \n\n" + gA + ".",
		"\n```\n" + gA + "\n```", "\n\n~~~\n" + gA + "\n~~~", "\n- ```\n  " + gA + "\n  ```",
	} {
		for _, tail := range []string{"", "\n", "\n\nFix brief: check the role\n"} {
			v, err := ParseVerdict("Verdict: NOT-FIXED\nDUPLICATE-OF:" + value + tail)
			if err != nil || v.Kind != VerdictDuplicate || v.DuplicateOf != gA {
				t.Errorf("%q: %+v, %v", value+tail, v, err)
			}
			if tail != "" && strings.Contains(tail, "brief") && v.FixBrief != "check the role" {
				t.Errorf("%q: fix brief = %q", value+tail, v.FixBrief)
			}
		}
	}
	// An empty field, or prose and code after a blank line, names nothing.
	for _, value := range []string{"", "\n\nSee the notes.", "\n\n```\ncurl x\n```", " none\n\n" + gA, "\n\nFix brief: like " + gA} {
		v, err := ParseVerdict("Verdict: NOT-FIXED\nDUPLICATE-OF:" + value + "\n")
		if err != nil || v.Kind != VerdictNotFixed {
			t.Errorf("%q: %+v, %v", value, v, err)
		}
	}
	v, err := ParseVerdict("Verdict: NOT-FIXED\nFix brief:\n```\nx := 1\n```\nDUPLICATE-OF: none\n")
	if err != nil || v.FixBrief != "x := 1" {
		t.Errorf("a fix brief in a fence: %+v, %v", v, err)
	}
	if v, err := ParseVerdict("Verdict:\n```\nNOT-FIXED\n```\n"); err == nil {
		t.Errorf("a verdict word was taken from code: %+v", v)
	}
}

func TestVerdictNestsTooDeep(t *testing.T) {
	ok := "Verdict: NOT-FIXED\n\n" + strings.Repeat("- ", maxNesting) + "x\n"
	if v, err := ParseVerdict(ok); err != nil || v.Kind != VerdictNotFixed {
		t.Fatalf("%+v, %v", v, err)
	}
	if _, err := ParseVerdict("Verdict: NOT-FIXED\n\n" + strings.Repeat("- ", maxNesting+1) + "x\n"); err == nil || !strings.Contains(err.Error(), "too deep") {
		t.Fatalf("err = %v", err)
	}
}

// What is a heading, a value and an item, and what only looks like one.
func TestParseVerdictForms(t *testing.T) {
	for in, want := range map[string]Verdict{
		"##\tVerdict\nPARTIAL":                         {Kind: VerdictPartial},
		"## Verdict ##\nPARTIAL":                       {Kind: VerdictPartial},
		"## **Verdict**\nPARTIAL":                      {Kind: VerdictPartial},
		"###### verdict\nPARTIAL":                      {Kind: VerdictPartial},
		"####### Verdict\nPARTIAL":                     {Kind: VerdictUnreadable},
		"##Verdict\nPARTIAL":                           {Kind: VerdictUnreadable},
		"Verdict: PARTIAL\n##Verdict\nFIXED":           {Kind: VerdictUnreadable},
		"Verdict: PARTIAL\nDUPLICATE-OF: None":         {Kind: VerdictPartial},
		"Verdict: PARTIAL\n**Fix brief: refuse it**":   {Kind: VerdictPartial, FixBrief: "refuse it"},
		"Verdict: PARTIAL\nFix brief: a\n```\nb\n```":  {Kind: VerdictPartial, FixBrief: "a"},
		"Verdict: PARTIAL\nFix brief:\n```go\nb\n```":  {Kind: VerdictPartial, FixBrief: "b"},
		"Verdict: PARTIAL\nVectors:\n\n- a\n\n\n- b":   {Kind: VerdictPartial, Vectors: []string{"a", "b"}},
		"Verdict: PARTIAL\nVectors:\n- None\n- n/a":    {Kind: VerdictPartial},
		"Verdict: PARTIAL\nVectors:\n- -\n- none":      {Kind: VerdictPartial},
		"Verdict: PARTIAL\nVectors:\n- `a` or `b`":     {Kind: VerdictPartial, Vectors: []string{"`a` or `b`"}},
		"Verdict: PARTIAL\n\nhttps://example.test:80 ": {Kind: VerdictPartial},
	} {
		v, err := ParseVerdict(in)
		if !reflect.DeepEqual(v, want) || (err != nil) != (want.Kind == VerdictUnreadable) {
			t.Errorf("%q: %+v, %v", in, v, err)
		}
	}
}
