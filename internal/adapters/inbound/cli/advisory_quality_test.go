package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/arxdsilva/ai-loops/internal/application/ticket"
	"github.com/arxdsilva/ai-loops/internal/domain/run"
)

// A run that already carries the advisory signal in its events needs no marker
// and never asks the port about the checkout.
func TestAdvisorySignalFromTheEventsAloneAsksNoOne(t *testing.T) {
	e, co := markerEnv(t)
	e.mark(t)
	e.app.Root = e.log.dir
	co.err = errors.New("the clone is not accepted")
	st, err := e.app.advisorySignal(context.Background(), run.State{Advisory: true})
	if err != nil || !st.Advisory {
		t.Fatalf("a folded advisory run: %+v, %v", st, err)
	}
	if len(co.asks) != 0 {
		t.Fatalf("the port was asked: %v", co.asks)
	}
	if _, err := e.app.advisorySignal(context.Background(), run.State{}); err == nil {
		t.Fatal("the same checkout, with no signal in the run, must ask the port and refuse")
	}
}

func TestAdvisoryStartSignalFromTheRefAndTheSource(t *testing.T) {
	ctx := context.Background()
	plain := func() *App { return &App{Getenv: func(string) string { return "" }} }
	lane := &App{Getenv: func(k string) string {
		if k == advisoryLaneEnv {
			return "1"
		}
		return ""
	}}

	adv, ghsa, err := plain().startSignal(ctx, advURL, "")
	if err != nil || !adv || ghsa != advID {
		t.Fatalf("advisory URL: %v %q %v", adv, ghsa, err)
	}
	adv, ghsa, err = lane.startSignal(ctx, advURL, "")
	if err != nil || !adv || ghsa != "" {
		t.Fatalf("a lane learns no advisory id from the ref: %v %q %v", adv, ghsa, err)
	}
	adv, ghsa, err = plain().startSignal(ctx, "not a url", ticket.SourceAdvisory)
	if err != nil || !adv || ghsa != "" {
		t.Fatalf("--source advisory: %v %q %v", adv, ghsa, err)
	}
	adv, _, err = plain().startSignal(ctx, "https://github.com/o/r/security/advisories/"+advID, "")
	if err != nil || !adv {
		t.Fatalf("a ref detected as an advisory page: %v %v", adv, err)
	}
	adv, ghsa, err = plain().startSignal(ctx, advID, "")
	if err != nil || !adv || ghsa != "" {
		t.Fatalf("a bare advisory id is detected, and names no URL: %v %q %v", adv, ghsa, err)
	}
	adv, _, err = plain().startSignal(ctx, "", "")
	if err != nil || adv {
		t.Fatalf("an empty ref is no advisory: %v %v", adv, err)
	}
}

func TestAdvisoryStartSignalWithAnAdvisoryRefNeedsNoCheckoutAnswer(t *testing.T) {
	a := &App{Getenv: func(string) string { return "" }, Checkout: &fakeCheckout{err: errors.New("must not be asked")}}
	adv, _, err := a.startSignal(context.Background(), "ignored text", ticket.SourceAdvisory)
	if err != nil || !adv {
		t.Fatalf("%v %v", adv, err)
	}
}

func TestAdvisoryMapOutsideTheProjectRootIsRefused(t *testing.T) {
	e := advSetup(t)
	e.mustDo(t, "run", "start", "--title", "x")
	e.putRun(t, "surface.md", planMap())
	e.app.Root = realTemp(t)
	_, err := e.app.readMap(context.Background())
	if err == nil || err.Error() != "the run directory is not under the project root" {
		t.Fatalf("got %v", err)
	}
}

func TestAdvisoryEndNamesWhyATestIsNotThere(t *testing.T) {
	testPath := func(e *rcEnv) string { return filepath.Join(e.app.Root, "internal/httpapi/orders_test.go") }
	cases := []struct {
		name  string
		setup func(t *testing.T, e *rcEnv)
		want  string
	}{
		{"a file that is not there", func(t *testing.T, e *rcEnv) {
			if err := os.Remove(testPath(e)); err != nil {
				t.Fatal(err)
			}
		}, "is not a regular file of this project"},
		{"a file that cannot be read", func(t *testing.T, e *rcEnv) {
			if err := os.Remove(testPath(e)); err != nil {
				t.Fatal(err)
			}
			if err := os.Mkdir(testPath(e), 0o755); err != nil {
				t.Fatal(err)
			}
		}, "orders_test.go cannot be read"},
		{"a file without the test", func(t *testing.T, e *rcEnv) {
			e.put(t, testPath(e), "package httpapi\n\nfunc TestSomethingElse(t *testing.T) {}\n")
		}, "orders_test.go does not hold TestOrderOwnerOnly"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			e := finishedRun(t)
			c.setup(t, e)
			n := len(e.events())
			if code := e.do("run", "end", "--no-clean"); code != 1 || !strings.Contains(e.err.String(), c.want) {
				t.Fatalf("exit %d, want %q in %q", code, c.want, e.err)
			}
			e.noNewEvent(t, n)
		})
	}
}

func TestAdvisoryMarkerUnreadableCheckoutRefuses(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root reads everything")
	}
	e, _ := markerEnv(t)
	root := filepath.Join(realTemp(t), "r")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(root, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(root, 0o755) })
	e.app.Root = root
	if code := e.probe(); code != 2 || !strings.Contains(e.err.String(), "look for") {
		t.Fatalf("an unreadable checkout must not pass as an ordinary one: exit %d %q", code, e.err)
	}
}

func TestAdvisoryMarkerGitFileLinesThatAreNotOnePath(t *testing.T) {
	for name, line := range map[string]string{
		"newline": "gitdir: /a\n/b\n",
		"return":  "gitdir: /a\r/b\n",
		"nul":     "gitdir: /a\x00/b\n",
		"empty":   "gitdir:\n",
		"no key":  "/a\n",
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, ".git"), []byte(line), 0o644); err != nil {
				t.Fatal(err)
			}
			if _, found, err := findMarker(dir); err == nil || found || !strings.Contains(err.Error(), "gitdir:") {
				t.Fatalf("found %v, err %v", found, err)
			}
		})
	}
}

func TestAdvisoryMarkerCommondirLinesThatAreNotOnePath(t *testing.T) {
	for name, line := range map[string]string{
		"newline": "../a\n../b\n",
		"return":  "../a\r../b\n",
		"nul":     "../a\x00b\n",
		"empty":   "\n",
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			gd := filepath.Join(dir, "gd")
			if err := os.MkdirAll(gd, 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(gd, "commondir"), []byte(line), 0o644); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, ".git"), []byte("gitdir: "+gd+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			if _, found, err := findMarker(dir); err == nil || found || !strings.Contains(err.Error(), "commondir") {
				t.Fatalf("found %v, err %v", found, err)
			}
		})
	}
}
