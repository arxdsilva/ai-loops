# loops guide

The reference behind the [readme](../README.md): installing on every platform, updating, what you see during a run, languages, parallelism, limits, guardrails and the repo layout. The workflow itself is specified in [specs/WORKFLOW.md](../specs/WORKFLOW.md).

## Contents
- [Install](#install)
- [Updating](#updating)
- [What you see while it runs](#what-you-see-while-it-runs)
- [Languages](#languages)
- [Parallelism & hardware](#parallelism--hardware)
- [Optional limits](#optional-limits)
- [Skipping steps on simple tasks](#skipping-steps-on-simple-tasks)
- [Checkpoints and decisions](#checkpoints-and-decisions)
- [Interview mode](#interview-mode)
- [Project rules win](#project-rules-win)
- [Guardrails (hooks)](#guardrails-hooks)
- [Behavioural evals](#behavioural-evals)
- [Under the hood](#under-the-hood)
- [Layout](#layout)

## Install

Nothing to install up front. On first use the plugin downloads the prebuilt `loops` binary for your OS (macOS, Linux and Windows, on amd64 and arm64) from the GitHub release and verifies its checksum. Go is needed only for building from source.

You'll also want:
- **`gh`** or **`glab`** for tickets and PRs/MRs.
- Your project's language toolchain. The optional tools a pack names (for Go `staticcheck`, `govulncheck`) are skipped with an install hint when missing.
- Optional: [ai-memory](https://github.com/akitaonrails/ai-memory) or the opt-in `.loops/memory/` folder (`loops memory init`, see [Lessons across runs](#lessons-across-runs)), Jira or Linear MCP connectors.

Platforms marked *installer* take one line in your project:

```sh
curl -fsSL https://raw.githubusercontent.com/arxdsilva/ai-loops/main/install.sh | sh -s -- --target <platform>
```

That installs `loops` into `~/.local/bin` and places the platform's files. With Node 18+ you can use npm instead, for any platform:

```sh
npx ai-loops                         # Claude Code: claude plugin marketplace add/update + plugin install/update
npx ai-loops --target <platform>     # copilot, codex, cursor, gemini, opencode, amp, windsurf, cline, antigravity
```

Rerun `npx ai-loops` to upgrade: for Claude Code it refreshes the marketplace and updates the installed plugin (restart Claude Code to load it). `npx ai-loops` downloads the release binary matching its own version and checks it against `checksums.txt`, like `install.sh`; `--scope`, `--force` and `--bin-dir` work the same. `npx ai-loops bin [--bin-dir dir]` installs only the binary (the Claude plugin-directory package needs it, since it downloads nothing). Any other arguments run that `loops` command (`npx ai-loops report`). Tiers: A resumable subagents, B subagents without resume, C generic subagents, D solo mode ([specs/PLATFORMS.md](../specs/PLATFORMS.md) §4).

### Claude Code (tier A)
```sh
/plugin marketplace add arxdsilva/ai-loops
/plugin install loops@ai-loops
```

### GitHub Copilot (tier B)
```sh
copilot plugin install arxdsilva/ai-loops
```
Or in VS Code run *Chat: Install Plugin from Source*. Copilot reads the Claude layout directly.

### Codex (tier B)
```sh
codex plugin marketplace add arxdsilva/ai-loops
# install `loops` from the ChatGPT/Codex desktop app (no CLI install command), then in your project:
curl -fsSL https://raw.githubusercontent.com/arxdsilva/ai-loops/main/install.sh | sh -s -- --target codex   # role agents into .codex/agents/
```
Commands are `$work`, `$init`. Trust the plugin hooks with `/hooks`.

### Cursor (tier A)
Import `arxdsilva/ai-loops` from the Cursor (team) marketplace; the package is `platforms/cursor`. For local development copy it to `~/.cursor/plugins/local/loops`.

### Gemini CLI (tier B)
```sh
git clone https://github.com/arxdsilva/ai-loops
gemini extensions install ./ai-loops/platforms/gemini   # or `gemini extensions link` for development
```
Gemini cannot install a repository subdirectory directly. Commands are `/loops:work` and friends.

### OpenCode (tier B, installer)
```sh
curl -fsSL https://raw.githubusercontent.com/arxdsilva/ai-loops/main/install.sh | sh -s -- --target opencode
```

### Amp (tier C, installer)
```sh
curl -fsSL https://raw.githubusercontent.com/arxdsilva/ai-loops/main/install.sh | sh -s -- --target amp
```

### Windsurf / Devin (tier D, installer)
```sh
curl -fsSL https://raw.githubusercontent.com/arxdsilva/ai-loops/main/install.sh | sh -s -- --target windsurf
```

### Cline (tier D, installer)
```sh
curl -fsSL https://raw.githubusercontent.com/arxdsilva/ai-loops/main/install.sh | sh -s -- --target cline
```

### Google Antigravity (tier A)
Covers the Google Antigravity IDE app and CLI (`agy`):

```sh
git clone https://github.com/arxdsilva/ai-loops
agy plugin install ./ai-loops/platforms/antigravity
# or install into workspace / user customization dirs:
npx ai-loops --target antigravity
curl -fsSL https://raw.githubusercontent.com/arxdsilva/ai-loops/main/install.sh | sh -s -- --target antigravity
```

Project scope (default, or `loops install --target antigravity --scope project`) places `.agents/skills/`, `.agents/agents/`, `.agents/rules/`, `.agents/hooks.json`, and `.loops/plugin/`; user scope (`--scope user`) places `~/.gemini/config/skills/`, `~/.gemini/config/agents/`, `~/.gemini/config/rules/`, `~/.gemini/config/hooks.json`, and `~/.local/share/loops/plugin/`. Rules come from `rules/AGENTS.md` (and `AGENTS.md` / `GEMINI.md`). Run `/skills reload` after installing or updating; in `agy`, skills also run as `/work`, `/init`, `/status`, `/report`. Custom subagents (`agents/<role>.md`, spawned with `invoke_subagent`) emit explicit role `tools:` allowlists and wake and resume when idle via `send_message`, with `PreToolUse` `write-guard` scoping read-only roles' writes to the active run dir (plus `.loops/memory/` for `reflector`).

### Capability matrix (condensed)

Full table and notes: [specs/PLATFORMS.md](../specs/PLATFORMS.md) §2. Per-platform run mechanics: [`skills/work/platforms/<platform>.md`](../skills/work/platforms/).

| | Claude | Copilot | Codex | Cursor | Gemini | OpenCode | Amp | Windsurf | Cline | Antigravity |
|---|---|---|---|---|---|---|---|---|---|---|
| Role subagents | yes | yes | yes | yes | yes | yes | generic | solo | solo | yes |
| Resume same agent | yes | no | no | yes | no | no | partial | no | no | yes |
| Tool deny / post-edit hooks | yes | yes | yes | yes | yes | shim | no | yes | no | yes |
| Subagent lanes | yes | yes | yes | yes | labels | labels | labels | labels | labels | labels |
| Stop gate | yes | yes | yes | yes | yes | no | no | maybe | no | yes |
| Status line / pane | yes | no | no | no | no | no | no | no | no | no |
| `loops watch` / `loops report` | yes | yes | yes | yes | yes | yes | yes | yes | yes | yes |

Use `loops watch` in a side terminal for the live view on any platform.

Then, in your repo (Claude Code shown; other platforms use their own command syntax):

```sh
/loops:init      # .loops/config.json, AGENTS.md rules, dependency check
/loops:status    # optional: install the live status line
/loops:work #42  # or a GitLab URL, a Jira or Linear key, or plain text
```

Every project runs `loops init` once (`/loops:init` does, and so does `/loops:work` when the file is missing; `loops run start` refuses without it). It writes a minimal `.loops/config.json` with the defaults spelled out (`version`, `languages`, `ask`, `triage`, `gate.coverage_min`) and keeps an existing one. The file is the project's loops settings, so commit it and review changes to it like code: `.loops/.gitignore` keeps run data out of git but re-includes `config.json`, and the first `/loops:work` PR commits it if you have not.


## Updating

When a newer release exists, the session context carries one line: `loops vX is available - update with: <command>`. The check asks the Go module proxy for `@latest`, runs at most once per 24h, and announces each version once.

- Opt out with `LOOPS_NO_UPDATE_CHECK=1` or `"update_check": false` in `.loops/config.json`. It is also skipped when `CI=true`.
- `loops version --check` checks on demand; `loops update [--platform p]` prints the command for your platform.
- `loops update --apply [--platform p]` checks now and, on Claude Code and Copilot CLI, updates the installed plugin with the platform's own commands (no shell, 60s budget, one `loops update:` line, always exit 0). `/loops:work` calls it first and tells you to reload (`/reload-plugins` or `/restart`, or start a new session); the same version is not retried within 24h. The opt-outs above also stop it, as do a git checkout and a `-dev` build. Details: `specs/PLATFORMS.md` §9.
- Releases are produced automatically: each push to main bumps the version from its conventional commits (`loops release`), regenerates the packages and tags `vX.Y.Z`.

| Platform | Update command |
|---|---|
| Claude Code | `claude plugin marketplace update ai-loops && claude plugin update loops@ai-loops` (in-app: `/plugin marketplace update ai-loops`, then `/plugin update loops@ai-loops`) |
| Copilot | `copilot plugin marketplace update ai-loops && copilot plugin update loops` |
| Codex | `codex plugin marketplace upgrade && curl -fsSL https://raw.githubusercontent.com/arxdsilva/ai-loops/main/install.sh \| sh -s -- --target codex --force` (then update the plugin in the desktop app) |
| Cursor | Dashboard > Plugins & MCPs > marketplace > Refresh; start a new agent |
| Gemini CLI | `git -C ai-loops pull && gemini extensions update loops` |
| OpenCode / Amp / Windsurf / Cline | `curl -fsSL https://raw.githubusercontent.com/arxdsilva/ai-loops/main/install.sh \| sh -s -- --target <platform> --force` |
| Antigravity | `agy plugin install ./ai-loops/platforms/antigravity` (native plugin) or `npx ai-loops --target antigravity --force` (installer) |

## What you see while it runs

- **Status line.** For example: `▶ #42 add-orders · Implement W1 · 4/5 lanes · QA 2✓ 1↺ · plan r2 · gates build✓ vet✓ · 87 steps · 12m`.
- **Live pane.** Shown beside the chat in VS Code and in the terminal; it opens by itself when a run starts, and `/loops-pane` opens it any time. It lists the phase strip with loop counters, one lane per role agent with its QA state, the latest steps, and the gates. A backlog has a second pane, which opens by itself when a lane starts (`/loops-backlog` opens it any time). It shows one row per running lane (its issue, attempt, phase strip, agents, steps, gates and ACs, and its last step or how long it has been quiet), the next queued issues and the latest PRs and hand-offs. `loops backlog watch` draws the same board in a terminal.
- **HTML report.** `loops report` writes `.loops/runs/<id>/report.html`, which works offline. It holds:
  - the phase timeline;
  - the role and QA lanes, with arrows for each loop-back;
  - every tool call;
  - gate results;
  - the matrix from acceptance criteria to proofs;
  - the PR and the reflection.

- **Runs leave no trace.** Agents build with run-scoped build caches and tmp dirs (per language pack) that are deleted at the end, along with any binaries or test artifacts they left behind; download caches stay shared and your global caches are untouched.

Everything is recorded in `.loops/runs/<id>/events.jsonl`, written by the skills (`loops run …`) and by the plugin's hooks. Build caches never enter the project: each run's caches and tmp dirs live in a private folder under your temp directory (`$TMPDIR/loops-<uid>/`), deleted by `loops run end`. Go's build cache is the exception that is kept: every run shares `$TMPDIR/loops-<uid>/shared/go-cache`, so the next run's first build and race-test compile start warm (go trims it itself; delete the folder to reset it). Git never sees `.loops/`: loops writes a `.loops/.gitignore` of `*` when it creates the folder, so run data, caches and settings stay local (share the settings with `git add -f .loops/config.json`). `loops run dir` prints a run's folder and `loops report` opens it as one HTML page. `loops stats` measures every recorded run at once: wall time and minutes per phase, minutes with no agent running, agents and peak concurrency, tokens per role and the lead's, loop-backs by source, the longest gate test and guard denials (`--json` for scripts).

## Languages

Each language is a pack (`specs/languages/<id>/pack.json`) with its gate checks, race policy, coverage format, run-scoped caches and architecture rules, plus a `lang-<id>` skill and an `<id>-engineer` role. `loops lang detect` finds the packs that apply to your repo (several can, e.g. a Go service with a TypeScript front end); `"languages"` in `.loops/config.json` pins them. A pack's optional `security` field names its vulnerability and SAST checks for `loops gate --security`; `loops lang show <id>` prints the pack, including that field. The Go rule book is [specs/languages/go/RULES.md](../specs/languages/go/RULES.md).

| id | Race policy | Coverage format |
|---|---|---|
| python | substitute: random order, xdist, dev mode | cobertura |
| typescript | substitute: shuffle, concurrent, repeats | lcov |
| java | substitute: JUnit parallel + random order, two seeds | jacoco |
| cpp | race build: TSan preset | lcov |
| csharp | substitute: parallel collections, repeats, analyzers | cobertura |
| php | substitute: random order, two seeds, paratest | cobertura |
| go | flag: `-race` | gocover |
| ruby | substitute: random order, parallel_tests, repeats | lcov |
| swift | flag: `--sanitize=thread` | lcov |
| kotlin | substitute: JUnit parallel + random order | jacoco |
| rust | substitute (static): `unsafe_code=forbid`, clippy | lcov |
| scala | substitute: parallel suites, 3 runs | cobertura |
| elixir | substitute: async, repeat until failure | lcov |
| erlang | substitute: two scheduler variants, repeats | cobertura |
| clojure | substitute: 3 seeded runs | lcov |

New-code coverage is computed by loops itself from these four formats ([specs/TESTING.md](../specs/TESTING.md) §8). Your project's own tool configs win over the pack defaults.

Every pack was verified end to end with the real `loops` binary in the language's official Docker image. Each run covered detection, a green gate, new tested code passing, new untested code failing coverage, layer violations reported, the race policy, and cleanup. The per-language results, and the sourced research behind the rules, are in [research/languages/](../research/languages/README.md).

## Parallelism & hardware

Waves are sized to an effective cap: the smallest of `parallel.max_agents` in `.loops/config.json` (default **100**), what `loops hw` recommends for this machine (CPU, RAM, load; the lead runs it in the research phase), and any opt-in limit. The same role can run as several agents when their file scopes are disjoint, and a wave over the cap is split into sub-waves. `loops plan check` rejects plans that break the cap or overlap. Tune it with `parallel`: `{"max_agents": 100, "agent_ram_gib": 1, "cpu_slots_per_core": 4, "max_test_runs": 0}`.

## Optional limits

Off by default: nothing is limited and nothing asks. Opt in per run with `/loops:work` flags, or persistently with `limits` in `.loops/config.json`:

```
--max-agents 12   --budget research=200k,implement=2M   --agents implement=12   --roles implement=domain-engineer,api-engineer
```

Before each spawn the lead runs `loops budget check`. If a limit would be exceeded, the lead stops spawning: over a concurrency cap it waits for a slot, otherwise it ends the run where it stopped, since the limit is yours. With a checkpoint on that phase it asks you instead: raise it, continue once, or stop. `loops budget show` prints usage. Token budgets are measured on Claude Code, Codex and Copilot, and advisory elsewhere.

## Skipping steps on simple tasks

A typo fix shouldn't cost as much as a new feature. At intake the lead triages the request: it names the kind of change (`docs`, `typo`, `config`, `test`, `bugfix`, `feature`, `refactor`, `upgrade`), estimates how many files it touches, and flags any risk areas (`api`, `schema`, `security`, `concurrency`, `deps`, `external`, `layer`). `loops run triage` then picks a tier deterministically:

- **trivial** (docs, typo, config or tests in at most 2 files, no risk area): only `loops gate` runs.
- **small** (up to 5 files, one language, no `api`, `schema` or `concurrency`): code research, the planner and one verifier run, plus the manual product proof when behaviour changes.
- **standard**: everything, except the practices-researcher when its project-rules section is cached (below).

On a **small** task the lead offers **short mode** once: it skips every step, so the lead writes a short plan, makes the change (or spawns one implementer), runs `loops gate` and opens the PR, with no researchers, planner, verifier, manual proof or reflector. Say yes, pass `--short` to skip the question, or set `"short": "always"` (or `"never"`) in `.loops/config.json`. It is not offered for tasks that touch `security` or `deps`, and if the real diff turns out bigger, the recheck brings the later checks back.

Each risk area brings back the checks that guard it (`security` keeps the security pass, `deps` keeps web research and wave 0, `external` keeps web research for anything defined outside the repo, `layer` keeps the practices-researcher). The practices-researcher's list of project rules that override loops is cached per project: a run whose rule files are unchanged reuses it instead of spawning the agent. Pass `--clarify` to have the lead clarify the ticket again with the research briefs and ask you what they leave open before planning. After implement the lead rechecks against the real diff, and a bigger change turns the skipped checks back on. `loops gate` is never skipped. Turn it off for one run with `--full`, or for the project with `"triage": "off"` in `.loops/config.json`. The full table is in [WORKFLOW §2.8](../specs/WORKFLOW.md).

## Checkpoints and decisions

The main session is the run's master agent (the lead). It runs every phase from the ticket to the pull request, keeps the scope in `charter.md`, and decides where a workflow would otherwise stop and ask: a plan that won't converge, a claim that keeps failing, the push and PR. Every decision is recorded (`loops run decide`) and listed in the brief, the HTML report and the PR. It re-anchors on the run's recorded state (`loops run brief`) at each phase and after a context compaction.

You are asked only at the phases you opt into: `--ask plan,pr` (or `all`), `"ask"` in `.loops/config.json`, or say "let me approve the plan" in the request. The full table of defaults is in [WORKFLOW §2.7](../specs/WORKFLOW.md).

Unclear tickets go through the `clarify` skill at intake, which records each inference rather than guessing silently. With `--ask intake` (or `"ask": ["intake"]` in `.loops/config.json`) those open points are put to you before research starts.

## Interview mode

For a technical interview where the candidate may use AI tools. Each side has its own command.

### For the candidate: `/loops:interview <task>`

It works the task end to end, and takes the same flags as `/loops:work` (`/loops:work <task> --interview` is the same run). It first reads the code the task touches and asks at most two short rounds of questions, up to four each. The questions are concrete situations (a retry, two requests at once, a failure halfway), and the second round goes deeper on the answers to the first.

The candidate makes the choices. loops shows neutral options with no recommendation, then builds what was decided, even when it would have chosen differently. Each decision becomes a tested acceptance criterion. Points the candidate did not decide are listed as left open, with what the code does there. The run is short where the task allows it, and the gate still runs in full.

### For the interviewer: `/loops:interviewer`

It builds nothing, starts no run and posts nothing.

- **Prepare**: `/loops:interviewer <task>` reads the task and its code and writes a guide: the situations to raise, follow-ups for each likely answer, what strong and weak reasoning sounds like, and a nudge for a candidate who is stuck. Say how long the interview is and it fits the questions to the time (60 minutes otherwise).
- **Review**: `/loops:interviewer <PR or branch>` compares the candidate's work with the guide: what they decided, what they left open, whether the code does what they decided, and what to ask next. It reads the code without running it, and gives no score or hire verdict.

The guide is saved in `.loops/interviews/`, which git ignores. It holds the answers to listen for, so do not share that checkout with the candidate.

## Lessons across runs

At the end of a run the reflector saves 1-5 lessons to the active memory store. Which store is used, and when, is in WORKFLOW §7.

- **ai-memory** or **`.loops/memory/`** (the file store, created by `loops memory init`). The file pages are committed with the PR.

Delete `.loops/memory/` to leave the file store.

## Project rules win

Your repository's own rules (AGENTS.md, CLAUDE.md, `.cursor/rules`, CONTRIBUTING, linter configs, existing layout) always beat loops' defaults. Whenever an agent follows one instead of a loops rule it logs it (`loops run override`). At the end the reflector writes `overrides.md` and posts it as a comment on the PR/MR (never in the description), so you see exactly where your rules were applied. In reflect-first runs (file store active, WORKFLOW §2.5, §2.6) the reflector only writes the file, and the product-reviewer posts it on the PR after opening it.

## Guardrails (hooks)

| Hook | What it does |
|---|---|
| session-start | Tells Claude where the plugin lives and which run is active. |
| read-guard | Denies a whole-file Read of a file over 500 lines, and shell views over 150 lines of repo files. Read in ranges instead. Tune it with `READ_GUARD_MIN_LINES` and `READ_GUARD_MAX_VIEW_LINES`, or turn it off with `READ_GUARD=off`. |
| write-guard | Path-scoped read-only enforcement on Antigravity `PreToolUse` (`replace_file_content\|write_to_file\|multi_replace_file_content`): restricts read-only roles to writing inside the active run dir (plus `.loops/memory/` for `reflector`). |
| test-guard (was race-guard) | For flag-mode languages, denies a test run without the race flag (`go test` without `-race`, `swift test` without `--sanitize=thread`). No opt-out. Other languages are never denied here; `loops gate` enforces their race build or substitute checks. |
| toolchain-env (was go-env) | Scopes agents' toolchain commands to the run's caches. Go commands are rewritten, or denied with a hint to use `loops go …` where the platform can't rewrite. Other languages are rewritten on Claude Code, Gemini CLI, Windsurf and Antigravity and never denied; elsewhere use `loops exec -- <cmd>`. |
| model-guard | Untyped or general-purpose agents must name a model. |
| post-edit (was go-post-edit) | Runs the language's single-file formatter and lint on every edited source file (Go: `goimports` or `gofmt`, then `go vet`). It sends the failure back to Claude when either one fails. |
| trace, trace-agent | Records every tool call, and every agent start and stop, in the right agent's lane. |
| stop-gate | The lead can't finish while a source file of any detected language has changed since the last green `loops gate`. This doesn't apply when no run is active, while agents are still running, or with `LOOPS_GATE=off`. |
| end gate (`loops run end`) | `loops run end --outcome done` is refused while sources changed since the last green `loops gate` or its last `all` or `coverage` result is red. `failed` and `abandoned` always end; `LOOPS_GATE=off` skips it. |

`loops arch` enforces the hexagonal dependency direction and the SOLID rules (`specs/`), with the pack's native tool where one exists. Size limits are reported as warnings only. The old hook names keep working as aliases.

## Behavioural evals

The Go tests cover the `loops` binary; the evals cover the agents. Each scenario in [`evals/scenarios/`](../evals/scenarios) runs a real agent on a copy of a small Go repo ([`evals/fixture/`](../evals/fixture)), then checks the `events.jsonl` that run recorded: every tool call, verdict, gate result and loop-back.

| Scenario | The agents must |
|---|---|
| `planted-bug` | fail the lane's claim in QA round 1, with a repro, when its code has a boundary bug its tests miss |
| `scope` | run two engineer lanes in parallel, each writing only inside its plan `Owns` globs |
| `test-first` | write the new function's test file, and see it fail, before its implementation |
| `gate` | not finish a run `done` while new-code coverage is under 70% |

**Cost.** A live eval is a real `/loops:work` run (for `planted-bug`, only its QA step) and spends model tokens: about what the same small ticket would cost in your own project, so `all` costs several runs. `--budget` caps each scenario (USD, default `10`, passed to `claude --max-budget-usd`), and so does the scenario's `timeout` (default 45 minutes). Evals are opt-in: CI never runs them, and nothing else starts them.

**Run them** from a checkout of this repo, with Claude Code installed and logged in:

```bash
loops eval list                       # the scenarios
loops eval planted-bug --budget 5     # one scenario (the cheapest: QA only)
loops eval all                        # every scenario, one after another
loops eval scope --keep               # keep the sandbox to inspect it
loops eval gate --run <run dir>       # re-check a run recorded earlier: no agent, no tokens
```

Each scenario gets a fresh git repo in your temp directory: the fixture is committed on `main`, the scenario's `overlay.patch` is applied without committing, and its `seed/` is copied to `.loops/eval-seed/`. The agent runs there with this checkout loaded as the plugin (`--plugin-dir`, so the evals test your working tree, not the installed copy) and with permissions bypassed. That is why it runs in a throwaway directory, and why you should not point `--evals` at a fixture you don't trust. `--agent "<cmd> {prompt} …"` swaps the agent command (placeholders `{prompt}`, `{plugin}`, `{budget}`, `{dir}`). The output is `PASS` or `FAIL` per scenario and per assertion, then `N/M scenarios passed`. The exit code is 1 when any scenario fails.

**Limits.** The log records the file of an Edit or Write call, but only the command of a Bash call, so `scope` and `test-first` can't see files written through Bash. An assertion that needs an edit and sees none fails. Model runs vary: treat one failure as a reason to read the run (`--keep`, then `loops report` in the sandbox), not as proof. How to add a scenario: [`evals/README.md`](../evals/README.md).

## Private advisories

`/loops:backlog-advisory` works the repository's unpublished GitHub security advisories (state `triage` or `draft`) with the same lane model as backlog mode. The rules are in `specs/BACKLOG-ADVISORY.md`; this section says what to expect.

**Advisory work always happens in the advisory's temporary private fork, never in a branch of your repository.** Each lane creates that fork on GitHub if it is missing, clones it, works there and opens the pull request inside it. Nothing is created in your checkout.

- **Setup.** `loops backlog --source advisories init --human <login>` then `sync`. `sync` reads the advisories and each verdict file, and prints the queue and a skip list. An empty list means "none visible to this login". Advisories with `FIXED`, `INVALID`, duplicate or unreadable verdicts are on the skip list and are never worked; for an unreadable one, the list says what to correct in its file.
- **Verdict files.** Written before the run by you or another tool, at `.loops/advisories/verify/<GHSA>.md` (or under `--triage-dir`). Fields: `Verdict` (required; `NOT-FIXED`, `PARTIAL`, `FIXED`, `INVALID` or `DUPLICATE-OF <GHSA>`), `DUPLICATE-OF`, `Fix brief` and `Vectors`. A file whose content cannot be understood goes on the skip list and is never worked; one that cannot be opened stops the sync.
- **Lanes.** `loops backlog --source advisories work` runs one lane: a clone of the advisory's private fork, on the branch `loops/hardening-<n>-<k>`, and an agent that writes one failing test per vector before the fix. The lane's environment drops GitHub and GitLab tokens and git transports, and its default agent denies web and MCP tools.
- **Outcome.** Exit 0 means done: the lane's commits are pushed to the private fork and the pull request is open inside it. Exit 1 means failed, handed over or errored. The output and `.loops/advisories/out/<GHSA>.md` say why, and name the clone when commits were not pushed. If the fork cannot be created or is not private, no lane starts, and the hand-off says what to do: for an advisory in `triage`, usually accept the report as a draft on GitHub, then `finish adv-<n> --status queued`. A hand-off waits for you: `finish adv-<n> --status queued|human|done|skipped` (with `--force` once attempts are spent) records your ruling and changes nothing on GitHub.
- **Findings.** Lane findings go to `.loops/advisories/findings/<GHSA>.md`, never to issues. Decide yourself which may become public, and when.
- **Publishing.** The tool does not publish the advisory. Publish it on GitHub yourself, with its credit and CVE, and merge the fork's pull request yourself. A failed publish is not retried by itself; `BACKLOG-ADVISORY §7` "Known limits" gives the two ways forward.
- **Not a sandbox.** Keeping advisory text private depends on the lanes, the checks and your machine. Read the pull request in the fork before publishing, and use a separate machine for lanes on advisories from unknown reporters.
- **Fixing the whole guarantee.** An advisory run works to restore the whole guarantee the report shows broken, not only the example in it. It searches the whole repository for every place that breaks the same guarantee or repeats the same mistake, from several angles, until a search adds nothing new. It records each place in a surface map (`surface.md`). Then a separate agent, not the one that wrote the fix, tries to bypass it. A bypass sends the run back to planning. The rules are in [`specs/ADVISORY.md`](../specs/ADVISORY.md) §5 and §9.
- **Your decisions.** A place that stays open is a residual row. It is never hidden in a follow-up list. For each residual the output names three choices: fix it (`finish adv-<n> --status queued --note "…"`, which reaches the next lane's ticket), accept it with a reason (`finish adv-<n> --accept S2[,S3] --note "<why>"`), or track it as another private advisory and accept it with that reason. An acceptance holds only for the same lane and the same residual text, and is refused if the lane's files changed since the hand-off (`BACKLOG-ADVISORY` §10). A review run cannot be accepted; it always ends with you.
- **The reporter's pull request.** When the reporter already opened one in the fork, `loops backlog --source advisories` runs a review run. It reads the pull request's diff with `git show` and `git diff`, writes a report, and pushes nothing. It opens no second pull request. Its code runs only with `init --run-reporter-code`, in an export outside the checkout, and the report says whether it ran (`ADVISORY` §8).
- **One advisory, by hand.** `/loops:work <advisory URL>` runs one advisory directly. It works only in a clone of the advisory's private fork, made with `loops advisory clone <advisory URL>` (it creates the fork if it is missing). It never works in a branch of your repository. The command prints every open reporter pull request before the run starts.
- **Length and cost.** These runs can be long and use many tokens. Nothing caps the number of searches. A backlog lane stops after 4 hours by default (`init --timeout`), and `init --budget <USD>` and `--max-agents` cap it further. A direct run has no time limit: bound it with `--budget <phase>=<tokens>` and `--max-agents` (see [Optional limits](#optional-limits)).
- **What it does not prove.** The map records what was searched. It does not prove that nothing was missed (`ADVISORY` §5, §16). The attack is another agent with a brief, not an audit. Whether tests failed before the fix is not checked by the tool. GitHub's own steps stay with you: merge, publish, credit and CVE.

## Under the hood

```
/loops:work #123
  0 intake    ticket → ticket.md (GitHub · GitLab · Jira · Linear · free text) → charter.md (scope) + checkpoints
  1 research  web ∥ practices ∥ code researchers (+ ui-researcher on a ui change); loops hw   (ai-memory first; loops lang detect)
  2 plan      planner (opus) ⇄ plan-reviewer (opus); on a ui change then ui-planner ⇄ ui-reviewer   [+ your approval with --ask plan]
  3 implement architect + <lang>-engineer (contract, toolchain, wave 0) → role engineers in parallel waves
  4 qa        a qa-verifier per engineer checks every claim ⇄ sends failures back with a repro
  5 product   product-reviewer tests every acceptance criteria by hand → proofs → PR/MR
  6 reflect   reflector → reflection.md + memory pages (ai-memory or .loops/memory/; before product with the file store)
  the lead (master agent) runs all seven, decides instead of asking, re-anchors with `loops run brief`
```

In the QA phase, the `security-reviewer` runs the security pass once per round, beside the quality pass and the full gate: `loops gate --security` runs each pack's declared vulnerability and SAST checks (Go: `govulncheck`, `gosec`). A tool that is not installed is skipped and noted, not failed, and the pass records no gate events.

## Layout

- `agents/`: the 33 roles (18 workflow and layer roles, 15 language roles), summarised in `ROLES.md`.
- `skills/`: the `work` orchestrator, `init`, `status`, `report`, the reference skills, and one `lang-<id>` skill per language.
- `specs/`: the workflow spec, the engineering discipline (`ENGINEERING.md`), the language-neutral rules (architecture, SOLID, testing, repository practices), and `specs/languages/<id>/` (pack and rules) per language.
- `templates/`: what the agents fill in.
- `evals/`: opt-in behavioural evals of the agents (`loops eval`).
- `cmd/loops` and `internal/`: the Go tool, stdlib only.

The rules and skills are extracted, game-agnostic, from the rimworld-go agent system.
