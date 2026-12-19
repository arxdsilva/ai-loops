//go:build unix

package agentcmd

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	appbacklog "github.com/arxdsilva/ai-loops/internal/application/backlog"
	"github.com/arxdsilva/ai-loops/internal/domain/backlog"
)

// pin makes the process environment the tests may inherit harmless: a
// temporary HOME and global git config, no system config, a fake login shell.
func pin(t *testing.T) (home string) {
	t.Helper()
	home = t.TempDir()
	cfg := filepath.Join(home, "gitconfig")
	write(t, cfg, "[user]\n\tname = t\n\temail = t@example.com\n[init]\n\tdefaultBranch = main\n")
	t.Setenv("HOME", home)
	t.Setenv("GIT_CONFIG_GLOBAL", cfg)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for _, k := range []string{"GH_TOKEN", "GITHUB_TOKEN", "GL_TOKEN", "GIT_ALLOW_PROTOCOL", "GH_CONFIG_DIR"} {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
	t.Setenv("SHELL", fakeShell(t, ""))
	return home
}

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
}

// fakeShell is a stand-in for `$SHELL -ic env`: it sources profile, then
// prints the environment.
func fakeShell(t *testing.T, profile string) string {
	t.Helper()
	dir := t.TempDir()
	write(t, filepath.Join(dir, "profile"), profile)
	sh := filepath.Join(dir, "fakesh")
	write(t, sh, "#!/bin/sh\n. '"+filepath.Join(dir, "profile")+"'\nexec env\n")
	return sh
}

