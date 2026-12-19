package agentcmd

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/arxdsilva/ai-loops/internal/domain/backlog"
)

func envMap(env []string) map[string][]string {
	m := map[string][]string{}
	for _, kv := range env {
		k, v, _ := strings.Cut(kv, "=")
		m[k] = append(m[k], v)
	}
	return m
}

func TestPrivateEnv(t *testing.T) {
	in := []string{
		"PATH=/usr/bin:/bin", "HOME=/home/u", "GIT_CONFIG_GLOBAL=/home/u/.gitconfig",
		"ANTHROPIC_API_KEY=sk-keep", "CLAUDE_CODE_OAUTH_TOKEN=oauth-keep", "KEEP=x=y",
		"CLAUDE_PROJECT_DIR=/caller", "CLAUDECODE=1",
		"GH_TOKEN=a", "GITHUB_TOKEN=b", "GITHUB_ACTOR=c", "GITLAB_TOKEN=d", "GLAB_TOKEN=e", "GH_HOST=f",
		"GL_TOKEN=g", "GIT_ASKPASS=/x", "SSH_ASKPASS=/x", "SSH_AUTH_SOCK=/s", "GIT_SSH=/ssh",
		"GIT_SSH_COMMAND=ssh -i k", "GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=core.x", "GIT_CONFIG_VALUE_0=y",
		"GIT_CONFIG_PARAMETERS='a=b'", "GIT_TERMINAL_PROMPT=1", "GIT_ALLOW_PROTOCOL=file", "LOOPS_ADVISORY_LANE=0",
		"GH_CONFIG_DIR=/home/u/.config/gh",
	}
	env := PrivateEnv(in, "/guards", "/ghdir")
	m := envMap(env)
	for _, k := range []string{
		"GH_TOKEN", "GITHUB_TOKEN", "GITHUB_ACTOR", "GITLAB_TOKEN", "GLAB_TOKEN", "GH_HOST", "GL_TOKEN",
		"GIT_ASKPASS", "SSH_ASKPASS", "SSH_AUTH_SOCK", "GIT_SSH", "GIT_CONFIG_PARAMETERS",
		"CLAUDE_PROJECT_DIR", "CLAUDECODE",
	} {
		if _, ok := m[k]; ok {
			t.Errorf("%s survived", k)
		}
	}
	for _, kv := range []string{
		"ANTHROPIC_API_KEY=sk-keep", "CLAUDE_CODE_OAUTH_TOKEN=oauth-keep", "HOME=/home/u",
		"GIT_CONFIG_GLOBAL=/home/u/.gitconfig", "KEEP=x=y",
	} {
		if !slices.Contains(env, kv) {
			t.Errorf("%s dropped", kv)
		}
	}
	for k, want := range map[string]string{
		"GH_CONFIG_DIR": "/ghdir", "GLAB_CONFIG_DIR": "/ghdir", "GIT_ALLOW_PROTOCOL": "none",
		"GIT_TERMINAL_PROMPT": "0", "GIT_SSH_COMMAND": "false", "LOOPS_ADVISORY_LANE": "1",
		"PATH": "/guards" + string(os.PathListSeparator) + "/usr/bin:/bin",
	} {
		if got := m[k]; len(got) != 1 || got[0] != want {
			t.Errorf("%s = %q, want one %q", k, got, want)
		}
	}
	pairs := map[string][]string{}
	n := len(m["GIT_CONFIG_COUNT"])
	if n != 1 {
		t.Fatalf("GIT_CONFIG_COUNT set %d times", n)
	}
	var count int
	for _, c := range m["GIT_CONFIG_COUNT"][0] {
		count = count*10 + int(c-'0')
	}
	for i := range count {
		k := m["GIT_CONFIG_KEY_"+itoa(i)]
		v := m["GIT_CONFIG_VALUE_"+itoa(i)]
		if len(k) != 1 || len(v) != 1 {
			t.Fatalf("pair %d: %q %q", i, k, v)
		}
		pairs[k[0]] = append(pairs[k[0]], v[0])
	}
	if _, ok := m["GIT_CONFIG_KEY_"+itoa(count)]; ok {
		t.Error("an inherited pair beyond the count survived")
	}
	want := map[string][]string{
		"remote.origin.pushurl":               {"disabled://loops"},
		"url.disabled://loops/.pushInsteadOf": {"https://", "ssh://", "git@", "file://", "/"},
		"credential.helper":                   {""},
		"commit.gpgsign":                      {"false"},
		"tag.gpgsign":                         {"false"},
	}
	if len(pairs) != len(want) {
		t.Errorf("pairs = %q", pairs)
	}
	for k, w := range want {
		if !slices.Equal(pairs[k], w) {
			t.Errorf("%s = %q, want %q", k, pairs[k], w)
		}
	}
}

func TestPrivateEnvWithoutPath(t *testing.T) {
	m := envMap(PrivateEnv([]string{"HOME=/h"}, "/g", "/d"))
	if got := m["PATH"]; len(got) != 1 || got[0] != "/g" {
		t.Fatalf("PATH = %q", got)
	}
}

func itoa(i int) string { return string(rune('0' + i)) }

func TestPrivateLaneArgv(t *testing.T) {
	deny := "--strict-mcp-config --disallowedTools mcp__*,WebSearch,WebFetch"
	argv, err := PrivateLaneArgv(backlog.Settings{}, "/wt", "do it")
	if err != nil || strings.Join(argv, "|") != "claude|-p|do it|--permission-mode|auto|--strict-mcp-config|--disallowedTools|mcp__*,WebSearch,WebFetch" {
		t.Fatalf("default = %q, %v", argv, err)
	}
	argv, _ = PrivateLaneArgv(backlog.Settings{Budget: "20"}, "/wt", "p")
	if got := strings.Join(argv[len(argv)-2:], " "); got != "--max-budget-usd 20" {
		t.Fatalf("budget tail = %q", got)
	}
	if got := strings.Join(argv, " "); !strings.Contains(got, deny) {
		t.Fatalf("budget argv lacks the denials: %q", argv)
	}
	argv, _ = PrivateLaneArgv(backlog.Settings{Agent: "my-agent {prompt} --dir {dir}"}, "/wt", "p q")
	if strings.Join(argv, "|") != "my-agent|p q|--dir|/wt" {
		t.Fatalf("custom = %q", argv)
	}
	if _, err := PrivateLaneArgv(backlog.Settings{Agent: "x"}, "/wt", "p"); err == nil {
		t.Fatal("custom template without {prompt} accepted")
	}
}

// An empty element on PATH is the working directory, which the lane's agent
// writes to.
func TestPrivateEnvWithEmptyPath(t *testing.T) {
	m := envMap(PrivateEnv([]string{"PATH=", "HOME=/h"}, "/g", "/d"))
	if got := m["PATH"]; len(got) != 1 || got[0] != "/g" {
		t.Fatalf("PATH = %q", got)
	}
}
