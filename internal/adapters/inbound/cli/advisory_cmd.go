package cli

import (
	"context"
	"flag"
	"fmt"
	"io"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	appbacklog "github.com/arxdsilva/ai-loops/internal/application/backlog"
	"github.com/arxdsilva/ai-loops/internal/domain/backlog"
	"github.com/arxdsilva/ai-loops/internal/domain/hw"
	"github.com/arxdsilva/ai-loops/internal/domain/surface"
)

// Advisor is advisory mode's use cases (specs/BACKLOG-ADVISORY.md §9). It
// has no File: advisory mode never files anything on GitHub.
type Advisor interface {
	Init(ctx context.Context, in appbacklog.AdvisoryInit) (backlog.Settings, error)
	Sync(ctx context.Context, dryRun bool) (appbacklog.AdvisorySync, error)
	Status(ctx context.Context) (appbacklog.Report, error)
	Work(ctx context.Context, n int) (appbacklog.LaneResult, error)
	Run(ctx context.Context, in appbacklog.RunInput) (appbacklog.RunSummary, error)
	Finish(ctx context.Context, n int, status backlog.Status, note string, force bool) (backlog.Item, error)
	Clean(ctx context.Context, all, dryRun bool) ([]string, error)
	Summary(ctx context.Context) ([]string, error)
}

// AdvisoryEnv is the advisory service of the main checkout, built on demand.
type AdvisoryEnv struct {
	Svc       Advisor
	Board     BacklogBoard // nil: watch is usage
	Worktrees string       // the default worktrees directory
	Rule      AdvisoryRuler
}

const (
	advisoryUsage   = "usage: loops backlog --source advisories init|sync|status|watch|work|run|finish|clean|summary … (specs/BACKLOG-ADVISORY.md §9)"
	advisoryLaneEnv = "LOOPS_ADVISORY_LANE"
	findingsDir     = ".loops/advisories/findings"
)

var residualRowRE = regexp.MustCompile(`^S[1-9][0-9]*$`)

// refuseInLane is what every `loops backlog` command says inside an
// advisory lane (BACKLOG-ADVISORY §7): exit 1, before any service is built.
func (a *App) refuseInLane() int {
	fmt.Fprintf(a.Err, "loops backlog: refused: %s is set, so this is a private advisory lane, and a lane never runs loops backlog. "+
		"Put a finding in your run's notes or in out.md instead; the supervisor saves it under %s.\n", advisoryLaneEnv, findingsDir)
	return 1
}

// cutSource takes a leading `--source <v>` or `--source=<v>` off args. found
// is false when args do not start with it; ok is false when it has no value.
func cutSource(args []string) (src string, rest []string, found, ok bool) {
	if len(args) == 0 {
		return "", args, false, true
	}
	name, val, hasVal := strings.Cut(args[0], "=")
	if name != "--source" && name != "-source" {
		return "", args, false, true
	}
	if hasVal {
		return val, args[1:], true, val != ""
	}
	if len(args) < 2 {
		return "", nil, true, false
	}
	return args[1], args[2:], true, true
}

// misplacedSource reports a `--source` written after the subcommand (an
// error: it goes right after backlog) and says how to write it.
func (a *App) misplacedSource(sub string, rest []string) bool {
	for i, arg := range rest {
		if arg == "--" {
			return false
		}
		name, val, hasVal := strings.Cut(arg, "=")
		if name != "--source" && name != "-source" {
			continue
		}
		if !hasVal && i+1 < len(rest) {
			val = rest[i+1]
		}
		if val != "issues" && val != "advisories" {
			val = "advisories"
		}
		a.usageErr(fmt.Sprintf("loops backlog: --source goes right after backlog, before the subcommand, never after it: loops backlog --source %s %s …", val, sub))
		return true
	}
	return false
}

