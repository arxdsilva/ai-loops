package cli

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/arxdsilva/ai-loops/internal/application/tracker"
	"github.com/arxdsilva/ai-loops/internal/domain/surface"
)

const surfaceUsage = "usage: loops surface check"

// cmdSurface implements `loops surface check`: it reads the active run's
// surface.md, once, under the project root, and prints its counts, or one line
// per problem (exit 1). A review run is checked as one (specs/ADVISORY.md §14).
func cmdSurface(a *App, ctx context.Context, args []string) int {
	if len(args) != 1 || args[0] != "check" {
		return a.usageErr(surfaceUsage)
	}
	st, err := a.Tracker.State(ctx, "")
	if err != nil {
		return a.fail("surface check", err)
	}
	text, err := a.readMap(ctx)
	if err != nil {
		if errors.Is(err, tracker.ErrNoActiveRun) {
			return a.fail("surface check", err)
		}
		fmt.Fprintf(a.Err, "loops surface check: surface.md: %s: write it in the run directory (templates/SURFACE.md) and run `loops surface check` again\n", scrub(err.Error()))
		return 1
	}
	m, err := surface.Parse(text)
	if err != nil {
		for _, line := range strings.Split(err.Error(), "\n") {
			fmt.Fprintf(a.Err, "surface.md: %s\n", scrub(line))
		}
		return 1
	}
	stage := surface.StagePlan
	if st.Review {
		stage = surface.StageReview
	}
	if ps := m.Check(stage); len(ps) > 0 {
		for _, p := range ps {
			fmt.Fprintf(a.Err, "surface.md: %s\n", scrub(p.String()))
		}
		return 1
	}
	var counts []string
	for _, s := range []surface.State{surface.StateFix, surface.StateFixed, surface.StateSafe, surface.StateResidual, surface.StateOpen} {
		if n := len(m.In(s)); n > 0 {
			counts = append(counts, fmt.Sprintf("%s %d", s, n))
		}
	}
	fmt.Fprintf(a.Out, "surface.md: ok: %d passes, %d rows (%s), checked for the %s stage\n", len(m.Passes), len(m.Rows), strings.Join(counts, ", "), stage)
	return 0
}
