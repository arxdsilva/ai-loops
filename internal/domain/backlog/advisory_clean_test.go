package backlog

import (
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"
)

// hostile holds what moves a terminal or fakes a line: ESC sequences (clear,
// clipboard), C1 controls as runes and as a raw byte, CR, every line break, a
// tab, bidirectional overrides and zero-width characters.
const hostile = "a\x1b[2Jb\x1b]52;c;ZXZpbA==\x07c\u009b31md\x9b1me\rf\r\ng\nh\u2028i\u2029j\u0085k\vl\fm\tn\u202eo\u2066p\u200bq\ufeffr\x7fs\x00t\U000e0041u"

func unsafeRune(s, keep string) (rune, bool) {
	if !utf8.ValidString(s) {
		return utf8.RuneError, true
	}
	for _, r := range s {
		if !strings.ContainsRune(keep, r) && (unicode.IsControl(r) || unicode.In(r, unicode.Cf, unicode.Zl, unicode.Zp)) {
			return r, true
		}
	}
	return 0, false
}

func TestCleanLine(t *testing.T) {
	got := CleanLine(hostile)
	if r, bad := unsafeRune(got, ""); bad {
		t.Fatalf("%q keeps %U", got, r)
	}
	if !strings.HasPrefix(got, "a[2Jb]52;c;ZXZpbA==c31md") || !strings.HasSuffix(got, "e f g h i j k l m nopqrstu") {
		t.Fatalf("CleanLine = %q", got)
	}
	// Plain text, its dashes and its spacing stay as they are.
	for _, s := range []string{"", "Path traversal \u2013 caf\u00e9 \u00d7 \u65e5\u672c", "  adv-2  high", "/wt/a  b\u2014c"} {
		if got := CleanLine(s); got != s {
			t.Errorf("CleanLine(%q) = %q", s, got)
		}
	}
}

func TestCleanText(t *testing.T) {
	got := CleanText(hostile)
	if r, bad := unsafeRune(got, "\n\t"); bad {
		t.Fatalf("%q keeps %U", got, r)
	}
	if !strings.HasSuffix(got, "e\nf\ng\nh\ni\nj\nk\nl\nm\tnopqrstu") {
		t.Fatalf("CleanText = %q", got)
	}
	if s := "## A\n\n\tcode \u2013 x\n"; CleanText(s) != s {
		t.Fatalf("CleanText(%q) = %q", s, CleanText(s))
	}
}

func TestCleanWords(t *testing.T) {
	got := CleanWords(" \n " + hostile + "\u00a0\u3000 end\r\n")
	if r, bad := unsafeRune(got, ""); bad {
		t.Fatalf("%q keeps %U", got, r)
	}
	if !strings.HasPrefix(got, "a[2Jb]52;c;ZXZpbA==c31md") || !strings.HasSuffix(got, "e f g h i j k l m nopqrstu end") {
		t.Fatalf("CleanWords = %q", got)
	}
	// A control character parts no word here, and it does in oneLine.
	if a, b := CleanWords("a\x00b"), oneLine("a\x00b", 9); a != "ab" || b != "a b" {
		t.Fatalf("CleanWords = %q, oneLine = %q", a, b)
	}
}

func TestOutFileIsClean(t *testing.T) {
	rep := Report{Advisory: Advisory{GHSA: gA, Summary: hostile}}
	lane := LaneOut{Tests: "line one\n\tgo test ./...\n" + hostile, Vectors: hostile + "\n- two", Draft: "Thank you.\n" + hostile}
	for _, reason := range []string{"", "note " + hostile} {
		out := OutFile(OutInput{N: 1, Ref: "clone /wt/" + hostile, Reason: reason, Lane: lane, Report: rep})
		if r, bad := unsafeRune(out, "\n\t"); bad {
			t.Fatalf("the file keeps %U:\n%q", r, out)
		}
		for _, w := range []string{"> line one\n> \tgo test ./...\n", "\n> - two\n", "> Thank you.\n"} {
			if !strings.Contains(out, w) {
				t.Errorf("the file lost %q:\n%s", w, out)
			}
		}
	}
}

func TestSummaryIsClean(t *testing.T) {
	st := State{Settings: Settings{Advisories: &AdvisorySettings{}}, Items: []Item{
		{Number: 1, Status: Done, PR: hostile}, {Number: 2, Status: Human, Note: hostile}}, Skips: []Skip{{Kind: hostile}}}
	for _, l := range AdvisorySummary(st, hostile) {
		if r, bad := unsafeRune(l, ""); bad {
			t.Errorf("a line keeps %U: %q", r, l)
		}
	}
}
