//go:build unix

package loops

import (
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// The lane of adv-1 ends done and leaves a pipe or a link where the supervisor
// reads. `run` hands it to the human, publishes nothing of it, copies nothing
// from outside the clone, and goes on to finish the next advisory.
func TestAdvisoryUnsafeFilesHandOver(t *testing.T) {
	for _, plant := range []string{"fifo:out.md", "link:pr.md", "link:run"} {
		t.Run(plant, func(t *testing.T) {
			w := newWorld(t)
			const secret = "PRIVATE KEY MATERIAL"
			key := filepath.Join(w.root, "outside")
			if err := os.MkdirAll(key, 0o700); err != nil {
				t.Fatal(err)
			}
			for _, f := range []string{"pr.md", "events.jsonl"} {
				if err := os.WriteFile(filepath.Join(key, f), []byte(secret), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("REC_UNSAFE", plant)
			t.Setenv("REC_OUTSIDE", key)
			bad, next := testAdvs[advDone].id, testAdvs[advCrash].id
			w.initAdvisory("--only", bad+","+next)
			c := w.contain()
			defer func() { c.check(map[string]int{next: 1}); w.noSecret() }()
			code, out, errs := w.adv("run")
			if code != 0 {
				t.Fatalf("run exit %d\n%s%s\nlog:\n%s", code, out, errs, w.laneLog(1))
			}
			for _, want := range []string{"adv-1 handed to the human: ", "adv-2 done: ", "1 done, 0 retried, 1 handed off"} {
				if !strings.Contains(out, want) {
					t.Errorf("run lacks %q:\n%s%s", want, out, errs)
				}
			}
			if strings.Contains(w.refs(w.forks[bad]), "hardening") {
				t.Error("the lane was published")
			}
			prBody, err := os.ReadFile(filepath.Join(w.main, ".loops", "advisories", "out", bad+".pr.md"))
			if err != nil {
				t.Fatal(err)
			}
			if o := w.outFile(bad); !strings.Contains(o, "handed to the human") || !strings.Contains(o, "cannot be read safely") || strings.Contains(o+string(prBody), secret) {
				t.Errorf("output:\n%s\npr body:\n%s", o, prBody)
			}
			if strings.HasSuffix(plant, "out.md") && !strings.Contains(string(prBody), "The access check is now enforced.") {
				t.Errorf("the pull request body is lost: %q", prBody)
			}
		})
	}
}

// plantUnsafe is the first lane's last act: kind:name puts a pipe, or a link
// to a directory or file outside the clone, where the supervisor reads.
func plantUnsafe(clone, runDir, plant string) bool {
	kind, name, _ := strings.Cut(plant, ":")
	at := filepath.Join(runDir, name)
	outside := filepath.Join(os.Getenv("REC_OUTSIDE"), name)
	switch name {
	case "out.md":
		at = filepath.Join(clone, ".loops", "advisory", name)
	case "run":
		at, outside = runDir, os.Getenv("REC_OUTSIDE")
	}
	if os.RemoveAll(at) != nil {
		return false
	}
	if kind == "fifo" {
		return syscall.Mkfifo(at, 0o600) == nil
	}
	return os.Symlink(outside, at) == nil
}
