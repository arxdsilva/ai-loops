package evalbox

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/arxdsilva/ai-loops/internal/adapters/outbound/agentcmd"
	"github.com/arxdsilva/ai-loops/internal/application/evalrun"
)

// DefaultAgent is the agent command template: Claude Code in print mode,
// loading the plugin from this checkout (not the installed copy), with
// permissions bypassed (the sandbox is a throwaway repo) and a spend cap.
// Placeholders: {prompt}, {plugin}, {budget}, {dir}.
const DefaultAgent = "claude -p {prompt} --plugin-dir {plugin} --permission-mode bypassPermissions --max-budget-usd {budget}"

// Agent runs the agent command in the sandbox.
type Agent struct {
	// Template is the command; fields are split on spaces, then each
	// placeholder is replaced (so {prompt} stays one argument).
	Template string
	Plugin   string // the plugin root to load
	Budget   string // spend cap, in USD
	// Out receives the agent's stdout and stderr (nil = discard).
	Out io.Writer
	// Loops is the loops binary the agent finds first on PATH when it runs
	// isolated ("" = the running binary).
	Loops string
	// TempDir is the parent of the plugin copy ("" = the OS temp dir).
	TempDir string
}

var _ evalrun.LaneAgent = Agent{}

// pluginAllow are the entries of the plugin root an isolated agent gets.
// Anything else (the evals, the recordings, the patches, the hidden tests)
// is never copied. This is not an OS sandbox: the agent can still read any
// path its user can.
var pluginAllow = []string{".claude-plugin", "agents", "skills", "specs", "templates", "hooks", "mod", "bin", "settings.json", "ROLES.md"}

// linkLoops makes dir hold a `loops` link to the running binary.
func (a Agent) linkLoops(dir string) error {
	bin := a.Loops
	if bin == "" {
		var err error
		if bin, err = os.Executable(); err != nil {
			return fmt.Errorf("find the running loops binary: %w", err)
		}
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		return err
	}
	return os.Symlink(bin, filepath.Join(dir, "loops"))
}

func withFirstOnPath(env []string, dir string) []string {
	out := make([]string, 0, len(env)+1)
	path := ""
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "PATH="); ok {
			path = v
			continue
		}
		out = append(out, kv)
	}
	if path != "" {
		dir += string(os.PathListSeparator) + path
	}
	return append(out, "PATH="+dir)
}

// copyPlugin copies the allow-listed entries of root into dst. A link, or any
// file that is not regular, is refused: a link could lead out of root.
func copyPlugin(root, dst string) error {
	if _, err := os.Stat(root); err != nil {
		return err
	}
	if err := os.MkdirAll(dst, 0o755); err != nil {
		return err
	}
	for _, name := range pluginAllow {
		src := filepath.Join(root, name)
		if _, err := os.Lstat(src); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(root, p)
			if err != nil || !filepath.IsLocal(rel) {
				return fmt.Errorf("%s leaves the plugin folder", p)
			}
			target := filepath.Join(dst, rel)
			switch {
			case d.Type()&fs.ModeSymlink != 0:
				return fmt.Errorf("%s is a link", rel)
			case d.IsDir():
				return os.MkdirAll(target, 0o755)
			case !d.Type().IsRegular():
				return fmt.Errorf("%s is not a regular file", rel)
			}
			info, err := d.Info()
			if err != nil {
				return err
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			return os.WriteFile(target, b, info.Mode().Perm())
		})
		if err != nil {
			return err
		}
	}
	return nil
}

// Argv expands the template for dir and prompt.
func (a Agent) Argv(dir, prompt string) ([]string, error) { return a.argv(dir, prompt, a.Plugin) }

func (a Agent) argv(dir, prompt, plugin string) ([]string, error) {
	tmpl := a.Template
	if strings.TrimSpace(tmpl) == "" {
		tmpl = DefaultAgent
	}
	return agentcmd.Expand(tmpl, map[string]string{"prompt": prompt, "plugin": plugin, "budget": a.Budget, "dir": dir})
}

// Run runs the agent in dir until it exits or timeout passes. With a context
// from evalrun.WithIsolated it loads a plugin copy that holds only the
// allow-listed folders, and finds the running loops binary first on PATH.
func (a Agent) Run(ctx context.Context, dir, prompt string, timeout time.Duration) error {
	return a.run(ctx, dir, prompt, timeout, false)
}

// RunPrivate is Run as a private advisory lane: the lane's environment is set
// and the forge and git credentials are removed from it.
func (a Agent) RunPrivate(ctx context.Context, dir, prompt string, timeout time.Duration) error {
	return a.run(ctx, dir, prompt, timeout, true)
}

func (a Agent) run(ctx context.Context, dir, prompt string, timeout time.Duration, private bool) error {
	plugin, env := a.Plugin, agentcmd.Env(os.Environ())
	isolated := evalrun.Isolated(ctx)
	if isolated || private {
		work, err := os.MkdirTemp(a.TempDir, "loops-agent-")
		if err != nil {
			return err
		}
		defer func() { _ = os.RemoveAll(work) }()
		bin, gh := filepath.Join(work, "bin"), filepath.Join(work, "gh")
		if err := a.linkLoops(bin); err != nil {
			return err
		}
		if err := os.Mkdir(gh, 0o755); err != nil {
			return err
		}
		if isolated {
			plugin = filepath.Join(work, "plugin")
			if err := copyPlugin(a.Plugin, plugin); err != nil {
				return fmt.Errorf("plugin copy: %w", err)
			}
		}
		if private {
			env = agentcmd.PrivateEnv(env, bin, gh)
		} else {
			env = withFirstOnPath(env, bin)
		}
	}
	argv, err := a.argv(dir, prompt, plugin)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = dir
	cmd.Env = env
	out := a.Out
	if out == nil {
		out = io.Discard
	}
	cmd.Stdout, cmd.Stderr = out, out
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return fmt.Errorf("agent stopped after %s: %w", timeout, ctx.Err())
		}
		return fmt.Errorf("agent: %w", err)
	}
	return nil
}
