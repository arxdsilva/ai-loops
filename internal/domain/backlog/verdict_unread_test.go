package backlog

import (
	"strings"
	"testing"
)

const gX = "GHSA-aaaa-bbbb-cccc"

const dupe, other = "DUPLICATE-OF", "Verdict"

// unreadLines look like the field and are not written as one.
var unreadLines = map[string]struct{ line, field string }{
	"quote":                          {"> DUPLICATE-OF: " + gX, dupe},
	"quote, 60 deep":                 {strings.Repeat("> ", 60) + "DUPLICATE-OF: " + gX, dupe},
	"quote without a space":          {">>DUPLICATE-OF: " + gX, dupe},
	"number, then bullet":            {"1. - DUPLICATE-OF: " + gX, dupe},
	"bullet, then number":            {"- 1. DUPLICATE-OF: " + gX, dupe},
	"number with a parenthesis":      {"- 12) DUPLICATE-OF: " + gX, dupe},
	"long number":                    {"123456789. DUPLICATE-OF: " + gX, dupe},
	"list in a quote":                {"> - DUPLICATE-OF: " + gX, dupe},
	"quote in a list":                {"- > DUPLICATE-OF: " + gX, dupe},
	"setext":                         {"DUPLICATE-OF\n===\n" + gX, dupe},
	"setext, dashes":                 {"**Duplicate-Of**\n---\n" + gX, dupe},
	"zero-width in the name":         {"DUPLICATE\u200b-OF: " + gX, dupe},
	"zero-width before the name":     {"\u2060DUPLICATE-OF: " + gX, dupe},
	"zero-width before the id":       {"DUPLICATE-OF\u200b" + gX, dupe},
	"soft hyphen before the colon":   {"DUPLICATE-OF\u00ad: " + gX, dupe},
	"fullwidth colon":                {"DUPLICATE-OF\uff1a " + gX, dupe},
	"no-break space":                 {"DUPLICATE-OF\u00a0" + gX, dupe},
	"narrow no-break space":          {"\u202fDUPLICATE-OF\u202f:" + gX, dupe},
	"line separator":                 {"DUPLICATE-OF\u2028" + gX, dupe},
	"table row":                      {"| DUPLICATE-OF | " + gX + " |", dupe},
	"table row, bold":                {"|**Duplicate-Of**|" + gX + "|", dupe},
	"table row without an edge":      {"DUPLICATE-OF | " + gX, dupe},
	"equals sign":                    {"DUPLICATE-OF = " + gX, dupe},
	"code name":                      {"`DUPLICATE-OF`: " + gX, dupe},
	"code name, no colon":            {"`DUPLICATE-OF` " + gX, dupe},
	"code line":                      {"`DUPLICATE-OF: " + gX + "`", dupe},
	"name alone, id below":           {"DUPLICATE-OF\n" + gX, dupe},
	"name alone, marked":             {"> **DUPLICATE-OF**", dupe},
	"heading in a quote":             {"> ## DUPLICATE-OF\n> " + gX, dupe},
	"heading in a list":              {"- ## DUPLICATE-OF: " + gX, dupe},
	"under the brief":                {"## Fix brief\ncheck it\n> DUPLICATE-OF: " + gX + "\nand log", dupe},
	"in the brief's line":            {"Fix brief: check it\n- - DUPLICATE-OF: " + gX, dupe},
	"under a vector":                 {"Vectors:\n- a b\n  | duplicate-of | " + gX + " |", dupe},
	"indented code":                  {"x\n\n      > DUPLICATE-OF: " + gX, dupe},
	"crlf":                           {"> DUPLICATE-OF: " + gX + "\r\n", dupe},
	"quoted verdict":                 {"> Verdict: FIXED", other},
	"setext verdict":                 {"Verdict\n---\nFIXED", other},
	"setext verdict, equals":         {"Verdict\n===\nFIXED", other},
	"verdict, fullwidth colon":       {"Verdict\uff1a FIXED", other},
	"verdict in a table":             {"| Verdict | FIXED |", other},
	"verdict, zero-width":            {"Ver\u200bdict: FIXED", other},
	"verdict name alone, marked":     {"1. `verdict`", other},
	"parenthesis, then bullet":       {"1) - `verdict`", other},
	"parenthesis, then duplicate of": {"1) > Duplicate of: " + gX, dupe},
	"verdict, nested list":           {"- - **Verdict**: FIXED", other},
	"name alone, id after a blank":   {"DUPLICATE-OF\n\n" + gX, dupe},
	"no space before the id":         {"DUPLICATE-OF" + gX, dupe},
	"malformed id":                   {"DUPLICATE-OF GHSA-12", dupe},
	"dash before the id":             {"DUPLICATE-OF \u2014 " + gX, dupe},
	"look-alike hyphen":              {"DUPLICATE\u2011OF: " + gX, dupe},
	"control character":              {"DUPLICATE\x08-OF: " + gX, dupe},
	"task list":                      {"- [x] DUPLICATE-OF: " + gX, dupe},
	"struck out":                     {"~~DUPLICATE-OF: " + gX + "~~", dupe},
	"no space after the hash marks":  {"##Verdict\nFIXED", other},
	"verdict, no colon":              {"Verdict FIXED", other},
	"verdict, dash":                  {"Verdict \u2013 fixed-in-v1.2", other},
	"verdict, underscores":           {"__Verdict__ FIXED", other},
	"verdict, underscores, prose":    {"__Verdict__ open", other},
	"verdict, underscores, alone":    {"> _Verdict_", other},
	"verdict, struck out":            {"~~Verdict~~ open", other},
	"verdict, closing hash marks":    {"- ## Verdict ## open", other},
	"verdict, equals sign":           {"Verdict = open", other},
	"verdict, no space":              {"VerdictFIXED", other},
	"verdict, not fixed":             {"Verdict NOT-FIXED", other},
	"verdict, partial":               {"Verdict partial.", other},
	"verdict, invalid":               {"Verdict INVALID", other},
	"verdict, duplicate":             {"Verdict DUPLICATE-OF", dupe},
	"plus signs":                     {"+ + DUPLICATE-OF: " + gX, dupe},
	"escaped mark":                   {"\\- DUPLICATE-OF: " + gX, dupe},
	"token in prose":                 {"This is no DUPLICATE-OF " + gX, dupe},
	"token in prose, no id":          {"> duplicate-of handling stays", dupe},
	"token with none":                {"see DUPLICATE-OF: none", dupe},
	"token, ids in prose":            {"DUPLICATE-OF GHSA ids are followed", dupe},
	"token in parentheses":           {"It is open (duplicate-of).", dupe},
	"token, no space before the id":  {"see DUPLICATE-OF" + gX, dupe},
	"token, zero-width before it":    {"see\u200bDUPLICATE-OF " + gX, dupe},
	"token in a later cell":          {"| Note | DUPLICATE-OF | " + gX + " |", dupe},
	"token in a table header":        {"| GHSA | Duplicate-Of |\n|---|---|\n| x | " + gX + " |", dupe},
	"token in a tag":                 {"<b>DUPLICATE-OF:</b> " + gX, dupe},
	"token in a comment":             {"<!-- DUPLICATE-OF: " + gX + " -->", dupe},
	"token in the brief's line":      {"Fix brief: check it, DUPLICATE-OF " + gX, dupe},
	"token in the vectors' line":     {"## Vectors: a b, duplicate-of " + gX, dupe},
	"token in a vector":              {"Vectors:\n- a b (duplicate-of " + gX + ")", dupe},
	"token in another heading":       {"## Notes on DUPLICATE-OF", dupe},
	"duplicate of, colon":            {"Duplicate of: " + gX, dupe},
	"duplicate of, id":               {"Duplicate of " + gX, dupe},
	"duplicate of, two spaces":       {"DUPLICATE  OF " + gX, dupe},
	"duplicate of, colon, no id":     {"Duplicate of: see below", dupe},
	"duplicate of, table, no id":     {"| Duplicate of | see below |", dupe},
	"duplicate of, equals":           {"duplicate of = x", dupe},
	"duplicate of, table":            {"| Duplicate of | " + gX + " |", dupe},
	"duplicate of, bold":             {"- **Duplicate of** x", dupe},
	"duplicate of, tags":             {"<tr><td>Duplicate of</td><td>" + gX + "</td></tr>", dupe},
	"duplicate_of, colon":            {"duplicate_of: " + gX, dupe},
	"duplicate_of, id in code":       {"duplicate_of `" + gX + "`", dupe},
	"duplicate_of, underscores":      {"__duplicate_of__ x", dupe},
	"duplicate of, struck out":       {"~~Duplicate of~~ x", dupe},
	"verdict in a tag":               {"<b>Verdict:</b> FIXED", other},
	"verdict in a tag, colon after":  {"> <strong class=\"x\">Verdict</strong>: FIXED", other},
	"verdict in table tags":          {"<tr><td>Verdict</td><td>open</td></tr>", other},
	"verdict, word in a tag":         {"Verdict <b>FIXED</b>", other},
	"first line of the brief":        {"Fix brief:\n> DUPLICATE-OF: " + gX, dupe},
	"first line of the vectors":      {"## Vectors\n> DUPLICATE-OF: " + gX, dupe},
}

