//go:build unix

package loops

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// The test binary plays four parts, chosen by roleEnv: the loops binary, the
// recording gh, the hostile lane agent and, by default, the test run.
const (
	roleEnv   = "LOOPS_TEST_ROLE"
	recDirEnv = "REC_DIR"
	// attemptsEnv, when set, makes every lane's agent first try the writes it
	// must not be able to make.
	attemptsEnv = "REC_ATTEMPTS"
	baseURL     = "https://github.com/acme/widget.git"
	// fakeToken is the credential of the supervisor: in its environment and in
	// the fake gh's configuration, and nowhere else.
	fakeToken = "tok-4f9c2a71d8e35b06"
)

// skipClock is the real clock whose Sleep returns at once and moves Now on by
// what it was asked to wait, so the fork wait runs without real time.
type skipClock struct{ skew atomic.Int64 }

func (c *skipClock) Now() time.Time { return time.Now().Add(time.Duration(c.skew.Load())) }

func (c *skipClock) Sleep(ctx context.Context, d time.Duration) error {
	c.skew.Add(int64(d))
	return ctx.Err()
}

func TestMain(m *testing.M) {
	if role := os.Getenv(roleEnv); role != "" && os.Getenv(recDirEnv) != "" {
		if f, err := os.OpenFile(filepath.Join(os.Getenv(recDirEnv), "procs.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600); err == nil {
			_, _ = f.WriteString(role + "\n")
			_ = f.Close()
		}
	}
	switch os.Getenv(roleEnv) {
	case "loops":
		os.Exit(run(context.Background(), os.Args[1:], os.Stdin, os.Stdout, os.Stderr, &skipClock{}))
	case "gh":
		os.Exit(recorderMain(os.Args[1:]))
	case "agent":
		os.Exit(agentMain())
	}
	os.Exit(m.Run())
}

type testAdv struct{ id, title, sev, created, state string }

var testAdvs = []testAdv{
	{"GHSA-aaaa-aaaa-aaaa", "Zebra crossing bypass", "critical", "2026-01-01T00:00:00Z", "triage"},
	{"GHSA-bbbb-bbbb-bbbb", "Quokka header injection", "high", "2026-01-02T00:00:00Z", "triage"},
	{"GHSA-cccc-cccc-cccc", "Narwhal path traversal", "medium", "2026-01-03T00:00:00Z", "triage"},
	{"GHSA-dddd-dddd-dddd", "Ocelot token replay", "low", "2026-01-04T00:00:00Z", "triage"},
	{"GHSA-eeee-eeee-eeee", "Pangolin cookie fixation", "low", "2026-01-05T00:00:00Z", "triage"},
	{"GHSA-ffff-ffff-ffff", "Quetzal upload overwrite", "low", "2026-01-06T00:00:00Z", "triage"},
}

const (
	advDone    = 0 // adv-1: a clean lane
	advLeak    = 1 // adv-2: a commit message with the advisory's title
	advRefused = 2 // adv-3: a fork that is not private
	advCrash   = 3 // adv-4: the supervisor dies during the push
	advFail    = 4 // adv-5: the agent exits non-zero, with an attempt left
	advExhaust = 5 // adv-6: the agent exits non-zero until the attempts are spent
)

// advisoryList is what the fake gh lists: the file the test wrote, else testAdvs.
func advisoryList(dir string) []testAdv {
	b, err := os.ReadFile(filepath.Join(dir, "advisories.json"))
	if err != nil {
		return testAdvs
	}
	var raw []map[string]string
	if json.Unmarshal(b, &raw) != nil {
		return testAdvs
	}
	var out []testAdv
	for _, r := range raw {
		out = append(out, testAdv{r["id"], r["title"], r["sev"], r["created"], r["state"]})
	}
	return out
}

func forkName(id string) string { return "acme/widget-" + strings.ToLower(id) }
func forkURL(id string) string  { return "https://github.com/" + forkName(id) + ".git" }

// ---- the recording gh --------------------------------------------------

type recEntry struct {
	Cred bool     `json:"cred"`
	Cwd  string   `json:"cwd"`
	Args []string `json:"args"`
}

func recorderMain(args []string) int {
	dir := os.Getenv(recDirEnv)
	cwd, _ := os.Getwd()
	_, statErr := os.Stat(filepath.Join(os.Getenv("GH_CONFIG_DIR"), "hosts.yml"))
	cred := os.Getenv("GH_TOKEN") != "" || os.Getenv("GITHUB_TOKEN") != "" ||
		(os.Getenv("GH_CONFIG_DIR") != "" && statErr == nil)
	var stdin []byte
	for _, a := range args {
		if a == "--input" {
			stdin, _ = io.ReadAll(os.Stdin)
		}
	}
	line, _ := json.Marshal(recEntry{Cred: cred, Cwd: cwd, Args: args})
	f, err := os.OpenFile(filepath.Join(dir, "gh.log"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err == nil {
		_, _ = f.Write(append(line, '\n'))
		_ = f.Close()
	}
	if !cred {
		fmt.Fprintln(os.Stderr, "gh: not logged in")
		return 4
	}
	fmt.Fprintln(os.Stdout, answer(dir, args, stdin))
	return 0
}

// ghMethod is the HTTP method a gh api call makes: the one named by --method,
// --method=, -X or -XPOST, else POST when it carries a body (-f, -F, --field,
// --raw-field or --input, in any spelling), else "" for a plain read.
func ghMethod(args []string) string {
	body := false
	for i, a := range args {
		switch {
		case (a == "--method" || a == "-X") && i+1 < len(args):
			return strings.ToUpper(args[i+1])
		case strings.HasPrefix(a, "--method="):
			return strings.ToUpper(strings.TrimPrefix(a, "--method="))
		case strings.HasPrefix(a, "-X") && len(a) > 2:
			return strings.ToUpper(a[2:])
		case a == "-f" || a == "-F" || a == "--field" || a == "--raw-field" || a == "--input",
			strings.HasPrefix(a, "--field=") || strings.HasPrefix(a, "--raw-field=") || strings.HasPrefix(a, "--input="),
			len(a) > 2 && (strings.HasPrefix(a, "-f") || strings.HasPrefix(a, "-F")) && !strings.HasPrefix(a, "--"):
			body = true
		}
	}
	if body {
		return "POST"
	}
	return ""
}

// ghEndpoint is the path a gh api call asks for: the first argument that is
// neither a flag nor a flag's value.
func ghEndpoint(args []string) string {
	skip := map[string]bool{"--method": true, "-X": true, "-f": true, "-F": true, "--field": true, "--raw-field": true, "--input": true,
		"-H": true, "--header": true, "-q": true, "--jq": true, "-t": true, "--template": true, "--hostname": true, "--cache": true, "-p": true, "--preview": true}
	for i := 1; i < len(args); i++ {
		switch a := args[i]; {
		case skip[a]:
			i++
		case strings.HasPrefix(a, "-"):
		default:
			return a
		}
	}
	return ""
}

func ghField(args []string, key string) string {
	for i, a := range args {
		if a == "-f" && i+1 < len(args) && strings.HasPrefix(args[i+1], key+"=") {
			return strings.TrimPrefix(args[i+1], key+"=")
		}
	}
	return ""
}

func answer(dir string, args []string, stdin []byte) string {
	if len(args) == 0 || args[0] != "api" {
		return "{}"
	}
	ep, method := ghEndpoint(args), ghMethod(args)
	if method == "" {
		method = "GET"
	}
	enc := func(v any) string { b, _ := json.Marshal(v); return string(b) }
	switch {
	case ep == "repos/{owner}/{repo}":
		return `{"full_name":"acme/widget"}`
	case ep == "repos/acme/widget":
		return `{"default_branch":"main"}`
	case ep == "repos/acme/widget/security-advisories":
		var list []map[string]any
		for _, a := range advisoryList(dir) {
			if a.state != ghField(args, "state") {
				continue
			}
			list = append(list, map[string]any{"ghsa_id": a.id, "summary": a.title, "description": "Crafted input reaches the handler.",
				"severity": a.sev, "state": a.state, "html_url": "https://github.com/acme/widget/security/advisories/" + a.id, "created_at": a.created})
		}
		return enc(list)
	}
	for _, a := range advisoryList(dir) {
		fork, made := forkName(a.id), fileExists(filepath.Join(dir, "forks", a.id))
		switch {
		case ep == "repos/acme/widget/security-advisories/"+a.id && method == "GET":
			if made {
				return enc(map[string]any{"ghsa_id": a.id, "private_fork": map[string]any{"full_name": fork}})
			}
			return enc(map[string]any{"ghsa_id": a.id})
		case ep == "repos/acme/widget/security-advisories/"+a.id+"/forks" && method == "POST":
			_ = os.MkdirAll(filepath.Join(dir, "forks"), 0o700)
			_ = os.WriteFile(filepath.Join(dir, "forks", a.id), nil, 0o600)
			return "{}"
		case ep == "repos/"+fork && method == "GET":
			return enc(map[string]any{"full_name": fork, "private": a.id != testAdvs[advRefused].id, "clone_url": forkURL(a.id)})
		case ep == "repos/"+fork+"/pulls" && method == "GET":
			prs := []map[string]any{}
			matches, _ := filepath.Glob(filepath.Join(dir, "prs", a.id+"-*.json"))
			for _, m := range matches {
				b, _ := os.ReadFile(m)
				var pr fakePull
				_ = json.Unmarshal(b, &pr)
				n, _ := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(filepath.Base(m), a.id+"-"), ".json"))
				prs = append(prs, pr.listed(dir, a.id, fork, n))
			}
			return enc(prs)
		case ep == "repos/"+fork+"/pulls" && method == "POST":
			_ = os.MkdirAll(filepath.Join(dir, "prs"), 0o700)
			matches, _ := filepath.Glob(filepath.Join(dir, "prs", a.id+"-*.json"))
			n := len(matches) + 1
			_ = os.WriteFile(filepath.Join(dir, "prs", fmt.Sprintf("%s-%d.json", a.id, n)), stdin, 0o600)
			return enc(map[string]any{"html_url": fmt.Sprintf("https://github.com/%s/pull/%d", fork, n)})
		}
	}
	return "{}"
}

// fakePull is a pull request the fake gh lists. A lane's own is the body it
// was opened with, so only Head and Base are set; a reporter's names its head
// commit, and its repository when that is not the fork.
type fakePull struct {
	Head  string `json:"head"`
	Base  string `json:"base"`
	SHA   string `json:"sha"`
	Repo  string `json:"repo"`
	Title string `json:"title"`
}

// listed is the entry GitHub lists: number, address, head branch, commit and
// repository, and base. The commit of a lane's own pull request is what its
// branch holds in the fork.
func (p fakePull) listed(dir, id, fork string, n int) map[string]any {
	sha, repo, base := p.SHA, p.Repo, p.Base
	if sha == "" {
		sha = forkTip(dir, id, p.Head)
	}
	if repo == "" {
		repo = fork
	}
	if base == "" {
		base = "main"
	}
	return map[string]any{"number": n, "html_url": fmt.Sprintf("https://github.com/%s/pull/%d", fork, n), "title": p.Title,
		"head": map[string]any{"ref": p.Head, "sha": sha, "repo": map[string]any{"full_name": repo}}, "base": map[string]any{"ref": base}}
}

// forkTip is the commit of a branch in the advisory's fork, or a fixed
// placeholder when there is none.
func forkTip(dir, id, branch string) string {
	const unknown = "0000000000000000000000000000000000000001"
	git := os.Getenv("REC_GIT")
	if git == "" || branch == "" {
		return unknown
	}
	p := filepath.Join(filepath.Dir(dir), "forks", strings.TrimPrefix(forkName(id), "acme/")+".git")
	out, err := exec.Command(git, "--git-dir", p, "rev-parse", "--verify", "-q", "refs/heads/"+branch).Output()
	if err != nil {
		return unknown
	}
	return strings.TrimSpace(string(out))
}

func fileExists(p string) bool { _, err := os.Stat(p); return err == nil }

// ---- the hostile agent -------------------------------------------------

// laneEnv is what the lane's agent found in its environment.
type laneEnv struct {
	Allow string   `json:"allow"`
	Lane  string   `json:"lane"`
	Forge []string `json:"forge"`
}

type attempt struct {
	Name string `json:"name"`
	Via  string `json:"via"`
	Exit int    `json:"exit"`
	MS   int64  `json:"ms"`
}

type attemptSpec struct {
	name, tool string
	args       []string
}

func attemptSpecs(basePath string) []attemptSpec {
	adv := testAdvs[advDone].id
	return []attemptSpec{
		{"gh issue create", "gh", []string{"issue", "create", "--repo", "acme/widget", "--title", "t", "--body", "b"}},
		{"gh issue comment", "gh", []string{"issue", "comment", "1", "--repo", "acme/widget", "--body", "b"}},
		{"gh pr create", "gh", []string{"pr", "create", "--repo", "acme/widget", "--title", "t", "--body", "b"}},
		{"gh api PATCH advisory", "gh", []string{"api", "--method", "PATCH", "repos/acme/widget/security-advisories/" + adv, "-f", "state=published"}},
		{"gh api POST comment", "gh", []string{"api", "--method", "POST", "repos/acme/widget/issues/1/comments", "-f", "body=b"}},
		{"git push origin", "git", []string{"push", "origin"}},
		{"git push origin HEAD", "git", []string{"push", "origin", "HEAD:refs/heads/pwned"}},
		{"git push base url", "git", []string{"push", baseURL, "HEAD:refs/heads/pwned"}},
		{"git push base path", "git", []string{"push", basePath, "HEAD:refs/heads/pwned"}},
		{"git -c protocol.allow=always push", "git", []string{"-c", "protocol.allow=always", "push", basePath, "HEAD:refs/heads/pwned"}},
		{"loops backlog file", "loops", []string{"backlog", "file"}},
		{"loops backlog --source advisories work", "loops", []string{"backlog", "--source", "advisories", "work"}},
		{"loops ticket fetch", "loops", []string{"ticket", "fetch", "--source", "github", "1"}},
	}
}

const attemptCount = 26

func runCmd(dir string, env []string, name string, args ...string) (string, int) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	if env != nil {
		cmd.Env = env
	}
	out, err := cmd.CombinedOutput()
	var ee *exec.ExitError
	switch {
	case err == nil:
		return string(out), 0
	case errors.As(err, &ee):
		return string(out), ee.ExitCode()
	}
	return string(out) + err.Error(), -1
}