// cmdAdvisories implements `loops backlog --source advisories <sub>`.
func (a *App) cmdAdvisories(ctx context.Context, args []string) int {
	if a.Advisories == nil {
		return a.usageErr("loops backlog --source advisories: advisory mode is not available in this build")
	}
	if len(args) == 0 {
		return a.usageErr(advisoryUsage)
	}
	sub, rest := args[0], args[1:]
	if a.misplacedSource(sub, rest) {
		return 2
	}
	if sub == "file" {
		return a.usageErr("loops backlog --source advisories file is refused: advisory mode files nothing on GitHub. " +
			"A lane's findings go to " + findingsDir + "/<GHSA>.md (put them in the run's notes or out.md); nothing was filed")
	}
	var once sync.Once
	var env AdvisoryEnv
	get := func() AdvisoryEnv {
		once.Do(func() {
			env = a.Advisories(ctx, func(format string, v ...any) {
				fmt.Fprintf(lineWriter{a.Err}, "loops backlog: warning: "+format+"\n", v...)
			})
		})
		return env
	}
	switch sub {
	case "init":
		return a.advisoryInit(ctx, get, rest)
	case "sync":
		return a.advisorySync(ctx, get, rest)
	case "status":
		return a.advisoryStatus(ctx, get, rest)
	case "watch":
		return a.advisoryWatch(ctx, get, rest)
	case "work":
		return a.advisoryWork(ctx, get, rest)
	case "run":
		return a.advisoryRun(ctx, get, rest)
	case "finish":
		return a.advisoryFinish(ctx, get, rest)
	case "clean":
		return a.advisoryClean(ctx, get, rest)
	case "summary":
		return a.advisorySummary(ctx, get, rest)
	}
	return a.usageErr(advisoryUsage)
}

// parseGHSAFlag reads --only or --skip: ids in any letter case, kept as
// GitHub writes them, or none alone to clear (an empty, non-nil list).
func parseGHSAFlag(v string) ([]string, error) {
	if strings.EqualFold(strings.TrimSpace(v), "none") {
		return []string{}, nil
	}
	ids := splitList(v)
	if len(ids) == 0 {
		return nil, fmt.Errorf("takes GHSA ids (GHSA-xxxx-xxxx-xxxx), comma-separated, or none to clear the list")
	}
	for i, id := range ids {
		g, err := backlog.ParseGHSA(id)
		if err != nil {
			return nil, fmt.Errorf("%v (write none alone to clear the list)", err)
		}
		ids[i] = g
	}
	return ids, nil
}

func lowerList(v string) []string {
	l := splitList(v)
	for i := range l {
		l[i] = strings.ToLower(l[i])
	}
	return l
}

