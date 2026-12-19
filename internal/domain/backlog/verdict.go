package backlog

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"
)

var (
	listRE     = regexp.MustCompile(`^(?:[-*+]|\d{1,3}[.)])\s+`)
	evidenceRE = regexp.MustCompile(`[A-Za-z0-9_.\-/]*[./][A-Za-z0-9_.\-/]*:[0-9]+`)

	// tokenRE is DUPLICATE-OF anywhere in a folded line. tagRE is an HTML tag,
	// and markupRE what may stand before the name of a field, in any nesting.
	tokenRE    = regexp.MustCompile(`(?:^|[^a-z0-9])duplicate-of(?:[^a-z0-9]|$|ghsa-)`)
	htmlTagRE  = regexp.MustCompile(`</?[a-z][^<>]*>`)
	markupRE   = regexp.MustCompile("^(?:[ >\\-+*#_`|~\\\\]|[0-9]+[.)]|\\[[ x]?\\])+")
	lookAlikes = []struct {
		name string
		re   *regexp.Regexp
	}{
		{"Verdict", regexp.MustCompile("^verdict(?:" + fieldEnd + "|[^a-z0-9]*(?:not-fixed|partial|fixed(?:-[^ ]+)?|invalid)[^a-z0-9]*$)")},
		{"DUPLICATE-OF", regexp.MustCompile("^duplicate[ _]of(?: ?[:=|~]|" + closingMark + "|[^a-z0-9]*ghsa-)")},
		{"Fix brief", regexp.MustCompile("^fix[ -]brief(?:" + fieldEnd + ")")},
		{"Vectors", regexp.MustCompile("^vectors(?:" + fieldEnd + ")")},
	}
)

// What ends the name of a field in a line that only looks like one.
const (
	closingMark = "[*`]|_+(?:[^a-z0-9_]|$)"
	fieldEnd    = " ?(?:$|[:=|~#])|" + closingMark
)

type fieldName struct{ alias, name string }

var fieldNames = []fieldName{
	{"verdict", "Verdict"},
	{"duplicate-of", "DUPLICATE-OF"},
	{"fix brief", "Fix brief"},
	{"fix-brief", "Fix brief"},
	{"vectors", "Vectors"},
}

// ParseVerdict reads a verdict file (BACKLOG-ADVISORY §2). A file that cannot
// be understood comes back as VerdictUnreadable with the reason.
func ParseVerdict(text string) (Verdict, error) {
	v, err := parseVerdict(text)
	if err != nil {
		return Verdict{Kind: VerdictUnreadable}, err
	}
	return v, nil
}

func parseVerdict(text string) (Verdict, error) {
	text = newlines.Replace(text)
	lines := strings.Split(text, "\n")
	md, problem := readMarkdown(lines)
	if problem != "" {
		return Verdict{}, errors.New(problem)
	}
	vals := map[string]string{}
	left := newLeftover(lines)
	record := func(name, val string) error {
		if _, dup := vals[name]; dup {
			return fmt.Errorf("repeated field %s", name)
		}
		vals[name] = val
		return nil
	}
	for i := 0; i < len(lines); i++ {
		if md[i].fence() {
			continue
		}
		line := lines[i]
		if h, ok := headingText(line); ok {
			name, rest, inline := fieldOf(h)
			if !inline {
				name = headingName(h)
			}
			if name == "" {
				continue
			}
			body, next := sectionBody(lines, md, i+1, name, rest)
			left.take(i, next, name, rest)
			if err := record(name, strings.TrimSpace(rest+"\n"+body)); err != nil {
				return Verdict{}, err
			}
			i = next - 1
			continue
		}
		if name, rest, ok := fieldOf(line); ok {
			body, next := lineBody(lines, md, i+1, name, rest)
			left.take(i, next, name, rest)
			if err := record(name, strings.TrimSpace(rest+"\n"+body)); err != nil {
				return Verdict{}, err
			}
			i = next - 1
		}
	}

	if err := left.check(md); err != nil {
		return Verdict{}, err
	}
	word, id, err := verdictWord(vals)
	if err != nil {
		return Verdict{}, err
	}
	fieldDup, err := duplicateField(vals["DUPLICATE-OF"])
	if err != nil {
		return Verdict{}, err
	}
	if id != "" && fieldDup != "" && id != fieldDup {
		return Verdict{}, fmt.Errorf("two different canonicals: %s and %s", id, fieldDup)
	}
	v := Verdict{Kind: word, FixBrief: vals["Fix brief"], Vectors: vectorItems(vals["Vectors"]), Evidence: evidenceOf(text)}
	if dup := cmpOr(id, fieldDup); dup != "" {
		v.Kind, v.DuplicateOf = VerdictDuplicate, dup
	} else if word == VerdictDuplicate {
		return Verdict{}, fmt.Errorf("DUPLICATE-OF needs a GHSA id")
	}
	return v, nil
}

// leftover is what a verdict file says outside the fields that were read.
type leftover struct {
	lines, text []string // the file, and what is left of each line
	read        []bool   // the line starts a field
}

