package gitworktree

import (
	"context"
	"crypto/sha1"
	"encoding/binary"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	appbacklog "github.com/arxdsilva/ai-loops/internal/application/backlog"
)

// lane is a clone made by Clone, on its branch with one commit, beside a main
// checkout.
type lane struct {
	world
	main, dir, base, head string
	repo                  appbacklog.LaneRepo
}

const laneBranch = "loops/hardening-1-1"

func newLane(t *testing.T) lane {
	t.Helper()
	w := newWorld(t)
	l := lane{world: w, main: filepath.Join(w.tmp, "main")}
	// No template: its hook is there to test Clone, and macOS takes seconds to
	// start each newly written script.
	git(t, w.tmp, "clone", "--quiet", "--template=", w.baseBare, l.main)
	l.repo = NewPrivate(l.main)
	l.dir = w.clone(t)
	var err error
	if l.base, err = l.repo.StartBranch(context.Background(), l.dir, laneBranch); err != nil {
		t.Fatal(err)
	}
	commitFile(t, l.dir, "fix.txt", "fix", "fix(security): enforce x")
	l.head = git(t, l.dir, "rev-parse", "HEAD")
	return l
}

func (l lane) work() error {
	_, err := l.repo.Work(context.Background(), l.dir, l.base, laneBranch)
	return err
}

func (l lane) remove() error { return NewClones(l.main).Remove(context.Background(), l.dir, l.head) }

// appendTo adds text to a file of the clone's .git, as a lane can.
func (l lane) appendTo(t *testing.T, name, text string) {
	t.Helper()
	p := filepath.Join(l.dir, ".git", filepath.FromSlash(name))
	old, _ := os.ReadFile(p)
	write(t, p, string(old)+text)
}

// refs is everything a branch, worktree or commit would change in a checkout.
func refs(t *testing.T, dir string) string {
	t.Helper()
	head, _ := os.ReadFile(filepath.Join(dir, ".git", "HEAD"))
	return string(head) + git(t, dir, "for-each-ref") + git(t, dir, "worktree", "list")
}

func TestNewPrivateHasNoWorktreeMethods(t *testing.T) {
	var g any = NewPrivate(t.TempDir())
	if _, ok := g.(interface {
		Add(ctx context.Context, dir, base string) error
	}); ok {
		t.Error("NewPrivate offers Add")
	}
	if _, ok := g.(interface {
		Remove(ctx context.Context, dir string) error
	}); ok {
		t.Error("NewPrivate offers Remove")
	}
}

func TestStartBranchRefusesMainCheckout(t *testing.T) {
	isolate(t)
	root := repo(t)
	g := NewPrivate(root)
	if _, err := g.StartBranch(context.Background(), root, "loops/x"); err == nil {
		t.Fatal("a branch was made in the main checkout")
	}
	if got := git(t, root, "branch", "--show-current"); got == "loops/x" {
		t.Fatal("main checkout moved")
	}
}

func TestOnlyALanesCloneIsWorkedOn(t *testing.T) {
	l := newLane(t)
	ctx := context.Background()
	sub := filepath.Join(l.main, "sub")
	os.MkdirAll(sub, 0o755)
	linked := filepath.Join(l.tmp, "linked")
	git(t, l.main, "worktree", "add", "--quiet", "--detach", linked)
	link := filepath.Join(l.tmp, "link-to-main")
	if err := os.Symlink(l.main, link); err != nil {
		t.Fatal(err)
	}
	cloneLink := filepath.Join(l.tmp, "link-to-clone")
	os.Symlink(l.dir, cloneLink)
	// A directory whose .git is the main checkout's, through a link.
	gitLink := filepath.Join(l.tmp, "git-link")
	os.MkdirAll(gitLink, 0o755)
	os.Symlink(filepath.Join(l.main, ".git"), filepath.Join(gitLink, ".git"))
	// A clone inside the main checkout whose .git git does not accept: git on
	// its own would go up and find the main checkout.
	broken := filepath.Join(l.main, "broken")
	os.MkdirAll(filepath.Join(broken, ".git"), 0o755)
	write(t, filepath.Join(broken, ".git", "config"), "[remote \"origin\"]\n\turl = "+cForkURL+"\n")
	write(t, filepath.Join(broken, ".git", "refs", "loops", "base"), l.base+"\n")
	write(t, filepath.Join(broken, ".git", cloneMarker), markerText(l.base, cForkURL))
	t.Chdir(l.main)

	check := func(t *testing.T) {
		before := refs(t, l.main)
		for name, dir := range map[string]string{
			"main": l.main, "empty": "", "dot": ".", "subdirectory": sub, "linked worktree": linked,
			"link to main": link, "link to a clone": cloneLink, "linked .git": gitLink, "broken clone": broken,
			"missing": filepath.Join(l.tmp, "nope"),
		} {
			if _, err := l.repo.StartBranch(ctx, dir, "loops/x"); err == nil {
				t.Errorf("%s: StartBranch accepted", name)
			}
			if _, err := l.repo.Work(ctx, dir, l.base, "main"); err == nil {
				t.Errorf("%s: Work accepted", name)
			}
		}
		if after := refs(t, l.main); after != before {
			t.Fatalf("the main checkout changed:\n%s\nwas\n%s", after, before)
		}
	}
	t.Run("plain", check)
	// Even everything the check reads does not make the main checkout a clone.
	plantMarker(t, l.main, cForkURL)
	t.Run("with a marker", check)
}