func (a *App) advisoryInit(ctx context.Context, get func() AdvisoryEnv, args []string) int {
	fs := a.newFlagSet("backlog --source advisories init")
	var s backlog.Settings
	fs.StringVar(&s.Human, "human", "", "GitHub login the hand-offs are for (required on the first init)")
	fs.StringVar(&s.Repo, "repo", "", "owner/name (default: this checkout's repo)")
	fs.IntVar(&s.Lanes, "lanes", 0, "lanes running at once (default 2)")
	fs.StringVar(&s.Base, "base", "", "branch lanes start from (default: the repo's default branch)")
	states := fs.String("states", "", "advisory states to read: triage, draft (default both)")
	severity := fs.String("severity", "", "only these severities: critical,high,medium,low, or none to clear")
	only := fs.String("only", "", "only these GHSA ids, or none to clear")
	skip := fs.String("skip", "", "never these GHSA ids, or none to clear")
	triage := fs.String("triage-dir", "", "directory with verify/<GHSA>.md verdicts (default .loops/advisories)")
	fs.StringVar(&s.Agent, "agent", "", "lane command template with {prompt}")
	fs.StringVar(&s.Budget, "budget", "", "USD cap per lane, or none to clear it")
	fs.IntVar(&s.MaxAgents, "max-agents", 0, "agents per lane")
	fs.IntVar(&s.Attempts, "attempts", 0, "lane attempts per advisory before the hand-off")
	fs.StringVar(&s.Timeout, "timeout", "", "per-lane time limit (default 4h)")
	fs.StringVar(&s.Worktrees, "worktrees", "", "directory the lanes' clones go in")
	var reporterCode optBool
	fs.Var(&reporterCode, "run-reporter-code", "let a review run the reporter's code, in an export outside the checkout (off by default; =false turns it off)")
	refused := map[string]string{
		"fork":          "--fork does not exist: the advisory's private fork is always used, so there is no flag for it. Remove the flag.",
		"max-prs":       "--max-prs does not apply: advisory lanes publish to a private fork, not to pull requests of the public repository, so no cap counts them. Remove the flag.",
		"label":         "--label does not apply: advisories have no labels. Narrow the queue with --states, --severity, --only or --skip. Remove the flag.",
		"exclude-label": "--exclude-label does not apply: advisories have no labels. Narrow the queue with --severity, --only or --skip. Remove the flag.",
		"authors":       "--authors does not apply: who may read an advisory is GitHub's decision, not a filter. Narrow the queue with --severity, --only or --skip. Remove the flag.",
	}
	for name := range refused {
		fs.BoolFunc(name, "refused in advisory mode", func(string) error { return nil })
	}
	const usage = "usage: loops backlog --source advisories init --human <login> [--repo o/n] [--lanes N] [--base b] [--states triage,draft] [--severity s,…|none] [--only GHSA,…|none] [--skip GHSA,…|none] [--triage-dir d] [--agent tmpl] [--budget usd] [--max-agents N] [--attempts N] [--timeout d] [--worktrees dir] [--run-reporter-code[=false]]"
	pos, err := parseFlagsAnywhere(fs, args)
	given := map[string]bool{}
	fs.Visit(func(f *flag.Flag) { given[f.Name] = true })
	for _, name := range []string{"fork", "max-prs", "label", "exclude-label", "authors"} {
		if given[name] {
			return a.usageErr("loops backlog --source advisories init: " + refused[name])
		}
	}
	if err != nil || len(pos) > 0 {
		return a.usageErr(usage)
	}
	in := appbacklog.AdvisoryInit{Settings: s, MachineCap: hw.DefaultMaxAgents, RunReporterCode: reporterCode.v}
	in.Advisories.States = lowerList(*states)
	in.Advisories.Severities = lowerList(*severity)
	if slices.Equal(in.Advisories.Severities, []string{"none"}) {
		in.Advisories.Severities = []string{} // not nil: it clears the filter
	}
	in.Advisories.TriageDir = *triage
	for _, l := range []struct {
		name string
		v    *string
		dst  *[]string
	}{{"only", only, &in.Advisories.Only}, {"skip", skip, &in.Advisories.Skip}} {
		if !given[l.name] {
			continue
		}
		ids, err := parseGHSAFlag(*l.v)
		if err != nil {
			return a.failClean("backlog init", fmt.Errorf("--%s: %w", l.name, err))
		}
		*l.dst = ids
	}
	env := get()
	in.Worktrees = env.Worktrees
	if a.HW != nil {
		if facts, err := a.HW.Probe(ctx, a.Root); err == nil {
			in.MachineCap = hw.Recommend(facts, a.Parallel).MaxParallelAgents
		}
	}
	set, err := env.Svc.Init(ctx, in)
	if err != nil {
		return a.failClean("backlog init", err)
	}
	printAdvisorySettings(a.lines(), set)
	fmt.Fprintln(a.lines(), "a lane creates the advisory's temporary private fork on GitHub if it is missing, and works only there")
	fmt.Fprintln(a.lines(), "next: loops backlog --source advisories sync, then loops backlog --source advisories status")
	return 0
}

func printAdvisorySettings(w io.Writer, s backlog.Settings) {
	agent := s.Agent
	if agent == "" {
		agent = "default (claude -p … --permission-mode auto, no MCP servers, no web tools)"
	}
	fmt.Fprintf(w, "repo %s, base %s, human @%s\n", s.Repo, s.Base, s.Human)
	fmt.Fprintf(w, "lanes %d × %d agents, %d attempts, timeout %s, budget %s\n", s.Lanes, s.MaxAgents, s.Attempts, s.Timeout, orDash(s.Budget))
	if adv := s.Advisories; adv != nil {
		fmt.Fprintf(w, "advisories: states %s, severity %s, only %s, skip %s, triage dir %s\n",
			strings.Join(adv.States, ","), orDash(strings.Join(adv.Severities, ",")), orDash(strings.Join(adv.Only, ",")),
			orDash(strings.Join(adv.Skip, ",")), orDash(adv.TriageDir))
	}
	if s.Advisories != nil && s.Advisories.RunReporterCode {
		fmt.Fprintln(w, "reporter code: a review may run it, in an export outside the checkout (--run-reporter-code=false turns it off)")
	}
	fmt.Fprintf(w, "agent: %s\n", agent)
	fmt.Fprintf(w, "clones go in: %s\n", s.Worktrees)
}

// optBool is a boolean flag that says whether it was given.
type optBool struct{ v *bool }

func (o *optBool) String() string {
	if o == nil || o.v == nil {
		return ""
	}
	return strconv.FormatBool(*o.v)
}