func newLeftover(lines []string) leftover {
	return leftover{lines: lines, text: slices.Clone(lines), read: make([]bool, len(lines))}
}

// take notes that the field name was read at a line, with the value rest on it
// and more up to next. Its value stays, but for the first word of a Verdict,
// which verdictWord judges and which may be DUPLICATE-OF.
func (l leftover) take(at, next int, name, rest string) {
	l.read[at], l.text[at] = true, rest
	if name != "Verdict" {
		return
	}
	for at < next-1 && strings.TrimSpace(l.text[at]) == "" {
		at++
	}
	if words := strings.Fields(l.text[at]); len(words) > 0 {
		l.text[at] = strings.Join(words[1:], " ")
	}
}

// check refuses a file with a line outside the fences that names DUPLICATE-OF,
// or looks like a field, and was not read as that: it is never ignored.
func (l leftover) check(md []mdLine) error {
	last := true
	for i := len(l.lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(l.lines[i])
		if line == "" {
			continue
		}
		// The bare word at the very end names no advisory.
		if bare := last && strings.EqualFold(line, "DUPLICATE-OF"); !bare && !md[i].fence() {
			if name := l.unread(i); name != "" {
				return fmt.Errorf("line %d looks like a %s field and is not written as one", i+1, name)
			}
		}
		last = false
	}
	return nil
}

// unread is the name of the field that line i seems to hold besides what was
// read of it, or "". Characters that cannot be seen count both as nothing and
// as a space.
func (l leftover) unread(i int) string {
	for _, unseen := range []rune{-1, ' '} {
		if tokenRE.MatchString(foldLine(l.text[i], unseen)) {
			return "DUPLICATE-OF"
		}
		if l.read[i] {
			continue
		}
		start := markupRE.ReplaceAllString(htmlTagRE.ReplaceAllString(foldLine(l.lines[i], unseen), "|"), "")
		for _, f := range lookAlikes {
			if f.re.MatchString(start) {
				return f.name
			}
		}
	}
	return ""
}

// foldLine makes what looks alike the same: spaces, dashes, colons and letter
// case. unseen replaces a character that cannot be seen; -1 drops it.
func foldLine(line string, unseen rune) string {
	return strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case unicode.Is(unicode.Cf, r), unicode.IsControl(r):
			return unseen
		case unicode.Is(unicode.Pd, r):
			return '-'
		case r == '\uff1a':
			return ':'
		}
		return unicode.ToLower(r)
	}, line)), " ")
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func verdictWord(vals map[string]string) (VerdictKind, string, error) {
	val, ok := vals["Verdict"]
	first := firstLine(val)
	if !ok || first == "" {
		return "", "", fmt.Errorf("the Verdict field is missing or empty")
	}
	words := strings.Fields(first)
	w := strings.ToUpper(strings.Trim(words[0], "*_`.,;:()"))
	switch {
	case w == "NOT-FIXED":
		return VerdictNotFixed, "", nil
	case w == "PARTIAL":
		return VerdictPartial, "", nil
	case w == "FIXED" || (strings.HasPrefix(w, "FIXED-") && len(w) > len("FIXED-")):
		return VerdictFixed, "", nil
	case w == "INVALID":
		return VerdictInvalid, "", nil
	case w == "DUPLICATE-OF":
		if len(words) < 2 {
			return VerdictDuplicate, "", nil
		}
		id, err := ParseGHSA(strings.Trim(words[1], "*_`.,;:()<>"))
		if err != nil {
			return "", "", fmt.Errorf("DUPLICATE-OF in Verdict: %w", err)
		}
		return VerdictDuplicate, id, nil
	}
	return "", "", fmt.Errorf("unknown verdict word %q", words[0])
}

func duplicateField(val string) (string, error) {
	v := strings.Trim(listRE.ReplaceAllString(firstLine(val), ""), "*_`<> ")
	switch strings.ToLower(v) {
	case "", "none", "-":
		return "", nil
	}
	id, err := ParseGHSA(strings.TrimRight(v, ".,;"))
	if err != nil {
		return "", fmt.Errorf("DUPLICATE-OF: %w", err)
	}
	return id, nil
}

func firstLine(s string) string {
	for l := range strings.SplitSeq(s, "\n") {
		if t := strings.TrimSpace(l); t != "" {
			return t
		}
	}
	return ""
}

func vectorItems(val string) []string {
	var out []string
	for l := range strings.SplitSeq(val, "\n") {
		t := strings.TrimSpace(listRE.ReplaceAllString(strings.TrimSpace(l), ""))
		if len(t) >= 2 && strings.HasPrefix(t, "`") && strings.HasSuffix(t, "`") && strings.Count(t, "`") == 2 {
			t = strings.TrimSpace(t[1 : len(t)-1])
		}
		switch strings.ToLower(t) {
		case "", "none", "-", "n/a":
			continue
		}
		out = append(out, t)
	}
	return out
}

func evidenceOf(text string) []string {
	var out []string
	seen := map[string]bool{}
	for _, m := range evidenceRE.FindAllString(text, -1) {
		if strings.HasPrefix(m, "//") {
			continue
		}
		if !seen[m] {
			seen[m] = true
			out = append(out, m)
		}
	}
	return out
}

