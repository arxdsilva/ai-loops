package backlog

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

var severities = []string{"critical", "high", "medium", "low"}

// Skip kinds besides a VerdictKind (BACKLOG-ADVISORY §2).
const (
	SkipFiltered      = "filtered"
	SkipEligibleAgain = "eligible-again"
)

// DefaultTriageDir holds the verdict files unless told otherwise.
const DefaultTriageDir = ".loops/advisories"

// ghsaRE writes both cases out: (?i) also takes letters that only fold to
// ASCII, such as U+017F for "s".
var ghsaRE = regexp.MustCompile(`^[Gg][Hh][Ss][Aa]-[A-Za-z0-9]{4}-[A-Za-z0-9]{4}-[A-Za-z0-9]{4}$`)

// ParseGHSA is CanonicalGHSA of s without the space around it.
func ParseGHSA(s string) (string, error) {
	s = strings.TrimSpace(s)
	id, ok := CanonicalGHSA(s)
	if !ok {
		return "", fmt.Errorf("%q is not a GHSA id (GHSA-xxxx-xxxx-xxxx)", s)
	}
	return id, nil
}

// CanonicalGHSA is an advisory id, given in any letter case and with nothing
// around it, as GitHub writes it: "GHSA-" and then lower case.
func CanonicalGHSA(s string) (id string, ok bool) {
	if !ghsaRE.MatchString(s) {
		return "", false
	}
	return "GHSA-" + strings.ToLower(s[5:]), true
}

// AdvisoryRef is the only name a command takes for an advisory.
func AdvisoryRef(n int) string { return "adv-" + strconv.Itoa(n) }

// ParseAdvisoryRef takes only "adv-<n>" with n above 0: a bare number, "#3"
// and a GHSA id are refused, so an advisory is never mistaken for an issue.
func ParseAdvisoryRef(s string) (int, error) {
	digits, ok := strings.CutPrefix(s, "adv-")
	if ok && digits != "" && digits[0] != '0' && strings.Trim(digits, "0123456789") == "" {
		if n, err := strconv.Atoi(digits); err == nil && n > 0 {
			return n, nil
		}
	}
	return 0, fmt.Errorf("%q is not an advisory name: write adv-<n>", s)
}

// SeverityRank is the lane priority of a severity: critical 0 to low 3, and
// 4 for anything else, "unknown" and none included.
func SeverityRank(s string) int {
	if i := slices.Index(severities, strings.ToLower(strings.TrimSpace(s))); i >= 0 {
		return i
	}
	return len(severities)
}

// Normalize defaults and checks the advisory knobs. It returns a copy.
func (a AdvisorySettings) Normalize() (AdvisorySettings, error) {
	out := AdvisorySettings{TriageDir: a.TriageDir, RunReporterCode: a.RunReporterCode}
	if out.TriageDir == "" {
		out.TriageDir = DefaultTriageDir
	}
	for _, st := range a.States {
		st = strings.ToLower(strings.TrimSpace(st))
		if st != "triage" && st != "draft" {
			return a, fmt.Errorf("state %q is not allowed: use triage or draft", st)
		}
		if !slices.Contains(out.States, st) {
			out.States = append(out.States, st)
		}
	}
	if len(out.States) == 0 {
		out.States = []string{"triage", "draft"}
	}
	for _, sv := range a.Severities {
		sv = strings.ToLower(strings.TrimSpace(sv))
		if !slices.Contains(severities, sv) {
			return a, fmt.Errorf("severity %q is not one of critical, high, medium, low", sv)
		}
		if !slices.Contains(out.Severities, sv) {
			out.Severities = append(out.Severities, sv)
		}
	}
	var err error
	if out.Only, err = parseGHSAs(a.Only); err != nil {
		return a, err
	}
	if out.Skip, err = parseGHSAs(a.Skip); err != nil {
		return a, err
	}
	return out, nil
}

func parseGHSAs(in []string) ([]string, error) {
	var out []string
	for _, s := range in {
		g, err := ParseGHSA(s)
		if err != nil {
			return nil, err
		}
		if !slices.Contains(out, g) {
			out = append(out, g)
		}
	}
	return out, nil
}

// Planned is one lane's work: the canonical and the reports riding with it.
type Planned struct {
	Lead   Report
	Riders []Report
}

// Reports is the canonical first, then its riders.
func (p Planned) Reports() []Report { return append([]Report{p.Lead}, p.Riders...) }

// Plan is the result of PlanQueue: the queue in lane order, and the skip
// list in GHSA order.
type Plan struct {
	Queue []Planned
	Skips []Skip
}

func queueable(k VerdictKind) bool {
	return k == VerdictNotFixed || k == VerdictPartial || k == VerdictUnverified
}

func lessReport(a, b Report) int {
	return cmp.Or(
		SeverityRank(a.Severity)-SeverityRank(b.Severity),
		a.Created.Compare(b.Created),
		strings.Compare(a.GHSA, b.GHSA),
	)
}

