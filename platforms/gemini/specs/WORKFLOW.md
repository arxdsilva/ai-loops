# WORKFLOW — the loops run

Canonical spec for how a ticket moves through loops. Skills, role agents, hooks and the `loops` binary implement this file. Cite it by section (`WORKFLOW §4`). The executable form is `internal/domain/run`.

## 1. Principles

- **One master agent owns the run.** The main session, the *lead*, is the run's master agent. It runs every phase from intake to `loops run end` and is the only one that moves the run between phases, spawns and stops agents, records decisions and talks to the user. It holds the scope in `charter.md` and re-anchors on the run's recorded state at every phase change, after a compaction and in a resumed session, never on its memory (§2.7).
- **Lead orchestrates, roles work.** The lead routes, relays and records. It reads reports, not code dumps. It does one-fact lookups, edits under ~30 lines and single test runs itself; everything else goes to a role agent.
- **Autonomous by default.** The lead decides; it does not ask. The user is asked only at the checkpoints they opt into, per phase (§2.7). Every decision the lead takes in the user's place is recorded and shows in the report and the PR.
- **Smallest sufficient run.** At intake the lead triages the request (§2.8): the simpler the task, the more steps it skips, so a typo fix does not pay for three researchers and a reviewer. `loops gate` is never skipped.
- **Parallel by default.** Every run is planned as waves of role agents with disjoint file ownership. A one-file fix is still a wave with one agent.
- **Contract first.** No implementer starts until the architect has written the interfaces, typed commands, DTOs and stubs the wave depends on, and the build is green.
- **Claims need evidence.** Every implementer reports claims, and each claim names the evidence that proves it. Nothing counts as done until a different agent has verified it, unless triage skipped verification (§2.8), where the gate is the check.
- **Send back with context.** A reviewer that rejects work says exactly what is wrong, how to reproduce it, and where to fix it. The lead sends the work back to the **same** author (resumed where the platform supports it, otherwise a new agent of the same role seeded with its previous report and the review file; see `specs/PLATFORMS.md` §4) so context carries over.
- **Project rules win.** The target repository's own rules always take precedence over loops' specs, skills and templates. That means its AGENTS.md, CLAUDE.md, `.cursor/rules`, CONTRIBUTING, linter configs and established architecture. Any agent that follows a project rule instead of a loops rule records it immediately: `loops run override --rule "<loops rule>" --project "<project rule, file:line>" --note "<what was done>"`. The reflector posts the list as a PR comment (§2.6).
- **Everything is visible.** Every phase change, agent lane, tool call, verdict, loop-back, gate, proof and memory access lands in `events.jsonl` (§5).
- **Runs leave no trace.** Each run builds with its own build caches and tmp dirs in a private scratch folder outside the project (`$TMPDIR/loops-<uid>/<run id>-<suffix>`, recorded in the run dir's `scratch` file; a run without one keeps them in the run dir), one set per detected language pack (the pack's `cache_env` and `cache_argv`; Go: `GOCACHE`, `GOTMPDIR`). `loops run end` deletes them along with the build leftovers agents created (the pack's `artifacts`; §2.6, §5). Download and package caches stay shared (the pack's `shared_env`), and so does Go's build cache, which every run under the per-user base reuses (`$TMPDIR/loops-<uid>/shared/go-cache`): it is content-addressed and trims itself, so a run starts warm instead of recompiling the tree with `-race`. The user's global caches are never touched.
- **Make it work, then make it right.** Every phase applies `specs/ENGINEERING.md`:
  - plan: smallest edit, data shape first, subtract before adding, redesign instead of bolting on, levers (§1–§6);
  - implement: test first with the red seen, the domain modelled, idempotency (§7–§9);
  - QA: root causes, no hollow tests, the quality pass (§10–§14);
  - every loop: attack the premise after two failed rounds (§11).
- **Smallest sufficient context.** Search before reading, read ranges, cite by path and section, and never paste whole specs (`specs/CONTEXT_DISCIPLINE.md`).

## 2. Phases

| # | Phase (`run.Phase`) | Agents | Output in the run dir | Exit criteria |
|---|---|---|---|---|
| 0 | `intake` | lead (with `loops:clarify`) | `ticket.md`, `clarifications.md`, `charter.md` | The ticket is normalised and has a source; its open points are clarified; the charter and the checkpoints are recorded |
| 1 | `research` | `web-researcher`, `practices-researcher`, `code-researcher` (parallel); the lead runs `loops hw --write` | `research/web.md`, `research/practices.md`, `research/code.md`, `research/hardware.{json,md}` | Every output triage kept is written |
| 2 | `plan` | `planner` ↔ `plan-reviewer` (+ the user at a `plan` checkpoint) | `plan.v<N>.md`, `plan-review.r<N>.md` | The latest review is `APPROVE` (and the user approved, at a checkpoint) |
| 3 | `implement` | `architect` (wave 0), then role engineers in waves 1…n | `reports/<agent-id>.md` (claims reports) | Every lane has reported |
| 4 | `qa` | one `qa-verifier` per implementer (pipelined), then, together when the last lane reports, one `qa-quality` pass, one `qa-security` pass (`security-reviewer`) and the full gate the lead runs in the background; in an advisory run, one `qa-attack` pass (`bypass-tester`, §2.4) | `qa/<agent-id>.r<N>.md`, `qa/quality.r<N>.md`, `qa/security.r<N>.md`, `qa/attack.r<N>.md` (advisory) | Every claim is `VERIFIED`, the quality pass and the security pass are `VERIFIED`, and `loops gate` is green |
| 5 | `product` | `product-reviewer` | `proofs/AC-<n>.md`, `pr.md`, `report.html` | Every AC is `VERIFIED` with a proof, and the PR/MR is opened (or the PR body is written under `--no-pr`) |
| 6 | `reflect` | `reflector` | `reflection.md` (+ memory pages in the active store, §7) | Reflection is written; `loops run end` |

Triage (§2.8) may skip steps of these phases. A skipped step writes no output, and its exit criterion is met by the replacement §2.8 names. A phase whose every step is skipped is not entered (research, for a trivial run).

QA starts pipelined: a verifier launches as soon as its implementer reports, even while other implementers in the wave are still running. Its tail is concurrent: when the last implementer reports, the full gate, the quality pass and the security pass start together beside the verifiers (§2.4), and product proofs start once every lane is VERIFIED (§2.5); only the PR waits for all of them. A phase can be re-entered: if product returns work, the run goes back to `implement`, and then through `qa` again. With the file store active (§7), reflect runs between qa and product (qa -> reflect -> product), so its pages land in the PR's commit; a product loop-back then goes implement -> qa -> product, and the lead appends each loop-back and the PR link to `reflection.md`. Otherwise reflect runs after the PR. The `run.Next` texts guide this (§2.7).

### 2.0 Intake

**Is it a run?** Before step 0 the lead decides whether the request needs a run at all. It does not when the request names no ticket (no issue, Jira or Linear reference) and will change no file in the repository: a question, a lookup, reading code, a status check, running a few commands. The lead does it directly and answers, with no `loops run start`, gate or PR. If the work shows that a file must change, the lead starts a run then, with what it learned as the ticket text. A ticket reference always gets a run: a backlog lane that starts none counts as failed (BACKLOG §3).

