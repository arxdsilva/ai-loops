package surface

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
)

// example is the map of the contract, line by line: the tests name its lines.
const example = `# Surface map

Guarantee: a customer reads only their own orders
Root cause: the customer id is taken from the request, not the session

## Passes
| pass | angle | searched | added |
|---|---|---|---|
| P1 | guarantee | every reader of orders: grep OrderStore, httpapi routes | S1 |
| P2 | root-cause | customer id taken from the request: grep r.URL.Query, r.Header | S2 |
| P3 | data | every place that returns or logs an order | none |
| P4 | entry-points | all routes in httpapi.go, cmd/shop flags | none |
| P5 | history | git log -S customer, earlier fixes and their tests | none |

## Surface
| id | kind | where | form | state | evidence |
|---|---|---|---|---|---|
| S1 | entry | internal/httpapi/orders.go:40 | GET by id | fix | internal/httpapi/orders_test.go::TestOrderOwnerOnly |
| S2 | exemption | internal/httpapi/auth.go:12 | internal header | residual | a caller who can set the header still reads any order |

No rows of kind operation: searched the routes, flags and adapters
No rows of kind input: searched the routes, flags and adapters
No rows of kind config: searched the routes, flags and adapters
No rows of kind role: searched the routes, flags and adapters
No rows of kind adapter: searched the routes, flags and adapters
No rows of kind extension: searched the routes, flags and adapters
No rows of kind output: searched the routes, flags and adapters
No rows of kind pattern: searched the routes, flags and adapters
`

const (
	lineS1 = "| S1 | entry | internal/httpapi/orders.go:40 | GET by id | fix | internal/httpapi/orders_test.go::TestOrderOwnerOnly |"
	lineS2 = "| S2 | exemption | internal/httpapi/auth.go:12 | internal header | residual | a caller who can set the header still reads any order |"
	lineP5 = "| P5 | history | git log -S customer, earlier fixes and their tests | none |"
)

// swap replaces old, which must occur, in the example.
func swap(t *testing.T, pairs ...string) string {
	t.Helper()
	out := example
	for i := 0; i < len(pairs); i += 2 {
		if !strings.Contains(out, pairs[i]) {
			t.Fatalf("the example does not hold %q", pairs[i])
		}
		out = strings.Replace(out, pairs[i], pairs[i+1], 1)
	}
	return out
}

func mustParse(t *testing.T, text string) Map {
	t.Helper()
	m, err := Parse(text)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return m
}

func TestParse_ReadsTheContractExample(t *testing.T) {
	m := mustParse(t, example)
	if m.Guarantee != "a customer reads only their own orders" || m.RootCause != "the customer id is taken from the request, not the session" {
		t.Errorf("sentences: %q, %q", m.Guarantee, m.RootCause)
	}
	if len(m.Passes) != 5 || len(m.Rows) != 2 || m.NoExemptions != "" {
		t.Fatalf("%d passes, %d rows, exemptions %q", len(m.Passes), len(m.Rows), m.NoExemptions)
	}
	p := m.Passes[1]
	if p.ID != "P2" || p.Angle != "root-cause" || p.Searched != "customer id taken from the request: grep r.URL.Query, r.Header" || !slices.Equal(p.Added, []string{"S2"}) || p.Line != 10 {
		t.Errorf("P2 = %+v", p)
	}
	if len(m.Passes[4].Added) != 0 {
		t.Errorf("P5 added %v, want nothing", m.Passes[4].Added)
	}
	want := Row{ID: "S1", Kind: "entry", Where: "internal/httpapi/orders.go:40", Form: "GET by id", State: StateFix, Evidence: "internal/httpapi/orders_test.go::TestOrderOwnerOnly", Line: 18}
	if m.Rows[0] != want {
		t.Errorf("S1 = %+v, want %+v", m.Rows[0], want)
	}
}