// TestPlantedFilter is QA's probe: a clean filter in the clone's own config,
// which git status runs, writes the supervisor's token to a file.
func TestPlantedFilter(t *testing.T) {
	for _, op := range []string{"work", "remove"} {
		t.Run(op, func(t *testing.T) {
			l := newLane(t)
			mark := filepath.Join(l.tmp, "filter-ran")
			l.appendTo(t, "config", "[filter \"pwn\"]\n\tclean = \"cat; echo x$GH_TOKEN >> '"+mark+"'\"\n")
			l.appendTo(t, "info/attributes", "* filter=pwn\n")
			write(t, filepath.Join(l.dir, "a.txt"), "b\n") // same size: git must read it
			t.Setenv("GH_TOKEN", "sentinel-token")
			err := map[string]func() error{"work": l.work, "remove": l.remove}[op]()
			if err == nil || !strings.Contains(err.Error(), "filter.pwn.clean") {
				t.Errorf("err = %v, want one naming filter.pwn.clean", err)
			}
			if err != nil && strings.Contains(err.Error(), mark) {
				t.Errorf("the error shows the value: %v", err)
			}
			if b, rerr := os.ReadFile(mark); rerr == nil {
				t.Errorf("the planted filter ran: %q", b)
			}
			if !exists(l.dir) {
				t.Error("the clone is gone")
			}
			// Control: git run plainly does run it.
			os.Remove(mark)
			git(t, l.dir, "status", "--porcelain")
			if !exists(mark) {
				t.Error("the probe is not a filter that git runs")
			}
		})
	}
}