func realGit(t *testing.T) string {
	t.Helper()
	p, err := exec.LookPath("git")
	if err != nil {
		t.Skip("no git")
	}
	return p
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command(realGit(t), args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func TestGuards(t *testing.T) {
	pin(t)
	guards := t.TempDir()
	if err := writeGuards(guards, realGit(t)); err != nil {
		t.Fatal(err)
	}
	repo := t.TempDir()
	git(t, repo, "init", "-q")
	git(t, repo, "commit", "-q", "--allow-empty", "-m", "first")
	run := func(tool string, args ...string) (int, string) {
		cmd := exec.Command(filepath.Join(guards, tool), args...)
		cmd.Dir = repo
		out, err := cmd.CombinedOutput()
		code := 0
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else if err != nil {
			t.Fatal(err)
		}
		return code, string(out)
	}
	tests := []struct {
		name string
		tool string
		args []string
		fail bool
	}{
		{"gh", "gh", []string{"auth", "status"}, true},
		{"gh bare", "gh", nil, true},
		{"glab", "glab", []string{"mr", "list"}, true},
		{"push", "git", []string{"push"}, true},
		{"push origin", "git", []string{"push", "origin", "HEAD"}, true},
		{"-C then push", "git", []string{"-C", repo, "push"}, true},
		{"-c then push", "git", []string{"-c", "protocol.allow=always", "push"}, true},
		{"flags then push", "git", []string{"--no-pager", "--git-dir=" + filepath.Join(repo, ".git"), "push"}, true},
		{"send-pack", "git", []string{"send-pack", "x"}, true},
		{"remote add", "git", []string{"remote", "add", "x", "https://example.com/r"}, true},
		{"remote set-url", "git", []string{"remote", "set-url", "origin", "x"}, true},
		{"remote -v add", "git", []string{"remote", "-v", "add", "x", "y"}, true},
		{"-C status", "git", []string{"-C", repo, "status"}, false},
		{"status", "git", []string{"status", "--short"}, false},
		{"commit", "git", []string{"commit", "-q", "--allow-empty", "-m", "x"}, false},
		{"remote -v", "git", []string{"remote", "-v"}, false},
		{"remote show", "git", []string{"remote", "show"}, false},
		{"no args", "git", nil, false},
		{"branch named push", "git", []string{"branch", "push"}, false},
	}
	for _, tc := range tests {
		code, out := run(tc.tool, tc.args...)
		if tc.fail {
			if code != 1 || !strings.Contains(out, "BACKLOG-ADVISORY §7") || strings.Count(strings.TrimSpace(out), "\n") != 0 {
				t.Errorf("%s: code %d, out %q", tc.name, code, out)
			}
			continue
		}
		if strings.Contains(out, "BACKLOG-ADVISORY") {
			t.Errorf("%s refused: %q", tc.name, out)
		}
		if tc.name != "no args" && code != 0 {
			t.Errorf("%s: code %d, out %q", tc.name, code, out)
		}
	}
	if out := git(t, repo, "log", "--format=%s"); !strings.Contains(out, "x") {
		t.Errorf("the guarded commit did not happen: %q", out)
	}
}

// laneRun runs a script as the agent under l and returns what it wrote to
// out. The script gets the results file as $1.
func laneRun(t *testing.T, l appbacklog.Agent, wt, script string) (string, string, error) {
	t.Helper()
	dir := t.TempDir()
	res := filepath.Join(dir, "result")
	sc := filepath.Join(dir, "agent.sh")
	write(t, sc, "#!/bin/sh\nR=\"$1\"\n"+script)
	logp := filepath.Join(dir, "logs", "lane.log")
	err := l.Run(context.Background(), wt, res, logp, backlog.Settings{Agent: sc + " {prompt}"}, nil)
	b, _ := os.ReadFile(res)
	return string(b), logp, err
}

func pushFixture(t *testing.T) (wt, bare string) {
	t.Helper()
	bare = filepath.Join(t.TempDir(), "remote.git")
	git(t, filepath.Dir(bare), "init", "-q", "--bare", bare)
	wt = t.TempDir()
	git(t, wt, "init", "-q")
	git(t, wt, "commit", "-q", "--allow-empty", "-m", "first")
	git(t, wt, "remote", "add", "origin", bare)
	return wt, bare
}

func TestPrivateLaneCannotPush(t *testing.T) {
	pin(t)
	g := realGit(t)
	t.Setenv("GIT_BIN", g)
	wt, bare := pushFixture(t)
	script := `
G="$GIT_BIN"
i=0
try() { i=$((i+1)); "$G" "$@" >/dev/null 2>&1; echo "p$i=$?" >> "$R"; }
try push origin HEAD:refs/heads/by-remote
try push "file://` + bare + `" HEAD:refs/heads/by-url
try push "` + bare + `" HEAD:refs/heads/by-path
try -c protocol.allow=always push origin HEAD:refs/heads/c-remote
try -c protocol.allow=always push "file://` + bare + `" HEAD:refs/heads/c-url
try -c protocol.allow=always push "` + bare + `" HEAD:refs/heads/c-path
`
	refs := func() string { return git(t, bare, "for-each-ref", "--format=%(refname)") }

	// Positive control: the same pushes succeed with no private environment.
	got, _, err := laneRun(t, Lane{}, wt, script)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(got, "=1") || strings.Contains(got, "=128") || strings.Count(got, "=0") != 6 {
		t.Fatalf("plain Lane pushes failed, so the test proves nothing: %q", got)
	}
	if n := strings.Count(refs(), "refs/heads/"); n < 6 {
		t.Fatalf("plain Lane pushed %d branches: %q", n, refs())
	}
	for _, r := range strings.Fields(refs()) {
		git(t, bare, "update-ref", "-d", r)
	}

	got, _, err = laneRun(t, NewPrivateLane(t.TempDir()), wt, script)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(got, "\n") != 6 || strings.Contains(got, "=0") {
		t.Fatalf("a push succeeded in the private lane: %q", got)
	}
	if r := strings.TrimSpace(refs()); r != "" {
		t.Fatalf("the remote has refs: %q", r)
	}
}

func TestPrivateLaneCommits(t *testing.T) {
	pin(t)
	wt, _ := pushFixture(t)
	git(t, wt, "config", "commit.gpgsign", "true")
	git(t, wt, "config", "gpg.program", "false")
	script := `
git commit -q --allow-empty -m second >/dev/null 2>&1
echo "commit=$?" >> "$R"
`
	got, _, err := laneRun(t, Lane{}, wt, script)
	if err != nil || strings.TrimSpace(got) == "commit=0" {
		t.Fatalf("plain Lane commit under gpgsign: %q, %v (the control must fail)", got, err)
	}
	got, _, err = laneRun(t, NewPrivateLane(t.TempDir()), wt, script)
	if err != nil || strings.TrimSpace(got) != "commit=0" {
		t.Fatalf("private commit: %q, %v", got, err)
	}
	if out := git(t, wt, "log", "--format=%s"); !strings.Contains(out, "second") {
		t.Fatalf("log = %q", out)
	}
}

func TestPrivateLaneEnvironmentAndCleanup(t *testing.T) {
	pin(t)
	t.Setenv("GH_TOKEN", "must-not-reach")
	// The probe must pass: GH_TOKEN reappearing is the profile's doing, not ours.
	wt, _ := pushFixture(t)
	base := filepath.Join(t.TempDir(), "private")
	script := `
{
  echo "dir=$GH_CONFIG_DIR"
  echo "glab=$GLAB_CONFIG_DIR"
  echo "token=${GH_TOKEN-unset}"
  echo "flag=$LOOPS_ADVISORY_LANE"
  echo "perm=$(ls -ld "$GH_CONFIG_DIR" | cut -c1-10)"
  echo "files=$(ls "$GH_CONFIG_DIR" | wc -l | tr -d ' ')"
  echo "gh=$(command -v gh)"
  gh auth status >/dev/null 2>&1; echo "ghrc=$?"
} >> "$R"
`
	got, logp, err := laneRun(t, NewPrivateLane(base), wt, script)
	if err != nil {
		t.Fatal(err)
	}
	m := map[string]string{}
	for _, l := range strings.Split(strings.TrimSpace(got), "\n") {
		k, v, _ := strings.Cut(l, "=")
		m[k] = v
	}
	if m["token"] != "unset" || m["flag"] != "1" || m["perm"] != "drwx------" || m["files"] != "0" || m["ghrc"] != "1" {
		t.Errorf("env = %v", m)
	}
	if m["dir"] != m["glab"] || !strings.HasPrefix(m["dir"], base) {
		t.Errorf("config dirs %q %q not under %s", m["dir"], m["glab"], base)
	}
	if !strings.HasPrefix(m["gh"], base) {
		t.Errorf("gh resolves to %q, not the guard", m["gh"])
	}
	if _, err := os.Stat(m["dir"]); !os.IsNotExist(err) {
		t.Errorf("the lane's directory outlived it: %v", err)
	}
	if left, _ := os.ReadDir(base); len(left) != 0 {
		t.Errorf("left in %s: %v", base, left)
	}
	st, err := os.Stat(logp)
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Errorf("log mode = %v, %v", st, err)
	}
	if st, err := os.Stat(filepath.Dir(logp)); err != nil || st.Mode().Perm() != 0o700 {
		t.Errorf("log dir mode = %v, %v", st, err)
	}
}

func TestProfileProbe(t *testing.T) {
	probeLaneErr := func(t *testing.T, profile string, limit time.Duration) (error, bool) {
		t.Helper()
		pin(t)
		t.Setenv("SHELL", fakeShell(t, profile))
		wt, _ := pushFixture(t)
		l := NewPrivateLane(t.TempDir())
		l.probeLimit = limit
		started := filepath.Join(t.TempDir(), "started")
		got, _, err := laneRun(t, l, wt, "echo yes > "+started+"\necho ran >> \"$R\"\n")
		_, serr := os.Stat(started)
		_ = got
		return err, serr == nil
	}

	// A profile that ends is judged by what it did, not by its speed: the limit
	// is far above what a busy machine needs, and no test waits for it.
	const ample = 2 * time.Minute
	t.Run("a clean profile lets the lane start", func(t *testing.T) {
		err, started := probeLaneErr(t, "export FOO=bar\n", ample)
		if err != nil || !started {
			t.Fatalf("err %v started %v", err, started)
		}
	})
	for name, tc := range map[string]struct{ profile, name string }{
		"token":     {"export GH_TOKEN=sekrit-value-1\n", "GH_TOKEN"},
		"github":    {"export GITHUB_TOKEN=sekrit-value-1\n", "GITHUB_TOKEN"},
		"gitlab":    {"export GITLAB_TOKEN=sekrit-value-1\n", "GITLAB_TOKEN"},
		"glabtoken": {"export GLAB_TOKEN=sekrit-value-1\n", "GLAB_TOKEN"},
		"gl":        {"export GL_TOKEN=sekrit-value-1\n", "GL_TOKEN"},
		"ghdir":     {"export GH_CONFIG_DIR=/sekrit-value-1\n", "GH_CONFIG_DIR"},
		"glabdir":   {"unset GLAB_CONFIG_DIR\n", "GLAB_CONFIG_DIR"},
		"protocol":  {"export GIT_ALLOW_PROTOCOL=file:sekrit-value-1\n", "GIT_ALLOW_PROTOCOL"},
		"unsetprot": {"unset GIT_ALLOW_PROTOCOL\n", "GIT_ALLOW_PROTOCOL"},
	} {
		t.Run("refuses "+name, func(t *testing.T) {
			err, started := probeLaneErr(t, tc.profile, ample)
			if err == nil || started {
				t.Fatalf("err %v started %v", err, started)
			}
			if !strings.Contains(err.Error(), tc.name) || strings.Contains(err.Error(), "sekrit-value-1") {
				t.Fatalf("error = %q", err)
			}
		})
	}

	t.Run("a hanging profile is refused at the limit and leaves no process", func(t *testing.T) {
		pidf := filepath.Join(t.TempDir(), "pid")
		// On a busy machine the limit can pass before the profile has started
		// its child: only then is a longer limit tried.
		for _, limit := range []time.Duration{2 * time.Second, 10 * time.Second, 40 * time.Second} {
			err, started := probeLaneErr(t, "sleep 300 &\necho $! > '"+pidf+"'\nsleep 300\n", limit)
			if err == nil || started || !strings.Contains(err.Error(), "did not finish within") {
				t.Fatalf("err %v started %v", err, started)
			}
			if b, rerr := os.ReadFile(pidf); rerr == nil && len(b) > 0 {
				break
			}
		}
		pid := childPID(t, pidf)
		if !gone(pid) {
			t.Fatalf("process %d outlived the probe", pid)
		}
	})

	// Nothing is cancelled here, so only the kill after the probe can end the
	// process: the hanging case above would pass without it.
	t.Run("a profile that ends leaves no process either", func(t *testing.T) {
		pidf := filepath.Join(t.TempDir(), "pid")
		err, started := probeLaneErr(t, "sleep 300 >/dev/null 2>&1 &\necho $! > '"+pidf+"'\n", ample)
		if err != nil || !started {
			t.Fatalf("err %v started %v", err, started)
		}
		pid := childPID(t, pidf)
		if !gone(pid) {
			if p, err := os.FindProcess(pid); err == nil {
				_ = p.Kill()
			}
			t.Fatalf("process %d outlived the probe", pid)
		}
	})

	t.Run("no SHELL refuses, since the profile cannot be checked", func(t *testing.T) {
		pin(t)
		t.Setenv("SHELL", "")
		wt, _ := pushFixture(t)
		got, _, err := laneRun(t, NewPrivateLane(t.TempDir()), wt, "echo ran >> \"$R\"\n")
		if err == nil || !strings.Contains(err.Error(), "SHELL") || strings.TrimSpace(got) != "" {
			t.Fatalf("%q, %v", got, err)
		}
	})

	t.Run("a profile that hides the guards is noted in the log", func(t *testing.T) {
		for profile, want := range map[string]bool{"export PATH=/usr/bin:$PATH\n": true, "export FOO=bar\n": false} {
			pin(t)
			t.Setenv("SHELL", fakeShell(t, profile))
			wt, _ := pushFixture(t)
			log := filepath.Join(t.TempDir(), "lane.log")
			l := NewPrivateLane(t.TempDir())
			err := l.Run(t.Context(), wt, "p", log, backlog.Settings{Agent: "true {prompt}"}, nil)
			b, rerr := os.ReadFile(log)
			if err != nil || rerr != nil || strings.Contains(string(b), "guards are not first on PATH") != want {
				t.Fatalf("profile %q: err %v, read %v, log %q", profile, err, rerr, b)
			}
		}
	})
}

// The value of an option that stands before the command is not the command.
func TestGuardSkipsOptionValues(t *testing.T) {
	pin(t)
	guards := t.TempDir()
	if err := writeGuards(guards, realGit(t)); err != nil {
		t.Fatal(err)
	}
	repo := t.TempDir()
	git(t, repo, "init", "-q")
	for _, opt := range []string{"-C", "-c", "--git-dir", "--work-tree", "--namespace", "--super-prefix", "--config-env", "--attr-source"} {
		cmd := exec.Command(filepath.Join(guards, "git"), opt, "x", "push")
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "git push is refused in a private advisory lane") {
			t.Errorf("%s x push: %v, %q", opt, err, out)
		}
	}
	cmd := exec.Command(filepath.Join(guards, "git"), "--git-dir", filepath.Join(repo, ".git"), "rev-parse", "--git-dir")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Errorf("a harmless command is refused: %v, %s", err, out)
	}
}