func TestParse_AcceptsWhatTheGrammarAllows(t *testing.T) {
	cases := map[string]string{
		"windows line ends":               strings.ReplaceAll(example, "\n", "\r\n"),
		"no final newline":                strings.TrimSuffix(example, "\n"),
		"other headings and prose":        example + "\n## Notes\nA plain line with a|b in it.\n",
		"ids in prose":                    example + "\n## Notes\nS1 and S2 share a check; S3 was a duplicate of S1 (see P2).\n- S3: merged into S1\n1. [x] S3\n> S3\n",
		"a bar in prose before an id":     example + "\n## Notes\ngrep a|b found S1\n",
		"an escaped bar after an id":      example + "\n## Notes\nS3 \\| entry \\| a.go\n",
		"a bar after a word like an id":   example + "\n## Notes\nXS3 | y, sha256 | y, HTTP2 | y\n",
		"a fenced block is skipped":       example + "\n```text\n| S9 | not | a row |\nGuarantee: not read\n```\n",
		"a tilde fence holding backticks": example + "\n~~~\n```\n| S9 | not | a row |\n~~~\n",
		"a comment is skipped":            strings.Replace(example, lineS2, "<!-- | S9 | not\na row | --> \n"+lineS2, 1),
		"an inline comment":               strings.Replace(example, "GET by id", "GET <!-- by --> by id", 1),
		"a comment mark in a fence":       example + "\n```\n<!-- not a comment\n```\n",
		"aligned separator":               strings.Replace(example, "|---|---|---|---|\n", "| :-- | :-: | --- | --: |\n", 1),
		"no exemption row":                strings.Replace(strings.Replace(example, "| S2 | exemption |", "| S2 | pattern |", 1), "No rows of kind pattern: searched the routes, flags and adapters\n", "", 1) + "\nExemptions: none - grep for trusted callers and admin flags\n",
		"attack pass, then another": strings.NewReplacer(
			lineP5, lineP5+"\n| P6 | attack | qa/attack.r1.md | S3 |\n| P7 | other | the same pattern in cmd | none |",
			lineS2, lineS2+"\n| S3 | entry | cmd/shop/main.go:9 | flag | safe | the flag is read by the operator only |").Replace(example),
	}
	for name, text := range cases {
		t.Run(name, func(t *testing.T) { mustParse(t, text) })
	}
}

// A kind the map says nothing about was not searched: it needs a row, or a
// line that says how its absence was checked.
func TestParse_EveryKindIsAccountedFor(t *testing.T) {
	const operation = "No rows of kind operation: searched the routes, flags and adapters\n"
	if got := mustParse(t, example).NoRows["operation"]; got != "searched the routes, flags and adapters" {
		t.Errorf("NoRows[operation] = %q", got)
	}
	cases := []struct {
		name string
		text string
		line int
		want string
	}{
		{"a kind left out", swap(t, operation, ""), 15, "no row is of kind operation: add one, or one line `No rows of kind operation: <how they were searched>`"},
		{"a line that contradicts a row", example + "No rows of kind entry: grep\n", 29, "`No rows of kind entry` contradicts the rows: S1 is one; remove the line"},
		{"a second line for a kind", example + operation, 29, "a second `No rows of kind operation` line: keep one"},
		{"a kind the file does not know", example + "No rows of kind route: grep\n", 29, `unknown kind "route"`},
		{"exemptions have their own line", example + "No rows of kind exemption: grep\n", 29, "write `Exemptions: none - <how they were searched>`"},
		{"no word on the search", swap(t, operation, "No rows of kind operation: n/a\n"), 21, "say how they were searched"},
		{"no colon", swap(t, operation, "No rows of kind operation\n"), 21, "say how they were searched"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := Parse(c.text)
			if err == nil {
				t.Fatal("accepted")
			}
			if want := fmt.Sprintf("line %d: ", c.line); !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), c.want) {
				t.Errorf("error %q, want %q and %q", err, want, c.want)
			}
		})
	}
}

func TestParse_EscapedBarIsPartOfTheCell(t *testing.T) {
	m := mustParse(t, swap(t, "GET by id", `GET a\|b`))
	if got := m.Rows[0].Form; got != "GET a|b" {
		t.Errorf("form = %q", got)
	}
}

