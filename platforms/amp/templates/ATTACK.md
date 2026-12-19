# Attack template

Written by `bypass-tester` as Agent id `qa-attack`, as `qa/attack.r<N>.md` (`agents/bypass-tester.md`, `specs/ADVISORY.md §9, §14`). `loops run ingest` reads the file with a strict reader and refuses it on any breach, so copy the shape exactly:

- Use the round `<N>` from the prompt in the file name, the header and the Agent line.
- Under `## Own search` and `## Attempts`, every item is real. An empty item, a `none`, or an unfilled `<...>` placeholder is refused.
- Under `## Findings` write either one line `None.` or the finding headings, never both. Ids are `S<n>` with `n` from 1 and no leading zero, one heading per id. Use `bypass` for a row the fix still lets through and `missing` for a place the map does not list.
- Write exactly one verdict line, after the findings and outside any code fence. Use `VERIFIED` only with `None.`; `FAILED` needs at least one finding.

Fill in a copy of the block below and delete these notes.

```markdown
# Attack r<N>

Agent: qa-attack | Role: bypass-tester | Round: <N>
Ran against: <running service and command | read only: why no service could run>

## Own search
- <angle>: <what was searched, before the surface map was opened>: <places found>

## Attempts
- <path, actor, input form>: <what was sent or read, and the result>

## Findings
None.

Verdict: VERIFIED | FAILED
```

A filled-in example with one finding:

```markdown
# Attack r2

Agent: qa-attack | Role: bypass-tester | Round: 2
Ran against: read only: the service needs a database that this check cannot start

## Own search
- guarantee: grep of every reader of the protected table: three handlers, one of them a list endpoint

## Attempts
- list endpoint, anonymous caller, default page size: returns rows owned by other users (read by code, ran nothing)

## Findings
### S4 bypass: list endpoint skips the owner filter
The list handler builds its query before the owner check, so the page size parameter reaches rows the fix never sees.

Verdict: FAILED
```