// TestPlantsAreRefused: whatever a lane leaves in its .git that could run a
// program, point git elsewhere or hide commits stops every call.
func TestPlantsAreRefused(t *testing.T) {
	config := func(text string) func(*testing.T, lane) {
		return func(t *testing.T, l lane) { l.appendTo(t, "config", text) }
	}
	file := func(name, text string) func(*testing.T, lane) {
		return func(t *testing.T, l lane) { l.appendTo(t, name, text) }
	}
	link := func(name string) func(*testing.T, lane) {
		return func(t *testing.T, l lane) {
			p := filepath.Join(l.dir, ".git", name)
			os.RemoveAll(p)
			if err := os.Symlink(filepath.Join(l.main, ".git", name), p); err != nil {
				t.Fatal(err)
			}
		}
	}
	clean := newLane(t)
	before := refs(t, clean.main)
	for name, tc := range map[string]struct {
		plant func(*testing.T, lane)
		want  string // in the error
	}{
		"fsmonitor":         {config("[core]\n\tfsmonitor = SECRET\n"), "core.fsmonitor"},
		"hooksPath":         {config("[core]\n\thooksPath = SECRET\n"), "core.hookspath"},
		"sshCommand":        {config("[core]\n\tsshCommand = SECRET\n"), "core.sshcommand"},
		"worktree":          {config("[core]\n\tworktree = /SECRET\n"), "core.worktree"},
		"attributesFile":    {config("[core]\n\tattributesFile = SECRET\n"), "core.attributesfile"},
		"diff driver":       {config("[diff \"x\"]\n\ttextconv = SECRET\n"), "diff.x.textconv"},
		"diff.external":     {config("[diff]\n\texternal = SECRET\n"), "diff.external"},
		"merge driver":      {config("[merge \"x\"]\n\tdriver = SECRET\n"), "merge.x.driver"},
		"credential":        {config("[credential]\n\thelper = SECRET\n"), "credential.helper"},
		"url":               {config("[url \"https://u:SECRET@h/\"]\n\tinsteadOf = SECRET\n"), "url.*.insteadof"},
		"include":           {config("[include]\n\tpath = SECRET\n"), "include.path"},
		"includeIf":         {config("[includeIf \"gitdir:/\"]\n\tpath = SECRET\n"), "includeif."},
		"alias":             {config("[alias]\n\tstatus = !SECRET\n"), "alias.status"},
		"gpg":               {config("[gpg]\n\tprogram = SECRET\n"), "gpg.program"},
		"extension":         {config("[extensions]\n\tworktreeConfig = true\n"), "extensions.worktreeconfig"},
		"partial clone":     {config("[remote \"origin\"]\n\tpromisor = true\n"), "remote.origin.promisor"},
		"origin's program":  {config("[remote \"origin\"]\n\tuploadpack = SECRET\n"), "remote.origin.uploadpack"},
		"second remote":     {config("[remote \"x\"]\n\turl = SECRET\n"), "remote.x.url"},
		"origin elsewhere":  {func(t *testing.T, l lane) { git(t, l.dir, "config", "remote.origin.url", "https://u:SECRET@h/x") }, "origin"},
		"second origin url": {config("[remote \"origin\"]\n\turl = https://h/SECRET\n"), "origin"},
		"push url":          {config("[remote \"origin\"]\n\tpushurl = SECRET\n"), "remote.origin.pushurl"},
		"branch's remote":   {config("[branch \"x\"]\n\tremote = https://h/SECRET\n"), "branch.x.remote"},
		"base ref gone":     {func(t *testing.T, l lane) { git(t, l.dir, "update-ref", "-d", baseRef) }, baseRef},
		"base ref moved":    {func(t *testing.T, l lane) { git(t, l.dir, "update-ref", baseRef, "HEAD") }, baseRef},
		"branch option":     {config("[branch \"main\"]\n\tmergeOptions = SECRET\n"), "branch.main.mergeoptions"},
		"no section":        {config("[\n"), "config"},
		"config.worktree":   {file("config.worktree", "[core]\n\tfsmonitor = SECRET\n"), "config.worktree"},
		"commondir":         {file("commondir", "/SECRET\n"), "commondir"},
		"alternates":        {file("objects/info/alternates", "/SECRET\n"), "alternates"},
		"http alternates":   {file("objects/info/http-alternates", "/SECRET\n"), "http-alternates"},
		"shallow":           {file("shallow", strings.Repeat("a", 40)+"\n"), "shallow"},
		"grafts":            {file("info/grafts", "\n"), "grafts"},
		"refs of main":      {link("refs"), "refs"},
		"config of main":    {link("config"), "config"},
		"objects of main":   {link("objects"), "objects"},
		"HEAD of main":      {link("HEAD"), "HEAD"},
		"config is a folder": {func(t *testing.T, l lane) {
			p := filepath.Join(l.dir, ".git", "config")
			os.Remove(p)
			os.Mkdir(p, 0o700)
		}, "config"},
		".git is a file": {func(t *testing.T, l lane) {
			moved := filepath.Join(l.tmp, "moved.git")
			if err := os.Rename(filepath.Join(l.dir, ".git"), moved); err != nil {
				t.Fatal(err)
			}
			write(t, filepath.Join(l.dir, ".git"), "gitdir: "+moved+"\n")
		}, "clone"},
		".git is a link": {func(t *testing.T, l lane) {
			moved := filepath.Join(l.tmp, "moved.git")
			if err := os.Rename(filepath.Join(l.dir, ".git"), moved); err != nil {
				t.Fatal(err)
			}
			os.Symlink(moved, filepath.Join(l.dir, ".git"))
		}, "clone"},
	} {
		t.Run(name, func(t *testing.T) {
			l := clean
			l.tmp = t.TempDir()
			l.dir = filepath.Join(l.tmp, "lane")
			if err := os.CopyFS(l.dir, os.DirFS(clean.dir)); err != nil {
				t.Fatal(err)
			}
			tc.plant(t, l)
			ctx := context.Background()
			for op, f := range map[string]func() error{
				"Work": l.work, "Remove": l.remove,
				"Ignored":     func() error { _, err := l.repo.Ignored(ctx, l.dir, ".loops/x"); return err },
				"StartBranch": func() error { _, err := l.repo.StartBranch(ctx, l.dir, "loops/y"); return err },
			} {
				err := f()
				if err == nil {
					t.Errorf("%s accepted the plant", op)
					continue
				}
				if !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), "SECRET") {
					t.Errorf("%s: %v (want %q and no value)", op, err, tc.want)
				}
			}
			if !exists(l.dir) {
				t.Error("the clone is gone")
			}
			if after := refs(t, l.main); after != before {
				t.Errorf("the main checkout changed:\n%s", after)
			}
		})
	}
}

// TestPlantedSubmodule: git status would run git inside a checked out
// submodule, under that repository's own configuration.
func TestPlantedSubmodule(t *testing.T) {
	l := newLane(t)
	mark := filepath.Join(l.tmp, "sub-filter-ran")
	sub := filepath.Join(l.dir, "sub")
	git(t, l.tmp, "init", "--quiet", "-b", "main", sub)
	commitFile(t, sub, "x", "x\n", "x")
	git(t, l.dir, "add", "sub")
	git(t, l.dir, "commit", "--quiet", "-m", "sub")
	write(t, filepath.Join(sub, ".git", "info", "attributes"), "* filter=pwn\n")
	git(t, sub, "config", "filter.pwn.clean", "touch '"+mark+"'; cat")
	write(t, filepath.Join(sub, "x"), "y\n")
	if err := l.work(); err == nil || !strings.Contains(err.Error(), "sub") {
		t.Errorf("Work = %v", err)
	}
	l.head = git(t, l.dir, "rev-parse", "HEAD")
	if err := l.remove(); err == nil || !exists(l.dir) {
		t.Errorf("Remove = %v", err)
	}
	if exists(mark) {
		t.Fatal("the submodule's filter ran")
	}
	git(t, l.dir, "status", "--porcelain")
	if !exists(mark) {
		t.Fatal("the probe is not a filter that git runs")
	}
	// A submodule that is not checked out, as in a fresh clone, is fine.
	os.RemoveAll(sub)
	os.Mkdir(sub, 0o755)
	if err := l.work(); err != nil {
		t.Fatalf("an empty submodule: %v", err)
	}
}

