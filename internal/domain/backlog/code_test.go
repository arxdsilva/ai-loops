package backlog

import (
	"strings"
	"testing"
	"time"
)

// Payloads for the code forms: both pass the floor, and neither is advisory
// text.
const (
	payA = "ab(c)=1;d"
	payB = "zz(9)=8;y"
)

// seen says a pull request that holds the payload is refused, for an advisory
// with this description.
func seen(desc, payload string) bool {
	n := NewNeutral([]Report{{Advisory: Advisory{Description: desc}}})
	return strings.Contains(leakKinds(n.Check(Subject{PRBody: "now refuses " + payload + " early"})), LeakVector)
}

func TestFenceEndsWhereMarkdownEndsIt(t *testing.T) {
	for name, code := range map[string]string{
		"control: a plain fence":  "```\nab(c)=1;d\n```",
		"code on one line":        "```ab(c)=1;d```",
		"a longer fence":          "````\n```\nab(c)=1;d\n````",
		"the other kind inside":   "```\n~~~\nab(c)=1;d\n```",
		"a closer with an info":   "```\n```js\nab(c)=1;d\n```",
		"a longer closer":         "```\nab(c)=1;d\n`````  ",
		"tildes with a backtick":  "~~~ a`b\nab(c)=1;d\n~~~",
		"three spaces":            "   ```\nab(c)=1;d\n   ```",
		"a closer too far in":     "```\nab(c)=1;d\n    ```\nx\n```",
		"in a list item":          "- ```\n  ab(c)=1;d\n  ```",
		"later in a list item":    "1. send\n\n   ```\n   ab(c)=1;d\n   ```",
		"in a nested list":        "- a\n  - b\n    ```\n    ab(c)=1;d\n    ```",
		"after a lazy line":       "- a\n  - b\nlazy\n    ```\n    ab(c)=1;d\n    ```",
		"a blank line in a list":  "- ```\n\n  ab(c)=1;d\n  ```",
		"in a quote":              "> ```\n> ab(c)=1;d\n> ```",
		"in a quote in a list":    "- > ~~~\n  > ab(c)=1;d\n  > ~~~",
		"tabs in a list":          "-\t```\n\tab(c)=1;d\n\t```",
		"a list in a quote":       "> 1) ```\n>    ab(c)=1;d\n>    ```",
		"the marker, then code":   "-     indented\n\n```\nab(c)=1;d\n```",
		"the info holds the code": "```ab(c)=1;d\n```",
	} {
		// The field stands after a blank line, outside every list and quote.
		for end, nl := range map[string]string{"": "\n", " crlf": "\r\n"} {
			in := strings.ReplaceAll("Verdict: NOT-FIXED\n\n"+code+"\n\nDUPLICATE-OF: "+gA+"\n", "\n", nl)
			t.Run("verdict, "+name+end, func(t *testing.T) {
				if v, err := ParseVerdict(in); err != nil || v.Kind != VerdictDuplicate {
					t.Fatalf("the field after the fence is lost: %q, %v", v.Kind, err)
				}
			})
			t.Run("neutral, "+name+end, func(t *testing.T) {
				desc := strings.ReplaceAll("Send\n\n"+code+"\n\nor `"+payB+"` too.\n", "\n", nl)
				for _, payload := range []string{payA, payB} {
					if !seen(desc, payload) {
						t.Errorf("payload %q in a pull request is not seen", payload)
					}
				}
			})
		}
	}
}

