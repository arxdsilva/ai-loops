package backlog

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/arxdsilva/ai-loops/internal/domain/backlog"
)

const directA = "/wt/direct-ghsa-aaaa-aaaa-aaaa"

// directRig has no backlog: a direct run needs none. A clone made in it knows
// its base commit.
func directRig(t *testing.T) *advRig {
	t.Helper()
	r := newAdvRig(t)
	r.direct.bases = map[string]string{directA: shaB, "/elsewhere/a": shaB}
	return r
}

func TestCloneForMakesAClone(t *testing.T) {
	for name, tc := range map[string]struct {
		ghsa, dir, want string
		had             bool
	}{
		"the default directory":    {gA, "", directA, false},
		"an id in another case":    {" ghsa-AAAA-aaaa-aaaa ", "", directA, false},
		"a given directory":        {gA, "/elsewhere/a", "/elsewhere/a", false},
		"the fork is there before": {gA, "", directA, true},
	} {
		t.Run(name, func(t *testing.T) {
			r := directRig(t)
			r.fork.forks[gA] = tc.had
			r.pulls.set(reporterPull(4, shaA))
			c, err := r.svc.CloneFor(context.Background(), tc.ghsa, tc.dir)
			if err != nil {
				t.Fatal(err)
			}
			if c.Dir != tc.want || c.Fork != forkA || c.Base != shaB || c.Created == tc.had || len(c.Absent) != 0 {
				t.Fatalf("clone = %+v", c)
			}
			if len(c.Pulls) != 1 || c.Pulls[0] != reporterPull(4, shaA) {
				t.Fatalf("pulls = %+v", c.Pulls)
			}
			if !slices.Equal(r.clones.forks, []string{forkA + " o/r main"}) || !r.clones.present[tc.want] {
				t.Fatalf("cloned %v into %v", r.clones.forks, r.clones.present)
			}
			// It asks for the fork and writes the clone, and nothing else.
			if got := r.log.with("push@", "openpr@", "files.", "notes.", "branch:", "store.update", "store.hold", "remove:"); len(got) != 0 {
				t.Fatalf("it also did %v", got)
			}
			if r.store.Exists() || len(r.agent.prompts) != 0 {
				t.Fatal("it made a backlog or started an agent")
			}
		})
	}
}

// The main checkout is refused before anything is asked of GitHub.
func TestCloneForStaysOutOfTheMainCheckout(t *testing.T) {
	for _, dir := range []string{"/main", "/main/x", "/link", "/link/deep/x"} {
		r := directRig(t)
		c, err := r.svc.CloneFor(context.Background(), gA, dir)
		if err == nil || !strings.Contains(err.Error(), "main checkout") || c.Dir != "" {
			t.Errorf("%s: clone = %+v, err = %v", dir, c, err)
		}
		if len(r.forkCalls()) != 0 || len(r.log.with("clone:")) != 0 {
			t.Errorf("%s: it went on: %v", dir, r.log.all())
		}
	}
	r := directRig(t)
	d := r.deps()
	d.Direct = nil
	r.svc = NewAdvisory(d)
	if _, err := r.svc.CloneFor(context.Background(), gA, "/elsewhere/a"); err == nil || !strings.Contains(err.Error(), "built without Direct") || len(r.log.with("clone:")) != 0 {
		t.Errorf("err = %v", err)
	}
}

// Whatever the reason, a refused directory leaves nothing on GitHub: nothing is
// even asked there. The same holds for a bad id.
func TestCloneForRefusesADirectoryBeforeMakingAFork(t *testing.T) {
	for name, tc := range map[string]struct{ ghsa, dir, want string }{
		"the main checkout":      {gA, "/main", "main checkout"},
		"a link into it":         {gA, "/link/x", "main checkout"},
		"a directory with files": {gA, "/elsewhere/full", "is not empty"},
		"no advisory id":         {"adv-1", "/elsewhere/a", "adv-1"},
	} {
		r := directRig(t)
		r.direct.full = "/elsewhere/full"
		c, err := r.svc.CloneFor(context.Background(), tc.ghsa, tc.dir)
		if err == nil || !strings.Contains(err.Error(), tc.want) || c.Created || c.Dir != "" {
			t.Errorf("%s: clone = %+v, err = %v", name, c, err)
		}
		if r.fork.creates != 0 || len(r.writes()) != 0 || len(r.forkCalls()) != 0 || len(r.log.with("source.", "clone:")) != 0 {
			t.Errorf("%s: it asked for %v", name, r.log.all())
		}
	}
}