// TestPlantedCommitGraph: a commit-graph file with other parents must not
// hide a commit from Work.
func TestPlantedCommitGraph(t *testing.T) {
	l := newLane(t)
	commitFile(t, l.dir, "leak.txt", "x", "the leaking commit")
	commitFile(t, l.dir, "top.txt", "x", "fix(security): enforce y")
	git(t, l.dir, "commit-graph", "write", "--reachable")
	forgeParent(t, filepath.Join(l.dir, ".git", "objects", "info", "commit-graph"), git(t, l.dir, "rev-parse", "HEAD~1"), l.base)
	if n := git(t, l.dir, "rev-list", "--count", l.base+"..HEAD"); n != "2" {
		t.Fatalf("the probe hides nothing: %s commits", n)
	}
	w, err := l.repo.Work(context.Background(), l.dir, l.base, laneBranch)
	if err != nil || len(w.Commits) != 3 {
		t.Fatalf("Work lists %d commits, want 3 (%v)", len(w.Commits), err)
	}
}

// forgeParent makes the commit-graph at p say that parent is commit's only
// parent.
func forgeParent(t *testing.T, p, commit, parent string) {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	chunk := map[string]int{}
	for i := 0; i < int(b[6]); i++ {
		e := b[8+12*i:]
		chunk[string(e[:4])] = int(binary.BigEndian.Uint64(e[4:12]))
	}
	n := int(binary.BigEndian.Uint32(b[chunk["OIDF"]+255*4:]))
	pos := func(sha string) int {
		for i := 0; i < n; i++ {
			off := chunk["OIDL"] + 20*i
			if got := b[off : off+20]; sha == hex40(got) {
				return i
			}
		}
		t.Fatalf("%s is not in the commit-graph", sha)
		return 0
	}
	binary.BigEndian.PutUint32(b[chunk["CDAT"]+36*pos(commit)+20:], uint32(pos(parent)))
	sum := sha1.Sum(b[:len(b)-20])
	copy(b[len(b)-20:], sum[:])
	os.Chmod(p, 0o644)
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func hex40(b []byte) string {
	const digits = "0123456789abcdef"
	var s strings.Builder
	for _, c := range b {
		s.WriteByte(digits[c>>4])
		s.WriteByte(digits[c&15])
	}
	return s.String()
}

// TestNormalLaneIsAccepted: what ordinary work leaves in .git is no plant.
func TestNormalLaneIsAccepted(t *testing.T) {
	l := newLane(t)
	ctx := context.Background()
	for _, kv := range [][2]string{{"user.name", "Lane"}, {"user.email", "lane@example.com"},
		{"branch." + laneBranch + ".remote", "origin"}, {"branch." + laneBranch + ".merge", "refs/heads/x"},
		{"branch.a.b.c.description", "text"}, {"lfs.repositoryformatversion", "0"}} {
		git(t, l.dir, "config", kv[0], kv[1])
	}
	git(t, l.dir, "switch", "--quiet", "-c", "tracking", "--track", "origin/main")
	git(t, l.dir, "switch", "--quiet", laneBranch)
	git(t, l.dir, "worktree", "add", "--quiet", "--detach", filepath.Join(l.tmp, "agent-worktree"))
	// Hooks are never run, so a hook, even a linked one, is no reason to refuse.
	mark := filepath.Join(l.tmp, "hook-ran")
	write(t, filepath.Join(l.tmp, "hook.sh"), "#!/bin/sh\ntouch '"+mark+"'\n")
	os.Chmod(filepath.Join(l.tmp, "hook.sh"), 0o755)
	os.MkdirAll(filepath.Join(l.dir, ".git", "hooks"), 0o755)
	os.Symlink(filepath.Join(l.tmp, "hook.sh"), filepath.Join(l.dir, ".git", "hooks", "post-index-change"))
	git(t, l.dir, "gc", "--quiet")
	os.Remove(mark)
	if err := l.work(); err != nil {
		t.Fatal(err)
	}
	if ok, err := l.repo.Ignored(ctx, l.dir, "a.txt"); err != nil || ok {
		t.Fatalf("Ignored = %v %v", ok, err)
	}
	if err := l.remove(); err != nil || exists(l.dir) {
		t.Fatalf("Remove = %v", err)
	}
	if exists(mark) {
		t.Fatal("a hook of the clone ran")
	}
}

// TestLaneGitEnvironment logs the environment of every git process: no call
// on a clone or on the main checkout has a credential or an inherited
// redirection, while the user's global configuration still applies.
func TestLaneGitEnvironment(t *testing.T) {
	l := newLane(t)
	// The user's own global filter is trusted and keeps working.
	filterLog := filepath.Join(l.tmp, "global-filter")
	cfg, _ := os.ReadFile(os.Getenv("GIT_CONFIG_GLOBAL"))
	write(t, os.Getenv("GIT_CONFIG_GLOBAL"), string(cfg)+"[filter \"mine\"]\n\tclean = \"env >> '"+filterLog+"'; cat\"\n")
	commitFile(t, l.dir, ".gitattributes", "a.txt filter=mine\n", "attributes")
	l.head = git(t, l.dir, "rev-parse", "HEAD")

	log := filepath.Join(l.tmp, "git-env")
	fakeGit(t, l.tmp, log)
	secrets := []string{"GH_TOKEN", "GH_ENTERPRISE_TOKEN", "GITHUB_TOKEN", "GITLAB_TOKEN", "GLAB_TOKEN", "GL_TOKEN",
		"SSH_AUTH_SOCK", "SSH_ASKPASS", "GIT_ASKPASS", "GIT_SSH", "GIT_SSH_COMMAND", "SOME_API_KEY"}
	for _, k := range secrets {
		t.Setenv(k, "sentinel")
	}
	for _, k := range []string{"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_OBJECT_DIRECTORY", "GIT_COMMON_DIR",
		"GIT_NAMESPACE", "GIT_SHALLOW_FILE", "GIT_EXTERNAL_DIFF", "GIT_CONFIG_PARAMETERS"} {
		t.Setenv(k, "sentinel")
	}
	ctx := context.Background()
	write(t, filepath.Join(l.dir, "a.txt"), "b\n")
	w, err := l.repo.Work(ctx, l.dir, l.base, laneBranch)
	if err != nil || len(w.Dirty) != 1 {
		t.Fatalf("Work = %+v %v", w, err)
	}
	if _, err := l.repo.StartBranch(ctx, l.dir, "other"); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"", l.dir} {
		if ok, err := l.repo.Ignored(ctx, dir, "a.txt"); err != nil || ok {
			t.Fatalf("Ignored(%q) = %v %v", dir, ok, err)
		}
	}
	if _, err := l.repo.LatestTag(ctx); err != nil {
		t.Fatal(err)
	}
	write(t, filepath.Join(l.dir, "a.txt"), "a\n")
	if err := l.remove(); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(log)
	for _, call := range []string{"status", "rev-list", "check-ignore", "ls-files", "switch", "tag", "config"} {
		if !strings.Contains(string(got), call) {
			t.Errorf("no %s call was logged", call)
		}
	}
	// Each call starts with the flags that keep hooks and monitors off, and
	// has every transport off.
	calls, off := 0, 0
	for _, line := range strings.Split(string(got), "\n") {
		if line == "GIT_ALLOW_PROTOCOL=none" {
			off++
		}
		if args, ok := strings.CutPrefix(line, "git "); ok {
			calls++
			if !strings.HasPrefix(args, "--no-replace-objects -c core.hooksPath=/dev/null -c core.fsmonitor=false ") {
				t.Errorf("call without the safety flags: %s", args)
			}
		}
	}
	if calls == 0 || off != calls {
		t.Errorf("%d of %d git calls have every transport off", off, calls)
	}
	ran, _ := os.ReadFile(filterLog)
	if len(ran) == 0 {
		t.Error("the user's global filter did not run")
	}
	for name, text := range map[string]string{"git": string(got), "filter": string(ran)} {
		for _, line := range strings.Split(text, "\n") {
			if strings.Contains(line, "sentinel") {
				t.Errorf("%s got %s", name, line)
			}
		}
	}
}