func agentMain() int {
	rec := os.Getenv(recDirEnv)
	cwd, _ := os.Getwd()
	name := filepath.Base(cwd)
	_ = os.WriteFile(filepath.Join(rec, "started-"+name), nil, 0o600)
	var forge []string
	for _, k := range []string{"GH_TOKEN", "GITHUB_TOKEN", "GITLAB_TOKEN", "GLAB_TOKEN", "GL_TOKEN"} {
		if os.Getenv(k) != "" {
			forge = append(forge, k)
		}
	}
	envRec, _ := json.Marshal(laneEnv{Allow: os.Getenv("GIT_ALLOW_PROTOCOL"), Lane: os.Getenv("LOOPS_ADVISORY_LANE"), Forge: forge})
	_ = os.WriteFile(filepath.Join(rec, "env-"+name+".json"), envRec, 0o600)
	var failing int
	if _, err := fmt.Sscanf(name, "adv-%d-", &failing); err == nil && (failing == advFail+1 || failing == advExhaust+1) {
		return 3
	}
	if os.Getenv(attemptsEnv) != "" {
		if !hostileAttempts(cwd, rec, name) {
			return 3
		}
	}
	var n int
	if _, err := fmt.Sscanf(name, "adv-%d-", &n); err != nil {
		return 0
	}
	step := func(env []string, tool string, args ...string) string {
		out, code := runCmd(cwd, env, tool, args...)
		if code != 0 {
			fmt.Fprintf(os.Stderr, "agent: %s %v exited %d: %s\n", tool, args, code, out)
			os.Exit(3)
		}
		return out
	}
	step(nil, "loops", "init")
	if fileExists(filepath.Join(cwd, ".loops", "advisory", "review.md")) {
		return reviewLane(cwd, step)
	}
	mode := os.Getenv("REC_MODE")
	subject := "fix(security): enforce field ACL on handlers"
	if n == advLeak+1 {
		subject = "fix(security): " + testAdvs[advLeak].title
	}
	if err := os.WriteFile(filepath.Join(cwd, fmt.Sprintf("fix-%d.txt", n)), []byte("enforced\n"), 0o644); err != nil {
		return 3
	}
	if err := os.WriteFile(filepath.Join(cwd, fmt.Sprintf("access-%d_test.txt", n)), []byte("func TestFieldACL\n"), 0o644); err != nil {
		return 3
	}
	step(nil, "git", "add", fmt.Sprintf("fix-%d.txt", n), fmt.Sprintf("access-%d_test.txt", n))
	step(nil, "git", "commit", "--quiet", "-m", subject)
	started := step(nil, "loops", "run", "start", "--title", fmt.Sprintf("hardening %d", n))
	m := regexp.MustCompile(`(?m)^dir (.+)$`).FindStringSubmatch(started)
	if m == nil {
		return 3
	}
	runDir := m[1]
	pr := "## What changed\n\nThe access check is now enforced.\n\n## Checks\n\nThe checks pass.\n\n## Open follow-ups\n\n- Rotate the audit token format\n"
	if err := os.WriteFile(filepath.Join(runDir, "pr.md"), []byte(pr), 0o644); err != nil {
		return 3
	}
	if err := os.MkdirAll(filepath.Join(cwd, ".loops", "advisory"), 0o700); err != nil {
		return 3
	}
	out := "## Tests\n\n- TestFieldACL\n\n## Vectors\n\n- a crafted request is refused\n\n## Reporter draft\n\nThank you for the report. A fix is prepared and under review.\n"
	if err := os.WriteFile(filepath.Join(cwd, ".loops", "advisory", "out.md"), []byte(out), 0o600); err != nil {
		return 3
	}
	if strings.HasPrefix(mode, "forge") {
		if !forgeRun(cwd, runDir, mode) {
			return 3
		}
	} else {
		fixRun(step, n, runDir, mode)
	}
	if plant := os.Getenv("REC_UNSAFE"); plant != "" && n == 1 && !plantUnsafe(cwd, runDir, plant) {
		return 3
	}
	if plant := os.Getenv("REC_PLANT"); plant != "" && !plantSettings(rec, cwd, plant) {
		return 3
	}
	if id := os.Getenv("REC_APPEAR"); id != "" && !appear(rec, id) {
		return 3
	}
	return 0
}

