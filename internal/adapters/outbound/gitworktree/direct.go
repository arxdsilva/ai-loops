package gitworktree

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/arxdsilva/ai-loops/internal/domain/backlog"
)

// placeTimeout bounds the one git call of Place, which reads a path.
const placeTimeout = 30 * time.Second

// ground is a directory that a direct clone stays clear of.
type ground struct{ path, what string }

// Place returns the directory for a direct clone, a clean absolute path with
// every link resolved: dir, or name beside the lanes' clones when dir is "".
// It refuses the main checkout, its git directory and its other worktrees, a
// directory inside one of them and one that holds one. Directories are compared
// by what they are, not by how they are spelled, so neither a link nor the case
// of a letter hides one. A directory that holds anything but a clone made here
// is refused too. It writes nothing.
func (c *Clones) Place(dir, name string) (string, error) {
	taken, err := c.grounds()
	if err != nil {
		return "", fmt.Errorf("the main checkout is not known, so no directory is known to be outside it: %w", err)
	}
	if dir == "" {
		if !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, "/\\\x00") {
			return "", fmt.Errorf("%q is not the name of a directory", name)
		}
		dir = filepath.Join(DefaultWorktrees(taken[0].path), name)
	}
	if dir, err = filepath.Abs(dir); err != nil {
		return "", err
	}
	place, err := resolve(dir)
	if err != nil {
		return "", err
	}
	for _, g := range taken {
		// Clone works in the second one, and replaces what it takes for its own.
		for _, p := range []string{place, place + ".partial"} {
			if err := g.clearOf(p); err != nil {
				return "", err
			}
		}
	}
	if !c.Exists(place) {
		if err := vacant(place); err != nil {
			return "", err
		}
	}
	return place, nil
}

// grounds lists the main checkout, first, its git directory and its other
// worktrees. One that is gone is left out.
func (c *Clones) grounds() ([]ground, error) {
	if c.main == "" {
		return nil, errors.New("it is not given")
	}
	main, err := filepath.Abs(c.main)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithTimeout(context.Background(), placeTimeout)
	defer cancel()
	out, err := localGit(ctx, main, nil, nil, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return nil, err
	}
	common := strings.TrimSuffix(out, "\n")
	list := []ground{{main, "the main checkout"}, {common, "the main checkout's git directory"}}
	notes := filepath.Join(common, "worktrees")
	trees, err := os.ReadDir(notes)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	for _, t := range trees {
		note := filepath.Join(notes, t.Name())
		text, err := os.ReadFile(filepath.Join(note, "gitdir"))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		dotGit := strings.TrimSuffix(string(text), "\n")
		if !filepath.IsAbs(dotGit) {
			dotGit = filepath.Join(note, dotGit)
		}
		if tree := filepath.Dir(dotGit); present(tree) {
			list = append(list, ground{tree, "another worktree of the main checkout"})
		}
	}
	return list, nil
}

// clearOf refuses a p, with its links resolved, that is g, is inside it or
// holds it.
func (g ground) clearOf(p string) error {
	at, err := filepath.EvalSymlinks(g.path)
	if err != nil {
		return err
	}
	for _, way := range []struct{ below, top, how string }{{p, at, "is, or is inside,"}, {at, p, "holds"}} {
		found, err := within(way.below, way.top)
		if err != nil {
			return err
		}
		if found {
			return fmt.Errorf("%q %s %s: a direct clone needs a place of its own", p, way.how, g.what)
		}
	}
	return nil
}

// within says whether p, or a directory above it, is top. A path that is not
// there yet is judged by the directories above it.
func within(p, top string) (bool, error) {
	want, err := os.Stat(top)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	for ; ; p = filepath.Dir(p) {
		fi, err := os.Stat(p)
		switch {
		case err == nil && os.SameFile(fi, want):
			return true, nil
		case err != nil && !errors.Is(err, fs.ErrNotExist):
			return false, err
		case p == filepath.Dir(p):
			return false, nil
		}
	}
}

// resolve follows every link of the absolute path p as far as p exists, and
// keeps the rest. A link that leads nowhere is an error, since what is made
// there would be made at its other end.
func resolve(p string) (string, error) {
	rest := ""
	for at := p; ; at = filepath.Dir(at) {
		_, err := os.Lstat(at)
		if err == nil {
			found, err := filepath.EvalSymlinks(at)
			if err != nil {
				return "", fmt.Errorf("%q cannot be followed: %w", at, err)
			}
			return filepath.Join(found, rest), nil
		}
		if !errors.Is(err, fs.ErrNotExist) || at == filepath.Dir(at) {
			return "", err
		}
		rest = filepath.Join(filepath.Base(at), rest)
	}
}

// Base returns the commit that the clone at dir was made on. It refuses a dir
// that is not a clone loops made of the private fork of advisory ghsa, and runs
// nothing from it.
func (c *Clones) Base(ctx context.Context, dir, ghsa string) (string, error) {
	if _, err := backlog.ParseGHSA(ghsa); err != nil {
		return "", err
	}
	m, err := advisoryMark(ctx, dir, ghsa)
	if err != nil {
		return "", err
	}
	if err := c.notMain(dir); err != nil {
		return "", fmt.Errorf("%q is not a clone made by loops: %w", dir, err)
	}
	return m.base, nil
}