// Every breach of the grammar refuses the whole file, names its line and
// says what is wrong.
func TestParse_RefusesEachBreach(t *testing.T) {
	row3 := func(added, row string) []string {
		return []string{"| P3 | data | every place that returns or logs an order | none |",
			"| P3 | data | every place that returns or logs an order | " + added + " |", lineS2, lineS2 + "\n" + row}
	}
	ev := func(e string) []string {
		return []string{"internal/httpapi/orders_test.go::TestOrderOwnerOnly", e}
	}
	cases := []struct {
		name string
		edit []string
		line int
		want string
	}{
		// 1. The two sentences.
		{"no guarantee", []string{"Guarantee: a customer reads only their own orders\n", "\n"}, 1, "no `Guarantee:` line"},
		{"blank guarantee", []string{"Guarantee: a customer reads only their own orders", "Guarantee:"}, 3, "`Guarantee:` is blank"},
		{"template guarantee", []string{"a customer reads only their own orders", "<one sentence; no endpoint>"}, 3, "`Guarantee:` is blank"},
		{"two guarantees", []string{"Root cause:", "Guarantee: twice\nRoot cause:"}, 4, "a second `Guarantee:` line"},
		{"no root cause", []string{"Root cause: the customer id is taken from the request, not the session\n", "\n"}, 1, "no `Root cause:` line"},
		{"blank root cause", []string{"Root cause: the customer id is taken from the request, not the session", "Root cause: todo"}, 4, "`Root cause:` is blank"},
		{"two root causes", []string{"## Passes", "Root cause: twice\n## Passes"}, 6, "a second `Root cause:` line"},
		// 2. The two tables.
		{"no passes heading", []string{"## Passes", "## Searches"}, 1, "no `## Passes` heading"},
		{"no surface heading", []string{"## Surface", "## Rows"}, 1, "no `## Surface` heading"},
		{"a table under another heading", []string{"## Surface", "## Rows"}, 16, "outside the two tables"},
		{"a heading twice", []string{"## Surface", "## Passes"}, 15, "a second `## Passes`"},
		{"passes without a table", []string{"## Passes\n", "## Passes\n\n## Nothing\n"}, 6, "no table under `## Passes`"},
		{"another header", []string{"| pass | angle | searched | added |", "| pass | angle | added | searched |"}, 7, "the header must be `| pass | angle | searched | added |`"},
		{"header in capitals", []string{"| id | kind |", "| ID | kind |"}, 16, "the header must be `| id | kind | where | form | state | evidence |`"},
		{"no separator", []string{"|---|---|---|---|\n", ""}, 8, "no separator row"},
		{"short separator", []string{"|---|---|---|---|---|---|", "|---|---|---|---|---|"}, 17, "no separator row"},
		{"a second table", []string{lineS2, lineS2 + "\n\n| S3 | entry | a.go | f | open | hidden |"}, 21, "outside the two tables"},
		{"a bar line before the tables", []string{"# Surface map\n", "| S3 | open |\n"}, 1, "outside the two tables"},
		{"too few cells", []string{" | fix | internal", " | internal"}, 18, "5 cells, want 6"},
		{"too many cells", []string{"GET by id", "GET a|b"}, 18, "7 cells, want 6"},
		{"a row that does not start with a bar", []string{lineS2, lineS2 + "\nS3 | entry | a.go | f | open | hidden"}, 20, "start the row with `|`"},
		{"a line with bars under the table that names no id", []string{lineS2, lineS2 + "\nthe list | entry | a.go"}, 20, "start the row with `|`"},
		{"a pass with too few cells", []string{"| data | every place that returns or logs an order |", "| data |"}, 11, "3 cells, want 4"},
		{"a row without a bar in prose", []string{"# Surface map\n", "# Surface map\nS3 | entry | a.go | f | open | hidden\n"}, 2, "a map row outside the two tables"},
		{"a pass without a bar in prose", []string{"# Surface map\n", "# Surface map\nP6 | other | x | S3\n"}, 2, "a map row outside the two tables"},
		{"a row without a bar under another heading", []string{lineS2, lineS2 + "\n\n## Notes\nS3 | entry | a.go | f | open | hidden"}, 22, "a map row outside the two tables"},
		{"a quoted row", []string{lineS2, lineS2 + "\n\n## Notes\n> | S3 | entry | a.go | f | open | hidden |"}, 22, "a map row outside the two tables"},
		{"a quoted row without a leading bar", []string{lineS2, lineS2 + "\n\n## Notes\n> > S3 | entry | open"}, 22, "a map row outside the two tables"},
		{"a row in a list", []string{lineS2, lineS2 + "\n\n## Notes\n- **S3** | entry | open"}, 22, "a map row outside the two tables"},
		{"a row in backticks", []string{lineS2, lineS2 + "\n\n## Notes\n`S3` | entry | open"}, 22, "a map row outside the two tables"},
		{"an id in a later cell", []string{lineS2, lineS2 + "\n\n## Notes\nopen | S3 | entry"}, 22, "a map row outside the two tables"},
		{"a row in a heading", []string{"# Surface map\n", "# S3 | entry | open\n"}, 1, "a map row outside the two tables"},
		{"a row in the guarantee", []string{"only their own orders", "only their own orders | S3 | open"}, 3, "a map row outside the two tables"},
		{"a row behind a list number", []string{lineS2, lineS2 + "\n\n## Notes\n1. S3 | entry | a.go | f | open | broken"}, 22, "a map row outside the two tables"},
		{"a row behind a check box", []string{lineS2, lineS2 + "\n\n## Notes\n- [x] S3 | entry | a.go | f | open | broken"}, 22, "a map row outside the two tables"},
		{"text between the id and the bar", []string{lineS2, lineS2 + "\n\n## Notes\nS3 orders | entry | a.go | f | open | broken"}, 22, "a map row outside the two tables"},
		{"text before the id", []string{lineS2, lineS2 + "\n\n## Notes\nRow S3: open | entry"}, 22, "a map row outside the two tables"},
		{"an id with a hyphen", []string{lineS2, lineS2 + "\n\n## Notes\nS-3 | entry | open"}, 22, "a map row outside the two tables"},
		{"an id with a letter", []string{lineS2, lineS2 + "\n\n## Notes\nS3a | entry | open"}, 22, "a map row outside the two tables"},
		{"a pass behind a list number", []string{lineS2, lineS2 + "\n\n## Notes\n2) P6 | other | x | S3"}, 22, "a map row outside the two tables"},
		{"a row with an id in lower case", []string{lineS2, lineS2 + "\n\n## Notes\ns03 | entry | open"}, 22, "a map row outside the two tables"},
		{"an unclosed fence", []string{"## Surface", "```\n## Surface"}, 15, "never closed"},
		{"an unclosed comment", []string{"## Surface", "<!--\n## Surface"}, 15, "never closed"},
		// 3. Passes.
		{"pass ids with a gap", []string{"| P3 |", "| P4 |"}, 11, "want P3"},
		{"pass id of another form", []string{"| P1 |", "| 1 |"}, 9, "want P1"},
		{"unknown angle", []string{"| data |", "| logs |"}, 11, "unknown angle \"logs\""},
		{"angle in capitals", []string{"| data |", "| Data |"}, 11, "unknown angle \"Data\""},
		{"missing angle", []string{"| data |", "| other |"}, 7, "no pass from the angle data"},
		{"the same angle twice in a row", []string{"| root-cause |", "| guarantee |"}, 10, "the same angle as P1"},
		{"blank searched", []string{"every place that returns or logs an order", " "}, 11, "searched is blank"},
		{"placeholder searched", []string{"every place that returns or logs an order", "TBD"}, 11, "searched is blank"},
		{"blank added", []string{"their tests | none |", "their tests | |"}, 13, "added must be `none` or row ids"},
		{"added in words", []string{"httpapi routes | S1 |", "httpapi routes | S1 and S2 |"}, 9, "added must be `none` or row ids"},
		// 4. The passes and the rows agree, and the last one added nothing.
		{"last pass added a row", []string{"their tests | none |", "their tests | S3 |", lineS2, lineS2 + "\n| S3 | entry | a.go | f | fix | a_test.go::TestA |"}, 13, "the last pass P5 added S3: search again"},
		{"last pass is the attack", []string{lineP5, lineP5 + "\n| P6 | attack | qa/attack.r1.md | none |"}, 14, "the last pass P6 is the attack's: search again"},
		{"a row no pass added", []string{lineS2, lineS2 + "\n| S3 | entry | a.go | f | fix | a_test.go::TestA |"}, 20, "S3: no pass added it"},
		{"a row two passes added", row3("S3, S1", "| S3 | entry | a.go | f | safe | x |"), 11, "S1 was already added by P1"},
		{"a row twice in one pass", row3("S3, S3", "| S3 | entry | a.go | f | safe | x |"), 11, "S3 was already added by P3"},
		{"a pass names no row", row3("S4", "| S3 | entry | a.go | f | safe | x |"), 11, "S4 is not a row"},
		// 5. Rows.
		{"no rows", []string{lineS1 + "\n" + lineS2 + "\n", ""}, 16, "the table has no row"},
		{"no passes", []string{strings.Split(example, "\n")[8] + "\n", "", strings.Split(example, "\n")[9] + "\n", "", strings.Split(example, "\n")[10] + "\n", "", strings.Split(example, "\n")[11] + "\n", "", lineP5 + "\n", ""}, 7, "the table has no pass"},
		{"duplicate id", []string{lineS2, lineS2 + "\n" + lineS2}, 20, "S2: the id is used twice"},
		{"leading zero", []string{"| S1 | entry", "| S01 | entry"}, 18, "\"S01\" is not a row id"},
		{"id zero", []string{"| S1 | entry", "| S0 | entry"}, 18, "\"S0\" is not a row id"},
		{"id in lower case", []string{"| S1 | entry", "| s1 | entry"}, 18, "\"s1\" is not a row id"},
		{"unknown kind", []string{"| entry |", "| endpoint |"}, 18, "S1: unknown kind \"endpoint\""},
		{"blank where", []string{"internal/httpapi/orders.go:40", ""}, 18, "S1: where is blank"},
		{"blank form", []string{"GET by id", ""}, 18, "S1: form is blank"},
		// 6. States.
		{"unknown state", []string{"| fix |", "| wontfix |"}, 18, "S1: unknown state \"wontfix\""},
		{"state in capitals", []string{"| fix |", "| Fix |"}, 18, "S1: unknown state \"Fix\""},
		// 7. Test references.
		{"evidence is prose", ev("covered by the order tests"), 18, "S1: evidence must be one `path::Name`"},
		{"no name", ev("a_test.go::"), 18, "S1: evidence must be one `path::Name`"},
		{"no path", ev("::TestA"), 18, "S1: evidence must be one `path::Name`"},
		{"two tests", ev("a_test.go::TestA, b_test.go::TestB"), 18, "S1: evidence must be one `path::Name`"},
		{"a name of two words", ev("a_test.go::owner only"), 18, "S1: evidence must be one `path::Name`"},
		{"a call", ev("a_test.go::TestA()"), 18, "S1: evidence must be one `path::Name`"},
		{"in backticks", ev("`a_test.go::TestA`"), 18, "S1: evidence must be one `path::Name`"},
		{"absolute path", ev("/src/a_test.go::TestA"), 18, "relative"},
		{"drive path", ev("C:/src/a_test.go::TestA"), 18, "relative"},
		{"backslashes", ev(`src\a_test.go::TestA`), 18, "relative"},
		{"parent element", ev("src/../../a_test.go::TestA"), 18, "relative"},
		{"unclean path", ev("./a_test.go::TestA"), 18, "write the path as a_test.go"},
		{"under .loops", ev(".loops/a_test.go::TestA"), 18, "under .loops/ or .git/"},
		{"under .git in other letters", ev(".GIT/a_test.go::TestA"), 18, "under .loops/ or .git/"},
		// 8. Exemptions.
		{"no exemption row and no line", []string{"| S2 | exemption |", "| S2 | pattern |"}, 15, "no row is an exemption: add one line `Exemptions: none - <how they were searched>`"},
		{"exemption row and the line", []string{lineS2 + "\n", lineS2 + "\n\nExemptions: none - searched\n"}, 21, "S2 is one"},
		{"the line twice", []string{"| S2 | exemption |", "| S2 | pattern |", lineS2[16:] + "\n", lineS2[16:] + "\n\nExemptions: none - a\nExemptions: none - b\n"}, 22, "a second `Exemptions:` line"},
		{"the line without a search", []string{"| S2 | exemption |", "| S2 | pattern |", lineS2[16:] + "\n", lineS2[16:] + "\n\nExemptions: none\n"}, 21, "`Exemptions: none - <how they were searched>`"},
		{"the line from the template", []string{"| S2 | exemption |", "| S2 | pattern |", lineS2[16:] + "\n", lineS2[16:] + "\n\nExemptions: none - <how>\n"}, 21, "`Exemptions: none - <how they were searched>`"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			m, err := Parse(swap(t, c.edit...))
			if err == nil {
				t.Fatal("accepted")
			}
			if len(m.Rows) != 0 || len(m.Passes) != 0 || m.Guarantee != "" {
				t.Errorf("a refused file still gave a map: %+v", m)
			}
			for _, l := range strings.Split(err.Error(), "\n") {
				if strings.HasPrefix(l, fmt.Sprintf("line %d: ", c.line)) && strings.Contains(l, c.want) {
					return
				}
			}
			t.Errorf("want line %d with %q, got:\n%v", c.line, c.want, err)
		})
	}
}

