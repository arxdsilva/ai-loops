package gitworktree

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"unicode"
)

// Git on a repository that a lane can write to (BACKLOG-ADVISORY section 7).
// The lane owns everything in its clone, .git included, and the supervisor
// runs git there as the user. So every call goes through laneGit: it first
// reads the clone's .git without running anything from it and refuses one
// that could run a program, point git elsewhere or hide commits, then runs
// git in LocalEnv. The check is repeated before each call; a process of the
// lane that is still alive could change the files between the two.

// localFlags come before every local call. Hooks and the file-system monitor
// run programs. Replace refs and the commit-graph file, which a lane can
// write, could show the checks other commits than the ones pushed.
var localFlags = []string{
	"--no-replace-objects",
	"-c", "core.hooksPath=/dev/null", "-c", "core.fsmonitor=false",
	"-c", "core.commitGraph=false", "-c", "submodule.recurse=false",
}

// envKeep is what LocalEnv keeps of the user's environment: what git needs to
// start and to find the user's global configuration, which is trusted.
var envKeep = map[string]bool{
	"HOME": true, "PATH": true, "USER": true, "LOGNAME": true, "LANG": true, "LANGUAGE": true, "TZ": true,
	"TMPDIR": true, "TMP": true, "TEMP": true, "XDG_CONFIG_HOME": true, "LD_LIBRARY_PATH": true, "DEVELOPER_DIR": true,
	"GIT_CONFIG_GLOBAL": true, "GIT_CONFIG_SYSTEM": true, "GIT_CONFIG_NOSYSTEM": true,
	// Windows.
	"SYSTEMROOT": true, "SYSTEMDRIVE": true, "WINDIR": true, "COMSPEC": true, "PATHEXT": true, "USERPROFILE": true,
	"HOMEDRIVE": true, "HOMEPATH": true, "APPDATA": true, "LOCALAPPDATA": true, "PROGRAMDATA": true, "PROGRAMFILES": true,
}

// refusedFiles are files of a .git that our clone never has: the first ones
// point git at another repository or configuration, the last two hide
// commits.
var refusedFiles = []string{"commondir", "config.worktree", "objects/info/alternates", "objects/info/http-alternates", "shallow", "info/grafts"}

// maxConfig is far above any clone's configuration.
const maxConfig = 1 << 20

// allowedKeys are what git init, git remote add and an ordinary commit write,
// and preferences people set in a repository. A key is here only if, by git's
// documentation, it can neither run a program, point git at another
// repository or configuration, nor hide a file or a commit; TestConfigKeys
// lists both kinds. Git LFS writes its format version when the user's global
// filter runs.
var allowedKeys = map[string]bool{
	"core.repositoryformatversion": true, "core.filemode": true, "core.bare": true, "core.logallrefupdates": true,
	"core.ignorecase": true, "core.precomposeunicode": true, "core.symlinks": true,
	"remote.origin.url": true, "remote.origin.fetch": true,
	"user.name": true, "user.email": true,
	"lfs.repositoryformatversion": true,
	// Line endings, and how names and ids are shown.
	"core.autocrlf": true, "core.eol": true, "core.safecrlf": true, "core.abbrev": true, "core.quotepath": true,
	// How commands that only the lane or the human runs behave.
	"pull.rebase": true, "pull.ff": true, "push.default": true, "push.autosetupremote": true, "fetch.prune": true,
	"merge.ff": true, "merge.conflictstyle": true, "rerere.enabled": true, "gc.auto": true, "init.defaultbranch": true,
	"branch.autosetupmerge": true, "branch.autosetuprebase": true,
}

var allowedBranchKeys = map[string]bool{"remote": true, "merge": true, "rebase": true, "description": true}

// editorBranchKeys are what VS Code's git and pull request extensions note
// about a branch. Git does not know them, and their value is one line of text.
var editorBranchKeys = map[string]bool{"vscode-merge-base": true, "github-pr-owner-number": true}

// ghResolved is where gh keeps the repository it takes a checkout for. It can
// name the base repository, so it stays refused, but a person's own gh writes
// it: the refusal says how to remove it.
const ghResolved = "remote.origin.gh-resolved"

