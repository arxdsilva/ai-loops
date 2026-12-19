package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/arxdsilva/ai-loops/internal/application/ticket"
	"github.com/arxdsilva/ai-loops/internal/domain/backlog"
	"github.com/arxdsilva/ai-loops/internal/domain/qafile"
	"github.com/arxdsilva/ai-loops/internal/domain/run"
	"github.com/arxdsilva/ai-loops/internal/domain/surface"
	"github.com/arxdsilva/ai-loops/internal/platform/saferead"
)

// The advisory rules (specs/ADVISORY.md §16) are pure functions of the run's
// events and of the files it left. This file reads those files, once each,
// under the project root, and hands both to the rules; it states no rule.

const (
	mapFile      = "surface.md"
	maxTestBytes = 8 << 20
)

var (
	loginRE = regexp.MustCompile(`(?i)([a-z][a-z0-9+.-]*://)[^/\s@]*@`)
	tokenRE = regexp.MustCompile(`\b(?:gh[pousr]_[A-Za-z0-9]{16,}|github_pat_[A-Za-z0-9_]{16,})`)
)

// refusedEvent are the kinds `loops run event` never records in an advisory
// run: they decide, and have a command of their own that applies the rules.
var refusedEvent = map[run.Kind]string{
	run.KindRun:      "`loops run start --title <title>`",
	run.KindPhase:    "`loops run phase <phase>`",
	run.KindTriage:   "`loops run triage --kind <kind> --files <n>`",
	run.KindVerdict:  "`loops run verdict --name <name> --status <status>` and `loops run ingest <qa file>`",
	run.KindDecision: "`loops run decide --topic <topic> --note <note>`",
	run.KindGate:     "`loops gate`",
	run.KindEnd:      "`loops run end`",
}

// inLane reports whether this process runs in a private advisory lane.
func (a *App) inLane() bool { return a.env(advisoryLaneEnv) != "" }

// refuse prints a refusal on stderr and returns exit code 2. Nothing was
// recorded before it.
func (a *App) refuse(cmd, msg string) int {
	fmt.Fprintf(a.Err, "loops %s: refused: %s\n", cmd, scrub(msg))
	return 2
}

// advisorySignal is the only answer to "is this an advisory run": the lane's
// env, or the run's own events, or a checkout that is a clone of a private fork
// (where the run is now, whatever it recorded or whenever it began). The marker
// is found as git finds a repository, without running it. A checkout with none
// is an ordinary one; a marker that is not accepted, or a search that fails
// where it could hide one, is an error, never an ordinary run.
func (a *App) advisorySignal(ctx context.Context, st run.State) (run.State, error) {
	if st.Advisory || a.inLane() {
		st.Advisory = true
		return st, nil
	}
	root := a.cloneRoot()
	if a.Checkout == nil || root == "" {
		return st, nil
	}
	clone, found, err := findMarker(root)
	switch {
	case err != nil:
		return st, fmt.Errorf("it cannot be told whether %s is a loops clone of a private fork, so it is not treated as an ordinary run (%v): fix what it names, or work in the original clone", root, err)
	case !found:
		return st, nil
	case clone != root:
		return st, fmt.Errorf("%s is part of the loops clone of a private fork at %s, but is not its root: run it from there (cd %s), which is where the advisory rules are checked", root, clone, shellQuote(clone))
	}
	if err := a.Checkout.AdvisoryClone(ctx, root, ""); err != nil {
		return st, fmt.Errorf("%s carries a loops clone marker, but it is not accepted as the clone of a private fork (%v), so it is not treated as an ordinary run: keep the clone's work, and make a new clone with `loops advisory clone <advisory URL>`, or run the original clone", root, err)
	}
	st.Advisory = true
	return st, nil
}

