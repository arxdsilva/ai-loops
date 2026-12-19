package qafile

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

var (
	attackHeaderRe  = regexp.MustCompile(`^#\s+Attack\s+r(\d+)\s*$`)
	attackAgentRe   = regexp.MustCompile(`^Agent:.*\|\s*Round:\s*(\S*)\s*$`)
	attackVerdictRe = regexp.MustCompile("^[\\s#>*_`-]*Verdict[*_`]*\\s*:(.*)$")
	attackFindingRe = regexp.MustCompile(`^###\s+S(\d+)\s+(bypass|missing):\s*(.*)$`)
)

// attackLikeRe is a line that reads as a finding, whatever its markup.
var attackLikeRe = regexp.MustCompile("(?i)^[\\s#>*_`|\\-\\x{00a0}\\x{200b}\\d.]*S\\s*\\d+\\s*[*_`|]*\\s*(bypass|missing)")

var attackNoneRe = regexp.MustCompile(`(?i)^[\s*_]*(none|no findings)[.\s*_]*$`)

var attackSections = []string{"Own search", "Attempts", "Findings"}

// parseAttack is the strict reader of attack.r<N>.md (templates/ATTACK.md).
// The file is written by an agent and its verdict decides whether an
// advisory run may end, so anything unclear is an error, never a pass.
func parseAttack(base string, round int, content string) (Doc, error) {
	d := Doc{Kind: KindAttack, Name: "attack", Round: round, Base: base}
	var (
		section   string
		sections  = map[string]bool{}
		bullets   = map[string]int{}
		ids       = map[string]bool{}
		verdicts  []string
		sawHeader bool
	)
	fence := ""
	nones := 0
	for i, raw := range strings.Split(content, "\n") {
		line := strings.TrimRight(raw, " \t\r")
		at := func(format string, a ...any) error {
			return fmt.Errorf("%s line %d: %s", base, i+1, fmt.Sprintf(format, a...))
		}
		trimmed := strings.TrimLeft(line, " \t")
		if fence != "" {
			if strings.HasPrefix(trimmed, fence) && strings.Trim(trimmed, fence[:1]) == "" {
				fence = ""
			}
			continue
		}
		blank := strings.TrimSpace(line) == ""
		inFindings := section == "Findings"
		if inFindings && !blank && !strings.HasPrefix(line, "### ") && !attackVerdictRe.MatchString(line) {
			if len(d.Items) == 0 && !strings.HasPrefix(line, "## ") {
				if !attackNoneRe.MatchString(line) {
					return Doc{}, at("under Findings only findings or one \"None.\" line are allowed, got %q", line)
				}
				if nones++; nones > 1 {
					return Doc{}, at("\"None.\" appears twice under Findings")
				}
			}
		}
		if v := attackVerdictRe.FindStringSubmatch(line); v != nil {
			verdicts = append(verdicts, strings.TrimSpace(v[1]))
			continue
		}
		if !sawHeader {
			if blank {
				continue
			}
			m := attackHeaderRe.FindStringSubmatch(line)
			if m == nil {
				return Doc{}, at("the first line must be \"# Attack r%d\"", round)
			}
			if n, _ := strconv.Atoi(m[1]); n != round {
				return Doc{}, at("the header says round %d but the file name says round %d", n, round)
			}
			sawHeader = true
			continue
		}
		if m := attackAgentRe.FindStringSubmatch(line); m != nil && section == "" {
			if n, err := strconv.Atoi(m[1]); err != nil || n != round {
				return Doc{}, at("the Agent line names round %q, the file name says %d", m[1], round)
			}
			continue
		}
		if strings.HasPrefix(line, "## ") {
			name := strings.TrimSpace(line[3:])
			if !containsStr(attackSections, name) {
				return Doc{}, at("unknown section %q (want %s)", name, strings.Join(attackSections, ", "))
			}
			if sections[name] {
				return Doc{}, at("section %q appears twice", name)
			}
			sections[name], section = true, name
			continue
		}
		if strings.HasPrefix(line, "### ") {
			if section != "Findings" {
				return Doc{}, at("a ### heading belongs under Findings")
			}
			m := attackFindingRe.FindStringSubmatch(line)
			if m == nil || strings.TrimSpace(m[3]) == "" || strings.HasPrefix(m[1], "0") {
				return Doc{}, at("a finding is \"### S<n> bypass: <title>\" or \"### S<n> missing: <title>\" with n from 1 and no leading zero, got %q", line)
			}
			if nones > 0 {
				return Doc{}, at("a finding after \"None.\"")
			}
			id := "S" + m[1]
			if ids[id] {
				return Doc{}, at("finding %s appears twice", id)
			}
			ids[id] = true
			d.Items = append(d.Items, Item{ID: id, Status: "FAILED", Blocking: true, Title: strings.TrimSpace(m[3]), Finding: m[2]})
			continue
		}
		if attackLikeRe.MatchString(line) {
			return Doc{}, at("a line that reads as a finding but is not \"### S<n> bypass|missing: <title>\": %q", line)
		}
		if section == "Own search" || section == "Attempts" {
			if text, ok := bulletText(line); ok {
				if hollow(text) {
					return Doc{}, at("an empty or placeholder item under %s", section)
				}
				bullets[section]++
			}
		}
		if strings.HasPrefix(trimmed, "```") || strings.HasPrefix(trimmed, "~~~") {
			fence = trimmed[:3]
			for _, r := range trimmed[3:] {
				if string(r) != fence[:1] {
					break
				}
				fence += fence[:1]
			}
		}
	}
	if fence != "" {
		return Doc{}, fmt.Errorf("%s: a code fence is never closed", base)
	}
	if !sawHeader {
		return Doc{}, fmt.Errorf("%s: no \"# Attack r%d\" header", base, round)
	}
	for _, s := range attackSections {
		if !sections[s] {
			return Doc{}, fmt.Errorf("%s: no \"## %s\" section", base, s)
		}
	}
	for _, s := range []string{"Own search", "Attempts"} {
		if bullets[s] == 0 {
			return Doc{}, fmt.Errorf("%s: %s has no item (an attack that searched nothing proves nothing)", base, s)
		}
	}
	if len(verdicts) != 1 {
		return Doc{}, fmt.Errorf("%s: want exactly one Verdict line, found %d", base, len(verdicts))
	}
	switch v := verdicts[0]; v {
	case "VERIFIED", "FAILED":
		d.Verdict = v
	default:
		return Doc{}, fmt.Errorf("%s: the Verdict must be exactly VERIFIED or FAILED, got %q", base, v)
	}
	switch {
	case d.Verdict == "FAILED" && len(d.Items) == 0:
		return Doc{}, fmt.Errorf("%s: Verdict FAILED needs a finding", base)
	case d.Verdict == "VERIFIED" && len(d.Items) > 0:
		return Doc{}, fmt.Errorf("%s: Verdict VERIFIED with %d finding(s)", base, len(d.Items))
	}
	return d, nil
}