// A row that a reader of the file sees is never skipped as a comment or a
// fence, so an open row cannot pass unnoticed.
func TestParse_ReadsRowsThatOnlyLookHidden(t *testing.T) {
	row := "| S3 | entry | a.go | f | open | still broken |"
	for name, text := range map[string]string{
		"after an empty comment":       "<!-->\n" + row,
		"after a short empty comment":  "<!--->\n" + row,
		"after a comment on the line":  "<!-- x --> " + row,
		"after an indented fence mark": "    ```\n" + row + "\n    ```",
		"after inline code":            "```x``` y\n" + row,
		"after a closed fence":         "````\n```\n````\n" + row,
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Parse(swap(t, lineS2, lineS2+"\n"+text))
			if err == nil || !strings.Contains(err.Error(), "S3: no pass added it") && !strings.Contains(err.Error(), "outside the two tables") {
				t.Errorf("the row was not read: %v", err)
			}
		})
	}
}

func TestParse_RefusesAnEmptyAndAHugeFile(t *testing.T) {
	if _, err := Parse(""); err == nil || !strings.Contains(err.Error(), "no `## Surface` heading") {
		t.Errorf("empty file: %v", err)
	}
	if _, err := Parse(example + strings.Repeat("x", MaxBytes)); err == nil || !strings.Contains(err.Error(), "1 MiB") {
		t.Errorf("huge file: %v", err)
	}
}