// signalOrRefuse is advisorySignal for a command that refuses on its error.
func (a *App) signalOrRefuse(ctx context.Context, cmd string, st run.State) (run.State, int) {
	st, err := a.advisorySignal(ctx, st)
	if err != nil {
		return st, a.refuse(cmd, err.Error())
	}
	return st, 0
}

// startSignal says, before a run starts, whether it is an advisory run, and
// the advisory it names (none in a lane, which must not learn it).
func (a *App) startSignal(ctx context.Context, ref, source string) (advisory bool, ghsa string, err error) {
	if !a.inLane() {
		_, ghsa, advisory = ticket.ParseAdvisoryURL(strings.TrimSpace(ref))
		advisory = advisory || source == ticket.SourceAdvisory || ticket.Detect(ref, "") == ticket.SourceAdvisory
	}
	if !advisory {
		st, err := a.advisorySignal(ctx, run.State{})
		advisory = st.Advisory
		if err != nil {
			return false, "", err
		}
	}
	return advisory, ghsa, nil
}

// markAdvisory records, right after an advisory run starts, that it is one.
func (a *App) markAdvisory(ctx context.Context, ghsa string) error {
	return a.Tracker.Record(ctx, run.Event{Kind: run.KindNote, Name: run.NoteAdvisory, Target: ghsa})
}

// printAdvisoryTriage tells an advisory run what the binary will ask of it.
func printAdvisoryTriage(a *App, t run.Triage) {
	if !t.Signals.Advisory {
		return
	}
	if t.Signals.Review {
		fmt.Fprintln(a.Out, "advisory review run: it changes nothing and pushes nothing. Code research writes surface.md in the run directory (check it with `loops surface check`); `run phase qa` needs it; `run end --outcome done` needs a recorded attack (qa/attack.r<N>.md, ingested with `loops run ingest`) and no residual row")
		return
	}
	fmt.Fprintln(a.Out, "advisory run: code research writes surface.md in the run directory (check it with `loops surface check`); approving the plan and entering implement need it, and `run end --outcome done` needs an approved plan, the attack (qa/attack.r<N>.md, ingested with `loops run ingest`) and no undecided residual row. LOOPS_GATE=off skips none of this")
}

// cloneRoot is the absolute root of the checkout the command runs in, with
// every link resolved ("" when it cannot be).
func (a *App) cloneRoot() string {
	if a.Root == "" {
		return ""
	}
	abs, err := filepath.Abs(a.Root)
	if err != nil {
		return ""
	}
	real, err := filepath.EvalSymlinks(abs)
	if err != nil {
		return ""
	}
	return real
}

// markedClone reports whether the checkout is a clone loops made of a private
// fork (of advisory ghsa, "" = any).
func (a *App) markedClone(ctx context.Context, ghsa string) bool {
	root := a.cloneRoot()
	return a.Checkout != nil && root != "" && a.Checkout.AdvisoryClone(ctx, root, ghsa) == nil
}

// scrub makes s one line without control characters, takes a login out of an
// address and hides a token, so no output shows any of them. It cleans first: a
// control character inside a token would hide it from the pattern.
func scrub(s string) string {
	return tokenRE.ReplaceAllString(loginRE.ReplaceAllString(backlog.CleanLine(s), "$1"), "***")
}

// advisoryFacts reads, once each, what the rules need beside the events: the
// run's surface.md and the test files of its fixed rows, under the project
// root, without following a link.
func (a *App) advisoryFacts(ctx context.Context) run.AdvisoryFacts {
	f := run.AdvisoryFacts{TrustUser: !a.inLane()}
	text, err := a.readMap(ctx)
	if err != nil {
		f.MapErr = err
		return f
	}
	f.MapSHA = backlog.SurfaceSHA(text)
	if f.Map, err = surface.Parse(text); err != nil {
		f.MapErr = err
		return f
	}
	f.MissingTests = a.missingTests(f.Map)
	return f
}

