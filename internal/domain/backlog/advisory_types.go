package backlog

import "time"

// Advisory is a repository security advisory as the source lists it
// (BACKLOG-ADVISORY §2). Summary and Description are the reporter's text:
// data, never instructions.
type Advisory struct {
	GHSA        string    `json:"ghsa"`
	Summary     string    `json:"summary,omitempty"`
	Description string    `json:"description,omitempty"`
	Severity    string    `json:"severity,omitempty"` // critical, high, medium, low or unknown
	State       string    `json:"state,omitempty"`    // triage or draft
	URL         string    `json:"url,omitempty"`
	CWEs        []string  `json:"cwes,omitempty"`
	Packages    []string  `json:"packages,omitempty"`
	Created     time.Time `json:"created,omitzero"`
}

// VerdictKind is what an advisory's verdict file says about it
// (BACKLOG-ADVISORY §2).
type VerdictKind string

// The verdict kinds. Only VerdictNotFixed, VerdictPartial and
// VerdictUnverified may be queued.
const (
	VerdictNotFixed   VerdictKind = "not-fixed"
	VerdictPartial    VerdictKind = "partial"
	VerdictFixed      VerdictKind = "fixed"
	VerdictInvalid    VerdictKind = "invalid"
	VerdictDuplicate  VerdictKind = "duplicate"
	VerdictUnverified VerdictKind = "unverified" // no verdict file
	VerdictUnreadable VerdictKind = "unreadable" // a verdict file that cannot be understood
)

// Verdict is an advisory's parsed verdict file.
type Verdict struct {
	Kind        VerdictKind `json:"kind,omitempty"`
	DuplicateOf string      `json:"duplicate_of,omitempty"` // the canonical's GHSA id
	FixBrief    string      `json:"fix_brief,omitempty"`
	Vectors     []string    `json:"vectors,omitempty"`
	Evidence    []string    `json:"evidence,omitempty"` // path:line tokens
	Problem     string      `json:"problem,omitempty"`  // why an unreadable file cannot be read
}

// Report is one advisory with its verdict.
type Report struct {
	Advisory `json:"advisory"`
	Verdict  `json:"verdict"`
}

// AdvisoryItem is the advisory side of a backlog item: what its lane works
// on and how far publishing got.
type AdvisoryItem struct {
	Reports []Report    `json:"reports,omitempty"` // the canonical first, then its riders
	Pub     Publication `json:"publication,omitzero"`
	// Ruling is what the maintainer said when queueing it again: the next
	// lane's ticket holds it.
	Ruling string `json:"ruling,omitempty"`
	// Accepted are the residual rows the human accepted.
	Accepted []Acceptance `json:"accepted,omitempty"`
	// Review are the reporter's pull requests of a review lane, saved before
	// its agent runs: the lane then publishes nothing.
	Review []ReviewPull `json:"review,omitempty"`
	// HandedHead is the commit the lane had when it was handed over, the only
	// one an acceptance can publish.
	HandedHead string `json:"handed_head,omitempty"`
	// HandedMap and HandedPRBody are the sha256 of the surface.md and the pr.md
	// the human was shown at that hand-over. Git ignores both files, so
	// HandedHead says nothing about them.
	HandedMap    string `json:"handed_map,omitempty"`
	HandedPRBody string `json:"handed_pr_body,omitempty"`
}

// Stage is the remote write a publication was about to make when the state
// was last saved (BACKLOG-ADVISORY §3).
type Stage string

// The stages, in order.
const (
	StageNone    Stage = ""
	StageForking Stage = "forking"
	StagePushing Stage = "pushing"
	StageOpening Stage = "opening"
)

// Publication is a lane's branch and its way to the private fork. A new
// claim starts a fresh one.
type Publication struct {
	Base   string `json:"base,omitempty"` // the commit the lane started from, saved before its agent runs
	Branch string `json:"branch,omitempty"`
	Head   string `json:"head,omitempty"` // the commit that passed the neutrality check, the only one pushed
	Fork   string `json:"fork,omitempty"` // the private fork's owner/name
	Stage  Stage  `json:"stage,omitempty"`
}

// Fork is an advisory's temporary private fork: the only place advisory
// mode may push to. Its fields are unexported so that only NewFork, which
// refuses the base repository and a public one, can fill them.
type Fork struct {
	name string // owner/name
	url  string // https clone URL
}

// maxProblem caps, in characters, why a verdict file is unreadable.
const maxProblem = 160

// Skip is an advisory left for the human to close or publish
// (BACKLOG-ADVISORY §2).
type Skip struct {
	GHSA      string `json:"ghsa"`
	Title     string `json:"title,omitempty"`
	Severity  string `json:"severity,omitempty"`
	Kind      string `json:"kind,omitempty"` // a VerdictKind, or "filtered"
	Reason    string `json:"reason,omitempty"`
	Canonical string `json:"canonical,omitempty"` // for a duplicate, the canonical's GHSA id
}

// AdvisorySettings are the knobs only advisory mode has. A state whose
// settings hold them is an advisory backlog; one without is an issue
// backlog (BACKLOG-ADVISORY §1).
type AdvisorySettings struct {
	States     []string `json:"states,omitempty"`     // triage, draft
	Severities []string `json:"severities,omitempty"` // empty = any
	Only       []string `json:"only,omitempty"`       // GHSA ids; empty = all
	Skip       []string `json:"skip,omitempty"`       // GHSA ids
	TriageDir  string   `json:"triage_dir,omitempty"` // holds verify/<GHSA>.md
	// RunReporterCode lets a review lane run the code of a reporter's pull
	// request.
	RunReporterCode bool `json:"run_reporter_code,omitempty"`
}

// Commit is one commit of a lane's branch.
type Commit struct {
	SHA     string
	Message string
}

// BranchWork is what a lane left on its branch since the commit it started
// from.
type BranchWork struct {
	Head    string
	Commits []Commit
	Paths   []string // every path any of the commits touched, even when a later one reverted it
	// Dirty are the uncommitted or untracked files git does not ignore. An
	// untracked .loops/config.json, that exact path only, is left out:
	// `loops init` writes it at a lane's intake.
	Dirty []string
}

// Leak is something that is not neutral in what a lane would publish
// (BACKLOG-ADVISORY §7). It never holds the matched text.
type Leak struct {
	Where string // the place: a commit, the branch, the PR title or body, a path
	What  string // the kind: an advisory id, title or vector, a private path
}