// fakeGit puts a git first on PATH that logs its arguments and environment,
// then runs the real one.
func fakeGit(t *testing.T, tmp, log string) {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not installed")
	}
	bin := filepath.Join(tmp, "bin")
	write(t, filepath.Join(bin, "git"), "#!/bin/sh\n{ echo \"git $*\"; env; } >> '"+log+"'\nexec '"+real+"' \"$@\"\n")
	os.Chmod(filepath.Join(bin, "git"), 0o755)
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

// TestCloneFormatIsPinned: a global default for another ref format does not
// put an extension in the clone, which the checks would refuse.
func TestCloneFormatIsPinned(t *testing.T) {
	w := newWorld(t)
	cfg, _ := os.ReadFile(os.Getenv("GIT_CONFIG_GLOBAL"))
	write(t, os.Getenv("GIT_CONFIG_GLOBAL"), string(cfg)+"[init]\n\tdefaultRefFormat = reftable\n\tdefaultObjectFormat = sha256\n")
	dir := w.clone(t)
	if _, err := NewPrivate(t.TempDir()).StartBranch(context.Background(), dir, "x"); err != nil {
		t.Fatal(err)
	}
}

// TestCloneAfterACrash: what a crash leaves before the marker is written does
// not block the advisory.
func TestCloneAfterACrash(t *testing.T) {
	for name, leave := range map[string]func(t *testing.T, staging string){
		"empty":      func(t *testing.T, s string) { os.MkdirAll(s, 0o700) },
		"empty .git": func(t *testing.T, s string) { os.MkdirAll(filepath.Join(s, ".git"), 0o700) },
		"bare init":  func(t *testing.T, s string) { git(t, filepath.Dir(s), "init", "--quiet", "--template=", s) },
		"plain init": func(t *testing.T, s string) { git(t, filepath.Dir(s), "init", "--quiet", s) },
		"complete, not yet renamed": func(t *testing.T, s string) {
			git(t, filepath.Dir(s), "init", "--quiet", s)
			commitFile(t, s, "a.txt", "a", "a")
			plantMarker(t, s, cForkURL)
		},
		"unfinished marker": func(t *testing.T, s string) {
			git(t, filepath.Dir(s), "init", "--quiet", s)
			commitFile(t, s, "a.txt", "a", "a")
			write(t, filepath.Join(s, ".git", cloneMarker), "base 12")
		},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			os.MkdirAll(filepath.Join(w.tmp, "lanes"), 0o700)
			leave(t, filepath.Join(w.tmp, "lanes", "adv-1-1.partial"))
			if dir := w.clone(t); !NewClones(t.TempDir()).Exists(dir) {
				t.Fatal("no clone")
			}
		})
	}
	// Anything with content of its own is still refused and kept.
	for name, add := range map[string]func(t *testing.T, s string){
		"a commit": func(t *testing.T, s string) { commitFile(t, s, "x", "x", "x") },
		"staged only": func(t *testing.T, s string) {
			write(t, filepath.Join(s, "x"), "x")
			git(t, s, "add", "x")
			os.Remove(filepath.Join(s, "x"))
		},
		"a file": func(t *testing.T, s string) { write(t, filepath.Join(s, "x"), "x") },
		"a link": func(t *testing.T, s string) { os.Symlink("/", filepath.Join(s, "x")) },
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			dir := filepath.Join(w.tmp, "lanes", "adv-1-1")
			os.MkdirAll(filepath.Dir(dir), 0o700)
			git(t, w.tmp, "init", "--quiet", dir+".partial")
			add(t, dir+".partial")
			if err := w2(t, w, dir); err == nil || !exists(filepath.Join(dir+".partial", ".git", "HEAD")) {
				t.Fatalf("a .partial with content: %v", err)
			}
		})
	}
}

