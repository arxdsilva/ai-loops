package backlog

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/arxdsilva/ai-loops/internal/domain/backlog"
)

// unsureFork answers with the zero fork, as ready, and an error.
type unsureFork struct {
	*fakeFork
	err error
}

func (f unsureFork) Find(context.Context, string, string) (backlog.Fork, bool, bool, error) {
	return backlog.Fork{}, true, true, f.err
}

// The branch is published too, so its name must not give the advisory away.
func TestAdvisoryBranchNameIsJudged(t *testing.T) {
	r := newAdvRig(t)
	r.src.list[0].Summary = "Hardening"
	r.init(t)
	r.sync(t)
	res := r.work(t)
	if res.Status != backlog.Human || !strings.Contains(res.Reason, "not neutral: branch (advisory title)") || r.fork.pushes != 0 || len(r.fork.prs) != 0 {
		t.Fatalf("res = %+v, pushes %d", res, r.fork.pushes)
	}
}

// What the human is told about a fork that cannot be used at publish time is
// what is wrong with it.
func TestAdvisoryForkStateAtPublish(t *testing.T) {
	for name, tc := range map[string]struct {
		then func(*advRig)
		want string
	}{
		"not ready any more":       {func(r *advRig) { r.fork.readyAt = r.clock.Now().Add(time.Hour) }, "the private fork cannot be read any more"},
		"not there any more":       {func(r *advRig) { r.fork.ghost = true }, "the private fork cannot be read any more"},
		"an error and a zero fork": {func(r *advRig) { r.svc.fork = unsureFork{r.fork, errors.New("HTTP 502")} }, "HTTP 502"},
	} {
		t.Run(name, func(t *testing.T) {
			r := readyAdv(t)
			r.agent.outcome = func(string) (backlog.LaneRun, error) {
				tc.then(r)
				return laneEnds("done", "", "ok")("")
			}
			res := r.work(t)
			if res.Status != backlog.Human || !strings.Contains(res.Reason, tc.want) || strings.Contains(res.Reason, "do not use it") || r.fork.pushes != 0 {
				t.Fatalf("res = %+v, pushes %d", res, r.fork.pushes)
			}
		})
	}
}
