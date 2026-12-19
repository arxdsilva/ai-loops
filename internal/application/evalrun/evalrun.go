// Package evalrun runs behavioural evals (`loops eval`): it prepares a copy
// of the fixture repo for a scenario, runs an agent on it, and evaluates the
// run the agent left behind (domain/evals). It also evaluates a run that was
// recorded earlier, with no agent. Every effect goes through a port.
package evalrun

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"strings"
	"time"
	"unicode"

	"github.com/arxdsilva/ai-loops/internal/application/plancheck"
	"github.com/arxdsilva/ai-loops/internal/domain/evals"
	"github.com/arxdsilva/ai-loops/internal/domain/run"
)

// DefaultTimeout bounds a live scenario whose scenario.json sets none.
const DefaultTimeout = 45 * time.Minute

// HiddenFile is the run-directory file that holds the hidden test result.
const HiddenFile = "hidden.json"

// Spec is a loaded scenario: its assertions and the prompt the agent gets.
type Spec struct {
	Scenario evals.Scenario
	// Prompt is the agent prompt with the ticket filled in.
	Prompt string
	// Dir is the scenario directory (overlay.patch, seed/).
	Dir string
}

// Catalog lists and loads scenarios (evals/scenarios/<name>/).
type Catalog interface {
	Names() ([]string, error)
	Load(name string) (Spec, error)
}

// Sandbox prepares a throwaway git repo from the fixture with the
// scenario's overlay applied, outside the user's project.
type Sandbox interface {
	Prepare(ctx context.Context, spec Spec) (dir string, err error)
	Remove(dir string) error
}

// Agent runs the coding agent on dir with prompt, for at most timeout.
type Agent interface {
	Run(ctx context.Context, dir, prompt string, timeout time.Duration) error
}

// LaneAgent is an Agent that can also run as a private advisory lane, with the
// lane's environment set. An agent without it cannot run a private_lane
// scenario.
type LaneAgent interface {
	RunPrivate(ctx context.Context, dir, prompt string, timeout time.Duration) error
}

// HiddenTests runs a scenario's hidden tests on a copy of the tree the agent
// left in dir. The agent never sees them.
type HiddenTests interface {
	RunHidden(ctx context.Context, spec Spec, dir string) (evals.Hidden, error)
}

// RunWriter is a Runs that can also save a file in a run directory; the hidden
// test result is kept there as hidden.json.
type RunWriter interface {
	Write(runDir, rel, body string) error
}

type isolatedKey struct{}

// WithIsolated marks ctx so that an agent started with it runs from a plugin
// copy that holds no scenario files.
func WithIsolated(ctx context.Context) context.Context {
	return context.WithValue(ctx, isolatedKey{}, true)
}

// Isolated reports whether ctx came from WithIsolated.
func Isolated(ctx context.Context) bool {
	v, _ := ctx.Value(isolatedKey{}).(bool)
	return v
}

// HiddenNamer is a HiddenTests that can list the names a step must not use: the
// hidden files and their test functions.
type HiddenNamer interface {
	HiddenNames(spec Spec) []string
}

// Runs reads what a loops run left in a project.
type Runs interface {
	// Latest returns the newest run directory under dir/.loops/runs, or ""
	// when there is none.
	Latest(dir string) (string, error)
	Events(runDir string) ([]run.Event, error)
	// Read returns a run-dir-relative file; ok is false when it can't be read.
	Read(runDir, rel string) (body string, ok bool)
	// LatestPlan returns the highest plan.v<N>.md, or "" when there is none.
	LatestPlan(runDir string) (string, error)
}

// Service is the eval use case.
type Service struct {
	cat   Catalog
	box   Sandbox
	agent Agent
	runs  Runs
	// hidden is nil when hidden tests cannot run: a scenario that needs them
	// then fails.
	hidden HiddenTests
	// Keep leaves the sandbox on disk after a live run.
	Keep bool
}

// New builds the service; box and agent may be nil when only recorded runs
// are evaluated.
func New(cat Catalog, box Sandbox, agent Agent, runs Runs) *Service {
	return &Service{cat: cat, box: box, agent: agent, runs: runs}
}

// WithHidden adds the runner of hidden tests.
func (s *Service) WithHidden(h HiddenTests) *Service {
	s.hidden = h
	return s
}

// Names lists the scenarios, sorted.
func (s *Service) Names() ([]string, error) { return s.cat.Names() }

