package surface

import (
	"cmp"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
)

// The closed words of the file.
const (
	angleAttack   = "attack"
	kindExemption = "exemption"
	addedNone     = "none"
	exemptionForm = "`Exemptions: none - <how they were searched>`"
	noRowsLabel   = "No rows of kind "
)

var (
	// requiredAngles each need a pass; attack and other are optional.
	requiredAngles = []string{"guarantee", "root-cause", "data", "entry-points", "history"}
	angles         = append(slices.Clone(requiredAngles), angleAttack, "other")
	kinds          = []string{"entry", "operation", "input", "config", "role", "adapter", "extension", "output", "pattern", kindExemption}
	states         = []State{StateFix, StateFixed, StateSafe, StateResidual, StateOpen}

	headingRe   = regexp.MustCompile(`^#{1,6}(\s|$)`)
	separatorRe = regexp.MustCompile(`^:?-+:?$`)
	rowIDRe     = regexp.MustCompile(`^S[1-9][0-9]*$`)
	driveRe     = regexp.MustCompile(`^[A-Za-z]:`)
	// strayRowRe finds a line that looks like a map row: a word that begins
	// like an id (S3, also S-3 or S3a) and a bar anywhere after it.
	strayRowRe = regexp.MustCompile(`(?:^|[^\p{L}\p{N}])[SPsp]-?[0-9].*\|`)
	testNameRe = regexp.MustCompile(`^[\p{L}\p{N}_-]*\p{L}[\p{L}\p{N}_-]*$`)
)

// table is one of the file's two tables while it is read.
type table struct {
	name, empty string   // heading without "## "; what to say when it has no row
	header      []string // the exact header cells
	heading     int      // line of the heading, 0 = not seen
	head        int      // line of the header row, 0 = not seen
	sep, closed bool     // the separator was read; a line after the table ended it
	broken      bool     // its header or separator is wrong: its rows mean nothing
}

type problem struct {
	line int
	msg  string
}

type parser struct {
	m                Map
	ids              map[string]bool // of the rows read so far
	passes, surface  table
	cur              *table
	guarantee, cause int // line of the sentence, 0 = not seen
	exemptions       int
	noRows           map[string]int // line that accounts for a kind without a row
	errs             []problem
}

// Parse reads surface.md. The error joins every problem of the file, each
// with its line number. A refused file gives no map at all.
func Parse(text string) (Map, error) {
	if len(text) > MaxBytes {
		return Map{}, errors.New("line 1: the file is larger than 1 MiB: shorten the evidence, not the rows")
	}
	p := &parser{
		m:       Map{NoRows: map[string]string{}},
		ids:     map[string]bool{},
		noRows:  map[string]int{},
		passes:  table{name: "Passes", empty: "the table has no pass: search, then record each pass", header: []string{"pass", "angle", "searched", "added"}},
		surface: table{name: "Surface", empty: "the table has no row: record every place with the guarantee or the root cause", header: []string{"id", "kind", "where", "form", "state", "evidence"}},
	}
	lines, unclosed := readable(text)
	if unclosed.line > 0 {
		p.errs = append(p.errs, unclosed)
	}
	for _, l := range lines {
		p.line(l.line, l.msg)
	}
	p.finish()
	if len(p.errs) == 0 {
		return p.m, nil
	}
	slices.SortStableFunc(p.errs, func(a, b problem) int { return cmp.Compare(a.line, b.line) })
	out := make([]error, len(p.errs))
	for i, e := range p.errs {
		out[i] = fmt.Errorf("line %d: %s", e.line, e.msg)
	}
	return Map{}, errors.Join(out...)
}

func (p *parser) errf(line int, format string, args ...any) {
	p.errs = append(p.errs, problem{line, fmt.Sprintf(format, args...)})
}

// line reads one line that is neither in a fence nor in a comment.
func (p *parser) line(n int, text string) {
	if strings.HasPrefix(text, "|") {
		p.tableLine(n, text)
		return
	}
	stray := strayRowRe.MatchString(strings.ReplaceAll(text, `\|`, " "))
	if stray {
		p.errf(n, "a map row outside the two tables: put it in its table and start the row with `|`, or write a bar in prose as `\\|`")
	}
	if headingRe.MatchString(text) {
		p.headingLine(n, text)
		return
	}
	if p.cur != nil && p.cur.head > 0 {
		p.cur.closed = true
	}
	switch {
	case strings.HasPrefix(text, "Guarantee:"):
		p.m.Guarantee = p.sentence(n, "Guarantee:", text, &p.guarantee)
	case strings.HasPrefix(text, "Root cause:"):
		p.m.RootCause = p.sentence(n, "Root cause:", text, &p.cause)
	case strings.HasPrefix(text, "Exemptions:"):
		p.exemptionsLine(n, text)
	case strings.HasPrefix(text, noRowsLabel):
		p.noRowsLine(n, text)
	case !stray && p.cur != nil && len(splitCells(text)) > 1:
		p.errf(n, "start the row with `|`, or write a bar in prose as `\\|`")
	}
}