func headingText(line string) (string, bool) {
	t := strings.TrimSpace(line)
	n := len(t) - len(strings.TrimLeft(t, "#"))
	if n == 0 || n > 6 || (len(t) > n && t[n] != ' ' && t[n] != '\t') {
		return "", false
	}
	return strings.TrimSpace(strings.TrimRight(t[n:], "# \t")), true
}

func headingName(h string) string {
	h = strings.ToLower(strings.Trim(h, "*_: \t"))
	for _, f := range fieldNames {
		if h == f.alias {
			return f.name
		}
	}
	return ""
}

// fieldOf reads a line that starts a field: "name: value", or DUPLICATE-OF
// and a valid GHSA id without the colon, whose value is then that id.
func fieldOf(line string) (name, rest string, ok bool) {
	t := strings.TrimSpace(line)
	t = listRE.ReplaceAllString(t, "")
	t = strings.TrimLeft(t, "*_ \t")
	for _, f := range fieldNames {
		n := len(f.alias)
		if len(t) < n || !strings.EqualFold(t[:n], f.alias) {
			continue
		}
		r := strings.TrimLeft(t[n:], "*_ \t")
		if !strings.HasPrefix(r, ":") {
			if id := bareCanonical(f.name, t[n:]); id != "" {
				return f.name, id, true
			}
			continue
		}
		r = strings.TrimSpace(strings.TrimLeft(r[1:], "* \t"))
		return f.name, strings.TrimSpace(strings.TrimSuffix(r, "**")), true
	}
	return "", "", false
}

// bareCanonical is the GHSA id that follows DUPLICATE-OF without a colon, or
// "" when that is prose. after is the text right behind the field's name.
func bareCanonical(name, after string) string {
	rest := strings.TrimLeft(after, "*_ \t")
	if name != "DUPLICATE-OF" || rest == "" || rest == after {
		return ""
	}
	id, err := ParseGHSA(strings.Trim(strings.Fields(rest)[0], "*_`.,;:()<>"))
	if err != nil {
		return ""
	}
	return id
}

// endsValue says line starts the next field, so the value of name, which is
// rest and then body so far, ends before it. A Verdict that is still empty
// takes a DUPLICATE-OF without a colon as its own word.
func endsValue(line, name, rest string, body []string) bool {
	next, _, ok := fieldOf(line)
	if !ok {
		return false
	}
	if name != "Verdict" || next != "DUPLICATE-OF" || firstLine(rest+"\n"+strings.Join(body, "\n")) != "" {
		return true
	}
	head, _, _ := strings.Cut(line, ":")
	return !strings.Contains(strings.ToUpper(head), "GHSA-")
}

func sectionBody(lines []string, md []mdLine, from int, name, rest string) (string, int) {
	var body []string
	j := from
	for ; j < len(lines); j++ {
		if md[j].kind == fenceMark {
			continue
		}
		if _, h := headingText(lines[j]); !md[j].fence() && (h || endsValue(lines[j], name, rest, body)) {
			break
		}
		body = append(body, lines[j])
	}
	return strings.TrimSpace(strings.Join(body, "\n")), j
}

func lineBody(lines []string, md []mdLine, from int, name, rest string) (string, int) {
	var body []string
	j := from
	for ; j < len(lines); j++ {
		l := lines[j]
		if md[j].fence() {
			if !takesFence(name, rest, body) {
				break
			}
			for ; j < len(lines) && md[j].fence(); j++ {
				if md[j].kind == fencedLine {
					body = append(body, md[j].text)
				}
			}
			j--
			continue
		}
		if _, h := headingText(l); h {
			break
		}
		if endsValue(l, name, rest, body) {
			break
		}
		if strings.TrimSpace(l) == "" {
			if goesOn(lines, md, j+1, name, rest, body) {
				for strings.TrimSpace(lines[j+1]) == "" {
					j++
				}
				continue
			}
			break
		}
		body = append(body, l)
	}
	return strings.Join(body, "\n"), j
}

// takesFence says the code of a fence belongs to the value of a "name: value"
// line: every vector does, and so does the value of a field that has none yet.
// A verdict word is never taken from code.
func takesFence(name, rest string, body []string) bool {
	return name == "Vectors" || (name != "Verdict" && firstLine(rest+"\n"+strings.Join(body, "\n")) == "")
}

// goesOn says the value goes on after a blank line: a list or a fence of
// vectors does, and so does the id of a DUPLICATE-OF that has none yet.
func goesOn(lines []string, md []mdLine, from int, name, rest string, body []string) bool {
	for j := from; j < len(lines); j++ {
		l := strings.TrimSpace(lines[j])
		switch {
		case l == "", name == "DUPLICATE-OF" && md[j].kind == fenceMark:
		case name == "Vectors":
			return md[j].fence() || listRE.MatchString(l)
		case name == "DUPLICATE-OF" && firstLine(rest+"\n"+strings.Join(body, "\n")) == "":
			_, err := duplicateField(l)
			return err == nil
		default:
			return false
		}
	}
	return false
}