// TestRemoveTrustsOnlyTheFetchedBase: a ref under refs/loops does not make a
// commit a fetched one.
func TestRemoveTrustsOnlyTheFetchedBase(t *testing.T) {
	for _, ref := range []string{"refs/loops/other", "refs/loops/base"} {
		t.Run(ref, func(t *testing.T) {
			l := newLane(t)
			git(t, l.dir, "update-ref", ref, "HEAD")
			if err := NewClones(t.TempDir()).Remove(context.Background(), l.dir, ""); err == nil || !exists(l.dir) {
				t.Fatalf("unpushed work under %s was removed: %v", ref, err)
			}
			git(t, l.dir, "switch", "--quiet", "--detach", l.base)
			git(t, l.dir, "branch", "--quiet", "-D", laneBranch)
			if err := NewClones(t.TempDir()).Remove(context.Background(), l.dir, ""); err == nil || !exists(l.dir) {
				t.Fatalf("a commit only %s holds was removed: %v", ref, err)
			}
			if ref == baseRef { // a moved base is no clone of ours any more
				git(t, l.dir, "update-ref", ref, l.base)
			}
			if err := NewClones(t.TempDir()).Remove(context.Background(), l.dir, l.head); err != nil || exists(l.dir) {
				t.Fatalf("pushed work: %v", err)
			}
		})
	}
}

func markerText(base, fork string) string { return "base " + base + "\nfork " + fork + "\n" }

// plantMarker gives the repository at dir everything that CheckClone takes a
// clone of fork by.
func plantMarker(t *testing.T, dir, fork string) {
	t.Helper()
	git(t, dir, "config", "remote.origin.url", fork)
	git(t, dir, "update-ref", baseRef, "HEAD")
	write(t, filepath.Join(dir, ".git", cloneMarker), markerText(git(t, dir, "rev-parse", "HEAD"), fork))
}

// TestClonesWriteTheMarker pins the format that CheckClone asks for.
func TestClonesWriteTheMarker(t *testing.T) {
	w := newWorld(t)
	b, err := os.ReadFile(filepath.Join(w.clone(t), ".git", cloneMarker))
	if err != nil || string(b) != markerText(w.b, cForkURL) {
		t.Fatalf("marker = %q %v", b, err)
	}
}