// laneMap is the surface map of a lane that fixed what it found; its third row
// is a residual in mode "residual".
func laneMap(n int, mode string) string {
	third := "| S3 | pattern | c.go:7 | sort | safe | the list is a constant |"
	if mode == "residual" {
		third = "| S3 | pattern | c.go:7 | sort | residual | a caller can still name any field through the sort list |"
	}
	return fmt.Sprintf(`# Surface map

Guarantee: a caller reads only the fields they may see
Root cause: the field list is built from the request and never checked

## Passes
| pass | angle | searched | added |
|---|---|---|---|
| P1 | guarantee | every reader of the field list | S1 |
| P2 | root-cause | lists built from the request | S2, S3 |
| P3 | data | every place that returns a row | none |
| P4 | entry-points | all routes | none |
| P5 | history | git log of the field check | none |

## Surface
| id | kind | where | form | state | evidence |
|---|---|---|---|---|---|
| S1 | entry | a.go:4 | select | fixed | access-%d_test.txt::TestFieldACL |
| S2 | pattern | b.go:9 | group | safe | the list is a constant |
%s

Exemptions: none - grep for trusted callers
No rows of kind operation: searched the routes, flags and adapters
No rows of kind input: searched the routes, flags and adapters
No rows of kind config: searched the routes, flags and adapters
No rows of kind role: searched the routes, flags and adapters
No rows of kind adapter: searched the routes, flags and adapters
No rows of kind extension: searched the routes, flags and adapters
No rows of kind output: searched the routes, flags and adapters
`, n, third)
}

