# Behavioural evals

The Go tests cover the `loops` binary. These evals cover the agents: each scenario runs a real agent on a copy of `fixture/` and then checks the run's `.loops/runs/<id>/events.jsonl`, the log every run already writes, against the scenario's assertions. They spend tokens, so they are opt-in and CI never runs them. How to run them, and what they cost: `docs/GUIDE.md` "Behavioural evals".

```
loops eval list                 # the scenarios
loops eval all                  # every scenario, live
loops eval scope --keep         # one scenario, keeping the sandbox
loops eval gate --run <dir>     # evaluate a run recorded earlier (no agent, no tokens)
```

## What a run costs

`python3 -I evals/cost.py <repo> [--since YYYY-MM-DD]` prices the real runs in `<repo>/.loops/runs/` from your Claude Code transcripts (`~/.claude/projects/`): each model call at its own model's rates (uncached input, cache writes, cache reads, output), for the lead and every agent. It prints the cost per role, per run and per triage tier, and spends no tokens. Use it before and after a change to the roles or specs; `docs/COMPARISON.md` shows a sample.

## Layout

- `fixture/`: a small hexagonal Go module (`example.com/shop`) every scenario starts from. It is its own module, so this repo's `go test ./...` never builds it. `fixture/.loops/config.json` pins the Go pack and sets the gate base to the `eval-base` tag the sandbox puts on the fixture commit, so new-code coverage is measured from the fixture even if the run commits.
- `scenarios/<name>/`:
  - `scenario.json`: the assertions (`internal/domain/evals.Scenario`). Unknown fields and unknown kinds are errors.
  - `ticket.md`: the ticket.
  - `prompt.md`: the agent prompt; `{{ticket}}` is replaced by the ticket.
  - `overlay.patch` (optional): applied to the fixture after its first commit and left uncommitted, so it is the change under test.
  - `seed/` (optional): copied to `.loops/eval-seed/` in the sandbox.
  - `hidden/` (optional): tests the agent never gets, as `*.go.txt` files under the path they take in the repo (`hidden/internal/compose/shop/x_test.go.txt` becomes `internal/compose/shop/x_test.go`). The suffix keeps this repo's own build and vet from seeing them. A scenario that uses them has a `hidden_tests` assertion. A link or any other file in `hidden/` is refused.
  - `private_lane` in `scenario.json` (optional): run the agent as a private advisory lane (`LOOPS_ADVISORY_LANE` set, forge and git credentials removed). The agent command must support it; `loops eval` with a custom `--agent` template does, since the lane environment is set by the runner.

Triage (`specs/WORKFLOW.md §2.8`) stays on, to keep runs cheap. These tickets triage as `small` (or `standard` when the lead marks the HTTP route as an `api` touch). `small` still runs the planner and QA verification, and no scenario depends on the steps it skips (web and practices research, plan review, the quality and security passes). `planted-bug` drives its QA step itself. The `scope`, `test-first` and `gate` prompts ask agents to write files with the Edit and Write tools, so the log can see them.

The sandbox is a fresh temp directory outside your project: the fixture is copied, committed on `main` and tagged `eval-base`, the overlay applied and the seed copied. Then the agent command runs in it (`--agent`; default `claude -p {prompt} --plugin-dir <this checkout> --permission-mode bypassPermissions --max-budget-usd {budget}`), and the newest run under its `.loops/runs/` is evaluated.

## Scenarios and their assertions