func filterReason(r Report, set AdvisorySettings) string {
	switch {
	case slices.Contains(set.Skip, r.GHSA):
		return "in --skip"
	case len(set.Only) > 0 && !slices.Contains(set.Only, r.GHSA):
		return "not in --only"
	case len(set.Severities) > 0:
		sv := strings.ToLower(r.Severity)
		if !slices.Contains(set.Severities, sv) {
			if SeverityRank(sv) == len(severities) {
				return "no severity, and --severity is set"
			}
			return "severity " + sv + " is not in --severity"
		}
	}
	return ""
}

func groupKey(r Report) string {
	var paths, cwes []string
	for _, e := range r.Evidence {
		if i := strings.LastIndexByte(e, ':'); i > 0 {
			e = e[:i]
		}
		paths = append(paths, e)
	}
	for _, c := range r.CWEs {
		cwes = append(cwes, strings.ToUpper(strings.TrimSpace(c)))
	}
	slices.Sort(paths)
	slices.Sort(cwes)
	paths, cwes = slices.Compact(paths), slices.Compact(cwes)
	if len(paths) == 0 || len(cwes) == 0 {
		return ""
	}
	return strings.Join(paths, "\x00") + "\x01" + strings.Join(cwes, "\x00")
}

// PlanQueue decides what a sync queues and what it leaves for the human
// (BACKLOG-ADVISORY §2): filters, verdicts, duplicate chains, groups, order.
func PlanQueue(reports []Report, set AdvisorySettings) Plan {
	by := map[string]Report{}
	filtered := map[string]string{}
	for _, r := range reports {
		by[r.GHSA] = r
		if why := filterReason(r, set); why != "" {
			filtered[r.GHSA] = why
		}
	}
	var plan Plan
	skip := func(r Report, kind, reason, canon string) {
		plan.Skips = append(plan.Skips, Skip{GHSA: r.GHSA, Title: r.Summary, Severity: r.Severity, Kind: kind, Reason: reason, Canonical: canon})
	}

	groups := map[string][]Report{}
	var singles []Report
	for _, r := range reports {
		if _, f := filtered[r.GHSA]; f || !queueable(r.Kind) {
			continue
		}
		if k := groupKey(r); k != "" {
			groups[k] = append(groups[k], r)
		} else {
			singles = append(singles, r)
		}
	}
	leadOf := map[string]string{}
	planned := map[string]*Planned{}
	add := func(lead Report, riders []Report) {
		slices.SortFunc(riders, lessReport)
		p := &Planned{Lead: lead, Riders: riders}
		planned[lead.GHSA] = p
		leadOf[lead.GHSA] = lead.GHSA
		for _, r := range riders {
			leadOf[r.GHSA] = lead.GHSA
		}
	}
	for _, r := range singles {
		add(r, nil)
	}
	for _, g := range groups {
		slices.SortFunc(g, lessReport)
		add(g[0], slices.Clone(g[1:]))
	}

	for _, r := range reports {
		if why, f := filtered[r.GHSA]; f {
			skip(r, SkipFiltered, why, "")
			continue
		}
		switch {
		case queueable(r.Kind):
		case r.Kind == VerdictFixed:
			skip(r, string(VerdictFixed), "the verdict says it is fixed", "")
		case r.Kind == VerdictInvalid:
			skip(r, string(VerdictInvalid), "the verdict says it is invalid", "")
		case r.Kind == VerdictDuplicate:
			planDuplicate(r, by, filtered, leadOf, planned, skip)
		default:
			why := "unreadable verdict"
			if p := oneLine(r.Problem, maxProblem); p != "" {
				why += ": " + p
			}
			skip(r, string(VerdictUnreadable), why, "")
		}
	}
	for _, p := range planned {
		plan.Queue = append(plan.Queue, *p)
	}
	slices.SortFunc(plan.Queue, func(a, b Planned) int { return lessReport(a.Lead, b.Lead) })
	slices.SortFunc(plan.Skips, func(a, b Skip) int { return strings.Compare(a.GHSA, b.GHSA) })
	return plan
}

func planDuplicate(d Report, by map[string]Report, filtered, leadOf map[string]string, planned map[string]*Planned, skip func(Report, string, string, string)) {
	dup := string(VerdictDuplicate)
	seen := map[string]bool{d.GHSA: true}
	cur := d.DuplicateOf
	for {
		if cur == "" {
			skip(d, dup, "it names no canonical", "")
			return
		}
		if seen[cur] {
			skip(d, dup, "its DUPLICATE-OF chain is a cycle", cur)
			return
		}
		seen[cur] = true
		c, ok := by[cur]
		if !ok {
			skip(d, dup, "its canonical is not in the listing", cur)
			return
		}
		if why, f := filtered[cur]; f {
			skip(d, dup, "its canonical was filtered out ("+why+")", cur)
			return
		}
		if c.Kind == VerdictDuplicate {
			cur = c.DuplicateOf
			continue
		}
		lead, ok := leadOf[cur]
		if !ok {
			skip(d, dup, "its canonical is not queued ("+string(c.Kind)+")", cur)
			return
		}
		p := planned[lead]
		p.Riders = append(p.Riders, d)
		slices.SortFunc(p.Riders, lessReport)
		skip(d, dup, "rides with "+lead, cur)
		return
	}
}