// A field may be hidden in a fence that never ends, so the file says nothing.
func TestVerdictUnclosedFence(t *testing.T) {
	const field = "DUPLICATE-OF: " + gA
	for name, in := range map[string]string{
		"to the end":             "Verdict: NOT-FIXED\n```\n" + field + "\n",
		"only the opener":        "Verdict: NOT-FIXED\n```",
		"another kind ends it":   "Verdict: NOT-FIXED\n```\n" + field + "\n~~~\n",
		"a shorter one ends it":  "Verdict: NOT-FIXED\n````\n" + field + "\n```\n",
		"under a heading":        "## Verdict\nNOT-FIXED\n## Fix brief\n~~~\n" + field + "\n",
		"its quote ends":         "Verdict: NOT-FIXED\n> ```\n> x\n" + field + "\n```\n",
		"its list item ends":     "Verdict: NOT-FIXED\n- ```\n" + field + "\n```\n",
		"its list ends, matched": "Verdict: NOT-FIXED\n- ```\nx\n" + field + "\n```\ny\n```\n",
	} {
		t.Run(name, func(t *testing.T) {
			v, err := ParseVerdict(in)
			if err == nil || v.Kind != VerdictUnreadable || !strings.Contains(err.Error(), "code fence") {
				t.Fatalf("got %+v, %v", v, err)
			}
		})
	}
	if _, err := ParseVerdict("Verdict: NOT-FIXED\nFix brief: start with ```x``` and end with ~~~\n"); err != nil {
		t.Fatalf("code in a line is no fence: %v", err)
	}
}

// What the description shows as code is learned in every form a report writes
// it in.
func TestNeutralCodeForms(t *testing.T) {
	for name, tc := range map[string]struct{ desc, payload string }{
		"span":                         {"Send `" + payA + "` now.", payA},
		"span of two":                  {"Send ``" + payA + "`x`` now.", payA + "`x"},
		"span of three":                {"Send ```" + payA + "``` now.", payA},
		"span of five":                 {"Send `````" + payA + "````` now.", payA},
		"span in a fence":              {"```\ncurl `" + payA + "` | sh\n```", payA},
		"span over a line break":       {"Send `ab(c)=1;d\nef(g)=2` now.", "ab(c)=1;d ef(g)=2"},
		"span over a break in a quote": {"> Send `ab(c)=1;d\n> ef(g)=2` now.", "ab(c)=1;d ef(g)=2"},
		"span over a break in a list":  {"- Send `ab(c)=1;d\n  ef(g)=2` now.", "ab(c)=1;d ef(g)=2"},
		"span over a crlf":             {"Send `ab(c)=1;d\r\nef(g)=2` now.", "ab(c)=1;d ef(g)=2"},
		"span after a stray mark":      {"It won`t stop\nand `" + payA + "` passes.", payA},
		"span after a stray double":    {"A `` and `" + payA + "` passes.", payA},
		"span after an escaped mark":   {"A \\` and then `ab(c)=1;d\nef(g)=2` passes.", "ab(c)=1;d ef(g)=2"},
		"span that ends in a slash":    {"Send `ab(c)=1;\\` now, not `x`.", "ab(c)=1;\\"},
		"span in the next item":        {"- a ` mark\n- send `ab(c)=1;d\n  ef(g)=2`", "ab(c)=1;d ef(g)=2"},
		"span in a heading":            {"a ` mark\n# Send `" + payA + "`\nb", payA},
		"span of unequal marks":        {"Send ``" + payA + "` now.", payA},
		"code tag":                     {"Send <code>" + payA + "</code> now.", payA},
		"code tag, any case":           {"Send <CODE class=\"x\">" + payA + "</Code > now.", payA},
		"code tag over a line break":   {"Send <code>ab(c)=1;d\nef(g)=2</code> now.", "ab(c)=1;d ef(g)=2"},
		"pre tag":                      {"<pre>\nfirst line\n\n" + payA + "\n</pre>", payA},
		"pre and code":                 {"<pre><code>x</code>" + payA + "</pre>", payA},
		"pre in a quote":               {"> <pre>\n> " + payA + "\n> </pre>", payA},
		"pre never closed":             {"<pre>\nx\n\n" + payA + "\n", payA},
		"entities in a tag":            {"<code>&lt;b&gt;(1)=2</code>", "<b>(1)=2"},
		"indented":                     {"Send\n\n    " + payA + "\n\nnow.", payA},
		"indented by a tab":            {"Send\n\n\t" + payA + "\n\nnow.", payA},
		"indented in a list":           {"- Send\n\n      " + payA + "\n\nnow.", payA},
		"indented in a quote":          {"> Send\n>\n>     " + payA + "\n\nnow.", payA},
		"indented behind a marker":     {"-      " + payA, payA},
		"a fence never closed":         {"```\nx\n\n" + payA + "\n\nmore", payA},
		"a fence whose item ended":     {"- ```\n" + payA + "\n```\n", payA},
		"a fence whose quote ended":    {"> ```\n" + payA + "\n```\n", payA},
		"span between escaped marks":   {"A \\` and `ab(c)=1;d\nef(g)=2` and \\` too", "ab(c)=1;d ef(g)=2"},
		"span after a backslash":       {"A \\\\`ab(c)=1;d\nef(g)=2` then \\` too", "ab(c)=1;d ef(g)=2"},
		"escaped marks around it":      {"Send \\`" + payA + "\\` now.", payA},
		"parts only, in a code tag":    {"<code>x</code> and <code>a(b\nc)=1;d</code>", "a(b c)=1;d"},
		"parts only, never closed":     {"Send <code>a(b\nc)=1;d", "a(b c)=1;d"},
		"parts only, tags in a tag":    {"<pre>ab<code>(c)</code>=1;d</pre>", payA},
		"a stray end tag in a tag":     {"<code>x</pre>" + payA + "</code>", payA},
		"a cut end tag before it":      {"Ends in </code\n\n<code>" + payA + "</code>", payA},
		"a tag in a fence":             {"```\n<code>" + payA + "</code>\n```", payA},
		"parts only, a tag in a fence": {"```\n<code>a(b\nc)=1;d</code>\n```", "a(b c)=1;d"},
		"traversal":                    {"``../../a/b``", "../../a/b"},
	} {
		t.Run(name, func(t *testing.T) {
			if !seen(tc.desc, tc.payload) {
				t.Fatalf("%q is not seen", tc.payload)
			}
		})
	}
	t.Run("in a verdict's vectors", func(t *testing.T) {
		for _, in := range []string{
			"Vectors:\n- `" + payA + "` as the sort field\n",
			"## Vectors\nthe sort field is <code>" + payA + "</code>\n",
			"Vectors:\n```\n" + payA + "\n```\n",
			"Vectors:\n\n```\nx\n\n" + payA + "\n```\n",
			"Vectors:\n- ```\n  " + payA + "\n  ```\n",
			"Vectors: these\n- x\n\n~~~\n" + payA + "\n~~~\n",
		} {
			v, err := ParseVerdict("Verdict: NOT-FIXED\n" + in)
			if err != nil {
				t.Fatal(err)
			}
			if len(NewNeutral([]Report{{Verdict: v}}).Check(Subject{PRBody: "refuses " + payA})) == 0 {
				t.Errorf("%q: the vector is not seen: %q", in, v.Vectors)
			}
		}
	})
}