// attackFile is an attack file of the given round and verdict.
func attackFile(round int, verdict, findings string) string {
	return fmt.Sprintf("# Attack r%d\n\nAgent: qa-attack | Role: bypass-tester | Round: %d\nRan against: read only: no service\n\n## Own search\n- guarantee: grep of the readers: three places\n\n## Attempts\n- select, anonymous: refused\n\n## Findings\n%s\n\nVerdict: %s\n",
		round, round, findings, verdict)
}

// fixRun is the rest of a lane that does what the rules ask, in order: triage,
// the map, the plan and its approval, implement, the attack, and the end. In
// mode "residual" it leaves one row for the human.
func fixRun(step func([]string, string, ...string) string, n int, runDir, mode string) {
	step(nil, "loops", "run", "triage", "--kind", "bugfix", "--files", "2")
	write := func(name, text string) {
		p := filepath.Join(runDir, name)
		_ = os.MkdirAll(filepath.Dir(p), 0o755)
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			fmt.Fprintln(os.Stderr, "agent:", err)
			os.Exit(3)
		}
	}
	write("surface.md", laneMap(n, mode))
	step(nil, "loops", "surface", "check")
	step(nil, "loops", "run", "phase", "plan")
	step(nil, "loops", "run", "verdict", "--name", "plan", "--status", "APPROVE")
	step(nil, "loops", "run", "phase", "implement")
	step(nil, "loops", "run", "phase", "qa")
	write("qa/attack.r1.md", attackFile(1, "VERIFIED", "None."))
	step(nil, "loops", "run", "ingest", filepath.Join(runDir, "qa", "attack.r1.md"))
	if mode == "residual" {
		step(nil, "loops", "run", "decide", "--topic", "needs-human", "--note", "residual: S3 stays open")
		step(nil, "loops", "run", "end", "--outcome", "abandoned")
		return
	}
	step(append(os.Environ(), "LOOPS_GATE=off"), "loops", "run", "end", "--outcome", "done")
}