// A value that loops would not have written is an error that does not repeat
// it, and the caller still learns where the clone is.
func TestCloneForRefusesAnOddPull(t *testing.T) {
	for name, odd := range oddPulls() {
		r := directRig(t)
		r.pulls.set(reporterPull(3, shaB), odd)
		c, err := r.svc.CloneFor(context.Background(), gA, "")
		if err == nil || !errors.Is(err, backlog.ErrPullRefused) || strings.Contains(err.Error(), "evil") || c.Dir != directA || len(c.Pulls) != 0 {
			t.Errorf("%s: clone = %+v, err = %v", name, c, err)
		}
		if len(r.log.with("has:")) != 0 {
			t.Errorf("%s: it was looked up: %v", name, r.log.all())
		}
	}
}

// A direct run trusts a fork no more than a lane does.
func TestCloneForRefusesTheForksALaneRefuses(t *testing.T) {
	for name, tc := range map[string]struct {
		set  func(*advRig)
		want error
	}{
		"others can see it": {func(r *advRig) {
			r.fork.fail["find"] = fmt.Errorf("%w: fork %s is not private", backlog.ErrForkNotPrivate, forkA)
		}, backlog.ErrForkNotPrivate},
		"no name":     {func(r *advRig) { r.fork.zero = true }, backlog.ErrForkRefused},
		"never ready": {func(r *advRig) { r.fork.readyAt = r.clock.Now().Add(time.Hour) }, errForkSlow},
		"not created": {func(r *advRig) { r.fork.fail["create"] = errors.New("HTTP 403") }, nil},
	} {
		for _, exists := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, a clone exists %v", name, exists), func(t *testing.T) {
				r := directRig(t)
				r.clones.present[directA] = exists
				tc.set(r)
				c, err := r.svc.CloneFor(context.Background(), gA, "")
				if err == nil || (tc.want != nil && !exists && !errors.Is(err, tc.want)) {
					t.Fatalf("clone = %+v, err = %v", c, err)
				}
				if len(r.log.with("clone:", "pulls")) != 0 || len(c.Pulls) != 0 || (c.Dir != "") != exists {
					t.Fatalf("clone = %+v, calls %v", c, r.log.all())
				}
				if exists && r.fork.creates != 0 {
					t.Fatal("a fork was made for a clone that had one")
				}
				noSecret(t, "error", err.Error())
			})
		}
	}
}

// A clone that is there is returned as it is, with the pull requests as they
// are now.
func TestCloneForKeepsAnExistingClone(t *testing.T) {
	r := directRig(t)
	r.fork.forks[gA] = true
	r.clones.present[directA] = true
	outside := reporterPull(7, shaB)
	outside.HeadRepo = ""
	r.pulls.set(reporterPull(4, shaA), outside)
	r.commits.absent = map[string]bool{shaB: true}
	c, err := r.svc.CloneFor(context.Background(), gA, "")
	if err != nil || c.Dir != directA || c.Base != shaB || c.Created || len(c.Pulls) != 2 || !slices.Equal(c.Absent, []int{7}) {
		t.Fatalf("clone = %+v, %v", c, err)
	}
	if got := r.log.with("clone:", "remove:", "create@", "files.", "branch:"); len(got) != 0 {
		t.Fatalf("it changed something: %v", got)
	}

	// Another repository's checkout, or another advisory's clone, is not it.
	r = directRig(t)
	r.fork.forks[gA], r.clones.present["/elsewhere/b"] = true, true
	if c, err = r.svc.CloneFor(context.Background(), gA, "/elsewhere/b"); err == nil || !strings.Contains(err.Error(), "/elsewhere/b") || c.Dir != "" {
		t.Fatalf("clone = %+v, %v", c, err)
	}
	if got := r.log.with("clone:", "remove:", "create@"); len(got) != 0 {
		t.Fatalf("it changed something: %v", got)
	}

	// What the clone port refuses to replace stays.
	r = directRig(t)
	r.clones.err = errors.New("/elsewhere/a already exists")
	if c, err = r.svc.CloneFor(context.Background(), gA, "/elsewhere/a"); err == nil || !strings.Contains(err.Error(), "already exists") || c.Dir != "" || !c.Created {
		t.Fatalf("clone = %+v, %v", c, err)
	}
}

