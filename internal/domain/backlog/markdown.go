package backlog

import "strings"

// maxNesting bounds the lists and quotes a line may stand in, so that reading
// stays linear in the length of the text.
const maxNesting = 64

// Why a text cannot be read for certain.
const (
	unclosedFence = "a code fence is never closed, so a field may be hidden in it"
	tooDeep       = "its lists or quotes nest too deep to tell text from a code fence"
)

type lineKind int

const (
	plainLine lineKind = iota
	fenceMark
	fencedLine
	indentedLine
)

// mdLine is a line of Markdown without the marks of the lists and quotes it
// stands in. starts says it does not continue the paragraph above it.
type mdLine struct {
	kind   lineKind
	text   string
	starts bool
}

// fence says the line is a fence or in one.
func (l mdLine) fence() bool { return l.kind == fenceMark || l.kind == fencedLine }

type container struct {
	quote, empty bool
	width        int
}

type mdReader struct {
	stack     []container
	fenceChar byte
	fenceSize int
	para      bool
	problem   string
}

// readMarkdown tells the lines of code from the others as CommonMark does. A
// fence that never ends, or that its list item or quote ends, is a problem:
// every line after it is then taken as code.
func readMarkdown(lines []string) ([]mdLine, string) {
	var r mdReader
	out := make([]mdLine, len(lines))
	for i, l := range lines {
		out[i] = r.line(l)
	}
	if r.problem == "" && r.fenceSize > 0 {
		r.problem = unclosedFence
	}
	return out, r.problem
}

func (r *mdReader) line(s string) mdLine {
	if r.problem != "" {
		return mdLine{kind: fencedLine, text: s}
	}
	c := newCursor(s)
	depth := r.match(&c)
	if r.fenceSize > 0 {
		return r.fenced(c, depth)
	}
	if c.blank() {
		r.stack, r.para = r.stack[:depth], false
		return mdLine{starts: true}
	}
	if r.para && depth < len(r.stack) && !startsBlock(c) {
		return mdLine{text: c.rest()}
	}
	para := r.para && depth == len(r.stack)
	r.stack = r.stack[:depth]
	if r.open(&c, para) {
		para = false
	}
	if r.problem != "" {
		return mdLine{kind: fencedLine, text: c.rest()}
	}
	return r.leaf(c, para)
}

// match consumes the marks of the open lists and quotes that the line goes on
// with, and says how many there are.
func (r *mdReader) match(c *cursor) int {
	for i := range r.stack {
		k := &r.stack[i]
		t := *c
		switch {
		case k.quote:
			if t.skip(4) > 3 || !t.quote() {
				return i
			}
		case c.blank():
			if k.empty {
				return i
			}
		case t.skip(k.width) < k.width:
			return i
		default:
			k.empty = false
		}
		*c = t
	}
	return len(r.stack)
}

// open consumes the marks of the lists and quotes that start on the line.
func (r *mdReader) open(c *cursor, para bool) bool {
	opened := false
	for !c.blank() {
		t := *c
		indent := t.skip(4)
		if indent > 3 {
			break
		}
		next := container{quote: t.quote()}
		if !next.quote {
			var ok bool
			if next.width, next.empty, ok = t.item(para); !ok {
				break
			}
			next.width += indent
		}
		if len(r.stack) == maxNesting {
			r.problem = tooDeep
			break
		}
		r.stack = append(r.stack, next)
		*c, para, opened = t, false, true
	}
	return opened
}

func (r *mdReader) leaf(c cursor, para bool) mdLine {
	t := c
	if t.skip(4) > 3 {
		r.para = para
		if para {
			return mdLine{text: c.rest()}
		}
		return mdLine{kind: indentedLine, text: c.rest(), starts: true}
	}
	rest := t.rest()
	if char, size, info := fenceStart(rest); size > 0 {
		r.fenceChar, r.fenceSize, r.para = char, size, false
		return mdLine{kind: fenceMark, text: info, starts: true}
	}
	_, heading := headingText(rest)
	r.para = !c.blank() && !heading && !isRule(rest) && !(para && isUnderline(rest))
	return mdLine{text: c.rest(), starts: !para || heading}
}

