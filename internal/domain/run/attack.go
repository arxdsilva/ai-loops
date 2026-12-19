package run

import (
	"fmt"
	"slices"
	"strings"
)

// The verdict names of the attack (specs/ADVISORY.md): the round's own
// verdict, one per bypass and one per place the map lacked.
const (
	verdictPlan   = "plan"
	verdictAttack = "attack"
	prefixBypass  = "attack:"
	prefixMissing = "attack-row:"
	// prefixMapSHA starts the Note of an attack verdict: the sha256 of the
	// surface.md that round saw.
	prefixMapSHA = "map:"
	// roleAttacker is the role that attacks the fix.
	roleAttacker = "bypass-tester"
)

// maxRowFailures is how many attack rounds may fail on the same row before
// the run hands over. Rounds that find new rows are not limited.
const maxRowFailures = 3

// AttackInfo is the newest attack on an advisory run's fix.
type AttackInfo struct {
	Status string `json:"status,omitempty"`  // VERIFIED or FAILED
	Ref    string `json:"ref,omitempty"`     // the attack file
	MapSHA string `json:"map_sha,omitempty"` // sha256 of the surface.md it saw
	Round  int    `json:"round,omitempty"`
	Stale  bool   `json:"stale,omitempty"` // something it judged has changed since
	// Replanned is true when a replan followed the last FAILED attack: plan
	// APPROVE, or CHANGES once the plan rounds are exhausted.
	Replanned bool `json:"replanned,omitempty"`
}

// finding is one row an attack named.
type finding struct {
	row     string
	missing bool // the map lacked it; else the attack broke it
}

func (f finding) String() string {
	if f.missing {
		return f.row + " (missing row)"
	}
	return f.row + " (bypass)"
}

func parseFinding(name string) (finding, bool) {
	if row, ok := strings.CutPrefix(name, prefixMissing); ok {
		return finding{row: row, missing: true}, true
	}
	row, ok := strings.CutPrefix(name, prefixBypass)
	return finding{row: row}, ok
}

func isAttackVerdict(name string) bool {
	_, ok := parseFinding(name)
	return ok || name == verdictAttack
}

// attackLog is what a run's verdicts, read in order, say about its attacks.
// A VERIFIED round that follows a failed one without a replan counts for
// nothing, so nobody clears a finding by asking again.
type attackLog struct {
	review bool

	failed      bool // some round failed
	failedRound int  // the last one that did
	approved    bool // the newest plan verdict since then, or since the start, approves
	next        int  // the lowest round a new attack may use

	planRounds int          // plan reviews since the last failure
	lastPlan   *VerdictInfo // the latest of them

	open  []finding // not closed by a VERIFIED round, first-seen order
	named []string  // every row a finding named, open or closed
	fails map[string][]int
}

// attacksOf reads the attacks of an advisory run.
func attacksOf(s State) attackLog {
	l := attackLog{review: s.Review}
	for _, v := range s.Verdicts {
		l.add(v)
	}
	return l
}

// add reads the next verdict and reports whether it is the newest word of an
// attack: a VERIFIED round that is not above every earlier round is not.
func (l *attackLog) add(v VerdictInfo) bool {
	if v.Name == verdictPlan {
		l.addPlan(v)
		return false
	}
	if v.Name == verdictAttack {
		fresh := v.Round >= l.next
		l.next = max(l.next, v.Round+1)
		if v.Status != StatusVerified {
			l.fail(v.Round)
			return true
		}
		if fresh && l.replanHolds() {
			l.open = nil
		}
		return fresh
	}
	f, ok := parseFinding(v.Name)
	if !ok {
		return false
	}
	if !slices.Contains(l.named, f.row) {
		l.named = append(l.named, f.row)
	}
	if v.Status == StatusVerified {
		return false // only a VERIFIED round closes a finding
	}
	l.fail(v.Round)
	l.next = max(l.next, v.Round+1)
	if !slices.Contains(l.open, f) {
		l.open = append(l.open, f)
	}
	if !slices.Contains(l.fails[f.row], v.Round) {
		if l.fails == nil {
			l.fails = map[string][]int{}
		}
		l.fails[f.row] = append(l.fails[f.row], v.Round)
	}
	return false
}

