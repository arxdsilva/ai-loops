package backlog

import (
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Subject is what a lane would publish (BACKLOG-ADVISORY §7).
type Subject struct {
	Commits []Commit
	Branch  string
	PRTitle string
	PRBody  string
	Paths   []string
}

// Leak kinds, as Leak.What holds them.
const (
	LeakID     = "advisory id"
	LeakTitle  = "advisory title"
	LeakVector = "vector"
	LeakPath   = "private path"
)

const idSep = `(?:\s*-\s*|[_ ./\s]?)`

var idRE = regexp.MustCompile(`ghsa` + idSep + `[a-z0-9]{4}` + idSep + `[a-z0-9]{4}` + idSep + `[a-z0-9]{4}|cve` + idSep + `\d{4}` + idSep + `\d{4,}`)

// Neutral checks text against an advisory's ids, titles and vectors.
type Neutral struct {
	titles  []string // FindingKey of each title, at least 4 characters
	vectors []string // normalized
}

// NewNeutral learns the titles and vectors of the reports in a ticket: each
// verdict's Vectors, and the code (codeOf) of these, of the title and of the
// description, when it has 8 or more characters and one outside
// [A-Za-z0-9_./-], or a "../".
func NewNeutral(reports []Report) Neutral {
	var n Neutral
	known := map[string]bool{}
	add := func(v string) {
		if !telling(v) {
			return
		}
		if v = normalize(v); v != "" && !known[v] {
			known[v] = true
			n.vectors = append(n.vectors, v)
		}
	}
	for _, r := range reports {
		if k := FindingKey(normalize(r.Summary)); len(k) >= 4 && !slices.Contains(n.titles, k) {
			n.titles = append(n.titles, k)
		}
		for _, v := range r.Vectors {
			add(v)
		}
		for _, text := range append([]string{r.Description, r.Summary}, r.Vectors...) {
			for _, v := range codeOf(text) {
				add(v)
			}
		}
	}
	return n
}

// telling says code is long and odd enough to point at the flaw.
func telling(v string) bool {
	v = strings.TrimSpace(v)
	return utf8.RuneCountInString(v) >= 8 &&
		(strings.Contains(v, "../") || strings.ContainsFunc(v, func(r rune) bool { return !plainRune(r) }))
}

func plainRune(r rune) bool {
	return r < 128 && (unicode.IsLetter(r) || unicode.IsDigit(r) || strings.ContainsRune("_./-", r))
}

// Check returns every leak in s; it never holds the matched text.
func (n Neutral) Check(s Subject) []Leak {
	var out []Leak
	seen := map[Leak]bool{}
	add := func(where, what string) {
		if l := (Leak{Where: where, What: what}); !seen[l] {
			seen[l] = true
			out = append(out, l)
		}
	}
	text := func(where, t string) {
		h := normalize(t)
		if idRE.MatchString(h) {
			add(where, LeakID)
		}
		key := " " + FindingKey(h) + " "
		for _, k := range n.titles {
			if strings.Contains(key, " "+k+" ") {
				add(where, LeakTitle)
				break
			}
		}
		for _, v := range n.vectors {
			if strings.Contains(h, v) {
				add(where, LeakVector)
				break
			}
		}
	}
	for _, c := range s.Commits {
		text("commit "+c.SHA[:min(len(c.SHA), 12)], c.Message)
	}
	text("branch", s.Branch)
	text("PR title", s.PRTitle)
	text("PR body", s.PRBody)
	for i, p := range s.Paths {
		where := fmt.Sprintf("path %d", i+1)
		text(where, p)
		q := strings.TrimPrefix(normalize(p), "./")
		if q == ".loops" || strings.HasPrefix(q, ".loops/") || strings.Contains(q, "/.loops/") {
			add(where, LeakPath)
		}
	}
	return out
}

// normalize lower-cases, percent-decodes once, drops zero-width and other
// format characters, folds dashes to '-' and collapses whitespace, so that
// letter case, spacing and encoding do not hide a match.
func normalize(s string) string {
	s = decodePercent(s)
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.Is(unicode.Cf, r):
			return -1
		case unicode.Is(unicode.Pd, r):
			return '-'
		}
		return unicode.ToLower(r)
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

func decodePercent(s string) string {
	if !strings.Contains(s, "%") {
		return s
	}
	b := make([]byte, 0, len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+2 < len(s) {
			if h, ok := hexByte(s[i+1], s[i+2]); ok {
				b = append(b, h)
				i += 2
				continue
			}
		}
		b = append(b, s[i])
	}
	return string(b)
}

func hexByte(a, b byte) (byte, bool) {
	x, ok1 := hexVal(a)
	y, ok2 := hexVal(b)
	return x<<4 | y, ok1 && ok2
}

func hexVal(c byte) (byte, bool) {
	switch {
	case c >= '0' && c <= '9':
		return c - '0', true
	case c >= 'a' && c <= 'f':
		return c - 'a' + 10, true
	case c >= 'A' && c <= 'F':
		return c - 'A' + 10, true
	}
	return 0, false
}