// bulletText is the text of a "- " or "* " list line.
func bulletText(line string) (string, bool) {
	t := strings.TrimLeft(line, " \t")
	if t == "-" || t == "*" {
		return "", true
	}
	if strings.HasPrefix(t, "- ") || strings.HasPrefix(t, "* ") {
		return strings.TrimSpace(t[2:]), true
	}
	return "", false
}

// hollow reports a list item that says nothing: empty, an unfilled template
// placeholder, or a "none".
func hollow(text string) bool {
	t := strings.ToLower(strings.Trim(text, " *_`."))
	switch t {
	case "", "none", "n/a", "na", "tbd", "todo", "-":
		return true
	}
	return strings.HasPrefix(t, "<")
}

func containsStr(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

// attackPlan: the file's verdict, one FAILED verdict per finding by the kind
// of the finding, and one loop-back to the planner when there is a finding.
func (d Doc) attackPlan() Plan {
	p := Plan{Verdicts: []Verdict{{Name: "attack", Status: d.Verdict, Role: RoleBypass}}}
	var ids []string
	for _, it := range d.Items {
		name := "attack:" + it.ID
		if it.Finding == "missing" {
			name = "attack-row:" + it.ID
		}
		p.Verdicts = append(p.Verdicts, Verdict{Name: name, Status: "FAILED", Role: RoleBypass})
		ids = append(ids, it.ID)
	}
	if len(ids) > 0 {
		p.LoopBacks = []LoopBack{{From: RoleBypass, To: "planner", Note: strings.Join(ids, ",")}}
	}
	return p
}
