package agentcmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	appbacklog "github.com/arxdsilva/ai-loops/internal/application/backlog"
	"github.com/arxdsilva/ai-loops/internal/domain/backlog"
)

// PrivateDeny is appended to the default command of a private lane: no MCP
// servers and no web tools (BACKLOG-ADVISORY §7). It is one argument, since
// the template splits on spaces.
const PrivateDeny = " --strict-mcp-config --disallowedTools mcp__*,WebSearch,WebFetch"

const defaultProbeLimit = 10 * time.Second

var privateRemovedExact = map[string]bool{
	"GL_TOKEN": true, "GIT_ASKPASS": true, "SSH_ASKPASS": true, "SSH_AUTH_SOCK": true,
	"GIT_SSH": true, "GIT_SSH_COMMAND": true, "GIT_CONFIG_COUNT": true, "GIT_CONFIG_PARAMETERS": true,
	"GIT_TERMINAL_PROMPT": true, "GIT_ALLOW_PROTOCOL": true, "LOOPS_ADVISORY_LANE": true,
}

var privateRemovedPrefix = []string{"GH_", "GITHUB_", "GITLAB_", "GLAB_", "GIT_CONFIG_KEY_", "GIT_CONFIG_VALUE_"}

// privateGitConfig are the lane's git settings, as GIT_CONFIG pairs.
var privateGitConfig = [][2]string{
	{"remote.origin.pushurl", "disabled://loops"},
	{"url.disabled://loops/.pushInsteadOf", "https://"},
	{"url.disabled://loops/.pushInsteadOf", "ssh://"},
	{"url.disabled://loops/.pushInsteadOf", "git@"},
	{"url.disabled://loops/.pushInsteadOf", "file://"},
	{"url.disabled://loops/.pushInsteadOf", "/"},
	{"credential.helper", ""},
	{"commit.gpgsign", "false"},
	{"tag.gpgsign", "false"},
}

// PrivateEnv is the environment of a private lane (BACKLOG-ADVISORY §7):
// environ without Env's variables, forge and git credentials and inherited
// git configuration, plus the settings that close git, guardDir first on
// PATH and ghDir as the (empty) gh and glab configuration.
func PrivateEnv(environ []string, guardDir, ghDir string) []string {
	out := make([]string, 0, len(environ)+8+2*len(privateGitConfig))
	path, hasPath := "", false
	for _, kv := range Env(environ) {
		k, v, _ := strings.Cut(kv, "=")
		if k == "PATH" {
			path, hasPath = v, true
			continue
		}
		if privateRemovedExact[k] || hasAnyPrefix(k, privateRemovedPrefix) {
			continue
		}
		out = append(out, kv)
	}
	p := guardDir
	if hasPath && path != "" {
		p += string(os.PathListSeparator) + path
	}
	out = append(out,
		"PATH="+p,
		"GH_CONFIG_DIR="+ghDir, "GLAB_CONFIG_DIR="+ghDir,
		"GIT_ALLOW_PROTOCOL=none", "GIT_TERMINAL_PROMPT=0", "GIT_SSH_COMMAND=false",
		"LOOPS_ADVISORY_LANE=1",
		"GIT_CONFIG_COUNT="+strconv.Itoa(len(privateGitConfig)))
	for i, kv := range privateGitConfig {
		n := strconv.Itoa(i)
		out = append(out, "GIT_CONFIG_KEY_"+n+"="+kv[0], "GIT_CONFIG_VALUE_"+n+"="+kv[1])
	}
	return out
}