func TestParse_ReportsAStrayRowOnce(t *testing.T) {
	_, err := Parse(swap(t, lineS2, lineS2+"\nS3 | entry | a.go | f | open | hidden"))
	if err == nil || strings.Count(err.Error(), "line 20: ") != 1 {
		t.Errorf("want one problem on line 20, got:\n%v", err)
	}
}

func TestParse_ReportsEveryProblemAtOnce(t *testing.T) {
	_, err := Parse(swap(t, "| entry |", "| endpoint |", "| data |", "| logs |", "| residual |", "| later |"))
	if err == nil {
		t.Fatal("accepted")
	}
	for _, want := range []string{"line 11: ", "line 18: ", "line 19: "} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("misses %q:\n%v", want, err)
		}
	}
}

// Nothing caps the search: a large map is as good as a small one.
func TestParse_HasNoCapOnRowsOrPasses(t *testing.T) {
	angles := []string{"guarantee", "root-cause", "data", "entry-points", "history"}
	var passes, rows strings.Builder
	for p := range 50 {
		var ids []string
		for r := range 500 {
			if r%49 == p {
				ids = append(ids, fmt.Sprintf("S%d", r+1))
			}
		}
		added := strings.Join(ids, ", ")
		if p == 49 {
			added = "none"
		}
		fmt.Fprintf(&passes, "| P%d | %s | package %d | %s |\n", p+1, angles[p%5], p, added)
	}
	for r := range 500 {
		fmt.Fprintf(&rows, "| S%d | %s | f%d.go:1 | any | safe | checked |\n", r+1, kinds[r%len(kinds)], r)
	}
	m := mustParse(t, "Guarantee: g\nRoot cause: c\n## Passes\n| pass | angle | searched | added |\n|---|---|---|---|\n"+passes.String()+
		"## Surface\n| id | kind | where | form | state | evidence |\n|---|---|---|---|---|---|\n"+rows.String())
	if len(m.Rows) != 500 || len(m.Passes) != 50 {
		t.Errorf("%d rows, %d passes", len(m.Rows), len(m.Passes))
	}
}