// LocalEnv is the environment of a git call that needs no remote: built from
// a short list of variables, so without credentials or inherited GIT_*
// redirection, and with every transport off.
func LocalEnv() []string {
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if k = strings.ToUpper(k); envKeep[k] || strings.HasPrefix(k, "LC_") {
			env = append(env, kv)
		}
	}
	return append(env, "GIT_ALLOW_PROTOCOL=none", "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "GIT_NO_LAZY_FETCH=1")
}

// localGit runs git at dir in LocalEnv plus env.
func localGit(ctx context.Context, dir string, env []string, stdin io.Reader, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "git", append(append([]string{}, localFlags...), args...)...)
	cmd.Dir, cmd.Env, cmd.Stdin = dir, append(LocalEnv(), env...), stdin
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", fmt.Errorf("git %s: %w: %s", subcommand(args), err, firstLine(errb.String()))
	}
	return out.String(), nil
}

// laneGit checks the clone at dir, then runs git on it. The repository is
// named outright: with a .git it cannot read, git would otherwise look for
// one in the directories above, which can be the main checkout.
func laneGit(ctx context.Context, dir string, args ...string) (string, error) {
	return laneGitIn(ctx, dir, nil, args...)
}

// laneGitIn is laneGit with stdin.
func laneGitIn(ctx context.Context, dir string, stdin io.Reader, args ...string) (string, error) {
	if err := CheckClone(ctx, dir); err != nil {
		return "", err
	}
	return localGit(ctx, dir, []string{"GIT_DIR=" + filepath.Join(dir, ".git"), "GIT_WORK_TREE=" + dir}, stdin, args...)
}

// laneStatus is git status of the clone at dir. Status would run git inside a
// checked out submodule, under that repository's own configuration, so one is
// refused: Clone fetches none.
func laneStatus(ctx context.Context, dir string) (string, error) {
	index, err := laneGit(ctx, dir, "ls-files", "--stage", "-z")
	if err != nil {
		return "", err
	}
	for _, e := range strings.Split(index, "\x00") {
		if _, path, ok := strings.Cut(e, "\t"); ok && strings.HasPrefix(e, "160000 ") && present(filepath.Join(dir, path, ".git")) {
			return "", fmt.Errorf("the clone has a checked out submodule at %q: git is not run on it", path)
		}
	}
	return laneGit(ctx, dir, "status", "--porcelain", "-z", "--untracked-files=all", "--ignore-submodules=dirty")
}

// CheckClone refuses a dir that is not a clone made by Clones, with a .git of
// its own, the fork as its only remote and the base commit that was fetched,
// or whose .git could make git run a program, use another repository or miss
// commits. It runs nothing from the clone.
func CheckClone(ctx context.Context, dir string) error {
	_, err := checkClone(ctx, dir)
	return err
}

// CheckForkClone is CheckClone for a caller that knows the fork: it also
// refuses a clone of another one.
func CheckForkClone(ctx context.Context, dir, forkURL string) error {
	m, err := checkClone(ctx, dir)
	if err == nil && m.fork != forkURL {
		return fmt.Errorf("%q is a clone of another fork", dir)
	}
	return err
}

func checkClone(ctx context.Context, dir string) (cloneMark, error) {
	gitDir := filepath.Join(dir, ".git")
	if !filepath.IsAbs(dir) || !real(dir) || !real(gitDir) {
		return cloneMark{}, fmt.Errorf("%q is not a clone made by loops", dir)
	}
	m, ok := readMark(gitDir)
	if !ok {
		return m, fmt.Errorf("%q is not a clone made by loops", dir)
	}
	if err := checkForkHost(m.fork); err != nil {
		return m, err
	}
	for _, f := range refusedFiles {
		if present(filepath.Join(gitDir, filepath.FromSlash(f))) {
			return m, fmt.Errorf("the clone's .git has the file %s: git is not run on it", f)
		}
	}
	if err := checkTypes(gitDir); err != nil {
		return m, err
	}
	if err := checkConfig(ctx, filepath.Join(gitDir, "config"), m.fork); err != nil {
		return m, err
	}
	return m, m.checkBase(gitDir)
}