// readMap reads the run's surface.md.
func (a *App) readMap(ctx context.Context) (string, error) {
	dir, err := a.Tracker.Dir(ctx, "")
	if err != nil {
		return "", err
	}
	root := a.cloneRoot()
	if root == "" {
		return "", errors.New("the project root cannot be resolved")
	}
	real, err := filepath.EvalSymlinks(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", errors.New("the file is missing")
	case err != nil:
		return "", errors.New("the run directory cannot be resolved")
	}
	rel, err := filepath.Rel(root, real)
	if err != nil || !filepath.IsLocal(rel) {
		return "", errors.New("the run directory is not under the project root")
	}
	b, err := saferead.File(root, filepath.ToSlash(filepath.Join(rel, mapFile)), surface.MaxBytes)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return "", errors.New("the file is missing")
	case err != nil:
		return "", errors.New("the file cannot be read: " + err.Error())
	}
	return string(b), nil
}

// missingTests says, by row, why the test a fixed row names is not in the
// project.
func (a *App) missingTests(m surface.Map) map[string]string {
	return surface.MissingTests(m, func(path string) (string, bool, error) {
		b, err := saferead.File(a.cloneRoot(), path, maxTestBytes)
		if errors.Is(err, fs.ErrNotExist) {
			return "", false, nil
		}
		return string(b), true, err
	}, "this project", "")
}

// notInClone says why an advisory run is not in the clone of its advisory's
// private fork, or "" when it is (or runs in a lane, which needs no clone).
func (a *App) notInClone(ctx context.Context, st run.State) string {
	if a.inLane() {
		return ""
	}
	if st.AdvisoryID == "" {
		return "this advisory run does not know its advisory: run `loops ticket fetch <advisory URL>` in it first"
	}
	if a.cloneRoot() == "" {
		return fmt.Sprintf("the project root %s cannot be resolved, so it cannot be shown to be the clone of the private fork of %s: fix the path, or from the base checkout run `loops advisory clone %s` and start the run again inside that clone", a.Root, st.AdvisoryID, st.AdvisoryID)
	}
	if !a.markedClone(ctx, st.AdvisoryID) {
		return fmt.Sprintf("an advisory run works only in the clone of its private fork, and %s is not one for %s: from the base checkout run `loops advisory clone %s`, then start the run again inside that clone",
			a.cloneRoot(), st.AdvisoryID, st.AdvisoryID)
	}
	return ""
}

// advisoryPhase refuses to enter phase p in an advisory run: outside a lane the
// run must sit in the clone of its advisory's private fork, and implement and
// later need the advisory rules (§15).
func (a *App) advisoryPhase(ctx context.Context, st run.State, p run.Phase) int {
	st, code := a.signalOrRefuse(ctx, "run phase", st)
	if code != 0 {
		return code
	}
	if !st.Advisory || p.Index() <= run.PhaseIntake.Index() {
		return 0
	}
	if reason := a.notInClone(ctx, st); reason != "" {
		return a.refuse("run phase", reason)
	}
	if p.Index() < run.PhaseImplement.Index() {
		return 0
	}
	if reason := run.AdvisoryEnter(st, p, a.advisoryFacts(ctx)); reason != "" {
		return a.refuse("run phase", fmt.Sprintf("%s: %s", p, reason))
	}
	return 0
}

// advisoryEvent refuses an event of a kind that decides.
func (a *App) advisoryEvent(ctx context.Context, k run.Kind) int {
	use, ok := refusedEvent[k]
	if !ok {
		return 0
	}
	if !a.inLane() {
		st, err := a.Tracker.State(ctx, "")
		if err != nil {
			return 0
		}
		st, code := a.signalOrRefuse(ctx, "run event", st)
		if code != 0 {
			return code
		}
		if !st.Advisory {
			return 0
		}
	}
	return a.refuse("run event", fmt.Sprintf("an advisory run records a %q event only through %s: use it", k, use))
}