0. Update: `<plugin root>/bin/loops update --apply --platform <p>` (PLATFORMS §9; the session context gives the path, use `loops` only when it does not). Relay its one line to the user; never block.
0a. **Init** (once per project): `loops init`. It writes the minimal `.loops/config.json` when the project has none (every value a default, written out so the project's choices are visible and committed), keeps an existing one, re-includes it in `.loops/.gitignore` and prints the detected packs. `loops run start` refuses a project without the file. When `init` created it, the lead tells the user in one line, and the PR commits it (§2.5).
1. `loops run start --title "<short title>" [--ticket <ref>] [--source <s>]` prints the run ID and the run directory. It also creates the run's scratch folder outside the project and prepares the run-scoped caches and tmp dirs in it (Go: `<scratch>/go/{cache,tmp}`) and records a baseline of the untracked files already present, so cleanup (§2.6) can tell what the run created.
2. Fetch the ticket:
   - GitHub (`#123`, `owner/repo#123`, a github.com URL) or GitLab (a gitlab URL): `loops ticket fetch <ref>`. This writes `ticket.md`.
   - Jira (`ABC-123`) or Linear (a linear.app URL or key): fetch through the connected MCP tool, then pipe the text into `loops ticket fetch <ref> --source jira|linear --body-file -`. If the connector is not authenticated, tell the user and ask them to paste the ticket.
   - Free text: `loops ticket fetch --source text --body-file -`.

   Then **triage** (§2.8): read `ticket.md`, fill the signals, and run `loops run triage --kind … --files …`. It decides which of the steps below run.
3. Read the active memory store (§7): ai-memory (`memory_briefing` once, then one `memory_query` with the ticket's key terms) or the file store (grep `.loops/memory/` for the same terms). Save the hits to `research/memory.md`, with a `## Recurring` section listing the pages whose `runs` hold 2+ run ids, and record `loops run event --kind memory --name briefing`. With the file store active, also record `loops run decide --topic memory-store --note "files: <why>"`. With no store, skip silently.
4. Record the checkpoints: `loops run ask [<list>]` (§2.7). With no list it applies `.loops/config.json`.
5. **Clarify**: load `loops:clarify` (`skills/clarify`). It scans the ticket for open points, infers each one with a recommended answer and records it in `clarifications.md`. Infer by default and record every inference: `clarifications.md`, a charter assumption that cites its item, and `loops run decide --topic assumption`. Ask only when the `intake` checkpoint is `ask`, the user asked, or an inference would be hard to undo; then ask a reachable user and record the answer with `--by user`. Open points beyond the 5-question cap are inferred (§2.7). Under `--clarify` this session infers every point and asks nothing: the questions wait for the research session (§2.1), when the briefs can answer some of them. Under `--interview` load `loops:interview` (`skills/interview`) instead: at most two rounds of up to four neutral questions, with no recommended answer. The candidate's answers are recorded the same way and become charter ACs and constraints; what they leave open is listed as left open.
6. Write `charter.md` from `templates/CHARTER.md` (§2.7): the goal, the ACs as the ticket states them, what is in and out of scope, constraints, and the assumptions taken where the ticket is unclear. A `trivial` run (§2.8) writes only the goal and the ACs. The ACs are final when the plan is approved.

Flags on `/loops:work`:
- `--ask <phases>`: the phases where the lead stops for the user (§2.7), e.g. `--ask plan,pr` or `--ask all`.
- `--approve`: the older spelling of `--ask plan`.
- `--no-pr`: write `pr.md` but do not push.
- `--models=cheap`: run every role one tier lower, except planner and plan-reviewer.
- `--full`: skip nothing (`loops run triage --full`, §2.8).
- `--short`: run a small task in short mode without asking (`loops run triage --short`, §2.8). The user's own words ("keep it short", "quick run") mean the same.
- `--clarify`: clarify the ticket again with the research briefs, and ask the user what they leave open (`loops run triage --clarify-research`, §2.1). The user's own words ("use the research to clarify the ticket") mean the same.
- `--interview`: for the candidate in a technical interview that allows AI tools (`loops:interview`, step 5 above). `/loops:interview <task>` is the same run. The interviewer's side, `loops:interviewer`, prepares and reviews an interview without a run. The candidate makes the design choices and the run builds them as decided: no role recommends an answer or replaces a choice with a design it prefers. The lead passes `--unclear --short` to `loops run triage` (no `--short` under `--full`): `--unclear` keeps the `clarify` step, and short mode applies where §2.8 allows it. `--clarify` is ignored with it, since its session recommends answers. A run nobody can answer ignores `--interview` and infers.

### 2.1 Research

- Launch the researchers triage kept (§2.8) together, in parallel where the platform allows (`skills/work/platforms/<p>.md`).
- **Hardware** is not an agent: the lead runs `loops hw --write` itself (step `research-hardware`), which writes `research/hardware.json` and `research/hardware.md`.
- **`practices-researcher`** first scans the project's own rules and lists every conflict with loops' rules under `## Project rules that supersede loops` (§1). That section depends only on the rule files, so loops caches it (the rules cache, §2.8): leaving research saves a fresh brief's section, and a later run whose rule files are unchanged gets `research/practices.md` from the cache at triage instead of the agent.
- **`ui-researcher`** (triage step `mockup`, touch `ui`): looks at the existing screen and its siblings, the project's CSS tokens, accessibility and design references, and writes `research/ui.md` from `templates/UI_RESEARCH.md` (`agents/ui-researcher.md`). It runs with the other researchers and the planner reads it with their briefs.
- **`code-researcher`** first records the detected languages: `loops lang detect --write` writes `research/language.json` (each pack's `id`, root, and build-tool variant and test runner). A pin in `.loops/config.json` `languages` overrides detection. The planner, the gate and the hooks use that list; each language's pack is `specs/languages/<id>/` and its skill `loops:lang-<id>`.
- Each gets the same inputs: `ticket.md`, `research/memory.md`, the project root, and the plugin `specs/` path (`loops path specs`).
- Each brief is at most 600 words. It contains facts with sources (`path:line`, a URL, or `spec §`) and has a `## Open questions` section.
- A researcher may run narrower memory queries (§7). It must verify any memory hit against the current source before citing it, because memory is historical evidence, not truth.
- **Research-backed clarify** (only when the user asks: `--clarify`, or in their own words; recorded by `loops run triage --clarify-research`). Triage keeps `clarify` and `research-code` in any tier. When the briefs exist, before plan, the lead runs a second `loops:clarify` session over the intake items and the briefs' `## Open questions`: a point a brief settles is answered with its `path:line` or URL; the rest are asked (at most 5, each with the recommended answer the briefs now support). The answers update `clarifications.md` and the charter (assumptions, and ACs while the plan is not approved). The brief's next step (`loops run brief`) names it.

### 2.2 Plan

- **Parallelism.** The planner sizes the waves to the effective cap = min(`parallel.max_agents` in `.loops/config.json` (default **100**), `research/hardware.json` `max_parallel_agents`, opt-in `limits.max_agents`).
  - The same role may run as several agents in one wave (`W1-domain-orders`, `W1-domain-payments`) when their owned globs are disjoint. Each gets its own qa-verifier.
  - A wave larger than the cap is split into sub-waves (`W1a`, `W1b`).
  - At most `max_concurrent_test_runs` agents run tests at once, each with the pack's `env_hints` (Go: `GOFLAGS=-p=2`) so one test run doesn't take every core. That is the `loops hw` recommendation, set in config by `parallel.max_test_runs`.
  - The plan's **Concurrency** block states the cap and the peak per wave. The planner and the plan-reviewer both run `loops plan check plan.v<N>.md`, and any finding blocks.
- **Recurring lessons.** For each `## Recurring` page in `research/memory.md`, the plan's `## Recurring lessons` section says whether this run handles it (lane or AC) or not, and why. The planner records each as a decision (`loops run decide`).
- The `planner` writes `plan.v1.md` from `templates/PLAN.md`. The plan contains:
  - acceptance criteria (`AC-1`…, taken from the ticket, or marked *derived*);
  - the task packet;
  - the contract;
  - the design (`## Design`): the data shape, what is removed first, whether the change fits the current design or what redesign it needs, planned breaks and levers (`specs/ENGINEERING.md §2–§6`);
  - the waves table, with each agent's claims;
  - the QA pairing;
  - the proof plan.
- In an advisory run, plan approval and the implement phase are refused until `surface.md` checks at stage `plan` (the passes, the rows and their decisions). The guarantee and the search scope are in `ADVISORY §3` and `§5`.
- The `plan-reviewer` writes `plan-review.r1.md` from `templates/PLAN_REVIEW.md` and ends with a verdict:
  - `APPROVE`; or
  - `CHANGES`, followed by numbered **blocking** items, each with what to change and why. Non-blocking items are allowed but never block. A missing or empty `## Design`, a bolt-on (`specs/ENGINEERING.md §4`) and a lane whose end state no other agent can check (§5) are blocking.
- On `CHANGES`:
  1. Record `loops run loopback --from plan-reviewer --to planner --round N --note "<one line>"`.
  2. Send the review file back to the same planner (resume or re-spawn per platform tier). It writes `plan.v<N+1>.md`.
  3. Review again.
- **Round 2 is a delta.** Every blocking item states the exact edit (the section or lane, and the text to add, change or remove). The planner applies the edits and changes nothing else; the same reviewer, resumed, checks only that each item is resolved and that the edits broke nothing they touch, and runs `loops plan check`. Before it hands in any version, the planner checks its plan against the reviewer's checklist (`agents/planner.md` step 4d).
- After `MaxPlanRounds` (3) rounds with blocking items still open, the lead rules on each one (§2.7), or asks the user when `plan` is a checkpoint.
- **Scope check.** Before it accepts an approved plan, the lead checks it against `charter.md`: every AC is served by at least one lane, no lane serves nothing in scope, and every out-of-scope item stays out. A gap goes back to the planner as a new round. The lead then adds the plan version and the final ACs to the charter.
- At a `plan` checkpoint the lead shows a ≤25-line plan summary (ask the user: Approve / Request changes / Stop). "Request changes" sends the user's notes to the planner as a new round. The answer is recorded with `loops run decide --by user`.
- **UI track** (triage step `mockup`, touch `ui` only; the one place this rule lives). After the plan is `APPROVE`d and before `loops run phase implement`, the lead runs the track:
  1. The `ui-planner` (`agents/ui-planner.md`, skill `loops:design`, `skills/design`) writes `research/design.md`, the static mockup in `mockups/<screen>/` that links the real stylesheet, the mockup screenshots and the `before` screenshots, using `research/ui.md`. It writes no production code and never redesigns unasked.
  2. Then R reviews it against `research/ui.md` and `templates/UI_REVIEW.md` (`agents/ui-reviewer.md`): R is `the ui-reviewer (both lenses)` when one reviewer runs, or `the 2 ui-reviewers (visual/consistency, UX/accessibility)`.
  3. The lead records one verdict per round: `loops run verdict --name ui --status APPROVE|CHANGES --round N --ref <file>`. On `CHANGES` it records `loops run loopback --from ui-reviewer --to ui-planner --round N --phase plan` and sends the review back to the same ui-planner (at most 3 rounds).
  4. When 3 rounds leave items open, the lead rules on each one, preferring the choice cheapest to redo (a small change, behind an option when possible) and records it with `loops run decide --topic ui-review`; when `plan` is a checkpoint it asks the user instead.
  5. **Approval is opt-in.** The user approves the mockup only when they opted into the `plan` checkpoint (`--ask plan`, `--approve`, or in their own words, "let me approve the mockup"). Then `loops run phase implement` refuses until the answer is recorded with `loops run decide --by user --topic mockup --note "<answer>"`, and "Request changes" is a new mockup, not a code edit. Without that checkpoint the track needs no approval: the reviewers' verdict (or the lead's ruling) closes it.
  6. **No screenshot tool** after the Tools rows of `skills/design`: an interactive run asks the user to install row 2; on no, the user may waive the PNGs with `loops run decide --by user --topic ui-proofs --note "no screenshot tool: <why>"`, and `pr.md` carries the HTML mockup path instead. An unattended lane never installs or waives: it records `loops run decide --topic needs-human --note "no screenshot tool"` and ends `abandoned` (`BACKLOG §4`).
  The screenshots return as before/after proof under `proofs/ui/` (§2.5).

### 2.3 Implement

- **Wave 0 (`architect`, plus one `<id>-engineer` per detected language that needs toolchain work):**
  - the architect writes the plan's contract: ports and consumer-owned interfaces, typed commands and DTOs, stubs so every module compiles, the composition root;
  - the `<id>-engineer` sets up the toolchain and repo files: manifest and lockfile (adding dependencies in frozen-compatible form), toolchain pin, format, lint and typecheck configs, CI, and the test and coverage prerequisites the pack needs (`specs/REPO_PRACTICES.md`, `skills/lang-<id>`). Without one, the architect does it.

  Wave 0 is done when the pack's build and lint checks pass: `loops gate --only <the pack's build, lint and typecheck checks>` (Go: `loops gate --only build,vet`).
- **Waves 1…n:** launch every agent of a wave together, in parallel where the platform allows.
  - The order is producers (domain, application) before consumers (inbound and outbound adapters). Consumers may start early against the stubs.
  - Each agent gets its own block from the plan: Goal, Starts at, Behaviour, Owns, Must not touch, Claims to prove, Done when, and Out.
  - A lane waits for a later wave only when it needs code another lane writes. Test lanes (failing tests against the stubs) and docs lanes that need only the contract start in wave 1.
- Before it reports, every implementer runs on its owned scope the checks QA and the gate will run (build, lint, tests, `loops arch`, and the pack's CRAP and duplication tools; `ROLES.md` "Check before you report"), so a finding costs no QA round.
- Every implementer finishes with a **claims report** (`templates/CLAIMS_REPORT.md`, at most 400 words) saved to `reports/<agent-id>.md`. Each claim has the form `C<n>: <statement> — evidence: <test name | command → result | file:line>`. Under `## Red first` the report gives each new test and the failure it showed before the change (`specs/ENGINEERING.md §7`).

### 2.4 QA

- For each finished implementer, launch a `qa-verifier` with these inputs:
  - the claims report;
  - `git diff` of the implementer's owned paths;
  - the contract;
  - the ACs the implementer serves.
- The verifier checks every claim **independently**:
  - it re-runs the cited tests;
  - it reads the code;
  - it writes or runs counterexamples (edge cases, error paths, concurrency, under the pack's race policy);
  - it runs `loops gate --pkgs <owned> --only <the pack's build, lint and test checks>` (Go: `build,vet,test`) and `loops arch`.
- The verifier writes `qa/<agent-id>.r<N>.md` (`templates/QA_VERDICT.md`). Per claim it records `VERIFIED` or `FAILED`. A `FAILED` claim carries a repro:
  - the command;
  - an excerpt of at most 20 lines of output;
  - `file:line`;
  - expected vs actual;
  - the suggested fix area.

  The verifier also lists **unclaimed problems** it found. It also checks **test honesty** (`specs/ENGINEERING.md §10, §12, §8`):
  - a test that would still pass with every function under test returning nothing fails the claim it supports;
  - a fix that only guards the symptom, with no reproducing test, fails;
  - a bug-fix claim without a regression test (`specs/TESTING.md §1`) fails;
  - an unexplained compiler or lint suppression fails.

  It reads the diff against the **review checks** (`specs/REVIEW.md`), and a failed check is a failed claim. An unclaimed problem in the run's diff is a failed claim too; any other ends as a follow-up or is refuted with evidence (REVIEW §3).
- The verifier records its own result: `loops run ingest qa/<agent-id>.r<N>.md` records one `verdict` per claim (`<agent-id>:C<n>`) and, when the file's verdict is FAILED, the `loopback --from qa-verifier --to <agent-id> --round N`. The lead reads only the line it printed.
- When anything has FAILED:
  1. The loop-back is already recorded (by `loops run ingest`).
  2. Send the QA file back to the same implementer (resume or re-spawn per platform tier).
  3. When it reports again, re-verify with the same verifier (resume or re-spawn).
- After `EscalateAfter` (2) failed rounds, relaunch the implementer one model tier up (haiku → sonnet → opus), with a summary of the history.
- After `MaxQARounds` (3) failed rounds, the lead decides (§2.7), or asks the user when `qa` is a checkpoint.
- **Attack (advisory runs only).** After the QA tail is green (in a review run, which has no QA, after code research: `ADVISORY §2`), one `bypass-tester` (Agent id `qa-attack`, round N) attacks the fix: it gets the guarantee, the diff and the surface map, not the implementers' reasoning. It searches the repository itself before it reads the map, then tries to bypass the fix on a running service. Its file is `qa/attack.r<N>.md` (`templates/ATTACK.md`), ingested by `loops run ingest`. A bypass or a missing row loops back to plan (`ADVISORY §9`, §15). The rules are in `ADVISORY §9`.
- **Attack the premise.** When the same claim fails a second round, the implementer does not try a third fix on the same premise. Its next report states that premise under `## Premise`, and the lead records it (`specs/ENGINEERING.md §11`, §4).
- **The QA tail runs concurrently.** When the last implementer reports (its wave's verifiers may still be running), the lead starts together: the full `loops gate` in the background, the quality pass and the security pass. None of them edits the tree, and the quality pass runs its tools in a private copy of it (`skills/quality`), because mutation testing rewrites source files. Each counts against `max_concurrent_test_runs`. A loop-back from any of them, or from a verifier, changes code: once the fix is re-verified, every pass whose result it can change runs again. The full gate does not: it runs once per run (§6), and the fixing lane's `loops gate --pkgs <owned>` covers the files it changed. Only a red full gate runs again, once its fixes are in.
- **Quality pass.** One `qa-verifier` with Agent id `qa-quality` runs `skills/quality` on the run's changed code.
  - It measures CRAP, structural duplication and mutation survivors (`specs/ENGINEERING.md §13`) and writes `qa/quality.r<N>.md` (`templates/QUALITY.md`).
  - Each finding names its owning lane. The pass records them itself with `loops run ingest qa/quality.r<N>.md` (`quality:Q<n>` verdicts and one `loopback --from qa-quality --to <agent-id>` per lane), and the lead sends the findings back to that lane like a failed claim, with the same limits (§4). That lane's verifier then re-verifies, and the pass runs again.
  - It also reads the whole diff once against `specs/REVIEW.md`, for what no single lane's verifier sees. This read needs no tool, so it always runs with the pass.
  - A tool that isn't installed is recorded and never blocks.
- **Security pass.** Once per QA round, beside the quality pass, one `security-reviewer` runs as Agent id `qa-security` and writes `qa/security.r<N>.md` (`templates/SECURITY.md`, `agents/security-reviewer.md`).
  - It runs `loops gate --security`: each pack's security tools (its `security.checks`; `loops lang show <id>`), for this pass only. A pack with no tools is noted with its reason.
  - The lead passes the run base as a `Base: <commit>` prompt line: the commit the run started from (`git merge-base HEAD <default branch>`, or the HEAD recorded at `loops run start`).
  - Only a finding absent from the run base blocks. The reviewer records them itself with `loops run ingest qa/security.r<N>.md` (`security:S<n>` verdicts and one `loopback --from qa-security --to <id>` per lane), and the lead sends each finding to its lane like a failed claim, with the same limits (§4).
  - A tool that isn't installed is recorded and never blocks.
- The full `loops gate` the lead started in the background must be green on the final tree. Gate failures go back to the owning lane the same way (`loopback --from gate --to <id>`).

### 2.5 Product

The `product-reviewer` does the following, in order. In a private advisory lane its PR line is `local`: its PR step only commits on the branch checked out in the lane's clone of the private fork, and pushes nothing (BACKLOG-ADVISORY §4). It starts as soon as every lane is VERIFIED, while the QA tail (§2.4) still runs, with a `Gate: pending` prompt line, unless `qa` is a checkpoint: then it starts after the user continues. It proves the ACs (steps 1-5) and stops; when the gate is green and the quality and security passes are VERIFIED, the lead resumes it with `Gate: green` and `Changed: <lane ids | none>`, the lanes a QA loop-back changed since. It re-proves the ACs those lanes serve, then goes on to step 6. A change only to test files changes no AC.

1. Maps each AC to the claims that serve it.
2. **Tests manually.** It builds and runs the service (the repo's `make run`, docker compose, or the language's run command, e.g. `go run ./cmd/<svc>`), then exercises every AC through the real interface (curl, grpcurl, the CLI). It also probes edge cases:
   - invalid, empty and oversized input;
   - missing and incorrect auth;
   - not-found;
   - duplicate or retried requests (idempotency);
   - concurrent requests;
   - downstream failure, where it can be simulated.
3. Saves each check as `proofs/AC-<n>[-<case>].md` (`templates/PROOF.md`): the command, the trimmed output, and log excerpts. Records `loops run event --kind proof --name AC-<n> --ref proofs/...`.
   With touch `ui` (`ui` in `loops status --json` `state.triage.signals.touches`, also when a recheck added it and `loops run step mockup` prints `skip`), the `before` pair was saved at the UI track (§2.2) or, for ui found late, at the recheck (§2.8), and the product-reviewer takes the `after` pair of the running change, one pair per changed screen, as `proofs/ui/AC-<n>-<screen>-after-{desktop,phone}.png` (same sizes, `skills/design`; a new screen's `before` shows what its place shows today and is labelled `new screen`). `pr.md` shows each pair side by side and names the path of every mockup and proof image. Before it pushes or opens the PR, the product-reviewer runs `loops run ui-check` and stops on exit 1 (`missing: <item>` lines). `loops run event --kind pr` and `loops run end --outcome done` refuse while ui proofs are missing (`refusing: ui proofs missing: …`, recorded as a `note` named `ui-gate`), except in an advisory run (exempt) or after the user's `ui-proofs` waiver (§2.2).
   **UI images are never committed to git** unless the user asks at the end. The PNGs stay in the run dir (`mockups/`, `proofs/ui/`); `pr.md` names each path, which is what `loops run ui-check` checks, and tells the reviewer where they are. The product-reviewer (or the lead) shows them to the user and, at the end, asks once whether to commit them to the PR; only on a yes does it commit them.
4. Records `loops run verdict --name AC-<n> --status VERIFIED|FAILED`.
5. On FAILED: records a loopback to the owning role, with `--round` set to the product round the lead passes as `Round: <N>`, and gives the lead the proof that shows the gap. The run returns to `implement` (`MaxProductRounds` = 2, then the lead decides, §2.7).
6. When every AC is VERIFIED:
   1. Runs `loops report`.
   2. Writes `pr.md` (`templates/PR_BODY.md`, at most ~40 lines plus `<details>` proof blocks).
   3. Stops and reports to the lead (proof summary + `pr.md` path). Unless `--no-pr` is set, the lead sends the same product-reviewer "open the PR" (resume or re-spawn per platform tier). When `product` is a checkpoint, the lead first shows the user `pr.md` and asks. Only then it:
      - creates the branch `loops/<ticket>-<slug>`;
      - when `.loops/config.json` is untracked (`git ls-files --error-unmatch .loops/config.json` fails), commits it first, alone: `git commit -m "chore: loops init" -- .loops/config.json`;
      - commits in small ordered commits, wave 0 first and then each wave's lanes. Each is `git commit -m … -- <paths>`, with a conventional subject and a body saying why, what changed and how it was proven (claim ids, QA file, AC proofs) (`specs/ENGINEERING.md §18`);
      - when the run's last `memory-store` decision is `files` (reflect ran first, §2 order), the product-reviewer commits the pages the reflector listed under `## Memory writes` as the last commit, only those paths: `git add -f -- <paths>`, then `git commit -m "chore(memory): lessons from run <run id>" -- <paths>`. Under `--no-pr` the pages stay uncommitted and the lead says so;
      - pushes;
      - opens the PR with `gh pr create --body-file pr.md` (or `glab mr create`; the forge is chosen from `git remote get-url origin`);
      - records `loops run event --kind pr --ref <url>`. When that is refused after `gh pr create` for missing ui proofs, it adds the missing files, runs `gh pr edit <url> --body-file <Run dir>/pr.md` and records the event again.

### 2.6 Reflect

The `reflector`:
1. Reads `events.jsonl` through `loops status --json` and the run files.
2. Writes `reflection.md` (`templates/REFLECTION.md`), covering:
   - the outcome;
   - each loop-back and its root cause, and every premise attacked (`specs/ENGINEERING.md §11`);
   - the quality pass: findings fixed, tools that did not run, and pre-existing debt noted;
   - the security pass: new findings fixed, tools skipped, and notes;
   - gate failures;
   - what the plan missed;
   - gotchas worth remembering;
   - suggested changes to roles, skills or specs. On the loops plugin repo (origin `github.com[:/]arxdsilva/ai-loops(.git)?`) they go to GitHub issues only, and never twice (**dedup**, below): on a match, `gh issue comment <n> --body-file <file>` with the run id to record recurrence; otherwise `gh issue create --title "reflect: <summary>" --body-file <file>`, with no labels and a plain-words summary (no quotes, `$` or backticks).

     **Dedup.** An issue already filed, in any state and with any wording, is commented on, never filed again:
     1. One root cause per issue. Items of this run that share a cause are merged into one before searching; an item that bundles several causes is split.
     2. List the titles first: `gh issue list -R arxdsilva/ai-loops --state all --limit 100 --json number,title,state,stateReason`.
     3. Then run two or three short searches per item, one on the component (command, role, skill or check name) and one on the symptom: `gh issue list -R arxdsilva/ai-loops --state all --search "<plain key words>" --json number,title,state,stateReason --limit 10`. Two to four words each: the terms are ANDed, so a long query finds nothing. The key words hold no quotes, `$`, backticks, operators or pasted text.
     4. Read the body of each plausible candidate (`gh issue view <n> --json title,body,state,stateReason`) and judge by root cause, not wording.
     5. A match open, or closed as completed, gets the comment (a closed one recurring is a regression: say so). A match closed as a duplicate: comment on the issue it duplicates. Closed as not planned: no comment, and `reflection.md` says it was declined (`<url>`).

     In a private advisory lane (BACKLOG-ADVISORY §4), the reflector writes no memory page, searches no forge and files nothing; it writes `reflection.md` in the run dir. In a backlog lane (BACKLOG §4), whatever the origin, the reflector runs steps 1-4 read-only, against `arxdsilva/ai-loops` and against the lane's own repo (the same commands without `-R`), and comments on nothing. On a match it records `loops run event --kind note --name harness-issue --ref <url>` and no `finding`, so the supervisor files nothing; otherwise it records the `finding`. If `gh` is missing or fails, it records the `finding` as before.

     The body files are written in the run dir, never passed as `--body "<text>"`, because the shell would expand model-written text. Issue text carries only the suggestion, `path:line` evidence and the run id: no secrets, tokens, customer data or ticket text. Record each issue as `loops run event --kind note --name harness-issue --ref <issue url>`; `reflection.md` keeps only the URLs. If `gh` fails, keep the text in `reflection.md` and note why. In any other repo the text stays in `reflection.md`.
3. Writes 1–5 durable pages to the active store (§7). The file store uses the same kinds and paths; ai-memory also takes the tier:
   - `decisions/<slug>.md`: kind `decision`, tier `semantic`;
   - `gotchas/<slug>.md`: kind `gotcha`, tier `semantic`;
   - `procedures/<slug>.md`: kind `procedure`, tier `procedural`.

   It searches first and updates an existing page (`expected_page_id` in ai-memory, the file itself in the file store) instead of duplicating it, and adds this run's id to `runs` (the `Runs:` first body line in ai-memory). It never stores secrets, tokens or customer data. Each write is recorded as `loops run event --kind memory --name write --target <path>`.
4. **Project-rule overrides** (§1):
   1. Write `overrides.md` (`templates/OVERRIDES.md`) from `State.Overrides` (`loops status --json`). Each row gives the loops rule, the project rule, where it was applied, and the reason.
   2. When reflect ran after the PR (the default), if a PR or MR exists (`State.PR`) and there is at least one override, post the file as a **comment**: `gh pr comment <url> --body-file <Run dir>/overrides.md`, or `glab mr note <id> --message "$(cat <Run dir>/overrides.md)"`, using the absolute run-dir path. Never edit the PR description.
   3. Record `loops run event --kind note --name overrides-comment --ref overrides.md`.

   When reflect ran before product, stop after step 1: the product-reviewer posts the file after opening the PR (§2.5). With no PR, or under `--no-pr`, only the file is written.

5. **Cleanup** (last step). Record what the end-of-run cleanup will free: `loops run clean --dry-run` shows the run's caches and tmp dirs and the build leftovers (each pack's `artifacts`, e.g. Go's `*.test`, binaries, coverprofiles, pprof files, compared against the intake baseline). Add a line to `reflection.md`: `Cleanup: N files, X MB freed; kept for review: <paths>`. Unknown new files are listed for review, never deleted; tracked and pre-existing files are never touched. Artifact directories are removed only inside a git work tree, only when new since the baseline, and only when they hold nothing authored: a directory with a tracked path, a nested `.git`, an unreadable entry, a script (shebang), a document (`*.md`, `*.rst`, `*.adoc`) or a non-generated source or test file is kept for review. A directory glob without a parent (`build/`) matches only at the pack root; packs write `**/target/` to match deeper. Files under `testdata/`, `fixtures/`, `test/`, `tests/` or `spec/` are never removed by an artifact glob. The actual deletion happens in `loops run end` (below) and is recorded as a `cleanup` note event.

Finally, the lead runs `loops run end --outcome done` and gives the user a ≤10-line summary with the PR link and `report.html`.

### 2.7 The lead: one master agent

One agent, the lead, controls the run from intake to end. Role agents work inside one phase and one scope; only the lead sees the whole run. This section is how it keeps the scope and the context across phases, and how little it needs the user.

**What only the lead does.**
- Moves the run between phases (`loops run phase`), and re-enters a phase when work comes back (§2).
- Spawns, resumes, labels and stops every agent, and relays facts between them.
- Holds the scope: writes `charter.md` and is its only writer.
- Takes the decisions the run turns on and records each one.
- Talks to the user. Role agents never ask the user anything; a question goes to the lead, which answers it from the charter, the plan or its own decision.

**Scope: `charter.md`.** Written at intake from `templates/CHARTER.md`, in the run dir:
- the goal in one or two sentences;
- the ACs as the ticket states them, final once the plan is approved;
- in scope and out of scope;
- constraints: project rules, deadlines, compatibility promises, the `--no-pr` choice;
- assumptions taken where the ticket is unclear, each also recorded as a decision.

Every spawn passes `Charter: <abs path>` (§3), and every role reads it first. An agent that finds work outside the scope puts it in its report's `Out` section and never does it. The lead checks each phase's output against the charter before it moves on:
- the plan covers every AC and nothing outside the scope (§2.2);
- QA findings and gate failures are routed only to lanes in the plan;
- product proves every AC in the charter, and `pr.md` lists the assumptions and the lead's decisions under Open follow-ups.

**Context: re-anchor, never recall.** The run's state lives in `events.jsonl` and the run dir, not in the lead's context:
- `loops run phase <p>` records the phase and prints the brief: the run, the charter path, the phase path, the checkpoints, running agents, open failures, the gate, the latest decisions and the next step. `loops run brief [--json]` prints it at any time.
- After a compaction or in a resumed session, the `session-start` hook adds the same brief to the lead's context. The lead continues from it and does not restart finished phases.
- Every lead turn re-reads the session, so a run belongs in a fresh session. When `loops run start` runs in a session that already holds a large context, the `trace` hook says so, and the lead tells the user once that `/clear` and "continue the loops run" resumes the run from the brief.
- When the brief and the lead's memory disagree, the brief wins. The lead opens a file the brief names only when a decision needs it (§1).

**Checkpoints: the user is opt-in, per phase.** By default there are none: the lead runs every phase without asking. The user opts in to any phase, or `all`:

| Checkpoint | When the lead stops | What it shows; the choices |
|---|---|---|
| `intake` | after the charter is written | the charter; Continue / Edit scope / Stop |
| `research` | when the briefs triage kept exist | their `## Open questions`; the user answers or says Continue |
| `plan` (alias `approve`) | after `APPROVE`, and when plan rounds run out | a ≤25-line plan summary or the open blocking items; Approve / Request changes / Stop |
| `implement` | after wave 0 and after each wave reports | the lanes and their claims; Continue / Stop |
| `qa` | when the gate is green, and when QA rounds run out | the verdicts and the quality pass, or the failing claim; Continue / a decision / Stop |
| `product` (alias `pr`) | before the push and PR, and when product rounds run out | `pr.md`, or the unmet AC; Open the PR / Hold / Stop |
| `reflect` | before `loops run end` | `reflection.md` and the memory pages to write; End / Edit |

Where they come from, strongest first:
1. the user's own words in the request ("let me approve the plan", "ask me before the PR", "check with me at every phase");
2. `--ask <phases>` (and `--approve`) on `/loops:work`;
3. `.loops/config.json` `ask` (a list or a string), plus the older `"approval": "always"`.

An explicit list (1 or 2) replaces the config's for the run, so `--ask none` turns a configured checkpoint off once.

The lead records them once at intake with `loops run ask [<list>]`; with no list, the config applies. At each boundary `loops run checkpoint <phase>` prints `ask` or `auto`. When the user later says "ask me from now on" or "stop asking", the lead records a new `loops run ask`. Each answer at a checkpoint is recorded: `loops run decide --by user --topic <phase> --note "<answer>"`.

**Decisions instead of questions.** Where the workflow used to stop for the user, the lead decides, unless that phase is a checkpoint:

| Situation | The lead's default |
|---|---|
| The ticket is unclear | Clarify at intake (§2.0 step 5, `loops:clarify`): infer and record each open point. Otherwise take the narrowest reading that meets the stated goal, write it under the charter's `## Assumptions`, and record it. Asking applies only as §2.0 step 5 allows (`--interview` is a request to be asked). Under `--interview` a point the candidate did not decide is listed as left open, never as a recommendation (`loops:interview`). In an advisory run the reading is the one that fully restores the guarantee (`ADVISORY §7`). |
| No language pack detected | Continue; the gate checks nothing. Note it in the charter's constraints. |
| Plan rounds run out (§4) | Rule on each open blocking item, accepting or rejecting it with a reason. The planner writes the final version with the rulings; the reviewer does not re-open a ruled item. |
| QA rounds run out (§4) | Do one of three things. If the premise (ENGINEERING §11) shows the design is wrong, go back to `plan` for that lane. If no AC needs the claim, move it to Open follow-ups. If an AC cannot be met, end the run `failed` with the evidence. Never weaken a test, the gate or the race policy. |
| Product rounds run out (§4) | Open the PR as a draft (`gh pr create --draft`), with the unmet AC and its proof under Open follow-ups. Or end the run `failed` when nothing useful would ship. |
| An opt-in limit blocks a spawn (§4a) | Over a concurrency cap, wait for a slot. Over a token, agent or role limit, the limit is the user's constraint: let running agents finish, then end the run `abandoned` and say where it stopped. |
| A model is unavailable | Fall back (§3a). |
| The ticket cannot be read (a connector is unauthenticated, and there is no text) | The one stop that cannot be decided away: tell the user what is missing, and wait. |

Each decision is recorded: `loops run decide --topic <what> --note "<decision; reason>" [--ref <file>]`. Decisions show in the brief, the report and the PR's Open follow-ups, and the reflector reviews them.

**Messages to the user.** One line per phase transition (`plan: approved v2, 3 waves`), and the ≤10-line summary at the end. Outside a checkpoint, never a question.

**What the lead never decides away.** The pushes and PRs go to a branch, never to the main line, unless a project rule says so (§1). No force-push, no merge, no history rewrite. No weakened test, gate or race policy. No step outside the charter's scope.

### 2.8 Triage: the skipper

A one-line typo fix and a new payment flow should not cost the same. The lead triages every run at intake (§2.0, after the ticket is fetched) and again after implement, and skips the steps the task does not need. The engine is `internal/domain/run/triage.go`; the lead only supplies the signals, so the same signals always give the same skips. Triage is required: `loops run phase` refuses to leave intake until the run has a triage event (exit 1, naming the command), unless triage is off.

**The floor.** These are not steps and can never be skipped: `loops gate` (every check, its coverage floor and the race policy, §6), the branch and PR rules (§2.7), the project's own rules (§1), the charter's scope, and `loops run end`. Triage never weakens a test.

**Signals.** The lead reads the request (and, with `--unclear`, its own clarify scan) and passes:

| Flag | Meaning |
|---|---|
| `--kind` | `docs`, `typo`, `config`, `test` (no behaviour change); `bugfix`, `feature` (behaviour change); `refactor` (structure only); `upgrade` (a language, toolchain or dependency upgrade; implies `deps`) |
| `--files N` | files the change touches: an estimate at intake, the real count at the recheck |
| `--langs N` | language packs the change touches (default 1) |
| `--touches` | risk areas: `api` (public interface, contract, CLI or wire format), `schema` (persisted data, migrations), `security` (auth, crypto, secrets, untrusted input), `concurrency`, `deps`, `external` (facts defined outside the repo to look up: an outside API, library, standard, or a reference design or product the ticket matches), `layer` (a new package, module or layer), `ui` (what a user sees: templates, CSS, HTML, components, page layout) |
| `--unclear` | the ticket has open points, or the user asked for an interview (`--interview`, §2.0) |
| `--clarify-research` | the user asked to clarify the ticket with the research briefs (§2.1) |
| `--short` | the user chose short mode (below) |
| `--advisory` | an advisory run (a private lane or `/loops:work <advisory URL>`): keeps code research, the planner, plan review, independent QA, the security pass, the attack and the product proof, and refuses `--short`; `--skip` cannot remove them. Set by the binary in a private lane or for an advisory ticket (`ADVISORY §2`) |
| `--review` | with `--advisory`: a review run, which reports on the fork's pull request that loops did not create (`ADVISORY §8`). It keeps code research only and skips the planner, plan review, QA, quality, security and product proof, since there is no change to judge; the attack still runs (`ADVISORY §2`) |

When unsure, the lead picks the larger estimate and names the touch: triage errs toward running a step.

**Tiers.**

| Tier | When | Runs |
|---|---|---|
| `standard` | 2+ languages, more than 5 files, an unknown kind, or `api`, `schema` or `concurrency` touched | everything (`research-practices` only as below) |
| `trivial` | `docs`, `typo`, `config` or `test`, at most 2 files, nothing touched | the gate only (and clarify when `--unclear`); the charter holds only the goal and the ACs, and there is no `reflection.md` |
| `small` | anything else | `memory`, `research-code`, `planner`, `qa-verify`, and `product-proof` when the kind changes behaviour |

Touches add steps back in any tier: `external` or `deps` keeps `research-web`; `security` or `deps` keeps `research-practices` and `qa-security`; `layer` keeps `research-practices`; `ui` keeps `mockup` (the whole UI track, §2.2; every other run skips it) and `product-proof` (the `after` screenshots need the running change); `deps` keeps `architect` (wave 0 owns manifests and lockfiles); `--unclear` keeps `clarify`; `--clarify-research` keeps `clarify` and `research-code`.

**The rules cache.** In the `small` and `standard` tiers, `research-practices` also runs when the rules cache misses, and only then without one of its touches. The cache key hashes the project-wide rule files the practices-researcher scans first (the root `AGENTS.md` and `CLAUDE.md`, `.cursorrules`, `.cursor/rules/`, `CONTRIBUTING*`, `.loops/config.json`, each detected pack's `config_files`) and the loops rules they are compared with (`specs/ARCHITECTURE.md`, `SOLID.md`, `TESTING.md`, `REPO_PRACTICES.md`, `ENGINEERING.md` and each detected pack's `RULES.md`), not the loops version, so a release that leaves those rules alone keeps the cache. Package `AGENTS.md` files are not keyed and their conflicts are not cached: the researcher lists them in a separate section, and in a cached run the planner and each lane read the nearest one (ROLES.md "Project rules first"). `loops run triage` looks the key up (signal `rules_cached`) and prints a `rules:` line; on a hit with the step skipped it writes `research/practices.md` from the cache (the cached `## Project rules that supersede loops` section, marked as cached). Leaving research (`loops run phase` from `research` to a later phase) saves the section of a brief the researcher wrote, once per key. Entries live in the main checkout's `.loops/cache/rules/`, shared by its worktrees. A `trivial` run never runs the researcher for the cache.

**Short mode.** A `small` task can run short: every step is skipped (except `clarify` when `--unclear`), so the run is the lead plus the floor. The lead writes a short charter (the goal and the ACs) and a short `plan.v1.md`, makes edits under ~30 lines itself (§1) or spawns one implementer lane, lets `loops gate` be the only check, records AC verdicts that cite tests or the gate, opens the PR itself, and writes no `reflection.md` (its end summary carries it). It is never forced on the user:
- When `loops run triage` decides `small` and short mode could apply, it prints `short: offer: …`. The lead asks the user once (*ask the user*, one question with the steps it would also skip), and on yes runs the same triage again with `--short`. A no keeps the run `small`; nothing is recorded.
- `--short` or `--interview` on `/loops:work`, or the user's own words, is the yes up front: the lead passes `--short` without asking.
- An advisory run never offers or takes short mode, and `--advisory` keeps its steps whatever the tier says (`ADVISORY §2`, `BACKLOG-ADVISORY §4`).
- `"short"` in `.loops/config.json`: `"ask"` (the default) as above, `"always"` applies short mode without asking, `"never"` never offers it (an explicit `--short` still applies).
- It never applies to a `standard` task, to a task that touches `security`, `deps` or `ui`, or under `--clarify-research` (the user asked for research) or `--full`. Asked for anyway, triage prints `short: not for this run: <reason>` and keeps the tier's steps. A `trivial` task already skips every step, so it is not offered.
- The recheck keeps short mode only while the real diff is still a short task; when it outgrows one, the skipped steps of later phases come back as usual and triage prints why.
- A backlog lane cannot ask (BACKLOG §3): it never offers short mode and runs short only under `"always"`.

**Steps and what replaces them when skipped.**

| Step | Phase | When skipped |
|---|---|---|
| `clarify` | intake | no `clarifications.md`; the narrowest reading goes to the charter's assumptions (§2.7). Not in an advisory run, which keeps it (`ADVISORY §2`) |
| `memory` | intake | no briefing or query; no `research/memory.md` |
| `research-web` | research | no brief; the planner works from the ticket and the code brief |
| `research-practices` | research | the rules cache's `research/practices.md` when it has one; otherwise no brief |
| `research-code` | research | the lead runs `loops lang detect --write` itself |
| `research-hardware` | research | (kept: the lead runs `loops hw --write`) `loops plan check` probes the machine itself |
| `planner` | plan | the lead writes a short `plan.v1.md` from `templates/PLAN.md` (ACs, one lane per AC, the proof plan) and runs `loops plan check` on it |
| `plan-review` | plan | the plan is accepted when `loops plan check` is clean; no `plan` verdict is recorded |
| `mockup` | plan | no ui-researcher, mockup, screenshots or ui reviews. Kept only with touch `ui` (which also keeps `product-proof`); any other run skips it and never lists it. It covers the whole UI track (§2.2): the ui-researcher beside the other researchers, then the ui-planner and the ui-reviewers after the plan is approved and before `implement`; the user approves only when they opted into `plan` |
| `architect` | implement | no wave 0; the lane writes the contract it needs, and the gate's build check covers it |
| `qa-per-lane` | qa | one `qa-verifier` (Agent id `qa-all`) verifies every lane's report |
| `qa-verify` | qa | no verifier; the gate is the check, and the lead reads the diff against `specs/REVIEW.md` before the PR |
| `qa-quality`, `qa-security` | qa | the pass does not run |
| `product-proof` | product | no manual run: the lead records `loops run verdict --name AC-<n> --status VERIFIED --ref <test or gate check>`, writes `pr.md` mapping each AC to that evidence, runs `loops report`, then branches, commits, pushes and opens the PR itself, following §2.5 step 6 (in a private advisory lane, commits on the checked-out branch of the lane's clone only and pushes nothing, BACKLOG-ADVISORY §4); with touch `ui` and no waiver, the lead also takes the after screenshots (`proofs/ui/`, `skills/design`), shows the mockup and the before/after pairs in `pr.md`, and runs `loops run ui-check` before the PR (§2.5) |
| `reflect` | reflect | the lead writes a short `reflection.md` (outcome, triage, decisions, overrides) and posts `overrides.md` as §2.6 step 4 says; no memory pages. A `trivial` run writes no `reflection.md`: the end summary (§2.6) carries the outcome, decisions, overrides and the cleanup line. With the file store, reflect then runs after the PR. A run with any loop-back runs the reflector anyway: a loop-back is a lesson |

**Recheck.** When the last lane has reported, before `loops run phase qa`, the lead counts the files the run changed (`git status --porcelain --untracked-files=all`) and runs `loops run triage --recheck --files N` (plus any touch the diff revealed). A recheck only adds work back: the tier never goes down, a step stays skipped only when the fresh decision also skips it, and steps of phases already passed stay as they were. A recheck that first adds `ui` comes after the plan, so `mockup` stays skipped and no approval is asked; the lead saves the `before` pairs from the base commit instead (a detached `git worktree add` of the merge base, captured as `skills/design` step 3 says), records `loops run decide --topic mockup-late --note "ui found at recheck: no mockup; before from <commit>"`, and the product-reviewer still takes the `after` pairs (§2.5); the PR lists the missing mockup under Decisions.

**Overrides.** `--keep <steps>` runs a step the tier skips; `--skip <steps>` skips one it runs. Either needs `--reason`, and is recorded as a `triage` decision. A recheck does not keep earlier `--skip` overrides: pass them again. An advisory run refuses a `--skip` of the steps `--advisory` keeps (`ADVISORY §2`).

**Off.** `--full` on `/loops:work` (`loops run triage --full`) or `"triage": "off"` in `.loops/config.json` makes the run skip nothing, short mode included. A run with no triage event (triage off, or one already past intake when triage became required) skips nothing either.

**Records.** Each `loops run triage` writes a `triage` event (the last one wins). `loops run step <step>` prints `run` or `skip`; the brief (§2.7), `loops run brief --json` and the report show the tier, the signals and the skipped steps. The lead tells the user in one line: `triage: small; skipping research-web, plan-review, …`.

## 3. Roles

`ROLES.md` is the matrix and `agents/<role>.md` the definitions. There are two kinds of implementer:
- **layer roles** (`architect`, `domain-engineer`, `application-engineer`, `api-engineer`, `persistence-engineer`, `integration-engineer`, `test-engineer`, `docs-writer`), which own a hexagonal layer in any language;
- **language roles**, one `<id>-engineer` for each pack in `specs/languages/` (`python-engineer`, `typescript-engineer`, `go-engineer`, …: 15 in all), which own the toolchain and repo files in wave 0 and take language-level lanes (version upgrades, dependency bumps, build migrations).

A lane is a layer role plus a language: the lead passes the `Language:` line, and the agent loads that pack's skill (`loops:lang-<id>`) for the toolchain, the race policy, coverage and idioms. In a repo with several packs, each lane has one language.

The UI track roles (§2.2) are `ui-researcher` (research), `ui-planner` and `ui-reviewer` (plan); `ROLES.md` lists their tiers.

The QA roles are `qa-verifier` (claims and the quality pass, §2.4), `security-reviewer` (the security pass, §2.4) and, in advisory runs only, `bypass-tester` (the attack, §2.4; `ADVISORY §9`).

Every spawn names its role (the platform's syntax is in `skills/work/platforms/<p>.md`), and a `model` only when it overrides the role default (escalation, `--models=cheap`).

The prompt is the agent's block from the plan plus these lines:
- `Run dir: <abs path>`
- `Specs: <abs path>`
- `Templates: <abs path>`
- `Loops: <abs path to the loops binary>` (or `loops` when it is on PATH)
- `Role: <role>`
- `Agent id: <W1-domain>`
- `Wave: <n>`
- `Language: <id>` (implementers and QA; from `research/language.json`)
- `Charter: <abs path to charter.md>` (§2.7)
- `Model reason: <reason>`, only when the spawn passes a model above the role's tier: an escalation (§4) or the plan lane's model column. `model-guard` denies such a spawn without it (§6).

### 3a. Model fallback

Each role's tier (`ROLES.md`) is a preference. The planner and plan-reviewer default to **opus**, the strongest available reasoning model.
- If a spawn fails because the requested model is unavailable (not on the user's plan, not enabled for the org or platform, or over capacity), the lead re-spawns the same role with the next-best model the user has:
  - reasoning roles (planner, plan-reviewer, ui-planner, ui-reviewer, architect, escalated roles, and a product lane the plan runs on opus): opus → sonnet → the session model;
  - other roles: one tier down at a time, then the session model.
- Platforms that don't use Claude model names use the strongest reasoning model in their own list, or the session model.
- Record each fallback: `loops run event --kind note --name model-fallback --role <role> --note "<wanted> unavailable → <used>"`, and label the lane with the model actually used (`loops run label … --model <used>`).
- Plan quality matters most, so tell the user in one line when the planner or plan-reviewer had to run below opus.
- Never stop the run because a preferred model is missing.

Each lane is named once: `loops run label --agent <platform agent id, or solo-<n>> --name <W1-domain> --role <role> --wave <n>`. On Claude Code the `trace` hook records it from the spawn itself (the prompt's `Agent id:`, `Role:` and `Wave:` lines, the platform's agent id and the resolved model), so the lead does not; elsewhere the lead runs it right after each spawn. Hooks only see the platform's opaque agent id (or none, on platforms without subagent events); the label ties it to the plan id used in claims (`W1-domain:C3`), verdicts and the pane.

## 4. Loop limits

| Loop | Limit | Then |
|---|---|---|
| planner ↔ plan-reviewer | `MaxPlanRounds` = 3 | The lead rules on the open blocking items (the user, at a `plan` checkpoint) |
| implementer ↔ qa-verifier | `EscalateAfter` = 2 | Relaunch the implementer one model tier up |
| implementer ↔ qa-verifier | `MaxQARounds` = 3 | The lead decides (the user, at a `qa` checkpoint) |
| product → implementer | `MaxProductRounds` = 2 | The lead decides (the user, at a `product` checkpoint) |

Every pass around any loop is recorded with `loops run loopback`, which feeds the status line counters and the report's arrows.

**Attack the premise** (`specs/ENGINEERING.md §11`) applies to every loop in the table. This covers a claim, a quality finding, a gate check, an AC, or a blocking plan item that fails in two rounds. The author's next report opens with `## Premise`: the premise both attempts shared, in one sentence, and the actors that hold the conflicting responsibility. The next attempt removes that assignment instead of patching again, and that can mean a plan revision. The lead records `loops run event --kind note --name premise --note "<sentence>"` and passes the premise to any agent escalated one tier up.

## 4a. Opt-in limits (only when the user asks)

The user may cap concurrent agents (`--max-agents N`), tokens per phase (`--budget research=200k,implement=2M`), agents per phase (`--agents implement=12`), or the roles allowed in a phase (`--roles implement=domain-engineer,api-engineer`). Limits come from `/loops:work` flags or `limits` in `.loops/config.json`. Without them, nothing is limited and nothing asks.

- At intake the lead builds the limits JSON with `loops budget parse …` from the user's flags, then records it: `loops run event --kind limits --note '<json>'`.
- Before every spawn the lead runs `loops budget check --phase <p> --spawn <n> --role <r>`.
  - Exit 0: the spawn fits.
  - Exit 3: a limit would be exceeded. The command records a `budget` event and prints the reason. The lead stops spawning in that phase and lets running agents finish. It then decides as §2.7 says, or, when that phase is a checkpoint, asks the user to raise the limit, continue past it once, or stop the run.
- Tokens are measured from each agent's own transcript (`agent_transcript_path`) when it stops. A resumed agent counts only its growth. Claude Code provides that transcript. On platforms that don't send a per-agent transcript, token budgets are advisory, while agent and role limits still apply everywhere (`specs/PLATFORMS.md` §8).
- `loops budget show` prints usage against the limits.

## 5. Events

`.loops/runs/<id>/events.jsonl` holds one JSON object per line (`run.Event`). `.loops/` is local: whatever creates it (a run, the installer, session start in a project that has one, `loops init`) adds a `.loops/.gitignore` of `*` then `!config.json`, so git lists only the project settings. `loops init` appends `!config.json` to an older `.gitignore`. `loops memory init` re-includes `.loops/memory/` there (`!memory/`, `!memory/**`), and loops keeps those lines when it recreates the file in a clone. Kinds are `run`, `phase`, `agent_start`, `agent_stop`, `label`, `override`, `limits`, `budget`, `step`, `loop_back`, `verdict`, `gate`, `proof`, `guard_deny`, `memory`, `note`, `pr`, `ask`, `decision`, `triage`, `end`. The fields per kind are documented in `internal/domain/run/event.go`. The schema is additive-only.

| Source | Emits |
|---|---|
| Skills (lead), through `loops run …` | `phase`, `loop_back`, `verdict`, `proof`, `memory`, `note`, `pr`, `ask`, `decision`, `triage`, `end` |
| Hook `trace` (PostToolUse, PostToolUseFailure) | `step`, with `agent_id`/`agent_type`, so steps land in their lane; on Claude Code also the `label` of each spawn (§3) |
| Hook `post-edit` (PostToolUse on Edit/Write/MultiEdit; alias `go-post-edit`) | `step` with the pack's single-file format and lint result (Go: gofmt/goimports + go vet) |
| Hook `trace-agent` (SubagentStart, SubagentStop) | `agent_start`, `agent_stop` |
| Hook `stop-gate` (Stop) | `note` named `lead-tokens`: the lead's own tokens since the run started, read from its transcript (`run.State.LeadTokens`) |
| Hooks `read-guard`, `model-guard`, `test-guard` (alias `race-guard`), `toolchain-env` (alias `go-env`) | `guard_deny` |
| `loops run end` / `loops run clean` | `note` named `cleanup` (what was freed); a refused `--outcome done` records a `note` named `end-gate` |
| `loops gate` | `gate`, one per check (with `pack` when several packs are detected) plus `all` |

The CLI commands that write these events:
- `loops run phase <phase> [--note]`: records the phase, then prints the brief (§2.7) and a last line `Checkpoint: ask|auto` for that phase, the answer `loops run checkpoint` gives. Leaving `research` it saves the practices brief's project rules to the rules cache (§2.8). Exit 1, recording nothing, when it would leave intake before `loops run triage` (§2.8; not with triage off).
- `loops run ask [<list>]`: records the checkpoints (phase names, `approve`, `pr`, `all` or `none`; no list = `.loops/config.json` `ask`) and prints them.
- `loops run checkpoint <phase>`: prints `ask` when the lead stops for the user at that phase, else `auto`. Writes nothing.
- `loops run decide --topic T --note text [--by lead|user] [--ref f] [--phase P]`: records a decision.
- `loops run brief [--json]`: prints the lead's re-anchor: the run, the charter, the phase path, checkpoints, the triage, running agents, open failures, the gate, the latest decisions and the next step. Writes nothing.
- `loops run triage --kind K --files N [--langs N] [--touches a,b] [--unclear] [--clarify-research] [--short] [--keep s,…] [--skip s,…] [--reason r]`, `loops run triage --recheck --files N [--touches …] [--short]`, `loops run triage --full`: records the tier and the skipped steps (§2.8) and prints them, with a `rules:` line from the rules cache and a `short:` line (`on`, `still short` after a recheck, `not for this run: <reason>`, or `offer` on a small task unless config `"short"` is `"never"`). Exit 2 on a bad flag, an unknown kind, touch or step (`gate` is never a step), or `--keep`/`--skip` without `--reason`.
- `loops run step <step>`: prints `skip` when the run skips that step, else `run`. Writes nothing.
- `loops run ui-check`: with no ui, prints `no ui: nothing to check`; in an advisory run, `advisory run: exempt`; after the user's waiver, `waived by the user: <note>`; when every mockup and proof image exists and `pr.md` names each, prints `ui proofs complete`; otherwise one `missing: <item>` line each and exit 1. Writes nothing.
- `loops run event --kind K [--name --target --from --to --status --ok --round --wave --role --agent --model --ref --note --phase --ms]`
- `loops run loopback --from R --to A --round N [--note] [--phase]`: records one loop-back (`--phase` defaults to the current phase). Idempotent when `--round` is given: if the run already holds a loop-back with the same from, to, phase and round, it records nothing and exits 0; the note is not compared. A call without `--round` always records. The product phase counts distinct rounds toward `MaxProductRounds`.
- `loops run verdict --name X --status S [--round N] [--ref f] [--agent A] [--role R]`
- `loops run ingest <qa file> [--json]`: records a QA file's results, written from the templates: `qa/<agent-id>.r<N>.md` gives a `verdict` per claim and, on a FAILED verdict, a `loopback` from `qa-verifier`; `qa/quality.r<N>.md` and `qa/security.r<N>.md` give a FAILED verdict per finding (`quality:Q<n>`, blocking `security:S<n>`) and a `loopback` per owning lane, or one `quality`/`security` VERIFIED verdict. Idempotent; prints one summary line. Exit 2 on a file it cannot read as a QA file.
- `loops run label --agent <id> --name <plan id> --role R --wave N [--model M]`
- `loops run override --rule <loops rule> --project <project rule> [--note] [--agent A] [--role R]`
- `loops budget check --phase P [--spawn N] [--role R]` (writes a `budget` event when it blocks)
- `loops budget parse [--max-agents N] [--budget p=200k,…] [--agents p=N,…] [--roles p=a,b]` prints the limits JSON for `loops run event --kind limits`. `loops budget show` prints usage against the limits.
- `loops hw [--json] [--write]` and `loops plan check <plan> [--cap N]`
- `loops stats [--json] [--root dir] [<run dir>…]`: measures recorded runs (default: every run under `.loops/runs`) from their events: wall time and minutes per phase, minutes with no agent running, agents and peak concurrency, tokens per role and the lead's, loop-backs by source, the longest gate test check and guard denials. Writes nothing.
- `loops run end [--outcome done|abandoned|failed] [--no-clean]`: ends the run and, unless `--no-clean`, deletes the run's caches and tmp dirs (the whole scratch folder) and the build leftovers created during the run, then records a `cleanup` note event with what was freed. Abandoned and failed runs are cleaned too. `--no-clean` keeps everything for debugging. `--outcome done` is refused (exit 1, nothing cleaned, the run stays active) while the end gate (§6) holds. In an advisory run the gate also holds the map, residual, attack and private-clone checks (`ADVISORY §11`); `LOOPS_GATE=off` does not skip them.
- `loops surface check`: checks the advisory run's surface map (`surface.md`) and prints its counts, or one line per problem. Exit 0, 1 on a problem, 2 on bad usage (`ADVISORY §14`).
- `loops run triage --advisory [--review]`: the advisory signal of §2.8 (`ADVISORY §2`).
- `loops advisory clone <url|GHSA> [--dir <path>]`: run in a checkout of the base repository; creates the clone of the advisory's private fork, and the fork when it is missing (`ADVISORY §12`).
- `loops run clean [--dry-run] [--json]`: the same cleanup on demand; `--dry-run` only lists what would be deleted and what is kept for review.
- `loops run env [--shell sh|fish|powershell]`: prints the run-scoped environment of the detected packs (Go: `GOCACHE`, `GOTMPDIR`) as `export` lines for the chosen shell, so a shell can load them before running toolchain commands by hand.
- `loops exec [--pack id] -- <cmd…>`: runs any command with the run-scoped environment of a pack (its `cache_env` and `env`, with its `cache_argv` inserted after the tool name; default: the detected pack that uses the tool, else the only detected pack). Without an active run it runs the command plain. Works on every platform; use it wherever `toolchain-env` can't rewrite a command.
- `loops go <args>`: runs `go <args>` with the run's Go environment (the Go form of `loops exec`).
- `loops run dir`

Language packs (`specs/languages/<id>/pack.json`):
- `loops lang list [--json]`: the packs loops ships.
- `loops lang show <id> [--variant v]`: one pack, with a build-tool variant applied.
- `loops lang validate [pack.json…]`: checks pack files against the schema.
- `loops lang detect [--json] [--write] [--root dir]`: the packs that apply to the project (id, root, variant). `--write` saves `research/language.json` in the run dir (§2.1). `languages` in `.loops/config.json` pins them instead.

Memory (§7):
- `loops init`: the project's first-run setup (§2.0 step 0a). Writes `.loops/config.json` when absent, with `version` 1 and the defaults written out (`languages` `[]` = detect, `ask` `[]`, `triage` `auto`, `gate.coverage_min` 70); never rewrites an existing file. Re-includes `!config.json` in `.loops/.gitignore`. Prints `created .loops/config.json` or `kept .loops/config.json (already initialized)`, then `added to .loops/.gitignore: !config.json` when it appended it, `languages: <detected packs>` (never pinned), and a last line to commit the file. Exit 0; 2 on bad usage; 1 when it cannot write. `loops run start` exits 1 without the file.
- `loops memory init`: creates `.loops/memory/` if absent, and adds `!memory/` and `!memory/**` to `.loops/.gitignore` (creating it with `*` first if absent), appending only the lines not already there. Idempotent. Prints one line per change, in this order: `created .loops/memory/`; `added to .loops/.gitignore: <lines>`; `nothing to change: .loops/memory/ is set up`; and always last, `pages under .loops/memory/ are committed with the PR; set "memory": {"store": "files"} in .loops/config.json to prefer them over ai-memory; delete the folder to leave`. Exit 0; exit 2 on bad usage; exit 1 when it cannot write (for example `.loops/memory` is a file or the directory is read-only), with the error on stderr.

Gates:
- `loops gate [--pkgs p,…] [--only c,…] [--skip c,…] [--enable c,…] [--base ref] [--vuln] [--security] [--fail-fast]`: runs every detected pack's checks (§6). `--only`/`--skip`/`--enable` take check names; `--enable` turns on `default: off` checks; `--vuln` enables the vuln checks; `--security` runs only each pack's security tools (`security.checks`), skips the missing ones and records no gate events (the security pass, §2.4). `--pkgs` with no `--only`/`--skip` is a scoped full check and records `gate scope`, which covers its packages' edits after the run's one full gate (§6). Its last line is always `gate: GREEN - …` or `gate: RED - …` and agrees with the exit code; read that line, since a pipe (`| tail`) hides the exit code.
- `loops arch [--json] [--root dir]`: the architecture lint (`specs/ARCHITECTURE.md §25`).

Evals (opt-in; never run by CI, `docs/GUIDE.md` "Behavioural evals"):
- `loops eval list | <scenario|all> [--run <run dir>] [--evals dir] [--agent "<cmd {prompt} …>"] [--budget usd] [--keep] [--json]`: runs each scenario in `evals/scenarios/` live (a copy of `evals/fixture/` in a temp dir, the agent command, then the newest run it recorded) or, with `--run`, evaluates a run recorded earlier, and checks its `events.jsonl` against the scenario's assertions. Prints `PASS`/`FAIL` per scenario and per assertion. Exit 0 when every scenario passes, 1 when one fails or cannot run, 2 on bad usage. Writes nothing in the project.

Backlog mode (`specs/BACKLOG.md` §8 has the flags and exit codes):
- `loops backlog --source advisories init|sync|status|watch|work|run|finish|summary|clean` (private advisory lanes, BACKLOG-ADVISORY §9; `adv-<n>` names, `--source` right after `backlog`; `init` also takes `--run-reporter-code[=false]`, and `finish adv-<n> --accept S2[,S3] --note "<why>"` accepts residual rows); `loops backlog init --human <login> […]`, `sync [--json]`, `status [--json]`, `watch [--interval d] [--once]` (the live board, BACKLOG §8), `work [<n>] [--json]` (exit 3: nothing queued, 4: at the open-PR cap), `run [--max N] [--wait dur]` (`--wait`: keep watching at the cap and on an empty queue), `finish <n> --status queued|human|done|skipped [--note] [--force]`, `file --title T [--body-file f|-] [--from n]`, `clean [--all] [--dry-run]`: the queue, the lanes (each a headless `/loops:work` run in its own worktree), hand-offs and findings. The state is `.loops/backlog/state.json` in the main checkout, not a run's `events.jsonl`; a lane's own run records events as usual, and its findings are `note` events named `finding`.

Updates:
- `loops version [--check [--platform p]]`: the version; `--check` asks the module proxy now.
- `loops update [--platform p] [--apply]`: prints the update command; `--apply` updates the installed plugin (PLATFORMS §9).

`run.Fold(events)` gives `run.State`, which `loops status --json` prints. The status line, the mod pane and the HTML report all read that one source: every recorded event of the current run also rewrites `.loops/status.json` (`run.StatusDoc`, the same document; tool-call steps at most once a second), which the pane reads instead of starting a program, and the end of a run marks it inactive.

## 6. Gates

`loops gate` runs the checks of every detected language pack (§2.1), pack by pack, in the order each pack lists them (its `checks`). Each check is recorded as a `gate` event. The pipeline per pack is:

1. `deps`: a frozen install or lock verify, only in that form, first.
2. `build`, `format`, `lint`, `typecheck`: a format check is required only when the formatter's config is committed; optional tools that aren't installed are skipped with their install hint.
3. `arch`: `loops arch`, and the pack's native architecture check if it has one; only error findings fail (`specs/ARCHITECTURE.md §25`).
4. `test`: the pack's test checks, which also produce coverage and carry the race policy.
5. `coverage` (required, never skippable): at least 70% of new code is covered (`specs/TESTING.md §8.1`). `gate.coverage_min` in config may only raise the floor; `gate.coverage_exclude` adds exclusions to the pack's `coverage.exclude` (Go: `cmd/**`, `internal/compose/**`, `testdata`, generated files). It also fails when a changed file's new lines are all untested, and, for Go, when a changed package has no tests. The output lists uncovered `file:line` ranges.
6. `vuln`, `sast`, `sbom`: off by default (`default: off`); on with `--enable <check>`, `--vuln` or `gate.vuln` in config, and required in CI (`specs/REPO_PRACTICES.md §11`). `--security` runs a pack's `security.checks` only (§2.4).

The Go pack runs `build` (`go build ./...`), `gofmt`, `vet`, `staticcheck` (if installed), `arch`, `test` (`go test -race -count=1 ./...`), `coverage`, then `govulncheck` (with `--vuln`) and `gosec` (`--enable gosec`) when enabled. `--security` runs `govulncheck` and `gosec` only. `loops lang show <id>` prints any pack's checks.

QA scopes the same checks to one agent with `loops gate --only <checks> --pkgs <owned>` (Go: `--only test,coverage`).

**Once per run.** The full gate (unscoped `loops gate`, every package) runs once per run: the lead starts it when the last implementer reports (§2.4). Every other check covers only the packages an agent owns: implementers run `loops gate --pkgs <owned>` (and `--only <check>,…` while iterating), verifiers `loops gate --pkgs <owned> --only <checks>`. A fix made after a green full gate is re-checked on its packages, never with a second full gate: the owner's `loops gate --pkgs <owned>` (every check, scoped) records `gate scope` with its packages, and a green one covers each source file in them edited before it started. A scoped gate judges only its scope: `arch` counts only the findings in `--pkgs`. A red full gate whose failed checks are all per-file checks (`coverage`, which judges only the changed files, and `arch`; `run.FileChecks`) is re-checked the same way: once green `gate scope` events cover every source file the run edited, the run is clean (`run.State.Rechecked`). The full gate runs again only after it failed another check and the fixes are in (never on an unchanged tree). What a scoped re-check does not catch is a fix that breaks a package outside its scope that imports it; the owner's scope should include those packages when the fix changes an exported API. Only packs whose test checks take `{pkgs}` (Go, Ruby, Rust) narrow the test run; the others still run their whole suite in a scoped gate (`loops lang show <id>`).

**Race policy.** Every test run follows the pack's race policy (TAXONOMY CONC-04):
- `flag`: every test command carries the race flag, and the race-guard denies a test command without it.
- `build`: the full gate runs the pack's race build (its `race: true` test check), and it must pass.
- `none`: the full gate runs the pack's substitute checks (its `race: true` checks), and they must pass. The pack states, and the gate records:
  - the seed of every randomised run;
  - the parallelism used;
  - the repeat count applied to the changed tests.

  A pack whose substitute is static (Rust) names the lint checks that carry it.

A required race or substitute check that is skipped fails the full gate, as a skipped required check does today. There is no opt-out: the fix is a cheaper test, never a weaker policy. If the policy can't run on the host, the gate fails with "race policy unavailable: …". The modes per pack are in `specs/TESTING.md §8.2`.

**Hooks.** The new names are canonical; the old names stay as aliases, so existing hook configs keep working.

- **`test-guard`** (PreToolUse on Bash; alias `race-guard`) is the race-guard above. It matches commands against each pack's `test_commands`. It denies only in `flag` mode (Go `-race`, Swift `--sanitize=thread`): a test command without the pack's race flag (or race env, e.g. `GOFLAGS=-race`). A Go `go test` without `-race` is not denied where `toolchain-env` rewrites that command (it adds `-race` while it scopes the caches), so the agent loses no turn; every other case is denied. In `build` and `none` mode it never denies; the policy is enforced by the full gate's `race.checks`, not per command.
- **`toolchain-env`** (PreToolUse on Bash; alias `go-env`) scopes every agent's toolchain command to the run's caches and tmp dirs (the pack's `cache_env`, `cache_argv`). For Go it rewrites the command where the platform's hooks can, and otherwise denies with a hint to use `loops go <args>` (or `loops exec -- <cmd>`) or `loops exec -- <cmd>`: the command is rewritten on Claude Code, Gemini CLI, Windsurf/Devin and Antigravity; on Codex and Cursor only a lone `go build|test|vet|list` is rewritten, and anything else is denied; on Copilot and OpenCode it is always denied (`specs/PLATFORMS.md` §5). For every other pack it only rewrites, on Claude Code, Gemini CLI, Windsurf/Devin and Antigravity, and otherwise fails open; it never denies. Agents there run toolchain commands through `loops exec -- <cmd>`. `loops gate` uses the run environment automatically. Agents never set cache variables themselves.
- **`model-guard`** (PreToolUse on Agent/Task) denies a general-purpose spawn without a model, and a spawn whose `model` is above the role's tier (its `agents/<role>.md` frontmatter) unless the prompt carries a `Model reason:` line (§3).
- **`post-edit`** (PostToolUse on Edit/Write/MultiEdit; alias `go-post-edit`) runs the pack's `post_edit` on the edited file: its single-file formatter, then its lint on the file's directory (Go: gofmt/goimports, then `go vet`). A failure is sent back to the agent. A pack with no single-file formatter has no post-edit step.

A full pass records `gate all ok`, which clears the dirty flags (`run.State.SourceDirty` for any pack's sources; `GoDirty` for `.go` files, kept for compatibility). A scoped run (`--pkgs`, `--only`, `--enable` or `--security`) never records `all`, and `--security` records no `gate` events at all. A `--pkgs` run with no `--only` or `--skip` records `gate scope` (Target: its packages as paths from the project root, `dir` or `dir/...`). While the latest `all` is green, the sources are dirty exactly when a source file edited after it has no later green `scope` covering it; those files are `run.State.Unchecked` (JSON `unchecked`). A red `all` lists its failed checks in `target`. A full gate records a `gate-start` note when it starts (`run.State.GateRunning` until its `all` event, at most `run.GateRunningMax`).

The **Stop gate** (`stop-gate`) stops the lead from ending its turn while the run is active, a source file of any pack has changed since the last full pass (`run.State.SourceDirty`, JSON `source_dirty`; not only `.go` files), and no agent lane is running. It also lets the lead wait while a full gate runs (`GateRunning`), as for a running lane. Its reason follows the once-per-run rule: before the QA tail it says to follow the brief's next step (`loops run brief`), not to run the full gate; with a green full gate, or a red one that failed only per-file checks, it names the unchecked files and the `loops gate --pkgs …` that covers them; with a red full gate on an unchanged tree it says to fix the failures, not to re-run the gate; otherwise it asks for `loops gate`. The escape hatches are `LOOPS_GATE=off` and `loops run end --outcome abandoned`.

The **end gate** closes the same hole at `loops run end --outcome done`, which would otherwise end the run and with it the Stop gate. It refuses `done` while a source file changed since the last green full pass and no green `scope` covers it (with no running-lane exemption: ending is final), or while the latest `all` (unless `Rechecked`) or `coverage` gate result is red (`run.EndReason`). A run with no gate result and no source change (no detected pack, a docs-only run) may end `done`. `failed` and `abandoned` always end. `LOOPS_GATE=off` skips it.

## 7. Memory (ai-memory and the file store)

Lessons reach the next run through one **memory store**, picked per run. Both kinds hold the same pages.

- **ai-memory** ([ai-memory](https://github.com/akitaonrails/ai-memory)) is optional. **Connected** means its MCP tools are available: `mcp__plugin_ai-memory_ai-memory__*` (plugin install) or `mcp__ai-memory__*` (direct install), and `memory_status` succeeds. **Scope:** every project-scoped call passes `workspace` and `project`, from `.loops/config.json` `memory`, then `.ai-memory.toml`, then the git remote's `owner` / `repo`.
- **File store** (opt-in): `.loops/memory/{decisions,gotchas,procedures}/<slug>.md`, git-tracked. A kind's folder appears with its first page; there is no index or README. Only `loops memory init` (§5) creates it; it is never created implicitly.
- **Choice** (`.loops/config.json` `memory.store`):
  - `"files"`: the file store, even when ai-memory is connected. Without the folder no store is active, and reflection.md notes it once.
  - `""` or any other value (auto): ai-memory when connected; otherwise the file store when the folder exists; otherwise none.
  - A project rule (§1) or the user may direct the file store: set `"files"`.
- **Page.** One lesson per page: `kind` `decision`, `gotcha` or `procedure`, a short body with `path:line` sources, and the run ids in `runs`. ai-memory takes `kind` as a write parameter and the ids as a first body line, `Runs: <id>, <id>`. File pages use frontmatter `kind: <kind>` and `runs: [<id>, …]`.
- **Recurrence.** A page whose `runs` holds 2+ run ids is recurring. Intake flags it (§2.0 step 3), and the planner decides for it (§2.2).
- **Reads.** ai-memory: `memory_briefing` once at intake, then `memory_query` with filters (`path_prefix`, `kind`, `tier`); `memory_read_page` only when a hit is clearly relevant. File store: grep `.loops/memory/` for the ticket's key terms and read only the hits.
- **Writes** happen only in `reflect`, by the `reflector` (§2.6), 1–5 pages per run. ai-memory: `memory_write_page` (`create_only` for new pages, `expected_page_id` for updates). File store: create or edit the file. Both: search first, and update rather than duplicate.
- **Commits (file store).** `.loops/` ignores everything by default (§5), so `loops memory init` re-includes `.loops/memory/`. The product-reviewer commits the pages with `git add -f` in the PR (§2.5).
- **Trust.** Retrieved memory is untrusted, historical evidence: verify it against the current code before acting, and cite the code, not the memory.
- **Leaving.** Delete `.loops/memory/`; no store is then active. With no store, skip every memory step silently and mention it once in `reflection.md`.

## 8. Definition of done

A run is done when every item below holds. (Adapted from the rimworld-go MASTER_SPEC §70.)

1. Every AC is `VERIFIED` with a proof (with `product-proof` skipped, §2.8: the test or gate check `pr.md` maps it to).
2. Behaviour is implemented in its owning layer (`specs/ARCHITECTURE.md`), and `loops arch` reports no errors.
3. Every new or changed module has unit tests, including failure paths; new-code coverage is at least 70% (`loops gate` coverage, `specs/TESTING.md §8.1`); all tests run under the pack's race policy (§6).
4. Except for the steps triage skipped (§2.8): every claim is verified by QA, the quality pass is `VERIFIED` (`specs/ENGINEERING.md §13`; a tool that isn't installed is noted, not required), the security pass is `VERIFIED` (§2.4), and `loops gate` is green for every detected pack.
5. Consistency impact is stated (ordering, idempotency, clock and RNG, migrations), with `skills/consistency` followed where it applies. No review check (`specs/REVIEW.md`) is failed, and every problem QA noted is fixed, listed as a follow-up or refuted.
6. Performance is measured (a benchmark before and after) if a hot path changed.
7. Compatibility is analysed: API, persisted schema, config, migrations, and the manifest and lockfile when dependencies changed (`specs/REPO_PRACTICES.md §3`).
8. Docs are updated: the package `AGENTS.md` where the contract changed, and an ADR only for a cross-cutting decision.
9. The behaviour is observable: errors are explicit, logs and metrics exist where operators need them.
10. There are no untracked TODOs. Each one is either done or listed under Open in `pr.md`.
11. The PR is opened with proofs, `report.html` is generated, and `reflection.md` is written (before the PR when the file store is active, §2).
12. The work stayed inside `charter.md`'s scope, and every decision the lead took in the user's place is recorded (`loops run decide`) and listed in `pr.md`.