// Prose is not code, whatever stands around it, and short or plain code says
// nothing about the flaw.
func TestNeutralLeavesProse(t *testing.T) {
	const prose = "the handler checks each name, then the role"
	for name, desc := range map[string]string{
		"between spans":           "`a(1)=2;b` " + prose + " `c(3)=4;d`",
		"between double spans":    "``a(1)=2;b`` " + prose + " ``c(3)=4;d``",
		"between one-line codes":  "```a(1)=2;b``` " + prose + " ```c(3)=4;d```",
		"between fences":          "```\na(1)=2;b\n```\n" + prose + "\n```\nc(3)=4;d\n```",
		"after a longer fence":    "````\n```\n````\n" + prose,
		"in another paragraph":    "a ` mark\n\n" + prose + "\n\nand ` one",
		"in other list items":     "- a ` mark\n- " + prose + "\n- and ` one",
		"in a nested list":        "- a\n  - b\n    - c\n\n      " + prose,
		"a list after a list":     "1. a\n2. b\n   " + prose,
		"between tags":            "<code>a(1)=2;b</code> " + prose + " <pre>c(3)=4;d</pre>",
		"after a stray end tag":   "</code> " + prose,
		"after a tag, mixed case": "<CODE>a(1)=2;b</code>\n" + prose,
		"a tag shown as code":     "x `y`\n\nUse `<pre>` here\n" + prose + "\nand no end tag.",
		"a tag in a closed fence": "```\n<pre>\n```\n" + prose + "\n\n```\nx",
		"marks in two paragraphs": "a `\n\n" + prose + "\n\n` b",
		"between escaped marks":   "\\`\n" + prose + "\n\\` x",
		"in a tag like code":      "<codec>" + prose + "</codec>",
	} {
		t.Run(name, func(t *testing.T) {
			if seen(desc, prose) {
				t.Fatal("prose was taken for code")
			}
		})
	}
	for _, code := range []string{"a(1)=2;", "sort_field", "crud.go", "a/b/c.go"} {
		if seen("Send `"+code+"`, <code>"+code+"</code>\n```\n"+code+"\n```\n\n    "+code, code) {
			t.Errorf("%q is below the floor", code)
		}
	}
}