func (p *parser) headingLine(n int, text string) {
	if p.cur != nil {
		p.cur.closed = true
	}
	p.cur = nil
	for _, t := range []*table{&p.passes, &p.surface} {
		if text != "## "+t.name {
			continue
		}
		if t.heading > 0 {
			p.errf(n, "a second `## %s` heading: keep one table", t.name)
			return
		}
		t.heading, p.cur = n, t
	}
}

// sentence reads one of the labelled lines, which occur once and say
// something.
func (p *parser) sentence(n int, label, text string, seen *int) string {
	if *seen > 0 {
		p.errf(n, "a second `%s` line: keep one", label)
		return ""
	}
	*seen = n
	v := strings.TrimSpace(strings.TrimPrefix(text, label))
	if isBlank(v) {
		p.errf(n, "`%s` is blank: write it in one sentence", label)
	}
	return v
}

func (p *parser) exemptionsLine(n int, text string) {
	if p.exemptions > 0 {
		p.errf(n, "a second `Exemptions:` line: keep one")
		return
	}
	p.exemptions = n
	how, ok := strings.CutPrefix(strings.TrimSpace(strings.TrimPrefix(text, "Exemptions:")), "none - ")
	if !ok || isBlank(how) {
		p.errf(n, "write %s", exemptionForm)
		return
	}
	p.m.NoExemptions = strings.TrimSpace(how)
}

// noRowsLine reads how the places of a kind that has no row were searched for.
func (p *parser) noRowsLine(n int, text string) {
	kind, how, _ := strings.Cut(strings.TrimPrefix(text, noRowsLabel), ":")
	kind, how = strings.TrimSpace(kind), strings.TrimSpace(how)
	switch {
	case kind == kindExemption:
		p.errf(n, "write %s", exemptionForm)
	case !slices.Contains(kinds, kind):
		p.errf(n, "unknown kind %q (want %s)", kind, strings.Join(kinds, ", "))
	case p.noRows[kind] > 0:
		p.errf(n, "a second `%s%s` line: keep one", noRowsLabel, kind)
	default:
		p.noRows[kind] = n
		p.m.NoRows[kind] = how
		if isBlank(how) {
			p.errf(n, "`%s%s:` is blank: say how they were searched", noRowsLabel, kind)
		}
	}
}

func (p *parser) tableLine(n int, text string) {
	t := p.cur
	if t == nil || t.closed {
		p.errf(n, "a `|` line outside the two tables: each table is one block under its heading, with no blank line between rows")
		return
	}
	cells := splitCells(text)
	switch {
	case t.broken:
	case t.head == 0:
		t.head = n
		if !slices.Equal(cells, t.header) {
			t.broken = true
			p.errf(n, "the header must be `| %s |`", strings.Join(t.header, " | "))
		}
	case !t.sep:
		t.sep = true
		if len(cells) != len(t.header) || slices.ContainsFunc(cells, func(c string) bool { return !separatorRe.MatchString(c) }) {
			t.broken = true
			p.errf(n, "no separator row: the line under the header must be |%s", strings.Repeat("---|", len(t.header)))
		}
	case t == &p.passes:
		p.pass(n, cells)
	default:
		p.row(n, cells)
	}
}

// fit pads or cuts a row to want cells, after reporting it, so that its id is
// still known to the other checks.
func (p *parser) fit(n int, cells []string, want int) []string {
	if len(cells) == want {
		return cells
	}
	p.errf(n, "%d cells, want %d (write a bar inside a cell as `\\|`)", len(cells), want)
	return append(cells, make([]string, want)...)[:want]
}