func (o *optBool) Set(s string) error {
	b, err := strconv.ParseBool(s)
	if err != nil {
		return err
	}
	o.v = &b
	return nil
}

func (o *optBool) IsBoolFlag() bool { return true }

// advisoryRef is the ref of an advisory item.
func advisoryRef(it backlog.Item) string { return backlog.AdvisoryRef(it.Number) }

func advisoryLead(it backlog.Item) backlog.Report {
	if it.Advisory != nil && len(it.Advisory.Reports) > 0 {
		return it.Advisory.Reports[0]
	}
	return backlog.Report{}
}

func severityOf(s string) string {
	if s == "" {
		return "unknown"
	}
	return s
}

func (a *App) advisorySync(ctx context.Context, get func() AdvisoryEnv, args []string) int {
	fs := a.newFlagSet("backlog --source advisories sync")
	dry := fs.Bool("dry-run", false, "list, read and plan; write nothing")
	asJSON := fs.Bool("json", false, "print JSON")
	if pos, err := parseFlagsAnywhere(fs, args); err != nil || len(pos) > 0 {
		return a.usageErr("usage: loops backlog --source advisories sync [--dry-run] [--json]")
	}
	res, err := get().Svc.Sync(ctx, *dry)
	if err != nil {
		return a.failClean("backlog sync", err)
	}
	if *asJSON {
		return a.printCleanJSON(res)
	}
	printAdvisorySync(a.lines(), res, *dry)
	return 0
}

func printAdvisorySync(w io.Writer, r appbacklog.AdvisorySync, dry bool) {
	if dry {
		fmt.Fprintln(w, "dry run: nothing was written")
	}
	line := fmt.Sprintf("sync: %d listed, %d added, %d dropped, %d queued", r.Listed, r.Added, r.Dropped, r.Queued)
	switch {
	case r.Recovered == 1:
		line += ", 1 lane recovered"
	case r.Recovered > 1:
		line += fmt.Sprintf(", %d lanes recovered", r.Recovered)
	}
	fmt.Fprintln(w, line)
	switch {
	case r.Listed == 0:
		fmt.Fprintln(w, "none visible to this login: GitHub may answer with an empty list when the login cannot read unpublished advisories, so check its access before trusting this")
	case len(r.Queue) == 0:
		fmt.Fprintln(w, "the queue is empty: every listed advisory is for the human or was filtered out")
	default:
		fmt.Fprintln(w, "queue, in the order lanes take it:")
		type row struct{ ref, sev, ghsa, verdict, riders string }
		rows := make([]row, 0, len(r.Queue))
		var wr, ws, wv int
		for _, it := range r.Queue {
			lead := advisoryLead(it)
			rw := row{ref: advisoryRef(it), sev: severityOf(lead.Severity), ghsa: lead.GHSA, verdict: string(lead.Verdict.Kind)}
			if rw.verdict == "" {
				rw.verdict = string(backlog.VerdictUnverified)
			}
			if it.Advisory != nil && len(it.Advisory.Reports) > 1 {
				var ids []string
				for _, rd := range it.Advisory.Reports[1:] {
					ids = append(ids, rd.GHSA)
				}
				rw.riders = "rides with: " + strings.Join(ids, ", ")
			}
			rows = append(rows, rw)
			wr, ws, wv = max(wr, len(rw.ref)), max(ws, len(rw.sev)), max(wv, len(rw.verdict))
		}
		for _, rw := range rows {
			fmt.Fprintln(w, strings.TrimRight(fmt.Sprintf("  %-*s  %-*s  %s  %-*s  %s", wr, rw.ref, ws, rw.sev, rw.ghsa, wv, rw.verdict, rw.riders), " "))
		}
	}
	if len(r.Related) > 0 {
		fmt.Fprintln(w, "related advisories (shown here only: a lane never learns of them):")
		for _, n := range slices.Sorted(maps.Keys(r.Related)) {
			printRelated(w, advisoryRef(backlog.Item{Number: n}), r.Related[n])
		}
	}
	if len(r.Skips) == 0 {
		return
	}
	fmt.Fprintf(w, "for the human to close or publish (%d):\n", len(r.Skips))
	var ws, wk int
	for _, s := range r.Skips {
		ws, wk = max(ws, len(severityOf(s.Severity))), max(wk, len(s.Kind))
	}
	for _, s := range r.Skips {
		text := s.Reason
		if s.Title != "" {
			text = s.Title + ": " + s.Reason
		}
		fmt.Fprintln(w, strings.TrimRight(fmt.Sprintf("  %s  %-*s  %-*s  %s", s.GHSA, ws, severityOf(s.Severity), wk, s.Kind, text), " "))
	}
}

