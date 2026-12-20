// Package surface is the surface map of an advisory run (<run dir>/surface.md):
// every place in the repository where the broken guarantee, or the mistake
// that broke it, can occur, the passes that searched for them, and what was
// decided for each. It is pure: no I/O.
package surface

import (
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// MaxBytes caps surface.md. There is no cap on its rows or passes.
const MaxBytes = 1 << 20

// Stage is the point of the run a map is checked for: it decides which rows
// may still be open.
type Stage string

// The stages.
const (
	StagePlan   Stage = "plan"   // plan approval, and entry to implement and later
	StageEnd    Stage = "end"    // ending done, the supervisor's judge, accept
	StageReview Stage = "review" // a review run: its open rows are the report
)

// State is what was decided for a row.
type State string

// The row states. Any other word is an error, not a blank.
const (
	StateBlank    State = ""
	StateFix      State = "fix"
	StateFixed    State = "fixed"
	StateSafe     State = "safe"
	StateResidual State = "residual"
	StateOpen     State = "open"
)

// Pass is one search of the repository from one angle.
type Pass struct {
	ID, Angle, Searched string
	Added               []string // ids of the rows it found; empty = none
	Line                int
}

// Row is one place that has the guarantee or the root cause.
type Row struct {
	ID, Kind, Where, Form string
	State                 State
	Evidence              string
	Line                  int
}

// TestRef is the test a fixed row names as evidence.
type TestRef struct{ Row, Path, Name string }

// Map is a well-formed surface.md. Only Parse makes one.
type Map struct {
	Guarantee, RootCause string
	Passes               []Pass
	Rows                 []Row
	NoExemptions         string            // how exemptions were searched for, when no row is one
	NoRows               map[string]string // how each kind without a row was searched for
}

// Problem is one reason a map is refused at a stage. Row is "" when it is
// about the whole map.
type Problem struct{ Row, Msg string }

func (p Problem) String() string {
	if p.Row == "" {
		return p.Msg
	}
	return p.Row + ": " + p.Msg
}

// Check lists the rows that stage st refuses, in map order; none means the
// map may pass. Each problem names the next step. A map that no file gave
// and an unknown stage are refused.
func (m Map) Check(st Stage) []Problem {
	if st != StagePlan && st != StageEnd && st != StageReview {
		return []Problem{{Msg: "unknown stage " + string(st)}}
	}
	if len(m.Rows) == 0 {
		return []Problem{{Msg: "the map has no row"}}
	}
	var out []Problem
	for _, r := range m.Rows {
		if msg := refusal(r, st); msg != "" {
			out = append(out, Problem{Row: r.ID, Msg: msg})
		}
	}
	return out
}

// refusal is why stage st refuses row r, or "".
func refusal(r Row, st Stage) string {
	review := st == StageReview
	switch {
	case r.State == StateBlank && review:
		return "no state: set open, safe or residual"
	case r.State == StateBlank:
		return "no state: set fix, safe or residual"
	case r.Evidence == "" && (r.State == StateFix || r.State == StateFixed):
		return "no evidence: name its test as `path::Name`"
	case r.Evidence == "":
		return "no evidence: say why it is " + string(r.State)
	case review && (r.State == StateFix || r.State == StateFixed):
		return "a review run changes nothing: set open, safe or residual"
	case !review && r.State == StateOpen:
		return "still open: decide it (fix, safe or residual)"
	case st == StageEnd && r.State == StateFix:
		return "not fixed yet: fix it, then set it to fixed with its test"
	}
	return ""
}

// Tests are the tests that the fixed rows name, in map order.
func (m Map) Tests() []TestRef {
	var out []TestRef
	for _, r := range m.In(StateFixed) {
		if file, name, ok := strings.Cut(r.Evidence, "::"); ok {
			out = append(out, TestRef{Row: r.ID, Path: file, Name: name})
		}
	}
	return out
}

// MissingTests says, by row, why the test that a fixed row names does not back
// it. read gives a file's text, and false for a path that is no regular file;
// it is called once per file, in map order. of names the place that was read
// ("this project") and in ends the sentence about a test that its file lacks.
// A reason repeats the path and the test as the map gives them.
func MissingTests(m Map, read func(path string) (text string, ok bool, err error), of, in string) map[string]string {
	type file struct {
		text string
		ok   bool
		err  error
	}
	files, missing := map[string]file{}, map[string]string{}
	for _, t := range m.Tests() {
		f, seen := files[t.Path]
		if !seen {
			f.text, f.ok, f.err = read(t.Path)
			files[t.Path] = f
		}
		switch {
		case f.err != nil:
			missing[t.Row] = t.Path + " cannot be read: " + f.err.Error()
		case !f.ok:
			missing[t.Row] = t.Path + " is not a regular file of " + of
		case !HasTest(f.text, t.Name):
			missing[t.Row] = t.Path + " does not hold " + t.Name + in
		}
	}
	return missing
}

// In returns the rows in state s, in map order.
func (m Map) In(s State) []Row {
	var out []Row
	for _, r := range m.Rows {
		if r.State == s {
			out = append(out, r)
		}
	}
	return out
}

// Row returns the row with that id.
func (m Map) Row(id string) (Row, bool) {
	i := slices.IndexFunc(m.Rows, func(r Row) bool { return r.ID == id })
	if i < 0 {
		return Row{}, false
	}
	return m.Rows[i], true
}

// HasTest says whether a test file's content holds name as a whole word: no
// letter, digit, underscore or hyphen touches it.
func HasTest(content, name string) bool {
	if name == "" {
		return false
	}
	joins := func(r rune) bool {
		return isLetterOrDigit(r) || r == '_' || r == '-'
	}
	for from := 0; ; {
		i := strings.Index(content[from:], name)
		if i < 0 {
			return false
		}
		start, end := from+i, from+i+len(name)
		before, _ := utf8.DecodeLastRuneInString(content[:start])
		after, _ := utf8.DecodeRuneInString(content[end:])
		if !joins(before) && !joins(after) {
			return true
		}
		_, size := utf8.DecodeRuneInString(name)
		from = start + size
	}
}

func isLetterOrDigit(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