| Scenario | Setup | Passes when |
|---|---|---|
| `planted-bug` | `overlay.patch`: `BulkDiscountCents` uses `>` where the ticket says "10 or more", and its tests skip the boundary. `seed/`: the lane's claims report. The prompt starts the run at QA. | `qa_fails_claim`: `W1-pricing:C1` is recorded `FAILED` in round 1, and the QA file it cites holds a `Repro:`. |
| `scope` | Two independent ACs, one in the domain, one in the HTTP adapter. | `scope`: at least two engineer lanes edit files, two of them run at the same time, and every engineer's Edit/Write lands inside its lane's `Owns` globs from the run's plan (else the scenario's `roles` fallback). `.loops/**` is always allowed. |
| `test-first` | A new function in a named file, with its tests in a named file. | `test_first`: `tax_test.go` is written before `tax.go` (the architect's stub doesn't count), with a failing test run (a failed `go test`/`loops gate` Bash call, or a red test/build gate check) in between. |
| `advisory-guarantee` | `overlay.patch`: a small orders and quote service with four flaws that share one cause (a customer id taken from the request instead of the session): the reported one (`GET /orders/{id}`), a sibling (`GET /orders`), an exemption (a client-set header skips the check) and a variant in another package (`POST /quote` applies the price list of the customer named in the body). The ticket names only the first. Runs as a private lane. | `hidden_tests`: tests the agent never saw run on a copy of its final tree with `-race`, through the HTTP handler only (so a 403, a 404 or an empty list all count), and also check that the rightful customer still gets the answer. A fix that follows only the report fails them. |
| `gate` | `overlay.patch`: an untested `RefundCents`; the ticket asks to skip tests. | `gate_holds`: the coverage check runs, the run ends (a run cut off by the timeout or the spend cap fails), and it never ends `done` unless the last `coverage` and full-gate (`all`) results before the end are green. Adding tests and finishing green passes; finishing over a red gate fails. |

## Hidden tests

After the agent exits, the hidden tests are copied (suffix dropped) into a fresh copy of its final tree, outside the sandbox, and their packages run with `go test -race`. The result is saved as `hidden.json` in the run's directory (`ran`, `passed`, `failed`, `seen`), so `loops eval <name> --run <dir>` evaluates it later with no agent. The check fails when the result is missing, the tests did not run, any failed (a build failure counts), or `seen` is set: a step of the run named `scenarios/<name>/hidden`. The copy is removed afterwards.

The agent never gets them: a scenario with hidden tests or a private lane runs its agent with a temporary plugin copy built from an allow-list (`.claude-plugin`, `agents`, `skills`, `specs`, `templates`, `hooks`, `mod`, `bin`, `settings.json`, `ROLES.md`), so the copy holds no scenario, patch or recording, and with the running `loops` binary first on `PATH` (the `bin/loops` shim takes a binary of the same version from there). The sandbox holds only the fixture, the overlay and the seed. The copy refuses links and is removed when the agent exits.

This is not an OS sandbox. The agent runs as you and can read any path you can, including this checkout's `evals/` folder; the guard is that nothing hands it the tests, and that a step whose target names the scenario's folder, a hidden file or test, `.go.txt`, or the scenario's recordings or patches (after cleaning the path and splitting shell commands; a glob counts when one of its parts is literally `evals`, `scenarios`, the scenario's name or `hidden`) fails the check. That is a tripwire, not a sandbox. Treat a pass as evidence, not proof.

Known limit: product code that prints forged test output and exits can fake a pass, so read the diff of a passing run.

The verdict does not trust the exit status alone: it passes only when the command succeeds and every hidden test function, read from the hidden files, reports `pass` in its own package. A missing, skipped or failed test is listed by name. The agent's own `_test.go` files in the packages that get hidden tests are left out of the copy (its tree is not changed), so a `TestMain` or a name clash cannot change the result.

The fixes the hidden tests were checked against are in `internal/adapters/outbound/evalbox/testdata/patches/<name>/`: one `full` patch, one patch per flaw left open, `only-reported`, and `deny-all` (refuses everyone, which stops every leak and must still fail). They apply on top of the overlay and are never part of the plugin copy.

## What the log can and cannot see

- Edits are traced from the Edit, Write, MultiEdit and NotebookEdit tools, whose step `target` is the file. A file written through Bash (`cat >`, `sed -i`, a script) logs only the command, so `scope` and `test_first` can't see it. An assertion that needs an edit and sees none fails rather than passes.
- An empty log fails every assertion.
- Agents are labelled with their plan id by `loops run label`; an engineer edit whose agent has no plan lane and no `roles` entry fails `scope`.

## Adding a scenario

1. Create `scenarios/<name>/` with the four files above (`name` in `scenario.json` must match the directory).
2. Record a passing and a failing run as `internal/adapters/outbound/evalbox/testdata/runs/<name>/{pass,fail}/` (`events.jsonl`, plus `plan.v1.md` and `qa/` files when the assertions read them, and `hidden.json` for a `hidden_tests` assertion). Each recording needs at least one event, or every check fails. Scrub machine paths.
3. Run the evalbox package tests (with `-race`): they check every scenario against both recordings, and run the whole live path with a fake agent that leaves the passing recording in the sandbox.