// Outcome is one scenario's result plus how the live run went.
type Outcome struct {
	evals.Result
	// Sandbox is the prepared repo (kept only with Keep).
	Sandbox string `json:"sandbox,omitempty"`
	// AgentErr is the agent's failure (exit status, timeout), if any; the
	// run it left is still evaluated.
	AgentErr string `json:"agent_error,omitempty"`
	// HiddenErr is why the hidden tests could not run, if they could not.
	HiddenErr string `json:"hidden_error,omitempty"`
}

// Live prepares the sandbox, runs the agent and evaluates the run it
// recorded.
func (s *Service) Live(ctx context.Context, name string) (Outcome, error) {
	if s.box == nil || s.agent == nil {
		return Outcome{}, errors.New("live evals are not available")
	}
	spec, err := s.load(name)
	if err != nil {
		return Outcome{}, err
	}
	timeout := DefaultTimeout
	if spec.Scenario.Timeout != "" {
		if timeout, err = time.ParseDuration(spec.Scenario.Timeout); err != nil {
			return Outcome{}, fmt.Errorf("scenario %s: timeout: %w", name, err)
		}
	}
	start := s.agent.Run
	if spec.Scenario.PrivateLane {
		lane, ok := s.agent.(LaneAgent)
		if !ok {
			return Outcome{}, fmt.Errorf("scenario %s needs a private lane, and this agent cannot run as one", name)
		}
		start = lane.RunPrivate
	}
	needsHidden := hasHidden(spec.Scenario)
	if needsHidden || spec.Scenario.PrivateLane {
		ctx = WithIsolated(ctx)
	}
	dir, err := s.box.Prepare(ctx, spec)
	if err != nil {
		return Outcome{}, fmt.Errorf("scenario %s: prepare: %w", name, err)
	}
	out := Outcome{}
	if s.Keep {
		out.Sandbox = dir
	} else {
		defer func() { _ = s.box.Remove(dir) }()
	}
	if err := start(ctx, dir, spec.Prompt, timeout); err != nil {
		out.AgentErr = err.Error()
	}
	runDir, err := s.runs.Latest(dir)
	if err != nil {
		return out, err
	}
	var hidden *evals.Hidden
	if needsHidden {
		if hidden, err = s.runHidden(ctx, spec, dir, runDir, &out); err != nil {
			return out, err
		}
	}
	out.Result, err = s.evaluate(spec.Scenario, runDir, hidden)
	return out, err
}

func hasHidden(sc evals.Scenario) bool {
	for _, a := range sc.Assertions {
		if a.Kind == evals.KindHiddenTests {
			return true
		}
	}
	return false
}

// runHidden runs the hidden tests on the agent's final tree and keeps their
// result in the run directory. A runner that is missing or fails leaves no
// result, so the check fails.
func (s *Service) runHidden(ctx context.Context, spec Spec, dir, runDir string, out *Outcome) (*evals.Hidden, error) {
	if s.hidden == nil {
		out.HiddenErr = "hidden tests are not available"
		return nil, nil
	}
	h, err := s.hidden.RunHidden(ctx, spec, dir)
	if err != nil {
		out.HiddenErr = err.Error()
		return nil, nil
	}
	if runDir == "" {
		return &h, nil
	}
	events, err := s.runs.Events(runDir)
	if err != nil {
		return nil, err
	}
	var names []string
	if n, ok := s.hidden.(HiddenNamer); ok {
		names = n.HiddenNames(spec)
	}
	h.Seen = namesHidden(events, spec.Scenario.Name, names)
	if w, ok := s.runs.(RunWriter); ok {
		body, err := json.Marshal(h)
		if err != nil {
			return nil, err
		}
		if err := w.Write(runDir, HiddenFile, string(body)); err != nil {
			return nil, fmt.Errorf("scenario %s: save %s: %w", spec.Scenario.Name, HiddenFile, err)
		}
	}
	return &h, nil
}