func (l *attackLog) addPlan(v VerdictInfo) {
	if v.Status != StatusApprove && v.Status != StatusChanges {
		return
	}
	l.planRounds++
	l.lastPlan = &v
	l.approved = planApproves(v.Status, l.planRounds)
}

// planFile is the round in the name of the newest plan review's file: the
// rounds start again after a failed attack, the files do not.
func (l attackLog) planFile() int {
	if l.lastPlan.Round > 0 {
		return l.lastPlan.Round
	}
	return l.planRounds
}

// planApproves reports whether the n-th plan verdict lets the run go on, for
// the first plan and for a replan alike: APPROVE, or CHANGES once the plan
// rounds are exhausted and the lead ruled.
func planApproves(status string, n int) bool {
	return status == StatusApprove || status == StatusChanges && n >= MaxPlanRounds
}

func (l *attackLog) fail(round int) {
	l.failed, l.failedRound, l.approved = true, round, false
	l.planRounds, l.lastPlan = 0, nil
}

// replanHolds reports whether no failed attack waits for a replan. A review
// run changes nothing, so it has nothing to replan.
func (l attackLog) replanHolds() bool { return l.review || !l.failed || l.approved }

// openOn returns the open findings on a row.
func (l attackLog) openOn(row string) (bypass, missing bool) {
	for _, f := range l.open {
		if f.row == row {
			bypass, missing = bypass || !f.missing, missing || f.missing
		}
	}
	return bypass, missing
}

func (l attackLog) openText() string {
	out := make([]string, len(l.open))
	for i, f := range l.open {
		out[i] = f.String()
	}
	return strings.Join(out, ", ")
}

// nextRound is the round a new attack uses.
func (l attackLog) nextRound() int { return max(l.next, 1) }

// attackTrack is Fold's bookkeeping for an advisory run. Order decides, never
// time, so it keeps the order of the events an attack depends on. What they
// mean is judged at the end: an agent's role may come after its start, even
// after the attack's verdict.
type attackTrack struct {
	log   attackLog
	info  AttackInfo
	ruled []string // rows whose residual the user decided, after their last failure

	now       int           // order of the latest event kept here, 0 = none
	starts    []attackStart // of every agent
	recorded  bool          // some agent_start carries a role
	attackers map[string]bool
	changedAt int // the latest change of the plan or the source
	mapAt     int // the latest edit of the run's surface.md
	verdictAt int // the latest attack verdict, whether it counts or not
	newest    attackSpan
}

// attackStart is the start of an agent.
type attackStart struct {
	agent    string
	attacker bool // the start itself says so
	first    bool // nothing shows that the agent started before in this run
	at       int
}

// attackSpan is where the newest attack lies in the order of the events.
type attackSpan struct{ previous, at, mapAt int } // the attack verdict before it, its own, the last map edit before it

func (a *attackTrack) tick() int {
	a.now++
	return a.now
}

func isAttacker(role string) bool {
	return strings.EqualFold(strings.TrimPrefix(role, "loops:"), roleAttacker)
}

// role notes who is an attacker; any event that names its agent may tell.
func (a *attackTrack) role(agent, role string) {
	if agent == "" || !isAttacker(role) {
		return
	}
	if a.attackers == nil {
		a.attackers = map[string]bool{}
	}
	a.attackers[agent] = true
}

func (a *attackTrack) start(agent, role string) {
	a.recorded = a.recorded || role != ""
	a.starts = append(a.starts, attackStart{agent: agent, attacker: isAttacker(role), first: !a.started(agent), at: a.tick()})
}

// started reports whether the agent started before. Without an id nothing
// shows that it did.
func (a *attackTrack) started(agent string) bool {
	return agent != "" && slices.ContainsFunc(a.starts, func(s attackStart) bool { return s.agent == agent })
}