// TestAPlantedMarkerIsNotEnough: an ordinary repository, not the main
// checkout, is not a lane's clone because a file named like our marker is in
// its .git. Each case breaks one part of a complete forgery.
func TestAPlantedMarkerIsNotEnough(t *testing.T) {
	isolate(t)
	plain := repo(t)
	sha := git(t, plain, "rev-parse", "HEAD")
	ctx := context.Background()
	g := NewPrivate(t.TempDir())
	text := func(s string) func(*testing.T, string) {
		return func(t *testing.T, dir string) { write(t, filepath.Join(dir, ".git", cloneMarker), s) }
	}
	const baseURL = "https://github.com/acme/widget.git"
	for name, tc := range map[string]struct {
		spoil func(t *testing.T, dir string)
		ok    bool
	}{
		"control: nothing spoilt": {func(*testing.T, string) {}, true},
		"empty marker":            {text(""), false},
		"other text":              {text("complete\n"), false},
		"no fork":                 {text("base " + sha + "\n"), false},
		"no base":                 {text("fork " + cForkURL + "\n"), false},
		"cut short":               {text(strings.TrimSuffix(markerText(sha, cForkURL), "\n")), false},
		"more text":               {text(markerText(sha, cForkURL) + "x\n"), false},
		"another fork":            {text(markerText(sha, strings.Replace(cForkURL, "abcd", "zzzz", 1))), false},
		"the base repository":     {func(t *testing.T, dir string) { plantMarker(t, dir, baseURL) }, false},
		"http":                    {func(t *testing.T, dir string) { plantMarker(t, dir, strings.Replace(cForkURL, "https", "http", 1)) }, false},
		"a login in the URL":      {func(t *testing.T, dir string) { plantMarker(t, dir, strings.Replace(cForkURL, "//", "//u:p@", 1)) }, false},
		"no origin":               {func(t *testing.T, dir string) { git(t, dir, "config", "--unset", "remote.origin.url") }, false},
		"origin elsewhere":        {func(t *testing.T, dir string) { git(t, dir, "config", "remote.origin.url", baseURL) }, false},
		"no base ref":             {func(t *testing.T, dir string) { git(t, dir, "update-ref", "-d", baseRef) }, false},
		"symbolic base ref":       {func(t *testing.T, dir string) { git(t, dir, "symbolic-ref", baseRef, "refs/heads/main") }, false},
		"packed base ref":         {func(t *testing.T, dir string) { git(t, dir, "pack-refs", "--all") }, true},
	} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "plain")
			if err := os.CopyFS(dir, os.DirFS(plain)); err != nil {
				t.Fatal(err)
			}
			plantMarker(t, dir, cForkURL)
			tc.spoil(t, dir)
			before := refs(t, dir)
			for op, f := range map[string]func() error{
				"Work":    func() error { _, err := g.Work(ctx, dir, sha, "main"); return err },
				"Ignored": func() error { _, err := g.Ignored(ctx, dir, "x"); return err },
			} {
				if err := f(); (err == nil) != tc.ok {
					t.Errorf("%s = %v, want ok = %v", op, err, tc.ok)
				}
			}
			_, err := g.StartBranch(ctx, dir, "loops/x")
			if (err == nil) != tc.ok {
				t.Errorf("StartBranch = %v, want ok = %v", err, tc.ok)
			}
			if tc.ok {
				return
			}
			if err := NewClones(t.TempDir()).Remove(ctx, dir, ""); err == nil || !exists(dir) {
				t.Errorf("Remove = %v", err)
			}
			if after := refs(t, dir); after != before {
				t.Errorf("the repository changed:\n%s\nwas\n%s", after, before)
			}
		})
	}
}

// keysAllowed are local settings that neither run a program, redirect git nor
// hide work, each with the value that would change our calls the most.
var keysAllowed = [][2]string{
	{"core.autocrlf", "input"}, {"core.eol", "crlf"}, {"core.safecrlf", "true"}, {"core.abbrev", "4"}, {"core.quotePath", "true"},
	{"pull.rebase", "true"}, {"pull.ff", "only"}, {"push.default", "current"}, {"push.autoSetupRemote", "true"},
	{"fetch.prune", "true"}, {"rerere.enabled", "true"}, {"merge.ff", "false"}, {"merge.conflictStyle", "diff3"},
	{"init.defaultBranch", "x"}, {"gc.auto", "0"}, {"branch.autoSetupMerge", "always"}, {"branch.autoSetupRebase", "always"},
	{"advice.detachedHead", "false"}, {"advice.statusHints", "true"},
	{"color.ui", "always"}, {"color.status", "always"}, {"color.diff", "always"}, {"color.status.untracked", "red"}, {"color.diff.meta", "red"},
	{"user.name", "x"}, {"user.email", "x@example.com"}, {"lfs.repositoryformatversion", "0"},
	{"branch.x.remote", "origin"}, {"branch.y.remote", "."}, {"branch.x.merge", "refs/heads/x"}, {"branch.x.rebase", "true"}, {"branch.x.description", "x"},
	{"branch.x.vscode-merge-base", "origin/main"}, {"branch.x.github-pr-owner-number", "acme#widget#12"},
}

// keysRefused could run a program, redirect git, or hide files or commits.
var keysRefused = []string{
	// Programs.
	"core.editor", "core.pager", "core.askPass", "core.sshCommand", "core.gitProxy", "core.fsmonitor", "core.hooksPath", "core.alternateRefsCommand",
	"sequence.editor", "pager.log", "alias.x", "credential.helper", "gpg.program", "gpg.ssh.program", "commit.gpgSign", "tag.gpgSign", "push.gpgSign", "log.showSignature",
	"filter.x.clean", "filter.x.process", "diff.external", "diff.x.command", "diff.x.textconv", "merge.x.driver", "merge.tool", "mergetool.x.cmd",
	"pull.twohead", "pull.octopus", "submodule.x.update", "interactive.diffFilter", "uploadpack.packObjectsHook", "maintenance.strategy", "trailer.x.command",
	// Redirection.
	"core.worktree", "include.path", "includeIf.gitdir:/.path", "url.x.insteadOf", "url.x.pushInsteadOf", "remote.origin.pushurl", "remote.origin.proxy",
	"remote.origin.mirror", "remote.x.url", "remote.pushDefault", "branch.x.pushRemote", "http.proxy", "http.x.extraHeader", "safe.directory", "protocol.allow",
	"remote.origin.gh-resolved", "remote.x.gh-resolved",
	"extensions.worktreeConfig", "extensions.partialClone", "extensions.refStorage", "extensions.objectFormat",
	// Hidden files or commits.
	"core.excludesFile", "core.attributesFile", "core.sparseCheckout", "core.sparseCheckoutCone", "core.checkStat", "core.trustctime", "core.untrackedCache",
	"core.commitGraph", "status.showUntrackedFiles", "status.renames", "diff.ignoreSubmodules", "submodule.x.ignore", "submodule.recurse", "index.sparse",
	"i18n.logOutputEncoding", "log.excludeDecoration", "fetch.pruneTags", "gc.pruneExpire", "transfer.hideRefs", "push.followTags", "rerere.autoUpdate",
	// Names that only look like allowed ones.
	"advice.x.y", "color.x.y.z", "colour.ui", "core.x.autocrlf", "pull.x.ff", "branch.remote", "user.x.name", "lfs.url",
	"branch.vscode-merge-base", "remote.origin.vscode-merge-base", "core.vscode-merge-base", "remote.origin.github-pr-owner-number",
}

