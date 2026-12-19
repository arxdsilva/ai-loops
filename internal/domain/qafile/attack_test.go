package qafile

import (
	"reflect"
	"strings"
	"testing"
)

const attackBase = "# Attack r1\n\nAgent: qa-attack | Role: bypass-tester | Round: 1\nRan against: read only: no service\n\n" +
	"## Own search\n- guarantee: grepped every caller of Open: found 3 places\n\n" +
	"## Attempts\n- GET /a with a long name: refused\n\n" +
	"## Findings\n%FINDINGS%\n\nVerdict: %VERDICT%\n"

func attack(findings, verdict string) string {
	return strings.NewReplacer("%FINDINGS%", findings, "%VERDICT%", verdict).Replace(attackBase)
}

func TestAttackVerified(t *testing.T) {
	d, err := Parse("qa/attack.r1.md", attack("None.", "VERIFIED"))
	if err != nil {
		t.Fatal(err)
	}
	if d.Kind != KindAttack || d.Round != 1 || d.Verdict != "VERIFIED" || len(d.Items) != 0 {
		t.Fatalf("doc = %+v", d)
	}
	want := Plan{Verdicts: []Verdict{{Name: "attack", Status: "VERIFIED", Role: RoleBypass}}}
	if p := d.Plan(); !reflect.DeepEqual(p, want) {
		t.Fatalf("plan = %+v", p)
	}
}

func TestAttackFailedPlan(t *testing.T) {
	f := "### S4 bypass: second path skips the check\nthe form path never calls it\n### S9 missing: batch import\nsame pattern"
	d, err := Parse("attack.r1.md", attack(f, "FAILED"))
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Items) != 2 || d.Items[0].ID != "S4" || d.Items[0].Finding != "bypass" || d.Items[1].ID != "S9" || d.Items[1].Finding != "missing" {
		t.Fatalf("items = %+v", d.Items)
	}
	want := Plan{
		Verdicts: []Verdict{
			{Name: "attack", Status: "FAILED", Role: RoleBypass},
			{Name: "attack:S4", Status: "FAILED", Role: RoleBypass},
			{Name: "attack-row:S9", Status: "FAILED", Role: RoleBypass},
		},
		LoopBacks: []LoopBack{{From: RoleBypass, To: "planner", Note: "S4,S9"}},
	}
	if p := d.Plan(); !reflect.DeepEqual(p, want) {
		t.Fatalf("plan = %+v", p)
	}
}

func TestAttackAgentNameAlias(t *testing.T) {
	if d, err := Parse("qa-attack.r2.md", strings.ReplaceAll(strings.ReplaceAll(attack("None.", "VERIFIED"), "r1", "r2"), "Round: 1", "Round: 2")); err != nil || d.Kind != KindAttack || d.Round != 2 {
		t.Fatalf("%+v %v", d, err)
	}
}