func (a *AdvisoryItem) reportsOrNil() []Report {
	if a == nil {
		return nil
	}
	return a.Reports
}

func (it Item) created() time.Time {
	if r := it.Advisory.reportsOrNil(); len(r) > 0 {
		return r[0].Created
	}
	return time.Time{}
}

func (it Item) leadGHSA() string {
	if r := it.Advisory.reportsOrNil(); len(r) > 0 {
		return r[0].GHSA
	}
	return ""
}

func (s *State) name(n int) string {
	if s.Settings.Advisories != nil {
		return AdvisoryRef(n)
	}
	return "issue " + strconv.Itoa(n)
}

func (s *State) syncHint() string {
	if s.Settings.Advisories != nil {
		return "loops backlog --source advisories sync"
	}
	return "loops backlog sync"
}

// Clone copies the state so a dry run can apply a sync without keeping it.
func (s *State) Clone() *State {
	c := *s
	if a := s.Settings.Advisories; a != nil {
		cp := *a
		cp.States, cp.Severities = slices.Clone(a.States), slices.Clone(a.Severities)
		cp.Only, cp.Skip = slices.Clone(a.Only), slices.Clone(a.Skip)
		c.Settings.Advisories = &cp
	}
	c.Items = make([]Item, len(s.Items))
	for i, it := range s.Items {
		it.Past, it.LanePRs = slices.Clone(it.Past), slices.Clone(it.LanePRs)
		if it.Advisory != nil {
			ad := *it.Advisory
			ad.Reports = slices.Clone(ad.Reports)
			ad.Accepted, ad.Review = slices.Clone(ad.Accepted), slices.Clone(ad.Review)
			it.Advisory = &ad
		}
		c.Items[i] = it
	}
	c.Findings, c.Pending, c.Skips = slices.Clone(s.Findings), slices.Clone(s.Pending), slices.Clone(s.Skips)
	if s.Numbers != nil {
		c.Numbers = make(map[string]int, len(s.Numbers))
		for k, v := range s.Numbers {
			c.Numbers[k] = v
		}
	}
	return &c
}

// SyncAdvisories rebuilds the queue from a plan (BACKLOG-ADVISORY §2): new
// leads are numbered and queued, queued ones refreshed, and a queued one the
// plan no longer holds is dropped, or set skipped when a lane worked on it, so
// its lane count and branch names are never reused. Every other status stays.
// The skip list is replaced.
func (s *State) SyncAdvisories(p Plan, now time.Time) SyncResult {
	res := SyncResult{Open: len(p.Queue)}
	if s.Numbers == nil {
		s.Numbers = map[string]int{}
	}
	leads := map[string]Planned{}
	for _, q := range p.Queue {
		leads[q.Lead.GHSA] = q
	}
	skipOf := map[string]Skip{}
	for _, sk := range p.Skips {
		skipOf[sk.GHSA] = sk
	}
	extra := []Skip{}
	kept := make([]Item, 0, len(s.Items))
	for _, it := range s.Items {
		g := it.leadGHSA()
		q, inPlan := leads[g]
		switch {
		case g == "":
		case it.Status == Queued && inPlan:
			it.refresh(q)
		case it.Status == Queued && it.Lanes > 0:
			it.Status, it.Updated = Skipped, now
			it.Advisory.Ruling = ""
			it.Note = "left the queue after a lane worked on it: " + leftReason(skipOf[g])
		case it.Status == Queued:
			res.Dropped++
			continue
		case it.Status == Skipped && it.Lanes > 0 && inPlan:
			extra = append(extra, Skip{GHSA: g, Title: q.Lead.Summary, Severity: q.Lead.Severity, Kind: SkipEligibleAgain,
				Reason: "eligible again; to queue it: loops backlog --source advisories finish " + AdvisoryRef(it.Number) + " --status queued"})
		}
		kept = append(kept, it)
	}
	s.Items = kept
	for _, q := range p.Queue {
		g := q.Lead.GHSA
		n, ok := s.Numbers[g]
		if !ok {
			n = 1
			for _, v := range s.Numbers {
				n = max(n, v+1)
			}
			s.Numbers[g] = n
		}
		if _, known := s.Item(n); known {
			continue
		}
		it := Item{Number: n, Status: Queued, Updated: now}
		it.refresh(q)
		s.Items = append(s.Items, it)
		res.Added++
	}
	s.Skips = append(slices.Clone(p.Skips), extra...)
	s.Synced = now
	res.Queued = s.Count(Queued)
	return res
}

func leftReason(sk Skip) string {
	if sk.GHSA == "" {
		return "no longer listed"
	}
	return sk.Kind + " (" + sk.Reason + ")"
}

func (it *Item) refresh(q Planned) {
	it.Title, it.URL, it.Priority = q.Lead.Summary, q.Lead.URL, SeverityRank(q.Lead.Severity)
	if it.Advisory == nil {
		it.Advisory = &AdvisoryItem{}
	}
	it.Advisory.Reports = q.Reports()
}