func hasAnyPrefix(s string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

// PrivateLaneArgv is the private lane's command: LaneArgv, except that the
// default also loads no MCP servers and denies the web tools. A custom
// template is used as given.
func PrivateLaneArgv(s backlog.Settings, dir, prompt string) ([]string, error) {
	if strings.TrimSpace(s.Agent) == "" {
		tmpl := DefaultLane + PrivateDeny
		if s.Budget != "" {
			tmpl += " --max-budget-usd {budget}"
		}
		return Expand(tmpl, map[string]string{"prompt": prompt, "budget": s.Budget, "dir": dir})
	}
	return LaneArgv(s, dir, prompt)
}

// PrivateLane runs advisory lanes with no way out (BACKLOG-ADVISORY §7); it
// implements the backlog Agent port.
type PrivateLane struct {
	dir        string
	probeLimit time.Duration
}

// NewPrivateLane returns a PrivateLane whose per-run directories (guards and
// the empty gh configuration) are made under dir.
func NewPrivateLane(dir string) *PrivateLane {
	return &PrivateLane{dir: dir, probeLimit: defaultProbeLimit}
}

// Run runs the agent as Lane.Run does, in PrivateEnv, once the user's shell
// has been checked (probe). The run's directory is removed when it ends.
func (l *PrivateLane) Run(ctx context.Context, dir, prompt, logPath string, s backlog.Settings, lease appbacklog.Lease) error {
	argv, err := PrivateLaneArgv(s, dir, prompt)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(l.dir, 0o700); err != nil {
		return err
	}
	run, err := os.MkdirTemp(l.dir, "lane-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(run)
	guards, ghDir := filepath.Join(run, "bin"), filepath.Join(run, "gh")
	for _, d := range []string{guards, ghDir} {
		if err := os.Mkdir(d, 0o700); err != nil {
			return err
		}
	}
	realGit, _ := exec.LookPath("git")
	if realGit != "" {
		realGit, _ = filepath.Abs(realGit)
	}
	if err := writeGuards(guards, realGit); err != nil {
		return err
	}
	env := PrivateEnv(os.Environ(), guards, ghDir)
	hidden, err := l.probe(ctx, env, guards, ghDir)
	if err != nil {
		return err
	}
	if hidden {
		if err := note(logPath, "== the shell profile puts other directories first: the gh and git guards are not first on PATH (forge access stays closed)"); err != nil {
			return err
		}
	}
	return runAgent(ctx, argv, dir, logPath, env, 0o700, 0o600, lease)
}

// probe runs the user's shell once under env, as an interactive one that
// loads the profile, and refuses when a forge credential is back or the
// settings that close git changed. It names the variable, never its value.
// hidden says the profile put other directories before the guards.
func (l *PrivateLane) probe(ctx context.Context, env []string, guards, ghDir string) (hidden bool, err error) {
	sh := os.Getenv("SHELL")
	if sh == "" {
		return false, errors.New("private lane refused: SHELL is not set, so the shell profile cannot be checked; set it to your shell and run again")
	}
	ctx, cancel := context.WithTimeout(ctx, l.probeLimit)
	defer cancel()
	cmd := exec.CommandContext(ctx, sh, "-ic", "env")
	cmd.Env = env
	var out bytes.Buffer
	cmd.Stdout = &out
	reap := isolate(cmd)
	cmd.WaitDelay = time.Second
	err = cmd.Run()
	reap()
	if ctx.Err() != nil {
		return false, fmt.Errorf("private lane refused: the profile of %s did not finish within %s", filepath.Base(sh), l.probeLimit)
	}
	if err != nil {
		return false, fmt.Errorf("private lane refused: running %s to check its profile: %w", filepath.Base(sh), err)
	}
	return checkProbe(out.Bytes(), guards, ghDir)
}

// note appends one line to the lane log, private like the log itself.
func note(logPath, line string) error {
	if err := os.MkdirAll(filepath.Dir(logPath), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	_, err = fmt.Fprintln(f, line)
	return errors.Join(err, f.Close())
}

func checkProbe(out []byte, guards, ghDir string) (hidden bool, err error) {
	seen := map[string]string{}
	for _, line := range strings.Split(string(out), "\n") {
		k, v, ok := strings.Cut(line, "=")
		if !ok || strings.ContainsAny(k, " \t") {
			continue
		}
		seen[k] = v
		credential := k == "GL_TOKEN" || hasAnyPrefix(k, []string{"GH_", "GITHUB_", "GITLAB_", "GLAB_"})
		if credential && k != "GH_CONFIG_DIR" && k != "GLAB_CONFIG_DIR" {
			return false, fmt.Errorf("private lane refused: the shell profile sets %s", k)
		}
	}
	for _, k := range []string{"GH_CONFIG_DIR", "GLAB_CONFIG_DIR"} {
		if seen[k] != ghDir {
			return false, fmt.Errorf("private lane refused: the shell profile changed %s", k)
		}
	}
	if seen["GIT_ALLOW_PROTOCOL"] != "none" {
		return false, errors.New("private lane refused: the shell profile changed GIT_ALLOW_PROTOCOL")
	}
	return filepath.SplitList(seen["PATH"] + string(filepath.ListSeparator))[0] != guards, nil
}