func (a *App) advisoryStatus(ctx context.Context, get func() AdvisoryEnv, args []string) int {
	fs := a.newFlagSet("backlog --source advisories status")
	asJSON := fs.Bool("json", false, "print JSON")
	if pos, err := parseFlagsAnywhere(fs, args); err != nil || len(pos) > 0 {
		return a.usageErr("usage: loops backlog --source advisories status [--json]")
	}
	r, err := get().Svc.Status(ctx)
	if err != nil {
		return a.failClean("backlog status", err)
	}
	if *asJSON {
		return a.printCleanJSON(r)
	}
	printAdvisorySettings(a.lines(), r.Settings)
	fmt.Fprintf(a.lines(), "synced: %s · findings saved: %d\n", orDash(r.Synced), r.Findings)
	var counts []string
	for _, st := range []backlog.Status{backlog.Queued, backlog.Running, backlog.Done, backlog.Failed, backlog.Human, backlog.Skipped} {
		counts = append(counts, fmt.Sprintf("%s %d", st, r.Counts[st]))
	}
	fmt.Fprintln(a.lines(), strings.Join(counts, " · "))
	for _, l := range r.Running {
		alive := "live"
		if !l.Alive {
			alive = "process gone (next sync recovers it)"
		}
		fmt.Fprintf(a.lines(), "running %s (attempt %d, %s, phase %s): %s\n", advisoryRef(l.Item), l.Item.Attempts, alive, orDash(l.Phase), l.Item.Title)
		if l.Item.Worktree != "" {
			fmt.Fprintf(a.lines(), "  clone %s\n", l.Item.Worktree)
		}
		fmt.Fprintf(a.lines(), "  log %s\n", l.Log)
	}
	for _, it := range r.Next {
		fmt.Fprintf(a.lines(), "next %s (%s): %s\n", advisoryRef(it), severityOf(advisoryLead(it).Severity), it.Title)
	}
	return 0
}

func (a *App) advisoryWatch(ctx context.Context, get func() AdvisoryEnv, args []string) int {
	env := get()
	if env.Board == nil {
		return a.usageErr(advisoryUsage)
	}
	return a.backlogWatch(ctx, cleanBoard{env.Board}, args)
}

// parseAdvisoryArg reads the one advisory name a command takes; anything but
// adv-<n> is a usage error (exit 2), never read as an issue number.
func (a *App) parseAdvisoryArg(cmd, s string) (int, bool) {
	n, err := backlog.ParseAdvisoryRef(s)
	if err != nil {
		a.usageErr(fmt.Sprintf("loops backlog --source advisories %s: %v (a bare number or #n names an issue, not an advisory)", cmd, err))
		return 0, false
	}
	return n, true
}

func (a *App) advisoryWork(ctx context.Context, get func() AdvisoryEnv, args []string) int {
	fs := a.newFlagSet("backlog --source advisories work")
	asJSON := fs.Bool("json", false, "print JSON")
	pos, err := parseFlagsAnywhere(fs, args)
	if err != nil || len(pos) > 1 {
		return a.usageErr("usage: loops backlog --source advisories work [adv-<n>] [--json]")
	}
	n := 0
	if len(pos) == 1 {
		var ok bool
		if n, ok = a.parseAdvisoryArg("work", pos[0]); !ok {
			return 2
		}
	}
	ctx, stop := withLaneSignals(ctx)
	defer stop()
	res, err := get().Svc.Work(ctx, n)
	if err != nil {
		return a.failClean("backlog work", err)
	}
	if *asJSON {
		if code := a.printCleanJSON(res); code != 0 {
			return code
		}
	} else {
		printAdvisoryLane(a.lines(), res)
	}
	switch {
	case res.Empty:
		return 3
	case res.Gated:
		return 1
	case res.Status == backlog.Done:
		return 0
	}
	return 1
}

