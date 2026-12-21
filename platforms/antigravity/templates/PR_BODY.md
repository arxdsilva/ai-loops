# PR body template

Written by `product-reviewer` as `pr.md`: at most about 40 lines before the `<details>` blocks. The footer line stays literal.

```markdown
## Summary
- <what changed and why>
- <...2-4 bullets>

## Acceptance criteria
- [x] AC-1 <criteria> - proof: <one-line result, command>
- [x] AC-2 <criteria> - proof: <...>

## How to verify
<commands a reviewer can run>

New-code coverage: <X>% (min 70%), tests run under each pack's race policy

## Risk / rollback
<what could go wrong; how to revert; migrations and their direction>

## Breaking changes
- <each changed behaviour that a caller, client or stored data can notice: what changed, who is affected, how to migrate; or "none"; advisory runs: `specs/ADVISORY.md §13`>

## Decisions and assumptions
- <each `loops run decide` the lead or user took, and each charter assumption, one line: what and why; or "none">

## Open follow-ups
- <item or "none"; an unmet AC of a draft PR goes here with its proof>

<details><summary>Proof AC-1 <criteria></summary>

<trimmed command, output and log excerpt>

</details>

<!-- With touch `ui`: one table per changed screen, the pairs from proofs/ui/, side by side, linked by the published URLs (WORKFLOW §2.5 step 3), never by run-dir paths. A new screen's Before cells say `new screen`. No screenshot tool: replace the tables with `No screenshots: <reason>`. -->
**<screen>**

| | Before | After |
|---|---|---|
| Desktop | ![before desktop](<url>/AC-<n>-<screen>-before-desktop.png) | ![after desktop](<url>/AC-<n>-<screen>-after-desktop.png) |
| Phone | ![before phone](<url>/AC-<n>-<screen>-before-phone.png) | ![after phone](<url>/AC-<n>-<screen>-after-phone.png) |

Run report: report.html (attached in run dir)
```