func TestAttackBreaches(t *testing.T) {
	ok := attack("None.", "VERIFIED")
	rep := func(old, new string) string { return strings.Replace(ok, old, new, 1) }
	failed := "### S4 bypass: x\nbody"
	for name, tc := range map[string]struct{ file, content string }{
		"header round differs":   {"attack.r1.md", strings.Replace(ok, "# Attack r1", "# Attack r2", 1)},
		"no header":              {"attack.r1.md", rep("# Attack r1\n", "")},
		"agent line round":       {"attack.r1.md", rep("Round: 1", "Round: 3")},
		"empty own search":       {"attack.r1.md", rep("- guarantee: grepped every caller of Open: found 3 places\n", "")},
		"own search placeholder": {"attack.r1.md", rep("- guarantee: grepped every caller of Open: found 3 places", "- <angle>: <what>: <places>")},
		"own search none":        {"attack.r1.md", rep("- guarantee: grepped every caller of Open: found 3 places", "- none")},
		"empty bullet":           {"attack.r1.md", rep("- GET /a with a long name: refused", "- ")},
		"no attempts":            {"attack.r1.md", rep("- GET /a with a long name: refused\n", "")},
		"missing own search":     {"attack.r1.md", rep("## Own search", "## Notes")},
		"missing findings":       {"attack.r1.md", rep("## Findings\nNone.\n", "")},
		"duplicate section":      {"attack.r1.md", rep("## Attempts", "## Own search\n- x\n## Attempts")},
		"unknown section":        {"attack.r1.md", rep("## Attempts", "## Extras\n- x\n## Attempts")},
		"no verdict":             {"attack.r1.md", rep("Verdict: VERIFIED\n", "")},
		"two verdicts":           {"attack.r1.md", ok + "Verdict: VERIFIED\n"},
		"placeholder verdict":    {"attack.r1.md", rep("Verdict: VERIFIED", "Verdict: VERIFIED | FAILED")},
		"lowercase verdict":      {"attack.r1.md", rep("Verdict: VERIFIED", "Verdict: verified")},
		"verdict with trailer":   {"attack.r1.md", rep("Verdict: VERIFIED", "Verdict: VERIFIED but see S4")},
		"failed no finding":      {"attack.r1.md", attack("None.", "FAILED")},
		"verified with finding":  {"attack.r1.md", attack(failed, "VERIFIED")},
		"unknown finding kind":   {"attack.r1.md", attack("### S4 flaw: x", "FAILED")},
		"finding without id":     {"attack.r1.md", attack("### bypass: x", "FAILED")},
		"finding no title":       {"attack.r1.md", attack("### S4 bypass:", "FAILED")},
		"finding no colon":       {"attack.r1.md", attack("### S4 bypass x", "FAILED")},
		"other heading":          {"attack.r1.md", attack("### Note\ntext", "VERIFIED")},
		"duplicate finding id":   {"attack.r1.md", attack(failed+"\n### S4 missing: y", "FAILED")},
		"round zero":             {"attack.r0.md", ok},
		"empty":                  {"attack.r1.md", ""},
	} {
		t.Run(name, func(t *testing.T) {
			if d, err := Parse(tc.file, tc.content); err == nil {
				t.Fatalf("parsed without error: %+v", d)
			}
		})
	}
}

func TestAttackCRLFAndBlankLines(t *testing.T) {
	c := strings.ReplaceAll(attack("### S4 bypass: x\nbody", "FAILED"), "\n", "\r\n")
	if d, err := Parse("attack.r1.md", c); err != nil || len(d.Items) != 1 {
		t.Fatalf("%+v %v", d, err)
	}
}

func TestOtherKindsUnchanged(t *testing.T) {
	d, err := Parse("qa/W1-domain.r1.md", laneFile)
	if err != nil || d.Kind != KindLane || len(d.Items) != 3 {
		t.Fatalf("%+v %v", d, err)
	}
}

func TestAttackFindingShapesNeverLost(t *testing.T) {
	heading := "### S4 bypass: x"
	var damaged []string
	for _, p := range []string{"", " ", "  ", "\t", "- ", "* ", "> ", "**", "_", "`", "1. ", "#", "##", "####", "#####", "######", "# ", "## ", "#### ", "###\t", "-### ", "\u00a0", "\u200b"} {
		damaged = append(damaged, p+heading, p+"S4 bypass: x", p+"S4 missing: x")
	}
	damaged = append(damaged,
		"###S4 bypass: x", "### S4bypass: x", "### s4 bypass: x", "### S4 BYPASS: x", "### S4 Bypass: x", "### S4 bypass : x",
		"### **S4 bypass**: x", "### S4 bypass x", "### S4 bypass:", "### S 4 bypass: x", "### S-4 bypass: x", "### S0 bypass: x",
		"### S01 bypass: x", "### S04 bypass: x", "### S４ bypass: x", "### S4 bypass：x", "**S4 bypass**: x", "### S4 flaw: x",
		"| S4 | bypass | x |", "### S4", "Finding: S4 bypass: x", "S4 bypass: x", "```\n"+heading+"\n```", "```\n"+heading, "~~~\n"+heading+"\n~~~")
	for _, h := range damaged {
		if d, err := Parse("attack.r1.md", attack(h, "VERIFIED")); err == nil {
			t.Errorf("%q under Findings with VERIFIED parsed: %+v", h, d)
		}
		if d, err := Parse("attack.r1.md", attack(h, "FAILED")); err == nil && (d.Verdict != "FAILED" || len(d.Items) != 1) {
			t.Errorf("%q under Findings with FAILED gave %+v", h, d.Items)
		}
		if !strings.Contains(h, "```") && !strings.Contains(h, "~~~") && attackLikeRe.MatchString(h) {
			for _, anchor := range []string{"refused\n", "3 places\n"} {
				c := strings.Replace(attack("None.", "VERIFIED"), anchor, anchor+h+"\n", 1)
				if _, err := Parse("attack.r1.md", c); err == nil {
					t.Errorf("%q after %q was accepted", h, anchor)
				}
			}
		}
	}
}