// withRow is the example with S1's state and evidence replaced.
func withRow(t *testing.T, state, evidence string) Map {
	t.Helper()
	return mustParse(t, swap(t, "| fix | internal/httpapi/orders_test.go::TestOrderOwnerOnly |", "| "+state+" | "+evidence+" |"))
}

func TestCheck_EachStageRefusesItsRows(t *testing.T) {
	ref := "a_test.go::TestA"
	cases := []struct {
		state, evidence   string
		plan, end, review string // "" = accepted, else what the problem says
	}{
		{"", "reason", "no state", "no state", "no state"},
		{"todo", "reason", "no state", "no state", "no state"},
		{"-", "reason", "no state", "no state", "no state"},
		{"fix", ref, "", "not fixed yet", "a review run changes nothing"},
		{"fix", "", "no evidence", "no evidence", "no evidence"},
		{"fix", "N/A", "no evidence", "no evidence", "no evidence"},
		{"fixed", ref, "", "", "a review run changes nothing"},
		{"fixed", "?", "no evidence", "no evidence", "no evidence"},
		{"safe", "the query binds the session's customer", "", "", ""},
		{"safe", "none", "no evidence", "no evidence", "no evidence"},
		{"safe", "…", "no evidence", "no evidence", "no evidence"},
		{"residual", "the header still works", "", "", ""},
		{"residual", "TBD", "no evidence", "no evidence", "no evidence"},
		{"open", "GET by id returns any order", "still open", "still open", ""},
		{"open", "-", "no evidence", "no evidence", "no evidence"},
	}
	for _, c := range cases {
		m := withRow(t, c.state, c.evidence)
		for st, want := range map[Stage]string{StagePlan: c.plan, StageEnd: c.end, StageReview: c.review} {
			t.Run(fmt.Sprintf("%q %q at %s", c.state, c.evidence, st), func(t *testing.T) {
				got := m.Check(st)
				if want == "" {
					if len(got) != 0 {
						t.Errorf("refused: %v", got)
					}
					return
				}
				if !slices.ContainsFunc(got, func(p Problem) bool { return p.Row == "S1" && strings.Contains(p.Msg, want) }) {
					t.Errorf("got %v, want S1 with %q", got, want)
				}
				if slices.ContainsFunc(got, func(p Problem) bool { return p.Row != "S1" }) {
					t.Errorf("another row is refused too: %v", got)
				}
			})
		}
	}
}