// checkTypes refuses anything in gitDir that is neither a directory nor a
// regular file: a link could lead a write to another repository. Hooks may be
// links, since none is ever run, and git's own file-system monitor leaves a
// socket.
func checkTypes(gitDir string) error {
	return filepath.WalkDir(gitDir, func(p string, d fs.DirEntry, err error) error {
		rel, _ := filepath.Rel(gitDir, p)
		switch {
		case errors.Is(err, fs.ErrNotExist): // a temporary file of git's
			return nil
		case err != nil:
			return fmt.Errorf("read the clone's .git: %w", err)
		case rel == "hooks":
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		case d.IsDir(), d.Type().IsRegular(), rel == "fsmonitor--daemon.ipc" && d.Type() == fs.ModeSocket:
			return nil
		}
		return fmt.Errorf("the clone's .git/%s is not a regular file: git is not run on it", filepath.ToSlash(rel))
	})
}

// checkConfig refuses a configuration file with a key that is not on the
// allow-list, or whose origin is not fork and nothing else. Git parses the
// text as plain data: from stdin, without following includes, outside the
// clone.
func checkConfig(ctx context.Context, path, fork string) error {
	if !regular(path) {
		return errors.New("the clone's .git/config is not a regular file: git is not run on it")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	text, err := io.ReadAll(io.LimitReader(f, maxConfig+1))
	if err != nil {
		return err
	}
	if len(text) > maxConfig {
		return errors.New("the clone's .git/config is too large: git is not run on it")
	}
	root := filepath.VolumeName(path) + string(filepath.Separator)
	list, err := localGit(ctx, root, nil, bytes.NewReader(text), "config", "--file", "-", "--no-includes", "--list", "-z")
	if err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("the clone's .git/config cannot be parsed: git is not run on it")
	}
	var origins []string
	for _, e := range strings.Split(list, "\x00") {
		k, v, _ := strings.Cut(e, "\n")
		if k == ghResolved {
			return fmt.Errorf("the clone's .git/config sets %s, which can point gh at the base repository: git is not run on it. To remove it, open .git/config in an editor and delete the gh-resolved line", k)
		}
		if k != "" && !allowedKey(k, v) {
			return fmt.Errorf("the clone's .git/config sets %s: git is not run on it", keyName(k))
		}
		if k == "remote.origin.url" {
			origins = append(origins, v)
		}
	}
	if len(origins) != 1 || origins[0] != fork {
		return errors.New("the clone's origin is not the private fork it was made from: git is not run on it")
	}
	return nil
}

// allowedKey takes a key as git lists it, section and name in lower case, and
// its value. A branch's remote may be a URL, so only origin and the
// repository itself are allowed there.
func allowedKey(k, value string) bool {
	if allowedKeys[k] {
		return true
	}
	section, sub, name := splitKey(k)
	switch section {
	case "advice":
		return sub == ""
	case "color":
		return !strings.Contains(sub, ".")
	case "branch":
		if editorBranchKeys[name] {
			return sub != "" && !strings.ContainsFunc(value, unicode.IsControl)
		}
		return sub != "" && allowedBranchKeys[name] && (name != "remote" || value == "origin" || value == ".")
	}
	return false
}

func splitKey(k string) (section, sub, name string) {
	section, rest, _ := strings.Cut(k, ".")
	if i := strings.LastIndex(rest, "."); i >= 0 {
		return section, rest[:i], rest[i+1:]
	}
	return section, "", rest
}

// keyName is the key as an error shows it: a middle part that is long or
// looks like an address, which can hold a password, is left out.
func keyName(k string) string {
	section, sub, name := splitKey(k)
	if len(sub) > 60 || strings.ContainsAny(sub, ":@") {
		k = section + ".*." + name
	}
	if len(k) > 120 {
		k = k[:120] + "..."
	}
	return k
}

// present says p exists; what cannot be looked up counts as existing.
func present(p string) bool {
	_, err := os.Lstat(p)
	return err == nil || !errors.Is(err, fs.ErrNotExist) && !isNotDir(p)
}

// isNotDir says p's parent is there but is no directory, so p is not there.
func isNotDir(p string) bool {
	fi, err := os.Stat(filepath.Dir(p))
	return err == nil && !fi.IsDir()
}

// subcommand is the first argument that is no option.
func subcommand(args []string) string {
	for _, a := range args {
		if !strings.HasPrefix(a, "-") {
			return a
		}
	}
	return ""
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(strings.TrimSpace(s), "\n")
	if len(s) > 200 {
		s = s[:200] + "..."
	}
	return s
}