func TestAttackFindingsSectionOnlyFindingsOrNone(t *testing.T) {
	for name, f := range map[string]string{
		"prose":       "nothing found, all good",
		"two nones":   "None.\nNone.",
		"none+prose":  "None.\nmore",
		"none+find":   "None.\n### S4 bypass: x",
		"fence only":  "```\n```",
		"bullet only": "- fine",
	} {
		if d, err := Parse("attack.r1.md", attack(f, "VERIFIED")); err == nil {
			t.Errorf("%s parsed: %+v", name, d)
		}
	}
	for _, f := range []string{"None.", "none", "**None**", "No findings.", "\n\nNone.\n\n"} {
		if _, err := Parse("attack.r1.md", attack(f, "VERIFIED")); err != nil {
			t.Errorf("%q: %v", f, err)
		}
	}
}

func TestAttackIDsOneSpelling(t *testing.T) {
	for _, id := range []string{"S0", "S01", "S007"} {
		if _, err := Parse("attack.r1.md", attack("### "+id+" bypass: x", "FAILED")); err == nil {
			t.Errorf("%s accepted", id)
		}
	}
}

func TestAttackCodeFences(t *testing.T) {
	ok := attack("None.", "VERIFIED")
	quoted := strings.Replace(ok, "refused\n", "refused\n```\n## Extras\nVerdict: FAILED\n### S9 bypass: quoted\n```\n", 1)
	d, err := Parse("attack.r1.md", quoted)
	if err != nil || d.Verdict != "VERIFIED" || len(d.Items) != 0 {
		t.Fatalf("%+v %v", d, err)
	}
	tilde := strings.Replace(ok, "refused\n", "refused\n~~~\nVerdict: FAILED\n~~~\n", 1)
	if _, err := Parse("attack.r1.md", tilde); err != nil {
		t.Fatal(err)
	}
	if _, err := Parse("attack.r1.md", strings.Replace(ok, "refused\n", "refused\n```\nVerdict: x\n", 1)); err == nil {
		t.Fatal("unclosed fence accepted")
	}
	body := attack("### S4 bypass: x\n```\nS4 bypass: quoted\n```", "FAILED")
	if d, err := Parse("attack.r1.md", body); err != nil || len(d.Items) != 1 {
		t.Fatalf("%+v %v", d, err)
	}
}

// Each file is whole but for the one breach, so no other rule refuses it.
func TestAttackBreachesNoOtherRuleCatches(t *testing.T) {
	whole := attack("### S4 bypass: x", "FAILED")
	for name, tc := range map[string]struct{ content, want string }{
		"a fence open to the end":  {whole + "```\n### S5 bypass: hidden\n", "a code fence is never closed"},
		"a tilde fence open":       {whole + "~~~\n", "a code fence is never closed"},
		"a finding after None":     {attack("None.\n### S1 bypass: x", "FAILED"), "a finding after \"None.\""},
		"a missing row after None": {attack("None.\n\n### S9 missing: x", "FAILED"), "a finding after \"None.\""},
	} {
		if d, err := Parse("attack.r1.md", tc.content); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %+v, %v; want %q", name, d, err, tc.want)
		}
	}
	for _, c := range []string{whole, whole + "```\nnotes\n```\n", attack("### S1 bypass: x", "FAILED")} {
		if _, err := Parse("attack.r1.md", c); err != nil {
			t.Errorf("%q: %v", c, err)
		}
	}
}
