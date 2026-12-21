package run

import (
	"sort"
	"strings"
)

var uiShots = [2]string{"desktop", "phone"}

// VerdictUI names the combined verdict the lead records for each ui review round.
const VerdictUI = "ui"

// TopicMockup is the decision topic of the user's mockup approval.
const TopicMockup = "mockup"

// TopicUIReview is the decision topic of the lead's rulings after the ui rounds run out.
const TopicUIReview = "ui-review"

// TopicUIProofs is the decision topic of the user's waiver of the ui proofs.
const TopicUIProofs = "ui-proofs"

// UIProofsRequired reports whether the run must carry the mockup and before/after proofs.
func UIProofsRequired(s State) bool {
	if Skips(s, StepMockup) || s.Advisory {
		return false
	}
	for _, d := range s.Decisions {
		if d.By == ByUser && d.Topic == TopicUIProofs {
			return false
		}
	}
	return true
}

// UIReviewers is the number of ui-reviewers the run spawns.
func UIReviewers(s State) int {
	if s.Triage.Tier == TierStandard {
		return 2
	}
	return 1
}

// UIRounds counts the ui review rounds recorded so far.
func UIRounds(s State) int { return roundsOf(s.Verdicts, VerdictUI) }

// UIProofGap lists the ui proofs missing from files and prBody, nil when complete.
func UIProofGap(files []string, prBody string) []string {
	have := map[string]bool{}
	for _, f := range files {
		have[f] = true
	}
	screens, acs, present := collectProofs(files)
	gap := screenGaps(screens, have)
	gap = append(gap, acGaps(acs, have)...)
	gap = append(gap, prGaps(present, prBody)...)
	sort.Strings(gap)
	return gap
}

// collectProofs returns the screens and AC numbers named by files and the
// proof paths present.
func collectProofs(files []string) (screens, acs map[string]bool, present []string) {
	screens, acs = map[string]bool{}, map[string]bool{}
	for _, f := range files {
		parts := strings.Split(f, "/")
		if len(parts) != 3 {
			continue
		}
		switch {
		case parts[0] == "mockups" && (parts[2] == "desktop.png" || parts[2] == "phone.png"):
			screens[parts[1]] = true
			present = append(present, f)
		case parts[0] == "proofs" && parts[1] == "ui":
			if n, ok := acNumber(parts[2]); ok {
				acs[n] = true
				present = append(present, f)
			}
		}
	}
	return screens, acs, present
}

func screenGaps(screens, have map[string]bool) []string {
	if len(screens) == 0 {
		return []string{"mockups/<screen>/{desktop,phone}.png (at least one screen)"}
	}
	var gap []string
	for sc := range screens {
		for _, w := range uiShots {
			if p := "mockups/" + sc + "/" + w + ".png"; !have[p] {
				gap = append(gap, p)
			}
		}
	}
	return gap
}

func acGaps(acs, have map[string]bool) []string {
	if len(acs) == 0 {
		return []string{"proofs/ui/AC-<n>-{before,after}-{desktop,phone}.png (at least one AC)"}
	}
	var gap []string
	for n := range acs {
		for _, when := range []string{"before", "after"} {
			for _, w := range uiShots {
				if p := "proofs/ui/AC-" + n + "-" + when + "-" + w + ".png"; !have[p] {
					gap = append(gap, p)
				}
			}
		}
	}
	return gap
}

func prGaps(present []string, prBody string) []string {
	if prBody == "" {
		return []string{"pr.md"}
	}
	var gap []string
	for _, p := range present {
		if !strings.Contains(prBody, p) {
			gap = append(gap, "pr.md does not show "+p)
		}
	}
	return gap
}

// acNumber extracts n from AC-<n>-{before,after}-{desktop,phone}.png.
func acNumber(name string) (string, bool) {
	rest, ok := strings.CutPrefix(name, "AC-")
	if !ok {
		return "", false
	}
	for _, when := range []string{"before", "after"} {
		for _, w := range uiShots {
			if n, ok := strings.CutSuffix(rest, "-"+when+"-"+w+".png"); ok && n != "" {
				return n, true
			}
		}
	}
	return "", false
}