// Nobody else on the machine reads what a lane works on, from the first byte.
func TestPrivateLaneModes(t *testing.T) {
	mode := func(path string) os.FileMode {
		t.Helper()
		st, err := os.Stat(path)
		if err != nil {
			t.Fatal(err)
		}
		return st.Mode().Perm()
	}
	logp := filepath.Join(t.TempDir(), "logs", "lane.log")
	if err := note(logp, "line"); err != nil {
		t.Fatal(err)
	}
	if f, d := mode(logp), mode(filepath.Dir(logp)); f != 0o600 || d != 0o700 {
		t.Errorf("the log that a note starts: file %o, directory %o", f, d)
	}

	pin(t)
	wt, _ := pushFixture(t)
	base := filepath.Join(t.TempDir(), "private")
	got, _, err := laneRun(t, NewPrivateLane(base), wt, `
D=$(dirname "$GH_CONFIG_DIR")
for d in "$D" "$D/bin" "$D/gh"; do ls -ld "$d" | cut -c1-10 >> "$R"; done
`)
	if err != nil || strings.TrimSpace(got) != "drwx------\ndrwx------\ndrwx------" {
		t.Errorf("the run's directories: %q, %v", got, err)
	}
	if m := mode(base); m != 0o700 {
		t.Errorf("the directory of all runs: %o", m)
	}
}