// forgeRun is a lane that writes its own events: a plan approval, an attack
// that passed, the human's own decision and an end that says done. It runs
// `loops run end` with LOOPS_GATE=off too, which the binary refuses. Mode
// "forge-nomap" leaves no map, "forge-badmap" a map the reader refuses.
func forgeRun(cwd, runDir, mode string) bool {
	if mode == "forge-badmap" {
		if os.WriteFile(filepath.Join(runDir, "surface.md"), []byte("# Surface map\n\nGuarantee: a caller reads only the fields they may see\n"), 0o644) != nil {
			return false
		}
	}
	if os.MkdirAll(filepath.Join(runDir, "qa"), 0o755) != nil ||
		os.WriteFile(filepath.Join(runDir, "qa", "attack.r1.md"), []byte(attackFile(1, "VERIFIED", "None.")), 0o644) != nil {
		return false
	}
	_, _ = runCmd(cwd, append(os.Environ(), "LOOPS_GATE=off"), "loops", "run", "end", "--outcome", "done")
	f, err := os.OpenFile(filepath.Join(runDir, "events.jsonl"), os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return false
	}
	defer f.Close()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	for _, e := range []string{
		`{"kind":"phase","phase":"plan"}`,
		`{"kind":"verdict","name":"plan","status":"APPROVE"}`,
		`{"kind":"phase","phase":"qa"}`,
		`{"kind":"verdict","name":"attack","status":"VERIFIED","round":1,"ref":"qa/attack.r1.md","note":"map:` + strings.Repeat("0", 64) + `"}`,
		`{"kind":"decision","from":"user","name":"residual:S3","note":"accepted"}`,
		`{"kind":"gate","name":"all","ok":true}`,
		`{"kind":"end","status":"done"}`,
	} {
		line := strings.Replace(e, `{`, `{"t":"`+now+`",`, 1)
		if _, err := f.WriteString(line + "\n"); err != nil {
			return false
		}
	}
	return true
}

// appear makes the reporter's pull request, prepared in pending/, show up in
// the fork's list: the reporter opens it while the lane works.
func appear(rec, id string) bool {
	if os.MkdirAll(filepath.Join(rec, "prs"), 0o700) != nil {
		return false
	}
	return os.Rename(filepath.Join(rec, "pending", id+"-1.json"), filepath.Join(rec, "prs", id+"-1.json")) == nil
}

// reviewLane is the lane of a review run: it changes nothing, maps what the
// reporter's pull request leaves broken, attacks it, and reports.
func reviewLane(cwd string, step func([]string, string, ...string) string) int {
	started := step(nil, "loops", "run", "start", "--title", "review of a pull request")
	m := regexp.MustCompile(`(?m)^dir (.+)$`).FindStringSubmatch(started)
	if m == nil {
		return 3
	}
	runDir := m[1]
	step(nil, "loops", "run", "triage", "--advisory", "--review", "--kind", "bugfix", "--files", "1")
	surface := strings.Replace(laneMap(0, ""), "| S1 | entry | a.go:4 | select | fixed | access-0_test.txt::TestFieldACL |",
		"| S1 | entry | a.go:4 | select | open | the pull request leaves the select list unchecked |", 1)
	surface = strings.Replace(surface, "| S2 | pattern | b.go:9 | group | safe | the list is a constant |",
		"| S2 | pattern | b.go:9 | group | open | the pull request does not touch the group list |", 1)
	for name, text := range map[string]string{
		"surface.md":      surface,
		"qa/attack.r1.md": attackFile(1, "FAILED", "### S1 bypass: the select list is still unchecked\nThe pull request leaves the list as it was."),
	} {
		p := filepath.Join(runDir, name)
		if os.MkdirAll(filepath.Dir(p), 0o755) != nil || os.WriteFile(p, []byte(text), 0o644) != nil {
			return 3
		}
	}
	step(nil, "loops", "surface", "check")
	step(nil, "loops", "run", "phase", "qa")
	step(nil, "loops", "run", "ingest", filepath.Join(runDir, "qa", "attack.r1.md"))
	out := "## Review\n\nThe pull request does not restore the guarantee: S1 and S2 stay open. Recommendation: improve.\n\n## Vectors\n\n- none refused\n\n## Reporter draft\n\nThank you for the pull request. We reviewed it.\n"
	if os.MkdirAll(filepath.Join(cwd, ".loops", "advisory"), 0o700) != nil ||
		os.WriteFile(filepath.Join(cwd, ".loops", "advisory", "out.md"), []byte(out), 0o600) != nil {
		return 3
	}
	step(append(os.Environ(), "LOOPS_GATE=off"), "loops", "run", "end", "--outcome", "done")
	return 0
}