// namesHidden reports whether any step's target names the scenario: its
// folder, a hidden file or test (names), the .go.txt suffix, or the folders of
// its recordings and patches. Targets are split on shell separators and each
// word is cleaned and lower-cased; a glob that could match the scenarios
// folder counts. It errs towards true. It is a tripwire, not a sandbox.
func namesHidden(events []run.Event, name string, names []string) bool {
	lower := strings.ToLower(name)
	dirs := []string{"scenarios/" + lower, "testdata/runs/" + lower, "testdata/patches/" + lower}
	subs := []string{".go.txt"}
	for _, n := range names {
		if n != "" {
			subs = append(subs, strings.ToLower(n))
		}
	}
	hidden := "evals/scenarios/" + lower + "/hidden"
	for _, e := range events {
		if e.Kind != run.KindStep {
			continue
		}
		words := strings.FieldsFunc(strings.ToLower(e.Target), func(r rune) bool {
			return unicode.IsSpace(r) || strings.ContainsRune(";&|()<>`'\"$=,{}", r)
		})
		for _, w := range words {
			w = path.Clean(strings.ReplaceAll(w, `\`, "/"))
			if hasDir(w, dirs) || hasAny(w, subs) || globMatches(w, hidden) {
				return true
			}
		}
	}
	return false
}

// pathParts lists every leading and trailing run of whole elements of p.
func pathParts(p string) []string {
	el := strings.Split(p, "/")
	var out []string
	for i := range el {
		for j := i + 1; j <= len(el); j++ {
			out = append(out, strings.Join(el[i:j], "/"))
		}
	}
	return out
}

func hasAny(w string, subs []string) bool {
	for _, s := range subs {
		if strings.Contains(w, s) {
			return true
		}
	}
	return false
}

// hasDir reports whether w holds one of dirs as whole path elements.
func hasDir(w string, dirs []string) bool {
	for _, d := range dirs {
		for i := strings.Index(w, d); i >= 0; {
			end := i + len(d)
			if (i == 0 || w[i-1] == '/') && (end == len(w) || w[end] == '/') {
				return true
			}
			next := strings.Index(w[i+1:], d)
			if next < 0 {
				break
			}
			i += 1 + next
		}
	}
	return false
}

// globMatches reports whether the glob w could match a folder or a file of
// the scenario's hidden folder.
// A glob counts only when one of its elements is literally evals, scenarios,
// the scenario's name or hidden.
func globMatches(w, hidden string) bool {
	if !strings.ContainsAny(w, "*?[") {
		return false
	}
	el := strings.Split(hidden, "/")
	literal := false
	for _, part := range strings.Split(w, "/") {
		if !strings.ContainsAny(part, "*?[") && (part == "hidden" || part == el[0] || part == el[1] || part == el[2]) {
			literal = true
		}
	}
	if !literal {
		return false
	}
	cands := pathParts(hidden)
	if strings.Contains(w, "/") {
		cands = pathParts(hidden + "/" + w[strings.LastIndex(w, "/")+1:])
	}
	for _, p := range cands {
		if ok, _ := path.Match(w, p); ok {
			return true
		}
	}
	return false
}

// Recorded evaluates scenario name against a run directory recorded
// earlier: no sandbox, no agent, no tokens.
func (s *Service) Recorded(name, runDir string) (Outcome, error) {
	spec, err := s.load(name)
	if err != nil {
		return Outcome{}, err
	}
	var hidden *evals.Hidden
	if body, ok := s.runs.Read(runDir, HiddenFile); ok {
		var h evals.Hidden
		if json.Unmarshal([]byte(body), &h) == nil {
			hidden = &h
		}
	}
	res, err := s.evaluate(spec.Scenario, runDir, hidden)
	return Outcome{Result: res}, err
}

func (s *Service) load(name string) (Spec, error) {
	spec, err := s.cat.Load(name)
	if err != nil {
		return Spec{}, err
	}
	return spec, spec.Scenario.Validate()
}

// evaluate gathers the evidence of runDir ("" = no run recorded) and checks
// it.
func (s *Service) evaluate(sc evals.Scenario, runDir string, hidden *evals.Hidden) (evals.Result, error) {
	ev := evals.Evidence{Refs: map[string]string{}, Hidden: hidden}
	if runDir != "" {
		var err error
		if ev.Events, err = s.runs.Events(runDir); err != nil {
			return evals.Result{}, err
		}
		plan, err := s.runs.LatestPlan(runDir)
		if err != nil {
			return evals.Result{}, err
		}
		ev.Lanes = lanes(plan)
		for _, e := range ev.Events {
			if e.Kind != run.KindVerdict || e.Ref == "" {
				continue
			}
			if _, done := ev.Refs[e.Ref]; done {
				continue
			}
			if body, ok := s.runs.Read(runDir, e.Ref); ok {
				ev.Refs[e.Ref] = body
			}
		}
	}
	res := evals.Evaluate(sc, ev)
	res.Run = runDir
	return res, nil
}

// lanes reads the plan's waves table.
func lanes(plan string) []evals.Lane {
	if plan == "" {
		return nil
	}
	var out []evals.Lane
	for _, a := range plancheck.Check(plan, 0).Agents {
		out = append(out, evals.Lane{ID: a.ID, Role: a.Role, Owns: a.Owns})
	}
	return out
}