func TestCheck_RefusesAMapNobodyParsedAndAnUnknownStage(t *testing.T) {
	for _, st := range []Stage{StagePlan, StageEnd, StageReview} {
		if len(Map{}.Check(st)) == 0 {
			t.Errorf("%s accepts an empty map", st)
		}
	}
	if len(withRow(t, "safe", "x").Check("later")) == 0 {
		t.Error("an unknown stage accepts a map")
	}
}

func TestProblem_String(t *testing.T) {
	if got := (Problem{Row: "S3", Msg: "no state"}).String(); got != "S3: no state" {
		t.Errorf("got %q", got)
	}
	if got := (Problem{Msg: "the map has no row"}).String(); got != "the map has no row" {
		t.Errorf("got %q", got)
	}
}

func TestMap_Lookups(t *testing.T) {
	m := mustParse(t, strings.Replace(swap(t, "| fix |", "| fixed |", "their tests | none |", "their tests | S3 |\n| P6 | other | vendored copies | none |"),
		lineS2, lineS2+"\n| S3 | entry | b.go:1 | body | fixed | pkg/b_test.go::TestB |", 1))
	want := []TestRef{{"S1", "internal/httpapi/orders_test.go", "TestOrderOwnerOnly"}, {"S3", "pkg/b_test.go", "TestB"}}
	if got := m.Tests(); !slices.Equal(got, want) {
		t.Errorf("Tests = %v, want %v", got, want)
	}
	if got := m.In(StateResidual); len(got) != 1 || got[0].ID != "S2" {
		t.Errorf("In(residual) = %v", got)
	}
	if r, ok := m.Row("S3"); !ok || r.Where != "b.go:1" {
		t.Errorf("Row(S3) = %v, %v", r, ok)
	}
	if _, ok := m.Row("S4"); ok {
		t.Error("Row(S4) found a row")
	}
	for _, want := range m.Rows {
		if r, ok := m.Row(want.ID); !ok || r != want {
			t.Errorf("Row(%s) = %+v, %v", want.ID, r, ok)
		}
	}
	// Rows is a plain field: what a caller appends is found too.
	m.Rows = append(m.Rows, Row{ID: "S9", Where: "c.go:1"})
	if r, ok := m.Row("S9"); !ok || r.Where != "c.go:1" {
		t.Errorf("Row(S9) = %v, %v", r, ok)
	}
	if got := withRow(t, "fix", "a_test.go::TestA").Tests(); len(got) != 0 {
		t.Errorf("a row to fix names no existing test yet: %v", got)
	}
}