// label counts as the first start of an attacker that has no other start. It
// does not make starts recorded.
func (a *attackTrack) label(agent, role string) {
	if isAttacker(role) && !a.started(agent) {
		a.starts = append(a.starts, attackStart{agent: agent, attacker: true, first: true, at: a.tick()})
	}
}

// edit reads a file edit.
func (a *attackTrack) edit(runID, file string, source bool) {
	if source {
		a.changedAt = a.tick()
	}
	if file = strings.ReplaceAll(file, `\`, "/"); strings.HasSuffix("/"+file, "/"+runID+"/surface.md") {
		a.mapAt = a.tick()
	}
}

// stale reports whether the newest attack does not count any more, or never
// did. No verdict names its agent, so the starts must show who attacked. Where
// the run records no start with a role, only what changed after the verdict
// counts. Elsewhere a fresh attacker must have started in this round, with
// nothing it judges changed after the round's first attacker start, fresh or
// resumed. Edits of the map count up to the verdict, which carries the map's
// hash from then on.
func (a *attackTrack) stale() bool {
	if !a.recorded {
		return a.changedAt > a.newest.at
	}
	first, fresh := 0, false
	for _, s := range a.starts {
		if !s.attacker && !a.attackers[s.agent] || s.at < a.newest.previous || s.at > a.newest.at {
			continue
		}
		if first == 0 {
			first = s.at
		}
		fresh = fresh || s.first
	}
	return !fresh || max(a.changedAt, a.newest.mapAt) > first
}

func (a *attackTrack) phase(p Phase) {
	if p == PhasePlan || p == PhaseImplement {
		a.changedAt = a.tick()
	}
}

func (a *attackTrack) verdict(v VerdictInfo, note string) {
	span := attackSpan{previous: a.verdictAt, at: a.tick(), mapAt: a.mapAt}
	switch v.Name {
	case verdictPlan:
		a.changedAt = span.at
	case verdictAttack:
		a.verdictAt = span.at
	}
	if a.log.add(v) {
		sha, _ := strings.CutPrefix(note, prefixMapSHA)
		if sha == note {
			sha = ""
		}
		a.info = AttackInfo{Status: v.Status, Ref: v.Ref, Round: v.Round, MapSHA: strings.TrimSpace(sha)}
		a.newest = span
	}
	if f, ok := parseFinding(v.Name); ok && v.Status != StatusVerified {
		a.ruled = slices.DeleteFunc(a.ruled, func(row string) bool { return row == f.row })
	}
}

func (a *attackTrack) decision(by, topic string) {
	row, ok := strings.CutPrefix(topic, ResidualTopic)
	if ok && by == ByUser && !slices.Contains(a.ruled, row) {
		a.ruled = append(a.ruled, row)
	}
}

// apply writes the result into an advisory run's state and leaves any other
// run as it was.
func (a *attackTrack) apply(s *State) {
	if !s.Advisory {
		return
	}
	s.Attack = a.info
	s.Attack.Stale = a.info.Status != "" && a.stale()
	s.Attack.Replanned = a.log.failed && a.log.approved
	s.PlanRounds = a.log.planRounds
	s.UserResiduals = a.ruled
}

// attackStands reports whether the newest attack verified the fix as it is.
func attackStands(s State, l attackLog) bool {
	return s.Attack.Status == StatusVerified && !s.Attack.Stale && l.replanHolds()
}

// staleText names a stale attack and the way forward, which is always open: a
// fresh attacker in the next round.
func staleText(s State, l attackLog) string {
	return fmt.Sprintf("attack r%d is stale (no fresh attacker started for it, or the plan, the map or the source changed after the first attacker started): start a fresh bypass-tester with a new agent id, one at a time, for round %d (%s), and do not resume an earlier one; where the platform does not record its start, record its start or label it before it reports", s.Attack.Round, l.nextRound(), attackFile(l.nextRound()))
}

func attackFile(round int) string { return fmt.Sprintf("qa/attack.r%d.md", round) }