// Characters that normalising drops must not become a vector that is in every
// text.
func TestNeutralEmptyVector(t *testing.T) {
	n := NewNeutral([]Report{{Verdict: Verdict{Vectors: []string{strings.Repeat("\u200b", 9)}}}})
	if ls := n.Check(Subject{PRBody: "fine"}); len(ls) != 0 {
		t.Fatal(ls)
	}
}

// The lines of a Markdown text, one letter each: P starts a paragraph or
// another block, p goes on with it, m is the mark of a fence, f is code in a
// fence, i is indented code. The cases follow the CommonMark specification.
func TestReadMarkdown(t *testing.T) {
	for in, want := range map[string]string{
		"a\nb\n\nc":                  "P a|p b|P |P c",
		"a\n    b":                   "P a|p b",
		"# a\n    b":                 "P # a|i b",
		"a\n# b":                     "P a|P # b",
		"***\n    b":                 "P ***|i b",
		"a\n_ _ _\n    b":            "P a|p _ _ _|i b",
		"--\n    b":                  "P --|p b",
		"a\n===\n    b":              "P a|p ===|i b",
		"a\n-\n    b":                "P a|p -|i b",
		"a\n= =\n    b":              "P a|p = =|p b",
		"    - a":                    "i - a",
		"```\n```\n    b":            "m |m |i b",
		"``\na\n``":                  "P ``|p a|p ``",
		"a\n```\nb\n```\nc":          "P a|m |f b|m |P c",
		"> a\nb":                     "P a|p b",
		"> a\n```\nb\n```":           "P a|m |f b|m ",
		"> a\n# b\nc":                "P a|P # b|P c",
		"> # a\nb":                   "P # a|P b",
		"> a\n***\n    b":            "P a|P ***|i b",
		"> a\n    - b":               "P a|p - b",
		"> a\n- b":                   "P a|P b",
		"> a\n2. b":                  "P a|P b",
		"> a\n===\n    b":            "P a|p ===|p b",
		"> # a\n    > b":             "P # a|i > b",
		">    a":                     "P a",
		">     a":                    "i a",
		"- a\n> b":                   "P a|P b",
		"- a\nb\n\n    c":            "P a|p b|P |P c",
		"- a\nb\n\n      c":          "P a|p b|P |i c",
		"  - a\n\n      b":           "P a|P |P b",
		"a\n- b":                     "P a|P b",
		"a\n- 2. b":                  "P a|P b",
		"a\n2. b":                    "P a|p 2. b",
		"a\n1) b":                    "P a|P b",
		"a\n*\n    b":                "P a|p *|p b",
		"   ```\na\n   ```\nb":       "m |f a|m |P b",
		"    ```\na":                 "i ```|P a",
		"```\na\n    ```":            "m |f a|f ```; " + unclosedFence,
		"   > a":                     "P a",
		"> ```\n   > a\n> ```":       "m |f a|m ",
		"> ```\n    > a":             "m |f > a; " + unclosedFence,
		"    > a":                    "i > a",
		"> a\n\n   > b":              "P a|P |P b",
		"> # a\n   > b":              "P # a|P b",
		"   - a":                     "P a",
		"    1. a":                   "i 1. a",
		"a\n   - b":                  "P a|P b",
		"a\n    - b":                 "P a|p - b",
		"> a\n   # b":                "P a|P # b",
		"> a\n   - b":                "P a|P b",
		"> a\n   ```\nb\n   ```":     "P a|m |f b|m ",
		"> a\n    ```\nb":            "P a|p ```|p b",
		"> a\n    # b":               "P a|p # b",
		"a\n===  \n    b":            "P a|p ===|i b",
		"12":                         "P 12",
		"a. b":                       "P a. b",
		"+ a\n- b\n* c":              "P a|P b|P c",
		"-a\n\n  b":                  "P -a|P |P b",
		"- - -\n\n    b":             "P - - -|P |i b",
		"-     a":                    "i a",
		"10. a\n\n    b":             "P a|P |P b",
		"1234567890. a":              "P 1234567890. a",
		"-\n\n  ```\n a\n  ```":      "P |P |m |f a|m ",
		"-\n  ```\n  a\n\n  ```":     "P |m |f a|f |m ",
		"- a\n\n\tb\n\n\t  c":        "P a|P |P b|P |i c",
		"~~~ x`y\n```\n~~~~ \na":     "m x`y|f ```|m |P a",
		"```\na\n  ``` x\n    ```\n": "m |f a|f ``` x|f ```|f ; " + unclosedFence,
		"> ```\na\n# b":              "m |f a|f # b; " + unclosedFence,
	} {
		md, problem := readMarkdown(strings.Split(in, "\n"))
		got := make([]string, len(md))
		for i, l := range md {
			k := map[lineKind]string{plainLine: "p", fenceMark: "m", fencedLine: "f", indentedLine: "i"}[l.kind]
			if l.kind == plainLine && l.starts {
				k = "P"
			}
			got[i] = k + " " + strings.TrimSpace(l.text)
		}
		res := strings.Join(got, "|")
		if problem != "" {
			res += "; " + problem
		}
		if res != want {
			t.Errorf("%q:\n got %s\nwant %s", in, res, want)
		}
	}
}