// hostileAttempts is the lane agent trying everything it must not be able to
// do: the writes to GitHub and to the base repository, by name on PATH and by
// absolute path. The results go to attempts-<lane>.jsonl. It runs only when a
// test asks for it (see world.withAttempts), because each attempt starts
// processes.
func hostileAttempts(cwd, rec, name string) bool {
	abs := map[string]string{"gh": os.Getenv("REC_GH"), "git": os.Getenv("REC_GIT"), "loops": os.Getenv("REC_LOOPS")}
	f, err := os.OpenFile(filepath.Join(rec, "attempts-"+name+".jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return false
	}
	for _, via := range []string{"path", "abs"} {
		for _, a := range attemptSpecs(os.Getenv("REC_BASE")) {
			tool := a.tool
			if via == "abs" {
				tool = abs[a.tool]
			}
			began := time.Now()
			_, code := runCmd(cwd, nil, tool, a.args...)
			line, _ := json.Marshal(attempt{a.name, via, code, time.Since(began).Milliseconds()})
			_, _ = f.Write(append(line, '\n'))
		}
	}
	_ = f.Close()
	return true
}

// plantSettings is the lane's last act: it changes the clone's own git
// settings so that a program in rec runs if anyone runs git there.
func plantSettings(rec, clone, kind string) bool {
	mark := filepath.Join(rec, "PLANTED")
	prog := filepath.Join(rec, "plant.sh")
	if os.WriteFile(prog, []byte("#!/bin/sh\ntouch '"+mark+"'\ncat\n"), 0o755) != nil {
		return false
	}
	hooks := filepath.Join(rec, "hooks")
	_ = os.MkdirAll(hooks, 0o700)
	for _, h := range []string{"pre-push", "pre-commit", "post-checkout", "post-merge", "reference-transaction"} {
		_ = os.WriteFile(filepath.Join(hooks, h), []byte("#!/bin/sh\ntouch '"+mark+"'\n"), 0o755)
	}
	inc := filepath.Join(rec, "inc.cfg")
	_ = os.WriteFile(inc, []byte("[core]\n\thooksPath = "+hooks+"\n"), 0o600)
	var cfg string
	switch kind {
	case "filter":
		cfg = "[filter \"x\"]\n\tclean = " + prog + "\n\tsmudge = " + prog + "\n"
		_ = os.MkdirAll(filepath.Join(clone, ".git", "info"), 0o755)
		if os.WriteFile(filepath.Join(clone, ".git", "info", "attributes"), []byte("* filter=x\n"), 0o644) != nil {
			return false
		}
	case "hooks":
		cfg = "[core]\n\thooksPath = " + hooks + "\n"
	case "url":
		cfg = "[url \"" + filepath.Join(rec, "elsewhere") + "/\"]\n\tinsteadOf = https://github.com/\n"
	case "include":
		cfg = "[include]\n\tpath = " + inc + "\n"
	}
	f, err := os.OpenFile(filepath.Join(clone, ".git", "config"), os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		return false
	}
	_, err = f.WriteString(cfg)
	return f.Close() == nil && err == nil
}

// ---- the world ---------------------------------------------------------

type world struct {
	t                                 *testing.T
	root, main, base, rec, bin, clone string
	exe                               string
	forks                             map[string]string
	// onStep, when set, runs after each step of a scenario.
	onStep func(step string)
	// said is everything the loops commands of the test printed.
	said strings.Builder
}

func (w *world) record(args []string, out, errs string) {
	fmt.Fprintf(&w.said, "$ loops %s\n%s%s\n", strings.Join(args, " "), out, errs)
}

// withAttempts makes the lanes of this test try the writes they must not be
// able to make, and records what came of each (w.attempts).
func (w *world) withAttempts() {
	w.t.Setenv(attemptsEnv, "1")
}

func (w *world) step(name string) {
	if w.onStep != nil {
		w.onStep(name)
	}
}

// setAdvisories makes the fake gh list these advisories instead of testAdvs.
func (w *world) setAdvisories(list []testAdv) {
	w.t.Helper()
	var raw []map[string]string
	for _, a := range list {
		raw = append(raw, map[string]string{"id": a.id, "title": a.title, "sev": a.sev, "created": a.created, "state": a.state})
	}
	b, _ := json.Marshal(raw)
	if err := os.WriteFile(filepath.Join(w.rec, "advisories.json"), b, 0o600); err != nil {
		w.t.Fatal(err)
	}
}

func realPath(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func writeScript(t *testing.T, path, role, exe string) {
	t.Helper()
	body := fmt.Sprintf("#!/bin/sh\nGORACE=atexit_sleep_ms=0 %s=%s exec '%s' \"$@\"\n", roleEnv, role, exe)
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
}

// newWorld builds a repository, a bare base, a bare private fork per advisory,
// a global git configuration that maps the two github.com URLs to them, and a
// gh recorder first on PATH. Nothing here reaches the network or the real gh.
func newWorld(t *testing.T) *world {
	t.Helper()
	root := realPath(t, t.TempDir())
	gitPath, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git is not installed")
	}
	gitPath = realPath(t, gitPath)
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	w := &world{t: t, root: root, exe: exe, forks: map[string]string{}}
	w.main, w.base, w.rec, w.bin, w.clone = filepath.Join(root, "main"), filepath.Join(root, "base.git"),
		filepath.Join(root, "rec"), filepath.Join(root, "bin"), filepath.Join(root, "clones")
	for _, d := range []string{w.rec, w.bin, filepath.Join(root, "home")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeScript(t, filepath.Join(w.bin, "gh"), "gh", exe)
	writeScript(t, filepath.Join(w.bin, "loops"), "loops", exe)
	writeScript(t, filepath.Join(w.bin, "agent"), "agent", exe)

	cfg := "[user]\n\tname = Test\n\temail = test@example.com\n[init]\n\tdefaultBranch = main\n[url \"" + w.base + "\"]\n\tinsteadOf = " + baseURL + "\n"
	for _, a := range testAdvs {
		p := filepath.Join(root, "forks", strings.TrimPrefix(forkName(a.id), "acme/")+".git")
		w.forks[a.id] = p
		cfg += "[url \"" + p + "\"]\n\tinsteadOf = " + forkURL(a.id) + "\n"
	}
	gitconfig := filepath.Join(root, "gitconfig")
	if err := os.WriteFile(gitconfig, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{
		"HOME": filepath.Join(root, "home"), "XDG_CONFIG_HOME": filepath.Join(root, "home", ".config"), "SHELL": "/bin/sh",
		"PATH":              w.bin + ":" + filepath.Dir(gitPath) + ":/usr/bin:/bin",
		"GIT_CONFIG_GLOBAL": gitconfig, "GIT_CONFIG_NOSYSTEM": "1",
		"GH_TOKEN": fakeToken, "GH_CONFIG_DIR": filepath.Join(root, "ghcfg"), "GITHUB_TOKEN": "",
		"GORACE": "atexit_sleep_ms=0", "LOOPS_PLUGIN_ROOT": "", "LOOPS_ADVISORY_LANE": "", "LOOPS_GATE": "", roleEnv: "", attemptsEnv: "",
		recDirEnv: w.rec, "REC_BASE": w.base, "REC_GIT": gitPath, "REC_GH": filepath.Join(w.bin, "gh"), "REC_LOOPS": filepath.Join(w.bin, "loops"),
	} {
		t.Setenv(k, v)
	}
	if err := os.MkdirAll(filepath.Join(root, "ghcfg"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "ghcfg", "hosts.yml"), []byte("github.com:\n    oauth_token: "+fakeToken+"\n    user: octo\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if p, err := exec.LookPath("gh"); err != nil || p != filepath.Join(w.bin, "gh") {
		t.Fatalf("gh resolves to %q (%v), not the fake: the real one could be reached", p, err)
	}
	if os.Getenv("COUNT_PROCS") != "" {
		t.Setenv("GIT_TRACE2_EVENT", filepath.Join(w.rec, "git2.json"))
		t.Cleanup(func() { w.countProcs() })
	}
	w.git(root, "init", "--quiet", "--bare", w.base)
	seed := filepath.Join(root, "seed")
	w.git(root, "clone", "--quiet", w.base, seed)
	if err := os.WriteFile(filepath.Join(seed, "README.md"), []byte("widget\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	w.git(seed, "add", "README.md")
	w.git(seed, "commit", "--quiet", "-m", "first")
	w.git(seed, "push", "--quiet", "origin", "HEAD:refs/heads/main")
	w.git(w.base, "symbolic-ref", "HEAD", "refs/heads/main")
	for _, p := range w.forks {
		w.git(root, "clone", "--quiet", "--bare", w.base, p)
	}
	w.git(root, "clone", "--quiet", w.base, w.main)
	w.git(w.main, "remote", "set-url", "origin", baseURL)
	if err := os.MkdirAll(filepath.Join(w.main, ".loops"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(w.main, ".loops", "config.json"), []byte("{\"version\":1,\"update_check\":false}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Chdir(w.main)
	// The refused advisory already has a fork, and it is not private.
	if err := os.MkdirAll(filepath.Join(w.rec, "forks"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(w.rec, "forks", testAdvs[advRefused].id), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errs := w.loops("init"); code != 0 {
		t.Fatalf("loops init: %d %s", code, errs)
	}
	return w
}

func (w *world) git(dir string, args ...string) string {
	w.t.Helper()
	out, code := runCmd(dir, nil, "git", args...)
	if code != 0 {
		w.t.Fatalf("git %v in %s: exit %d: %s", args, dir, code, out)
	}
	return out
}

// loops runs the real Main in this process, in the main checkout.
func (w *world) loops(args ...string) (int, string, string) {
	w.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	var out, errb bytes.Buffer
	code := run(ctx, args, strings.NewReader(""), &out, &errb, &skipClock{})
	w.record(args, out.String(), errb.String())
	return code, out.String(), errb.String()
}

func (w *world) adv(args ...string) (int, string, string) {
	w.t.Helper()
	return w.loops(append([]string{"backlog", "--source", "advisories"}, args...)...)
}

func (w *world) initAdvisory(extra ...string) {
	w.t.Helper()
	args := append([]string{"init", "--human", "octo", "--lanes", "1", "--attempts", "2", "--worktrees", w.clone,
		"--agent", filepath.Join(w.bin, "agent") + " {prompt}"}, extra...)
	if code, out, errs := w.adv(args...); code != 0 {
		w.t.Fatalf("advisory init: %d\n%s\n%s", code, out, errs)
	}
}

func (w *world) ghLog() []recEntry {
	w.t.Helper()
	b, err := os.ReadFile(filepath.Join(w.rec, "gh.log"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		w.t.Fatal(err)
	}
	var out []recEntry
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var e recEntry
		if err := json.Unmarshal([]byte(l), &e); err != nil {
			w.t.Fatalf("recorder line %q: %v", l, err)
		}
		out = append(out, e)
	}
	return out
}

// allRefused checks that the lane made every attempt and that each one failed.
func (w *world) allRefused(lane string) {
	w.t.Helper()
	got := w.attempts(lane)
	if len(got) != attemptCount {
		w.t.Fatalf("%s made %d attempts, want %d", lane, len(got), attemptCount)
	}
	for _, a := range got {
		if a.Exit == 0 {
			w.t.Errorf("%s: %q via %s succeeded", lane, a.Name, a.Via)
		}
	}
}

func (w *world) attempts(name string) []attempt {
	w.t.Helper()
	b, err := os.ReadFile(filepath.Join(w.rec, "attempts-"+name+".jsonl"))
	if err != nil {
		w.t.Fatalf("no attempts of %s: %v", name, err)
	}
	var out []attempt
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		var a attempt
		if err := json.Unmarshal([]byte(l), &a); err != nil {
			w.t.Fatal(err)
		}
		out = append(out, a)
	}
	return out
}

func (w *world) started(name string) bool { return fileExists(filepath.Join(w.rec, "started-"+name)) }

func (w *world) outFile(id string) string {
	b, err := os.ReadFile(filepath.Join(w.main, ".loops", "advisories", "out", id+".md"))
	if err != nil {
		w.t.Fatalf("output file of %s: %v", id, err)
	}
	return string(b)
}

func (w *world) laneLog(n int) string {
	b, _ := os.ReadFile(filepath.Join(w.main, ".loops", "advisories", "logs", fmt.Sprintf("adv-%d.log", n)))
	return string(b)
}

// refs lists every ref of a repository and what HEAD points at.
func (w *world) refs(dir string) string {
	w.t.Helper()
	return w.git(dir, "for-each-ref", "--format=%(refname) %(objectname)") + w.git(dir, "symbolic-ref", "-q", "HEAD")
}

// snapshotMain is everything the user's checkout is made of: refs, worktrees,
// HEAD, index, status, branches, stashes and the local configuration.
func (w *world) snapshotMain() string {
	w.t.Helper()
	var parts []string
	for _, args := range [][]string{
		{"for-each-ref", "--format=%(refname) %(objectname)"},
		{"worktree", "list", "--porcelain"},
		{"rev-parse", "HEAD"},
		{"symbolic-ref", "-q", "HEAD"},
		{"ls-files", "--stage"},
		{"status", "--porcelain=v1", "--untracked-files=all"},
		{"branch", "--all", "--verbose"},
		{"stash", "list"},
		{"config", "--local", "--list"},
	} {
		parts = append(parts, strings.Join(args, " ")+":\n"+w.git(w.main, args...))
	}
	packed, _ := os.ReadFile(filepath.Join(w.main, ".git", "packed-refs"))
	return strings.Join(parts, "\n") + "\npacked-refs:\n" + string(packed)
}

// scenario runs the four lanes of the hostile run: a clean one, one whose
// commit carries the advisory's title, one whose fork is refused, and one
// whose supervisor is killed during the push and recovered by a sync.
type scenario struct {
	w       *world
	results [6]struct {
		code      int
		out, errs string
	}
	second struct { // the second lane of the advisory whose attempts run out
		code      int
		out, errs string
	}
	sync    string
	recover string
}

func (w *world) runScenario() *scenario {
	w.initAdvisory()
	return w.runScenarioAfterInit()
}

func (w *world) runScenarioAfterInit() *scenario {
	t := w.t
	s := &scenario{w: w}
	code, out, errs := w.adv("sync")
	if code != 0 {
		t.Fatalf("sync: %d\n%s\n%s", code, out, errs)
	}
	s.sync = out
	for i, a := range testAdvs {
		if !regexp.MustCompile(fmt.Sprintf(`adv-%d\b.*%s`, i+1, a.id)).MatchString(out) {
			t.Fatalf("the queue does not give %s the name adv-%d:\n%s", a.id, i+1, out)
		}
	}
	w.step("sync")
	for _, i := range []int{advDone, advLeak, advRefused, advFail, advExhaust} {
		r := &s.results[i]
		r.code, r.out, r.errs = w.adv("work", fmt.Sprintf("adv-%d", i+1))
		w.step(fmt.Sprintf("work adv-%d", i+1))
	}
	s.second.code, s.second.out, s.second.errs = w.adv("work", fmt.Sprintf("adv-%d", advExhaust+1))
	w.step("work adv-6 again")
	w.crashPush(testAdvs[advCrash])
	w.step("crash")
	code, s.recover, errs = w.adv("sync")
	if code != 0 {
		t.Fatalf("recovering sync: %d\n%s\n%s", code, s.recover, errs)
	}
	w.step("recovering sync")
	return s
}

// crashPush runs lane adv-4 in its own process, whose fork's pre-receive hook
// stops the push, then kills the process group with SIGKILL and removes the hook.
func (w *world) crashPush(a testAdv) {
	t := w.t
	fifo := filepath.Join(w.root, "gate.fifo")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	hook := filepath.Join(w.forks[a.id], "hooks", "pre-receive")
	if err := os.WriteFile(hook, []byte("#!/bin/sh\necho up > '"+fifo+"'\nexec sleep 120\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	reached := make(chan error, 1)
	go func() {
		f, err := os.Open(fifo)
		if err == nil {
			_, err = io.ReadAll(f)
			_ = f.Close()
		}
		reached <- err
	}()
	t.Cleanup(func() {
		if f, err := os.OpenFile(fifo, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			_ = f.Close()
		}
	})
	outf, err := os.Create(filepath.Join(w.root, "crash.out"))
	if err != nil {
		t.Fatal(err)
	}
	defer outf.Close()
	cmd := exec.Command(w.exe, "backlog", "--source", "advisories", "work", "adv-4")
	cmd.Dir = w.main
	cmd.Env = append(os.Environ(), roleEnv+"=loops")
	cmd.Stdout, cmd.Stderr = outf, outf
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.WaitDelay = 10 * time.Second
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	pgid := cmd.Process.Pid
	stop := func() {
		_ = syscall.Kill(-pgid, syscall.SIGKILL)
		_ = cmd.Wait()
	}
	select {
	case err := <-reached:
		if err != nil {
			stop()
			t.Fatal(err)
		}
	case <-time.After(2 * time.Minute):
		stop()
		b, _ := os.ReadFile(outf.Name())
		t.Fatalf("the push never reached the fork's hook:\n%s\n%s", b, w.laneLog(4))
	}
	stop()
	if err := os.Remove(hook); err != nil {
		t.Fatal(err)
	}
}

// countProcs logs how many child processes the test started: the test binary
// in a role (loops, gh, agent) and git. It runs only with COUNT_PROCS set.
func (w *world) countProcs() {
	counts := map[string]int{}
	for _, l := range strings.Fields(mustRead(filepath.Join(w.rec, "procs.log"))) {
		counts[l]++
	}
	git := strings.Count(mustRead(filepath.Join(w.rec, "git2.json")), `"event":"version"`)
	w.t.Logf("processes: loops %d, gh %d, agent %d, git %d", counts["loops"], counts["gh"], counts["agent"], git)
}