func (r *mdReader) fenced(c cursor, depth int) mdLine {
	if depth < len(r.stack) {
		r.problem = unclosedFence
		return mdLine{kind: fencedLine, text: c.rest()}
	}
	if t := c; t.skip(4) < 4 {
		rest := t.rest()
		if n := runOf(rest, r.fenceChar); n >= r.fenceSize && strings.Trim(rest[n:], " \t") == "" {
			r.fenceSize = 0
			return mdLine{kind: fenceMark, starts: true}
		}
	}
	return mdLine{kind: fencedLine, text: c.rest()}
}

func startsBlock(c cursor) bool {
	if c.skip(4) > 3 {
		return false
	}
	rest := c.rest()
	_, size, _ := fenceStart(rest)
	_, heading := headingText(rest)
	if size > 0 || heading || isRule(rest) || c.quote() {
		return true
	}
	_, _, ok := c.item(false)
	return ok
}

func fenceStart(s string) (char byte, size int, info string) {
	if s == "" || (s[0] != '`' && s[0] != '~') {
		return 0, 0, ""
	}
	n := runOf(s, s[0])
	if n < 3 || (s[0] == '`' && strings.Contains(s[n:], "`")) {
		return 0, 0, ""
	}
	return s[0], n, strings.TrimSpace(s[n:])
}

// isRule says the line is a thematic break, such as "* * *", and no list item.
func isRule(s string) bool {
	if s == "" || !strings.Contains("-*_", s[:1]) {
		return false
	}
	return strings.Trim(s, s[:1]+" \t") == "" && strings.Count(s, s[:1]) >= 3
}

// isUnderline says the line makes the paragraph above it a heading.
func isUnderline(s string) bool {
	s = strings.TrimRight(s, " \t")
	return strings.Trim(s, "=") == "" || strings.Trim(s, "-") == ""
}

func runOf(s string, char byte) int {
	n := 0
	for n < len(s) && s[n] == char {
		n++
	}
	return n
}

// cursor reads the start of a line by columns; a tab goes to the next multiple
// of four, and pad is what is left of one that was read in part.
type cursor struct {
	s             string
	pos, col, pad int
	end           int // where the white space at the end of the line starts
}

func newCursor(s string) cursor {
	return cursor{s: s, end: len(strings.TrimRight(s, " \t"))}
}

func (c *cursor) rest() string { return c.s[c.pos:] }
func (c *cursor) blank() bool  { return c.pos >= c.end }

// skip consumes at most n columns of white space and says how many it did.
func (c *cursor) skip(n int) int {
	got := 0
	for got < n {
		if c.pad == 0 {
			if c.pos >= len(c.s) {
				break
			}
			switch c.s[c.pos] {
			case ' ':
				c.pad = 1
			case '\t':
				c.pad = 4 - c.col%4
			default:
				return got
			}
			c.pos++
		}
		k := min(c.pad, n-got)
		c.pad -= k
		c.col += k
		got += k
	}
	return got
}

func (c *cursor) quote() bool {
	if !strings.HasPrefix(c.rest(), ">") {
		return false
	}
	c.pos++
	c.col++
	c.skip(1)
	return true
}

// item consumes the mark of a list item and the space after it. In a paragraph
// only an item with text, and with the number 1 if any, starts a list.
func (c *cursor) item(para bool) (width int, empty, ok bool) {
	s := c.rest()
	n := 0
	for n < len(s) && n < 9 && s[n] >= '0' && s[n] <= '9' {
		n++
	}
	marks := "-+*"
	if n > 0 {
		marks = ".)"
	}
	if n == len(s) || !strings.Contains(marks, s[n:n+1]) || isRule(s) || (para && n > 0 && s[:n] != "1") {
		return 0, false, false
	}
	n++
	if n < len(s) && s[n] != ' ' && s[n] != '\t' {
		return 0, false, false
	}
	c.pos += n
	c.col += n
	if c.blank() {
		return n + 1, true, !para
	}
	t := *c
	if got := t.skip(5); got < 5 {
		*c = t
		return n + got, false, true
	}
	return n + 1, false, true
}