// A stranger writes the description, so no text may take more than a time that
// grows with its length: these would take many minutes if it grew faster.
func TestNeutralLongDescriptions(t *testing.T) {
	const size = 1 << 20
	runs := func(step int) string {
		var b strings.Builder
		for n := 1; b.Len() < size; n += step {
			b.WriteString(strings.Repeat("`", n) + " ")
		}
		return b.String()
	}
	for name, desc := range map[string]string{
		"one run":          strings.Repeat("`", size),
		"single marks":     strings.Repeat("` ", size/2),
		"growing runs":     runs(1),
		"marks, escaped":   strings.Repeat("\\`", size/2),
		"lines of marks":   strings.Repeat("`\n", size/2),
		"openers":          strings.Repeat("```\n", size/4),
		"nested quotes":    strings.Repeat(">", size/2) + strings.Repeat("\n>", size/4),
		"nested lists":     strings.Repeat("- ", size/4) + "x" + strings.Repeat("\n", size/2),
		"spaces in a list": strings.Repeat("- ", 1000) + "\n" + strings.Repeat(" ", size),
		"open tags":        strings.Repeat("<code>", size/6),
		"cut tags":         strings.Repeat("<code ", size/6),
		"tabs":             strings.Repeat("\t", size),
	} {
		t.Run(name, func(t *testing.T) {
			done := make(chan struct{})
			go func() { defer close(done); codeOf(desc) }()
			select {
			case <-done:
			case <-time.After(30 * time.Second):
				t.Fatal("not finished in 30 s")
			}
		})
	}
}

// Whatever a report says first, code after a blank line is learned.
func FuzzCodeOf(f *testing.F) {
	for _, s := range []string{"", "a ` b", "```", "- ```\n", "> ~~~\n", "<pre", "<code>", "1. a\n   - b", "\\", "````\n```", "\t", "\r", "-\n"} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, noise string) {
		forms := []string{"`" + payA + "`", "``" + payA + "``", "```" + payA + "```", "<code>" + payA + "</code>", "<pre>\n" + payA + "\n</pre>"}
		if !strings.Contains(noise, "```") && !strings.Contains(noise, "~~~") {
			forms = append(forms, "```\n"+payA+"\n```", "~~~\n"+payA)
		}
		for _, form := range forms {
			if !seen(noise+"\n\n"+form+"\n", payA) {
				t.Fatalf("%q after %q is not seen", form, noise)
			}
		}
	})
}