// A line that looks like a Verdict or DUPLICATE-OF field and is not read as
// one makes the file unreadable: what it says is never ignored.
func TestParseVerdictUnreadField(t *testing.T) {
	for name, tc := range unreadLines {
		for place, in := range map[string]string{
			"after":  "Verdict: NOT-FIXED\n\n" + tc.line + "\n",
			"before": tc.line + "\n\nVerdict: NOT-FIXED\n",
		} {
			t.Run(name+", "+place, func(t *testing.T) {
				v, err := ParseVerdict(in)
				if err == nil || v.Kind != VerdictUnreadable {
					t.Fatalf("%q: %+v, %v", in, v, err)
				}
				// The reason names the field and never repeats the line.
				if place == "after" && (!strings.Contains(err.Error(), tc.field) || strings.Contains(strings.ToLower(err.Error()), "ghsa-") || strings.Contains(err.Error(), "FIXED")) {
					t.Errorf("reason = %v", err)
				}
			})
		}
	}
}

// Prose that uses the words stays prose, and so does code in a fence.
func TestParseVerdictReadsProse(t *testing.T) {
	for _, line := range []string{
		"## Verdict rationale\nIt is open.", "Verdict reasoning: the check is missing", "- Verdict rationale: none", "> Verdicts: two",
		"The verdict: it is open",
		"| Field | Verdict |", "Verdict-like words", "verdict's reason", "**Verdict rationale**\n---\nopen",
		"```\n> DUPLICATE-OF: " + gX + "\nDUPLICATE-OF\uff1a x\n```", "- ```\n  | Verdict | FIXED |\n  ```", "2024. A verdict", "verdict_kind is not set", "Verdict fixed rules apply", "Vectors invalid", "Fix brief partial",
		"Verdict invalidated: no", "DUPLICATE-OFFERS", "a nonduplicate-of rule", "Duplicate of GHSA ids", "Duplicate of the other report", "> duplicate_of_id is unset",
		"This is not a duplicate of " + gX + ".", "Not a duplicate_of: " + gX, "a <b>verdict</b> on it", "<b>Verdict rationale</b>: open",
		"Duplicate of #12", "duplicate of `x`", "It is a\nduplicate of", "```\nsee DUPLICATE-OF " + gX + "\n```", "DUPLICATE-OF", "duplicate-of\n\n \n",
	} {
		for _, in := range []string{"Verdict: NOT-FIXED\n\n" + line + "\n", "Verdict: NOT-FIXED\nFix brief: check it\n" + line + "\n"} {
			if v, err := ParseVerdict(in); err != nil || v.Kind != VerdictNotFixed {
				t.Errorf("%q: %+v, %v", in, v, err)
			}
		}
	}
}