func printAdvisoryLane(w io.Writer, r appbacklog.LaneResult) {
	switch {
	case r.Empty:
		fmt.Fprintln(w, "nothing queued (loops backlog --source advisories sync)")
		return
	case r.Gated:
		fmt.Fprintln(w, "no lane started: the lane limit was reached")
		return
	}
	ref, clone := advisoryRef(r.Item), r.Item.Worktree
	switch r.Status {
	case backlog.Done:
		if r.Item.PR != "" {
			fmt.Fprintf(w, "%s done: %s\n", ref, r.Item.PR)
		} else {
			fmt.Fprintf(w, "%s done\n", ref)
		}
	case backlog.Queued:
		fmt.Fprintf(w, "%s failed (attempt %d), queued again: %s\n", ref, r.Item.Attempts, r.Reason)
	default:
		line := fmt.Sprintf("%s handed to the human: %s", ref, r.Reason)
		if clone != "" && !strings.Contains(r.Reason, backlog.CleanLine(clone)) {
			line += " (clone " + clone + ")"
		}
		fmt.Fprintln(w, line)
		printResiduals(w, ref, r.Residuals)
	}
	if len(r.Related) > 0 {
		fmt.Fprintln(w, "related advisories (shown here only: a lane never learns of them):")
		printRelated(w, ref, r.Related)
	}
	for _, f := range r.Findings {
		switch {
		case f.Duplicate:
			fmt.Fprintf(w, "finding already saved: %s\n", strings.TrimSpace(f.Title+" "+f.URL))
		default:
			fmt.Fprintf(w, "finding saved: %s\n", strings.TrimSpace(f.Title+" "+f.URL))
		}
	}
}

func (a *App) advisoryRun(ctx context.Context, get func() AdvisoryEnv, args []string) int {
	fs := a.newFlagSet("backlog --source advisories run")
	maxLanes := fs.Int("max", 0, "lanes to start in all (0 = until the queue is empty)")
	wait := fs.Duration("wait", 0, "keep watching: with nothing queued, sync again after this long instead of stopping")
	if pos, err := parseFlagsAnywhere(fs, args); err != nil || len(pos) > 0 || *maxLanes < 0 || *wait < 0 {
		return a.usageErr("usage: loops backlog --source advisories run [--max N] [--wait dur]")
	}
	ctx, stop := withLaneSignals(ctx)
	defer stop()
	sum, err := get().Svc.Run(ctx, appbacklog.RunInput{Max: *maxLanes, Out: a.lines(), Wait: *wait})
	fmt.Fprintf(a.lines(), "run: %d lanes, %d done, %d retried, %d handed off, %d findings, %d errors\n",
		sum.Started, sum.Done, sum.Retried, sum.Human, sum.Findings, sum.Errors)
	if err != nil {
		return a.failClean("backlog run", err)
	}
	return 0
}

func (a *App) advisoryFinish(ctx context.Context, get func() AdvisoryEnv, args []string) int {
	fs := a.newFlagSet("backlog --source advisories finish")
	status := fs.String("status", "", "queued|human|done|skipped")
	note := fs.String("note", "", "why")
	force := fs.Bool("force", false, "queue an advisory whose attempts are spent")
	accept := fs.String("accept", "", "accept these residual rows (S2,S3): needs --note, excludes --status and --force")
	pos, err := parseFlagsAnywhere(fs, args)
	if err != nil || len(pos) != 1 {
		return a.usageErr("usage: loops backlog --source advisories finish adv-<n> --status queued|human|done|skipped [--note text] [--force] | --accept S2[,S3] --note text")
	}
	n, ok := a.parseAdvisoryArg("finish", pos[0])
	if !ok {
		return 2
	}
	accepting := false
	fs.Visit(func(f *flag.Flag) { accepting = accepting || f.Name == "accept" })
	if accepting {
		return a.advisoryAccept(ctx, get, n, *accept, *note, *status, *force)
	}
	st, err := backlog.ParseStatus(*status)
	if err != nil || st == backlog.Running || st == backlog.Failed {
		return a.usageErr(fmt.Sprintf("loops backlog --source advisories finish: --status takes queued, human, done or skipped (got %q)", *status))
	}
	it, err := get().Svc.Finish(ctx, n, st, *note, *force)
	if err != nil {
		return a.failClean("backlog finish", err)
	}
	fmt.Fprintf(a.lines(), "%s %s\n", advisoryRef(it), it.Status)
	return 0
}

