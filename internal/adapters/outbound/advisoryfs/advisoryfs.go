// Package advisoryfs keeps the private files of advisory mode
// (specs/BACKLOG-ADVISORY.md sections 7 and 8): verdict files, a lane's ticket
// and out.md, findings and outputs. Directories are 0700 and files 0600; ids
// pass backlog.ParseGHSA before any path is built.
package advisoryfs

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/arxdsilva/ai-loops/internal/domain/backlog"
	"github.com/arxdsilva/ai-loops/internal/platform/atomicfile"
	"github.com/arxdsilva/ai-loops/internal/platform/loopsdir"
)

// Dir is the private directory inside .loops.
const Dir = "advisories"

// Files is the advisory files of the checkout at root.
type Files struct{ root string }

// New returns the files of the main checkout at root.
func New(root string) *Files { return &Files{root: root} }

func (f *Files) base() string { return filepath.Join(f.root, loopsdir.Name, Dir) }

func private(dir string) error {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return os.Chmod(dir, 0o700)
}

func write(path string, data string) error {
	return atomicfile.WriteFile(path, []byte(data), 0o600)
}

// Verdict reads verify/<ghsa>.md under dir (relative to the main checkout
// when not absolute). A missing file is found = false.
func (f *Files) Verdict(dir, ghsa string) (string, bool, error) {
	id, err := backlog.ParseGHSA(ghsa)
	if err != nil {
		return "", false, err
	}
	if !filepath.IsAbs(dir) {
		dir = filepath.Join(f.root, dir)
	}
	p := filepath.Join(dir, "verify", id+".md")
	if err := f.noLinks(f.base(), p); err != nil {
		return "", false, err
	}
	b, err := os.ReadFile(p)
	if errors.Is(err, fs.ErrNotExist) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return string(b), true, nil
}

// errLink says a path is a symbolic link, which is never followed.
func errLink(p string) error { return fmt.Errorf("%s is a symbolic link: refused", p) }

// noLinks refuses a symbolic link at from, at path, or at any component
// between them. path must be at or below from. Missing paths pass.
func (f *Files) noLinks(from, path string) error {
	from, path = filepath.Clean(from), filepath.Clean(path)
	rel, err := filepath.Rel(from, path)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return nil
	}
	cur := from
	parts := []string{""}
	if rel != "." {
		parts = append(parts, strings.Split(rel, string(filepath.Separator))...)
	}
	for _, p := range parts {
		cur = filepath.Join(cur, p)
		fi, err := os.Lstat(cur)
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if fi.Mode()&fs.ModeSymlink != 0 {
			return errLink(cur)
		}
	}
	return nil
}

func ticketDir(worktree string) string { return filepath.Join(worktree, loopsdir.Name, "advisory") }

// PutTicket writes the lane's ticket to <clone>/.loops/advisory/ticket.md.
func (f *Files) PutTicket(worktree, body string) error {
	return f.putLane(worktree, "ticket.md", body)
}

// putLane writes a file of the clone's .loops/advisory. It follows no symbolic
// link there.
func (f *Files) putLane(worktree, name, body string) error {
	loops := filepath.Join(worktree, loopsdir.Name)
	p := filepath.Join(ticketDir(worktree), name)
	if err := f.noLinks(loops, p); err != nil {
		return err
	}
	dir, err := loopsdir.Ensure(worktree)
	if err != nil {
		return err
	}
	for _, d := range []string{worktree, dir, ticketDir(worktree)} {
		if err := private(d); err != nil {
			return err
		}
	}
	return write(p, body)
}

// AddFinding adds a "## <title>" section to findings/<ghsa>.md unless one
// with that title is there. A lane wrote both texts, and the human reads them in
// a terminal, so control characters are dropped, as in PutOut.
func (f *Files) AddFinding(ghsa, title, body string) (string, error) {
	id, err := backlog.ParseGHSA(ghsa)
	if err != nil {
		return "", err
	}
	title = backlog.CleanWords(title)
	if title == "" {
		return "", errors.New("a finding needs a title")
	}
	dir, err := f.ensure("findings")
	if err != nil {
		return "", err
	}
	p := filepath.Join(dir, id+".md")
	if err := f.noLinks(f.base(), p); err != nil {
		return "", err
	}
	old, err := os.ReadFile(p)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return "", err
	}
	head := "## " + title
	for _, l := range strings.Split(string(old), "\n") {
		if strings.Join(strings.Fields(l), " ") == head {
			return p, nil
		}
	}
	text := string(old)
	if text != "" && !strings.HasSuffix(text, "\n") {
		text += "\n"
	}
	if text != "" {
		text += "\n"
	}
	text += head + "\n\n" + strings.TrimSpace(backlog.CleanText(body)) + "\n"
	if err := write(p, text); err != nil {
		return "", fmt.Errorf("%s: %w", p, err)
	}
	return p, nil
}

// PutOut writes out/<ghsa>.md and out/<ghsa>.pr.md and returns the first.
func (f *Files) PutOut(ghsa, body, prBody string) (string, error) {
	id, err := backlog.ParseGHSA(ghsa)
	if err != nil {
		return "", err
	}
	dir, err := f.ensure("out")
	if err != nil {
		return "", err
	}
	p := filepath.Join(dir, id+".md")
	pr := filepath.Join(dir, id+".pr.md")
	if err := f.noLinks(f.base(), pr); err != nil {
		return "", err
	}
	if err := f.noLinks(f.base(), p); err != nil {
		return "", err
	}
	if err := write(p, body); err != nil {
		return "", err
	}
	if err := write(pr, backlog.CleanText(prBody)); err != nil {
		return "", err
	}
	return p, nil
}

func (f *Files) ensure(sub string) (string, error) {
	dir := filepath.Join(f.base(), sub)
	if err := f.noLinks(f.base(), dir); err != nil {
		return "", err
	}
	if _, err := loopsdir.Ensure(f.root); err != nil {
		return "", err
	}
	if fi, err := os.Lstat(filepath.Join(f.root, loopsdir.Name)); err == nil && fi.Mode()&fs.ModeSymlink == 0 {
		if err := private(filepath.Join(f.root, loopsdir.Name)); err != nil {
			return "", err
		}
	}
	for _, d := range []string{f.base(), dir} {
		if err := private(d); err != nil {
			return "", err
		}
	}
	return dir, nil
}