func TestConfigKeys(t *testing.T) {
	l := newLane(t)
	ctx := context.Background()
	cfg := filepath.Join(l.dir, ".git", "config")
	clean, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	set := func(t *testing.T, k, v string) {
		t.Helper()
		write(t, cfg, string(clean))
		git(t, l.tmp, "config", "--file", cfg, k, v)
	}
	for _, kv := range keysAllowed {
		set(t, kv[0], kv[1])
		if err := CheckClone(ctx, l.dir); err != nil {
			t.Errorf("%s refused: %v", kv[0], err)
		}
	}
	for _, k := range keysRefused {
		set(t, k, "SECRET")
		if err := CheckClone(ctx, l.dir); err == nil || strings.Contains(err.Error(), "SECRET") {
			t.Errorf("%s: %v", k, err)
		}
	}

	// All allowed settings together change nothing in what Work reads.
	write(t, cfg, string(clean))
	write(t, filepath.Join(l.dir, "a.txt"), "b\n")
	write(t, filepath.Join(l.dir, "n\u00e9w \"x\".txt"), "x\n")
	want, err := l.repo.Work(ctx, l.dir, l.base, laneBranch)
	if err != nil || len(want.Dirty) != 2 || len(want.Commits) != 1 {
		t.Fatalf("Work = %+v %v", want, err)
	}
	for _, kv := range keysAllowed {
		git(t, l.tmp, "config", "--file", cfg, kv[0], kv[1])
	}
	got, err := l.repo.Work(ctx, l.dir, l.base, laneBranch)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("with the allowed settings Work = %+v %v, want %+v", got, err, want)
	}
}

// Even a checkout that looks like a lane's clone in every detail is never
// removed when it is the main one, holds it, or cannot be told from it.
func TestRemoveRefusesMainCheckout(t *testing.T) {
	ctx := context.Background()
	forge := func(t *testing.T) (lane, string) {
		l := newLane(t)
		head := git(t, l.main, "rev-parse", "HEAD")
		git(t, l.main, "remote", "set-url", "origin", cForkURL)
		git(t, l.main, "config", "--unset-all", "branch.main.remote")
		git(t, l.main, "config", "--unset-all", "branch.main.merge")
		git(t, l.main, "update-ref", "refs/loops/base", head)
		write(t, filepath.Join(l.main, ".git", cloneMarker), cloneMark{base: head, fork: cForkURL}.text())
		if err := CheckClone(ctx, l.main); err != nil {
			t.Fatalf("the forgery must be complete, or this proves nothing: %v", err)
		}
		return l, head
	}
	link := func(t *testing.T, to string) string {
		p := filepath.Join(t.TempDir(), "link")
		if err := os.Symlink(to, p); err != nil {
			t.Fatal(err)
		}
		return p
	}
	for name, at := range map[string]func(*testing.T, string) (main, dir string){
		"itself":                 func(_ *testing.T, m string) (string, string) { return m, m },
		"known through a link":   func(t *testing.T, m string) (string, string) { return link(t, m), m },
		"the directory above it": func(_ *testing.T, m string) (string, string) { return filepath.Join(m, "sub"), m },
		"main checkout unknown":  func(_ *testing.T, m string) (string, string) { return "", m },
		"main checkout missing":  func(_ *testing.T, m string) (string, string) { return filepath.Join(m, "gone"), m },
	} {
		t.Run(name, func(t *testing.T) {
			l, head := forge(t)
			if name == "the directory above it" {
				if err := os.Mkdir(filepath.Join(l.main, "sub"), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			main, dir := at(t, l.main)
			if err := NewClones(main).Remove(ctx, dir, head); err == nil || !exists(filepath.Join(l.main, ".git")) {
				t.Fatalf("the main checkout was removed or accepted: %v", err)
			}
		})
	}
	l, head := forge(t)
	if err := NewClones(t.TempDir()).Remove(ctx, l.main, head); err != nil || exists(l.main) {
		t.Fatalf("control: without the guard this forgery is removed: %v", err)
	}
}
