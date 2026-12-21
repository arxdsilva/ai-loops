# UI review template

Written by the `ui-reviewer` as `ui-review.r<N>.md` (alone) or `ui-review-<lens>.r<N>.md` (`visual`, `ux`). Severity is Nielsen 0-4: 0 not a problem, 1 cosmetic, 2 minor, 3 major, 4 catastrophic. Any 3-4 makes the verdict CHANGES; a failed WCAG AA item is at least 3.

```markdown
# UI review r<N> (lens: visual | ux | both)

Judged against research/ui.md's goal. One or two reviewers find only part of the problems.

## Findings
F1. problem: <what is wrong>
    evidence: <screenshot, file:line or measured value>
    rule: <NN/g heuristic or WCAG id>
    severity: <0-4>
    suggested change: <concrete edit>

## Notes
<findings rated 0-2 and what already works>

Verdict: APPROVE|CHANGES
```