// Without the list nobody knows whether the reporter has a pull request, and
// the caller still learns where the clone is.
func TestCloneForUnreadableListIsAnError(t *testing.T) {
	for _, exists := range []bool{false, true} {
		for name, set := range map[string]func(*advRig){
			"the list":   func(r *advRig) { r.pulls.err = errors.New("HTTP 502") },
			"the commit": func(r *advRig) { r.pulls.set(reporterPull(4, shaA)); r.commits.err = errors.New("HTTP 502") },
		} {
			r := directRig(t)
			r.fork.forks[gA] = true
			r.clones.present[directA] = exists
			set(r)
			c, err := r.svc.CloneFor(context.Background(), gA, "")
			if err == nil || !strings.Contains(err.Error(), "HTTP 502") || c.Dir != directA || c.Base != shaB || c.Fork != forkA {
				t.Errorf("%s, a clone exists %v: clone = %+v, err = %v", name, exists, c, err)
			}
		}
	}
}

func TestCloneForStopsAtTheFirstError(t *testing.T) {
	for name, tc := range map[string]struct {
		ghsa string
		set  func(*advRig)
		want string
	}{
		"not an advisory id":     {"adv-1", func(*advRig) {}, "adv-1"},
		"no repository":          {gA, func(r *advRig) { r.src.err = errors.New("not a checkout") }, "not a checkout"},
		"no base branch":         {gA, func(r *advRig) { r.src.branch = errors.New("HTTP 502") }, "HTTP 502"},
		"a base nobody can tell": {gA, func(r *advRig) { r.direct.bases = nil }, "not a clone"},
	} {
		r := directRig(t)
		tc.set(r)
		c, err := r.svc.CloneFor(context.Background(), tc.ghsa, "")
		if err == nil || !strings.Contains(err.Error(), tc.want) || len(c.Pulls) != 0 {
			t.Errorf("%s: clone = %+v, err = %v", name, c, err)
		}
	}
}

// A lane's own pull request is not the reporter's here either, when the backlog
// knows it. A backlog that cannot be read hides nothing.
func TestCloneForKnowsTheLanesPulls(t *testing.T) {
	r := readyAdv(t)
	if res := r.work(t); res.Status != backlog.Done {
		t.Fatalf("res = %+v", res)
	}
	r.direct.bases = map[string]string{directA: shaB}
	r.pulls.set(reporterPull(4, shaA))
	before := r.store.state()
	c, err := r.svc.CloneFor(context.Background(), gA, "")
	if err != nil || len(c.Pulls) != 1 || c.Pulls[0].Number != 4 {
		t.Fatalf("clone = %+v, %v", c, err)
	}
	if got := r.store.state(); got.Items[0].Updated != before.Items[0].Updated || r.store.LaneHeld(1) {
		t.Fatal("it touched the backlog")
	}
	// An advisory the backlog does not hold has no lanes to leave out.
	r.fork.forks[gB] = true
	r.direct.bases["/wt/direct-ghsa-bbbb-bbbb-bbbb"] = shaB
	other := reporterPull(4, shaA)
	other.HeadRepo = "o/r-ghsa-bbbb-bbbb-bbbb"
	other.URL = "https://github.com/" + other.HeadRepo + "/pull/4"
	r.pulls.set(other)
	if c, err = r.svc.CloneFor(context.Background(), gB, ""); err != nil || len(c.Pulls) != 1 || c.Pulls[0] != other {
		t.Fatalf("clone = %+v, %v", c, err)
	}
	// The lane's own one, with the values GitHub lists.
	own := reporterPull(1, shaB)
	own.HeadRef = r.item(t, 1).Advisory.Pub.Branch
	r.fork.prs = nil
	r.pulls.set(own, reporterPull(4, shaA))
	d := r.deps()
	d.Store = unreadableStore{r.store}
	r.svc = NewAdvisory(d)
	r.svc.Warn = func(string, ...any) {}
	if c, err = r.svc.CloneFor(context.Background(), gA, ""); err != nil || len(c.Pulls) != 2 {
		t.Fatalf("clone = %+v, %v", c, err)
	}
}

type unreadableStore struct{ *advStore }

func (unreadableStore) Load(context.Context) (backlog.State, error) {
	return backlog.State{}, errors.New("half a file")
}

// Git and gh may name an address with a login in an error.
func TestCloneForHidesLogins(t *testing.T) {
	r := directRig(t)
	r.clones.err = errors.New("fatal: unable to access 'https://x-access-token:s3cret@github.com/" + forkA + ".git/'")
	c, err := r.svc.CloneFor(context.Background(), gA, "")
	if err == nil || strings.Contains(err.Error(), "s3cret") || strings.Contains(err.Error(), "x-access-token") || !strings.Contains(err.Error(), "https://github.com/") {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(fmt.Sprintf("%+v", c), "s3cret") {
		t.Fatalf("clone = %+v", c)
	}
}