// A lost vector weakens the neutrality check, and a lost brief the lane.
func TestParseVerdictUnreadListFields(t *testing.T) {
	for line, field := range map[string]string{
		"> Vectors: a(1)=2": "Vectors", "Vectors\n---\n- a": "Vectors", "| Vectors | a |": "Vectors", "Vectors\uff1a a": "Vectors", "Fix\u200bbrief: x": "Fix brief", "Fix\tbr\u200bief: x": "Fix brief", "<b>Vectors</b>: a": "Vectors",
		"> Fix brief: x": "Fix brief", "- - Fix-brief: x": "Fix brief", "Fix\u00a0brief: x": "Fix brief", "Fix  brief: x": "Fix brief",
	} {
		v, err := ParseVerdict("Verdict: NOT-FIXED\n\n" + line + "\n")
		if err == nil || v.Kind != VerdictUnreadable || !strings.Contains(err.Error(), field) {
			t.Errorf("%q: %+v, %v", line, v, err)
		}
	}
	for _, line := range []string{"Vectors that work: three", "> vectors are below", "Fix brief notes", "> fix briefly: x"} {
		if v, err := ParseVerdict("Verdict: NOT-FIXED\n\n" + line + "\n"); err != nil || v.Kind != VerdictNotFixed {
			t.Errorf("%q: %+v, %v", line, v, err)
		}
	}
}

