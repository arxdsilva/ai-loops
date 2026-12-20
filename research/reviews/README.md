# Review findings

What reviewers (CodeRabbit and people) asked to change in pull requests, one JSON object per line. It is the evidence behind `specs/REVIEW.md`: each finding names the check that would have caught it before the PR.

`prest.jsonl` covers the author's pull requests to [prest/prest](https://github.com/prest/prest/pulls) from 2026-11-09, when loops was first released, to 2026-12-20. Only public pull requests are in it. Never add a finding from a security advisory or a private fork.

## Fields

| Field | Meaning |
|---|---|
| `id` | `c<n>` inline comment, `r<n>-<k>` k-th finding in a review body, `i<n>` pre-merge check in the summary comment |
| `pr`, `url`, `path` | where it is |
| `loops_run` | whether a loops run produced the PR. Read from the run folders for #1134, #1159, #1163, #1164 and #1166; inferred from the branch name and the PR text for #1106 and #1122 |
| `reviewer`, `source`, `severity` | who, in which kind of comment, and the severity the reviewer gave |
| `check` | the `specs/REVIEW.md` check that covers it |
| `status` | `fixed` (in code, or stated in the docs or PR when that was the answer), `open`, or `declined` |
| `summary` | the problem in one or two sentences |
| `same_as` | an earlier finding this one repeats; leave these out when counting |

## What it says

94 findings, 86 without repeats: 28 in PRs from a loops run, 58 in PRs without one.

| Check | Loops run | No run | Total |
|---|---|---|---|
| R11 docs say what the code does | 6 | 8 | 14 |
| R1 replaced behaviour is kept or declared | 0 | 13 | 13 |
| R8 test isolation and cleanup | 6 | 3 | 9 |
| R2 failure and recovery paths | 2 | 5 | 7 |
| R7 assertions prove the claim | 2 | 5 | 7 |
| R9 the project's written rules | 1 | 6 | 7 |
| R4 accepted input at its edges | 2 | 4 | 6 |
| R12 the PR itself | 1 | 5 | 6 |
| R10 works from a clean checkout | 4 | 1 | 5 |
| R3 everything that grows has a limit | 1 | 3 | 4 |
| R5 atomic updates and owned resources | 0 | 4 | 4 |
| R6 errors and diagnostics | 3 | 1 | 4 |

- **#1172 and #1173 hold 49 of the 86.** They were built with general-purpose agents, outside `/loops:work`: no plan, no QA lane, no product proof.
- **In #1163, loops QA saw two of the eight findings and let them through**, one as a harmless judgement call and one as "optional hardening". Nothing made a verifier's side notes block or reach the owner.
- **Two findings were in the fix for an earlier comment** (#1122 `args.ts`, #1159 `git.md`): a fix needs the same review as the first diff.
- #1164, a loops run, got no finding.

## Queries

```sh
cd research/reviews
# count by check, without repeats
jq -rs 'map(select(.same_as == null)) | group_by(.check) | map([.[0].check, length] | @tsv) | .[]' prest.jsonl
# still open
jq -r 'select(.status == "open" and .same_as == null) | [.pr, .check, .summary, .url] | @tsv' prest.jsonl
# everything one check would have caught
jq -r 'select(.check == "R1") | [.pr, .summary] | @tsv' prest.jsonl
```

## Adding a pull request

Read the inline comments (`gh api repos/<owner>/<repo>/pulls/<n>/comments`), the review bodies (`pulls/<n>/reviews`: CodeRabbit puts architecture and low-severity findings only there) and the summary comment (`issues/<n>/comments`). Add one line per finding and check `status` against the code, since CodeRabbit does not mark every fix. A finding that fits no check means `specs/REVIEW.md` is missing one: add the check in the same change.
