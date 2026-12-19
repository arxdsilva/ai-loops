package gitworktree

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"regexp"
	"strconv"
	"strings"

	"github.com/arxdsilva/ai-loops/internal/domain/backlog"
)

// maxBlob is far above the length of a test file a person reads.
const maxBlob = 1 << 20

var (
	// commitRE is a whole object id. shaRE also takes the lengths between,
	// which git would look up as the name of a branch.
	commitRE = regexp.MustCompile(`^([0-9a-f]{40}|[0-9a-f]{64})$`)
	// forkIDRE finds the advisory at the end of a private fork's URL.
	forkIDRE = regexp.MustCompile(`(?i)[^/]-(ghsa(?:-[0-9a-z]{4}){3})(?:\.git)?$`)
)

// FileAt reads a regular file of commit sha in a lane's clone, whatever the
// working tree holds. A path that cannot be a file of a commit, a link, a
// submodule and a file over maxBlob are no file (ok is false); a sha that is
// not a commit of the clone is an error.
func (g *Private) FileAt(ctx context.Context, dir, sha, path string) (string, bool, error) {
	has, err := g.Has(ctx, dir, sha)
	if err != nil {
		return "", false, err
	}
	if !has {
		return "", false, errors.New("the commit to read is not in the clone")
	}
	if !fs.ValidPath(path) || strings.Contains(path, "\x00") {
		return "", false, nil
	}
	out, err := laneGit(ctx, dir, "--literal-pathspecs", "ls-tree", "--full-tree", "--long", "-z", sha, "--", path)
	if err != nil {
		return "", false, err
	}
	blob, ok := regularBlob(out, path)
	if !ok {
		return "", false, nil
	}
	text, err := laneGit(ctx, dir, "cat-file", "blob", blob)
	if err != nil || len(text) > maxBlob {
		return "", false, err
	}
	return text, true, nil
}

// regularBlob finds path in the output of ls-tree --long -z, and its object
// when it is a regular file of at most maxBlob bytes.
func regularBlob(out, path string) (blob string, ok bool) {
	for _, e := range strings.Split(out, "\x00") {
		meta, name, _ := strings.Cut(e, "\t")
		f := strings.Fields(meta) // mode, type, object, size
		if name != path || len(f) != 4 || f[0] != "100644" && f[0] != "100755" || f[1] != "blob" || !commitRE.MatchString(f[2]) {
			continue
		}
		size, err := strconv.ParseInt(f[3], 10, 64)
		return f[2], err == nil && size <= maxBlob
	}
	return "", false
}

// Has says whether sha is the id of a commit in a lane's clone. Git is asked
// for the object's own id, so a branch that the lane named like one is none.
func (g *Private) Has(ctx context.Context, dir, sha string) (bool, error) {
	if err := g.laneOnly(dir); err != nil {
		return false, err
	}
	if !commitRE.MatchString(sha) {
		return false, errors.New("the commit to read is not a full commit id")
	}
	out, err := laneGitIn(ctx, dir, strings.NewReader(sha+"\n"), "cat-file", "--batch-check=%(objectname) %(objecttype)")
	return err == nil && strings.TrimSpace(out) == sha+" commit", err
}

// Checkouts tells a direct run's clone of a private fork from any other
// checkout.
type Checkouts struct{}

// AdvisoryClone returns nil only when dir is a clone that loops made of the
// private fork of advisory ghsa ("" = of any). It runs nothing from dir, and
// no error holds an address found there: one can contain a login.
func (Checkouts) AdvisoryClone(ctx context.Context, dir, ghsa string) error {
	_, err := advisoryMark(ctx, dir, ghsa)
	return err
}

// advisoryMark is AdvisoryClone with the marker that the check accepted.
func advisoryMark(ctx context.Context, dir, ghsa string) (cloneMark, error) {
	m, err := checkClone(ctx, dir)
	if err != nil {
		return cloneMark{}, err
	}
	found := forkIDRE.FindStringSubmatch(m.fork)
	if found == nil {
		return cloneMark{}, fmt.Errorf("%q is not a clone of an advisory's private fork", dir)
	}
	of, err := backlog.ParseGHSA(found[1])
	if err != nil {
		return cloneMark{}, fmt.Errorf("%q is not a clone of an advisory's private fork", dir)
	}
	if ghsa == "" {
		return m, nil
	}
	id, err := backlog.ParseGHSA(ghsa)
	if err != nil {
		return cloneMark{}, err
	}
	if id != of {
		return cloneMark{}, fmt.Errorf("%q is a clone of the private fork of %s, not of %s", dir, of, id)
	}
	return m, nil
}