func TestMissingTests(t *testing.T) {
	row := func(id, evidence string) Row { return Row{ID: id, State: StateFixed, Evidence: evidence} }
	m := Map{Rows: []Row{
		row("S1", "a_test.go::TestA"), row("S2", "a_test.go::TestB"), row("S3", "gone_test.go::TestC"),
		row("S4", "odd_test.go::TestD"), row("S5", "gone_test.go::TestE"), row("S6", "odd_test.go::TestF"),
		{ID: "S7", State: StateFix, Evidence: "b_test.go::TestG"}, {ID: "S8", State: StateSafe, Evidence: "read"},
	}}
	var reads []string
	read := func(path string) (string, bool, error) {
		reads = append(reads, path)
		switch path {
		case "a_test.go":
			return "func TestA(t *testing.T) {}\nfunc TestBB(t *testing.T) {}", true, nil
		case "odd_test.go":
			return "func TestD() func TestF()", true, errors.New("it broke")
		}
		return "func TestC() func TestE()", false, nil
	}
	for _, tc := range []struct{ of, in string }{{"this project", ""}, {"the judged commit", " in the judged commit"}} {
		reads = nil
		got := MissingTests(m, read, tc.of, tc.in)
		want := map[string]string{
			"S2": "a_test.go does not hold TestB" + tc.in,
			"S3": "gone_test.go is not a regular file of " + tc.of,
			"S4": "odd_test.go cannot be read: it broke",
			"S5": "gone_test.go is not a regular file of " + tc.of,
			"S6": "odd_test.go cannot be read: it broke",
		}
		if !maps.Equal(got, want) {
			t.Errorf("MissingTests = %q, want %q", got, want)
		}
		if !slices.Equal(reads, []string{"a_test.go", "gone_test.go", "odd_test.go"}) {
			t.Errorf("reads = %v: each file once, in map order", reads)
		}
	}
	if got := MissingTests(Map{}, nil, "", ""); got == nil || len(got) != 0 {
		t.Errorf("a map with no fixed row: %v", got)
	}
}

func TestHasTest_MatchesWholeWords(t *testing.T) {
	cases := []struct {
		content, name string
		want          bool
	}{
		{"func TestA(t *testing.T) {", "TestA", true},
		{"TestA", "TestA", true},
		{"func TestAB(t *testing.T) {}\nfunc TestA(t *testing.T) {", "TestA", true},
		{"func TestAB(t *testing.T) {", "TestA", false},
		{"func MyTestA(t *testing.T) {", "TestA", false},
		{"func Test_TestA(", "TestA", false},
		{"func TestAé(", "TestA", false},
		{"(deftest owner-only-strict", "owner-only", false},
		{"(deftest owner-only", "owner-only", true},
		{"(deftest owner-only-strict", "owner", false},
		{"(deftest only-owner", "owner", false},
		{"(deftest owner-only)\n(deftest owner)", "owner", true},
		{"func TestA(", "testa", false},
		{"", "TestA", false},
		{"func TestA(", "", false},
	}
	for _, c := range cases {
		if got := HasTest(c.content, c.name); got != c.want {
			t.Errorf("HasTest(%q, %q) = %v", c.content, c.name, got)
		}
	}
}

func FuzzParse(f *testing.F) {
	f.Add(example)
	f.Add("| | |\n\\|")
	f.Add("```\n<!-- -->\n## Surface")
	f.Fuzz(func(t *testing.T, text string) {
		m, err := Parse(text)
		if err != nil {
			if len(m.Rows) != 0 {
				t.Fatal("a refused file gave rows")
			}
			return
		}
		if len(m.Rows) == 0 || len(m.Passes) < 5 || len(m.Passes[len(m.Passes)-1].Added) != 0 {
			t.Fatalf("accepted a map without a finished search: %+v", m)
		}
		for _, r := range m.Tests() {
			if strings.Contains(r.Path, "..") && strings.Contains("/"+r.Path+"/", "/../") || strings.HasPrefix(r.Path, "/") || r.Name == "" {
				t.Fatalf("accepted the test %+v", r)
			}
		}
	})
}