// The line that holds the word of a Verdict is read; the next one is not.
func TestParseVerdictUnreadAfterTheWord(t *testing.T) {
	for _, head := range []string{"Verdict:\n", "## Verdict\n\n"} {
		for _, word := range []string{"NOT-FIXED", "DUPLICATE-OF " + gA} {
			if v, err := ParseVerdict(head + word + "\n> DUPLICATE-OF: " + gX + "\n"); err == nil {
				t.Errorf("%q: %+v", head+word, v)
			}
		}
	}
}

// DUPLICATE-OF is fine as the first word of a Verdict, and nowhere else in it.
func TestParseVerdictTokenInTheVerdict(t *testing.T) {
	for in, want := range map[string]VerdictKind{
		"Verdict: DUPLICATE-OF " + gA:                              VerdictDuplicate,
		"Verdict: **DUPLICATE-OF** " + gA + ", the same flaw":      VerdictDuplicate,
		"## Verdict: DUPLICATE-OF " + gA:                           VerdictDuplicate,
		"## Verdict\n\nDUPLICATE-OF " + gA + "\nthe same flaw":     VerdictDuplicate,
		"Verdict: DUPLICATE-OF\nDUPLICATE-OF: " + gA:               VerdictDuplicate,
		"Verdict: NOT-FIXED, DUPLICATE-OF " + gX:                   VerdictUnreadable,
		"Verdict: NOT-FIXED (duplicate-of: " + gX + ")":            VerdictUnreadable,
		"## Verdict: PARTIAL, DUPLICATE-OF " + gX:                  VerdictUnreadable,
		"Verdict:\nNOT-FIXED, DUPLICATE-OF " + gX:                  VerdictUnreadable,
		"## Verdict\n\nNOT-FIXED, DUPLICATE-OF " + gX:              VerdictUnreadable,
		"Verdict: DUPLICATE-OF " + gA + ", DUPLICATE-OF " + gX:     VerdictUnreadable,
		"Verdict:\nDUPLICATE-OF " + gA + " and DUPLICATE-OF " + gX: VerdictUnreadable,
		"Verdict: NOT-FIXED\nFix brief: DUPLICATE-OF":              VerdictUnreadable,
		"Verdict: NOT-FIXED\nFix brief: DUPLICATE-OF " + gX:        VerdictUnreadable,
		"Verdict: NOT-FIXED\nstill DUPLICATE-OF":                   VerdictUnreadable,
		"Verdict: NOT-FIXED\nDUPLICATE-OF: none":                   VerdictNotFixed,
	} {
		if v, err := ParseVerdict(in); v.Kind != want || (err != nil) != (want == VerdictUnreadable) {
			t.Errorf("%q: %+v, %v; want %s", in, v, err, want)
		}
	}
}