func (p *parser) pass(n int, cells []string) {
	whole := len(cells) == len(p.passes.header)
	cells = p.fit(n, cells, len(p.passes.header))
	ps := Pass{ID: cells[0], Angle: cells[1], Searched: cells[2], Line: n}
	if want := fmt.Sprintf("P%d", len(p.m.Passes)+1); ps.ID != want {
		p.errf(n, "pass id %q, want %s: number the passes without a gap", ps.ID, want)
		ps.ID = want
	}
	defer func() { p.m.Passes = append(p.m.Passes, ps) }()
	if !whole {
		return
	}
	if !slices.Contains(angles, ps.Angle) {
		p.errf(n, "%s: unknown angle %q (want %s)", ps.ID, ps.Angle, strings.Join(angles, ", "))
	}
	if k := len(p.m.Passes); k > 0 && p.m.Passes[k-1].Angle == ps.Angle {
		p.errf(n, "%s: the same angle as %s: search from another one", ps.ID, p.m.Passes[k-1].ID)
	}
	if isBlank(ps.Searched) {
		p.errf(n, "%s: searched is blank: say what was searched and how", ps.ID)
	}
	if cells[3] == addedNone {
		return
	}
	for _, id := range strings.Split(cells[3], ",") {
		if id = strings.TrimSpace(id); !rowIDRe.MatchString(id) {
			p.errf(n, "%s: added must be `none` or row ids (S1, S2), got %q", ps.ID, cells[3])
			return
		}
		ps.Added = append(ps.Added, id)
	}
}

func (p *parser) row(n int, cells []string) {
	whole := len(cells) == len(p.surface.header)
	cells = p.fit(n, cells, len(p.surface.header))
	r := Row{ID: cells[0], Kind: cells[1], Where: cells[2], Form: cells[3], State: State(cells[4]), Evidence: cells[5], Line: n}
	if isBlank(cells[4]) {
		r.State = StateBlank
	}
	if isBlank(r.Evidence) {
		r.Evidence = ""
	}
	if !rowIDRe.MatchString(r.ID) {
		p.errf(n, "%q is not a row id (want S1, S2, …)", r.ID)
	} else if p.ids[r.ID] {
		p.errf(n, "%s: the id is used twice: give the new row the next free id", r.ID)
		return
	}
	p.ids[r.ID] = true
	p.m.Rows = append(p.m.Rows, r)
	if !whole {
		return
	}
	if !slices.Contains(kinds, r.Kind) {
		p.errf(n, "%s: unknown kind %q (want %s)", r.ID, r.Kind, strings.Join(kinds, ", "))
	}
	if r.Where == "" {
		p.errf(n, "%s: where is blank: name the file and line", r.ID)
	}
	if r.Form == "" {
		p.errf(n, "%s: form is blank: name the form of the input or access", r.ID)
	}
	switch {
	case r.State == StateBlank: // Check refuses it, with its stage
	case !slices.Contains(states, r.State):
		p.errf(n, "%s: unknown state %q (want fix, fixed, safe, residual or open)", r.ID, r.State)
	case (r.State == StateFix || r.State == StateFixed) && r.Evidence != "":
		if msg := badTestRef(r.Evidence); msg != "" {
			p.errf(n, "%s: %s", r.ID, msg)
		}
	}
}

// badTestRef is what is wrong with a path::Name reference, or "".
func badTestRef(ref string) string {
	file, name, ok := strings.Cut(ref, "::")
	if !ok || file == "" || !testNameRe.MatchString(name) || strings.Contains(file, "`") {
		return "evidence must be one `path::Name` without backticks, with a name of one word, got " + fmt.Sprintf("%q", ref)
	}
	elems := strings.Split(file, "/")
	if path.IsAbs(file) || driveRe.MatchString(file) || strings.Contains(file, `\`) || slices.Contains(elems, "..") {
		return "the test's path must be relative to the project root, with / and no .. element"
	}
	if slices.ContainsFunc(elems, func(e string) bool { return strings.EqualFold(e, ".loops") || strings.EqualFold(e, ".git") }) {
		return "the test's path must not be under .loops/ or .git/: name a test of the project"
	}
	if c := path.Clean(file); c != file {
		return "write the path as " + c
	}
	return ""
}

// finish checks what only the whole file shows.
func (p *parser) finish() {
	if p.guarantee == 0 {
		p.errf(1, "no `Guarantee:` line")
	}
	if p.cause == 0 {
		p.errf(1, "no `Root cause:` line")
	}
	passes, rows := p.complete(&p.passes, len(p.m.Passes)), p.complete(&p.surface, len(p.m.Rows))
	if passes {
		p.checkSearch()
	}
	if passes && rows {
		p.checkAdded()
	}
	if rows {
		p.checkExemptions()
		p.checkKinds()
	}
}

// complete reports whether a table was read with at least one row.
func (p *parser) complete(t *table, rows int) bool {
	switch {
	case t.heading == 0:
		p.errf(1, "no `## %s` heading", t.name)
	case t.head == 0:
		p.errf(t.heading, "no table under `## %s`", t.name)
	case t.broken:
	case rows == 0:
		p.errf(t.head, "%s", t.empty)
	default:
		return true
	}
	return false
}