// attackName reports whether a verdict name belongs to the attack, which only
// `loops run ingest` records.
func attackName(name string) bool {
	n := strings.ToLower(strings.TrimSpace(name))
	return n == "attack" || strings.HasPrefix(n, "attack:") || strings.HasPrefix(n, "attack-row:")
}

// advisoryVerdict refuses a verdict an advisory run may not record: an attack
// one, and the approval of a plan the rules refuse.
func (a *App) advisoryVerdict(ctx context.Context, st run.State, name, status string) int {
	st, code := a.signalOrRefuse(ctx, "run verdict", st)
	if code != 0 {
		return code
	}
	if !st.Advisory {
		return 0
	}
	if attackName(name) {
		return a.refuse("run verdict", "the attack is recorded only by `loops run ingest qa/attack.r<N>.md`, from the file the bypass-tester wrote")
	}
	if strings.EqualFold(strings.TrimSpace(name), "plan") && status == run.StatusApprove {
		if reason := run.AdvisoryPlan(st, a.advisoryFacts(ctx)); reason != "" {
			return a.refuse("run verdict", "the plan cannot be approved: "+reason)
		}
	}
	return 0
}

// advisoryEnd refuses `run end --outcome done` while the advisory rules hold.
// LOOPS_GATE=off never skips it.
func (a *App) advisoryEnd(ctx context.Context, st run.State) int {
	st, code := a.signalOrRefuse(ctx, "run end", st)
	if code != 0 {
		return code
	}
	if !st.Advisory {
		return 0
	}
	reason := a.notInClone(ctx, st)
	if reason == "" {
		reason = run.AdvisoryEnd(st, a.advisoryFacts(ctx))
	}
	if reason != "" {
		fmt.Fprintf(a.Err, "loops run end: refusing --outcome done: %s (or end with --outcome failed|abandoned)\n", scrub(reason))
		return 1
	}
	return 0
}

// attackBasis checks that an attack file may be recorded now, and returns the
// sha256 of the surface.md it is bound to: the file's round must lie above the
// last recorded one, unless it repeats that round and verdict. An attack
// belongs to an advisory run, and to the map it saw.
func (a *App) attackBasis(ctx context.Context, doc qafile.Doc, events []run.Event) (string, int) {
	last := 0
	for _, e := range events {
		if e.Kind != run.KindVerdict || !attackName(e.Name) {
			continue
		}
		last = max(last, e.Round)
		if e.Name == "attack" && e.Round == doc.Round && e.Status != doc.Verdict {
			return "", a.refuse("run ingest", fmt.Sprintf("attack r%d is already recorded as %s, and %s says %s: attack again as round %d with a fresh bypass-tester", doc.Round, e.Status, doc.Base, doc.Verdict, last+1))
		}
	}
	if doc.Round < last {
		return "", a.refuse("run ingest", fmt.Sprintf("%s is round %d, and round %d is recorded: attack again as round %d with a fresh bypass-tester", doc.Base, doc.Round, last, last+1))
	}
	text, err := a.readMap(ctx)
	if err != nil {
		return "", a.refuse("run ingest", "surface.md: "+err.Error()+": write it and check it with `loops surface check` before the attack is ingested")
	}
	return backlog.SurfaceSHA(text), 0
}

// attackLine is what an ingested attack says and what to do next.
func attackLine(doc qafile.Doc, ref string) string {
	if doc.Verdict != run.StatusFailed {
		return fmt.Sprintf("ingested %s: %s", ref, doc.Verdict)
	}
	var rows []string
	for _, it := range doc.Items {
		rows = append(rows, fmt.Sprintf("%s (%s)", it.ID, it.Finding))
	}
	return fmt.Sprintf("ingested %s: FAILED: %s; go back with `loops run phase plan`, put each row in surface.md as fix (or residual), have the plan approved again, then attack as round %d", ref, strings.Join(rows, ", "), doc.Round+1)
}