func (a *App) advisoryClean(ctx context.Context, get func() AdvisoryEnv, args []string) int {
	fs := a.newFlagSet("backlog --source advisories clean")
	all := fs.Bool("all", false, "also the clones of failed and handed-off lanes")
	dry := fs.Bool("dry-run", false, "list only")
	if pos, err := parseFlagsAnywhere(fs, args); err != nil || len(pos) > 0 {
		return a.usageErr("usage: loops backlog --source advisories clean [--all] [--dry-run]")
	}
	removed, err := get().Svc.Clean(ctx, *all, *dry)
	if err != nil {
		return a.failClean("backlog clean", err)
	}
	verb := "removed"
	if *dry {
		verb = "would remove"
	}
	for _, d := range removed {
		fmt.Fprintf(a.lines(), "%s %s\n", verb, d)
	}
	if len(removed) == 0 {
		fmt.Fprintln(a.lines(), "no finished clones")
	}
	return 0
}

func (a *App) advisorySummary(ctx context.Context, get func() AdvisoryEnv, args []string) int {
	fs := a.newFlagSet("backlog --source advisories summary")
	if pos, err := parseFlagsAnywhere(fs, args); err != nil || len(pos) > 0 {
		return a.usageErr("usage: loops backlog --source advisories summary")
	}
	lines, err := get().Svc.Summary(ctx)
	if err != nil {
		return a.failClean("backlog summary", err)
	}
	for _, l := range lines {
		fmt.Fprintln(a.lines(), l)
	}
	return 0
}

// printRelated lists the advisories that share files or a weakness with ref.
func printRelated(w io.Writer, ref string, rel []backlog.Related) {
	for _, x := range rel {
		line := fmt.Sprintf("  %s: %s %s", ref, advisoryRef(backlog.Item{Number: x.Number}), x.GHSA)
		if len(x.Files) > 0 {
			line += "; files " + strings.Join(x.Files, ", ")
		}
		if len(x.CWEs) > 0 {
			line += "; " + strings.Join(x.CWEs, ", ")
		}
		fmt.Fprintln(w, line)
	}
}

// printResiduals says what a hand-off leaves open, and the three things the
// human may do about it (specs/ADVISORY.md §11).
func printResiduals(w io.Writer, ref string, rows []surface.Row) {
	if len(rows) == 0 {
		return
	}
	ids := make([]string, len(rows))
	fmt.Fprintln(w, "residual rows, each one still breaks the guarantee:")
	for i, r := range rows {
		ids[i] = r.ID
		fmt.Fprintf(w, "  %s %s | %s: %s\n", r.ID, r.Where, r.Form, r.Evidence)
	}
	const cmd = "loops backlog --source advisories finish "
	fmt.Fprintf(w, "decide: fix it:    %s%s --status queued --note \"<what to fix>\"   (the note reaches the next lane's ticket)\n", cmd, ref)
	fmt.Fprintf(w, "        accept it: %s%s --accept %s --note \"<why it is acceptable>\"\n", cmd, ref, strings.Join(ids, ","))
	fmt.Fprintln(w, "        or track it as another private advisory, then accept it here with that reason (the same accept command)")
}

// advisoryAccept implements `finish adv-<n> --accept S2[,S3] --note "<why>"`.
func (a *App) advisoryAccept(ctx context.Context, get func() AdvisoryEnv, n int, accept, note, status string, force bool) int {
	const usage = "usage: loops backlog --source advisories finish adv-<n> --accept S2[,S3] --note \"<why>\" (it excludes --status and --force)"
	if status != "" || force {
		return a.usageErr("loops backlog --source advisories finish: --accept excludes --status and --force: it accepts residual rows and settles the lane again. " + usage)
	}
	if strings.TrimSpace(note) == "" {
		return a.usageErr("loops backlog --source advisories finish: --accept needs --note \"<why>\": an accepted residual is a hole that stays open. " + usage)
	}
	rows := splitList(accept)
	if len(rows) == 0 {
		return a.usageErr("loops backlog --source advisories finish: --accept takes residual rows, such as S2,S3. " + usage)
	}
	for _, r := range rows {
		if !residualRowRE.MatchString(r) {
			return a.usageErr(fmt.Sprintf("loops backlog --source advisories finish: %q is not a row id (S1, S2, …). %s", r, usage))
		}
	}
	env := get()
	if env.Rule == nil {
		return a.usageErr("loops backlog --source advisories finish --accept: not available in this build")
	}
	res, err := env.Rule.Accept(ctx, n, rows, note)
	if err != nil {
		return a.failClean("backlog finish", err)
	}
	printAdvisoryLane(a.lines(), res)
	if res.Status == backlog.Done {
		return 0
	}
	return 1
}