// checkSearch: every named angle was used, and the search went on until a
// pass that is not the attack's added nothing.
func (p *parser) checkSearch() {
	for _, a := range requiredAngles {
		if !slices.ContainsFunc(p.m.Passes, func(ps Pass) bool { return ps.Angle == a }) {
			p.errf(p.passes.head, "passes: no pass from the angle %s: search from it too", a)
		}
	}
	last := p.m.Passes[len(p.m.Passes)-1]
	if len(last.Added) > 0 {
		p.errf(last.Line, "passes: the last pass %s added %s: search again, until a pass adds none", last.ID, strings.Join(last.Added, ", "))
	}
	if last.Angle == angleAttack {
		p.errf(last.Line, "passes: the last pass %s is the attack's: search again from another angle", last.ID)
	}
}

// checkAdded: every row was found by exactly one pass.
func (p *parser) checkAdded() {
	by := map[string]string{}
	for _, ps := range p.m.Passes {
		for _, id := range ps.Added {
			if !p.ids[id] {
				p.errf(ps.Line, "%s: %s is not a row of the surface table", ps.ID, id)
			}
			if first := by[id]; first != "" {
				p.errf(ps.Line, "%s: %s was already added by %s: name it once", ps.ID, id, first)
				continue
			}
			by[id] = ps.ID
		}
	}
	for _, r := range p.m.Rows {
		if by[r.ID] == "" && rowIDRe.MatchString(r.ID) {
			p.errf(r.Line, "%s: no pass added it: name it in the `added` cell of the pass that found it", r.ID)
		}
	}
}

func (p *parser) checkExemptions() {
	i := slices.IndexFunc(p.m.Rows, func(r Row) bool { return r.Kind == kindExemption })
	switch {
	case i >= 0 && p.exemptions > 0:
		p.errf(p.exemptions, "the `Exemptions: none` line contradicts the rows: %s is one; remove the line", p.m.Rows[i].ID)
	case i < 0 && p.exemptions == 0:
		p.errf(p.surface.heading, "no row is an exemption: add one line %s", exemptionForm)
	}
}

// checkKinds: every kind but exemption, which has its own line, has a row or a
// line that says how it was searched. A kind nobody thought of shows here.
func (p *parser) checkKinds() {
	for _, k := range kinds {
		if k == kindExemption {
			continue
		}
		i := slices.IndexFunc(p.m.Rows, func(r Row) bool { return r.Kind == k })
		switch line := p.noRows[k]; {
		case i >= 0 && line > 0:
			p.errf(line, "`%s%s` contradicts the rows: %s is one; remove the line", noRowsLabel, k, p.m.Rows[i].ID)
		case i < 0 && line == 0:
			p.errf(p.surface.heading, "no row is of kind %s: add one, or one line `%s%s: <how they were searched>`", k, noRowsLabel, k)
		}
	}
}

// splitCells splits a table line on its bars; `\|` is a literal bar.
func splitCells(text string) []string {
	var cells []string
	var b strings.Builder
	text = strings.TrimPrefix(text, "|")
	for i := 0; i < len(text); i++ {
		switch {
		case text[i] == '\\' && i+1 < len(text) && text[i+1] == '|':
			b.WriteByte('|')
			i++
		case text[i] == '|':
			cells = append(cells, strings.TrimSpace(b.String()))
			b.Reset()
		default:
			b.WriteByte(text[i])
		}
	}
	if rest := strings.TrimSpace(b.String()); rest != "" || len(cells) == 0 {
		cells = append(cells, rest)
	}
	return cells
}

// isBlank reports whether a cell says nothing: empty, only punctuation, a
// placeholder word or an unfilled <template> text.
func isBlank(s string) bool {
	if strings.HasPrefix(s, "<") && strings.HasSuffix(s, ">") {
		return true
	}
	switch strings.ToLower(strings.TrimFunc(s, func(r rune) bool { return !isLetterOrDigit(r) })) {
	case "", "n/a", "none", "todo", "tbd":
		return true
	}
	return false
}
