package backlog

import (
	"html"
	"regexp"
	"strings"
)

var (
	tagRE    = regexp.MustCompile(`(?i)<(/?)(code|pre)(?:[\s/][^<>]*)?>`)
	newlines = strings.NewReplacer("\r\n", "\n", "\r", "\n")
)

type textRange struct{ from, to int }

// codeOf is everything a description may show as code: the lines of fenced and
// indented blocks, code spans, in a fence too, and what stands in <code> and
// <pre>. When in doubt it takes more: a fence or a tag that never ends goes on
// to the end of the text.
func codeOf(desc string) []string {
	md, _ := readMarkdown(strings.Split(newlines.Replace(desc), "\n"))
	var out []string
	var outside strings.Builder
	var hidden []textRange
	for i := 0; i < len(md); {
		j := blockEnd(md, i)
		lines := make([]string, 0, j-i)
		for _, l := range md[i:j] {
			lines = append(lines, l.text)
		}
		text, kind := strings.Join(lines, "\n"), md[i].kind
		if kind == plainLine {
			exact, loose := spans(text, true)
			out = appendRanges(out, text, exact, loose)
			for _, s := range exact {
				hidden = append(hidden, textRange{outside.Len() + s.from, outside.Len() + s.to})
			}
		} else {
			out = append(out, lines...)
		}
		for _, l := range lines {
			exact, loose := spans(l, false)
			out = appendRanges(out, l, exact, loose)
		}
		if kind == fencedLine {
			out = append(out, tagged(text, nil)...)
		} else {
			outside.WriteString(text + "\n")
		}
		i = j
	}
	return append(out, tagged(outside.String(), hidden)...)
}

// blockEnd is where the paragraph or the fenced code that starts at i ends.
func blockEnd(md []mdLine, i int) int {
	j := i + 1
	if k := md[i].kind; k == plainLine || k == fencedLine {
		for j < len(md) && md[j].kind == k && !md[j].starts {
			j++
		}
	}
	return j
}

// appendRanges adds the text of each range, and without the backslash at its
// end, which belongs to an escaped mark or to the code.
func appendRanges(out []string, text string, lists ...[]textRange) []string {
	for _, l := range lists {
		for _, r := range l {
			s := text[r.from:r.to]
			out = append(out, s)
			if t := strings.TrimSuffix(s, `\`); t != s {
				out = append(out, t)
			}
		}
	}
	return out
}

// spans finds the code spans of a text: what stands between two runs of
// backticks of the same length. If a run has no partner, nobody can tell where
// the writer meant a span to end, so loose holds what stands between any two
// neighbours. With escapes, a backslash takes a backtick out of an opening run.
func spans(text string, escapes bool) (exact, loose []textRange) {
	var runs []textRange
	byLen := map[int][]int{}
	for i := 0; i < len(text); {
		n := runOf(text[i:], '`')
		if n > 0 {
			byLen[n] = append(byLen[n], len(runs))
			runs = append(runs, textRange{i, i + n})
		}
		i += max(n, 1)
	}
	alone := false
	for i := 0; i < len(runs); i++ {
		n := runs[i].to - runs[i].from
		if escapes && escaped(text[:runs[i].from]) {
			n--
		}
		if n == 0 {
			continue
		}
		next := byLen[n]
		for len(next) > 0 && next[0] <= i {
			next = next[1:]
		}
		byLen[n] = next
		if len(next) == 0 {
			alone = true
			continue
		}
		exact = append(exact, textRange{runs[i].to, runs[next[0]].from})
		i = next[0]
	}
	for i := 1; alone && i < len(runs); i++ {
		loose = append(loose, textRange{runs[i-1].to, runs[i].from})
	}
	return exact, loose
}

func escaped(before string) bool {
	return (len(before)-len(strings.TrimRight(before, `\`)))%2 == 1
}

// tagged is the content of the <code> and <pre> elements of a text: each line
// between two tags, and all of it without the tags, as written and with its
// entities decoded. A tag that starts in a hidden range is text.
func tagged(text string, hidden []textRange) []string {
	var out []string
	var whole strings.Builder
	depth := map[string]int{}
	open, from := 0, 0
	add := func(s string) {
		out = append(out, s)
		if u := html.UnescapeString(s); u != s {
			out = append(out, u)
		}
	}
	piece := func(s string) {
		if open == 0 {
			return
		}
		whole.WriteString(s)
		for l := range strings.SplitSeq(s, "\n") {
			add(l)
		}
	}
	for _, m := range tagRE.FindAllStringSubmatchIndex(text, -1) {
		for len(hidden) > 0 && hidden[0].to <= m[0] {
			hidden = hidden[1:]
		}
		if len(hidden) > 0 && hidden[0].from <= m[0] {
			continue
		}
		piece(text[from:m[0]])
		from = m[1]
		name := strings.ToLower(text[m[4]:m[5]])
		switch {
		case m[2] == m[3]:
			depth[name]++
			open++
		case depth[name] > 0:
			depth[name]--
			open--
			if open == 0 {
				add(whole.String())
				whole.Reset()
			}
		}
	}
	piece(text[from:])
	add(whole.String())
	return out
}
