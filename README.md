# loops: the multi-agent coding workflow that proves its work

**Give your AI coding agent a ticket. Get back a pull request with proof that every acceptance criteria works.**

[![CI](https://github.com/arxdsilva/ai-loops/actions/workflows/ci.yml/badge.svg)](https://github.com/arxdsilva/ai-loops/actions/workflows/ci.yml) [![release](https://img.shields.io/github/v/release/arxdsilva/ai-loops?sort=semver)](https://github.com/arxdsilva/ai-loops/releases) [![npm](https://img.shields.io/npm/v/ai-loops)](https://www.npmjs.com/package/ai-loops) [![license: MIT](https://img.shields.io/badge/license-MIT-green)](LICENSE) ![dependencies: 0](https://img.shields.io/badge/dependencies-0-blue)

**loops** is an open-source, multi-agent workflow plugin for **Claude Code, GitHub Copilot, Codex, Cursor, Gemini CLI, OpenCode, Amp, Windsurf, Cline and Google Antigravity**. One ticket (GitHub, GitLab, Jira, Linear or plain text) becomes a team of specialist AI agents: they research, plan, build in parallel, re-test each other's work, prove each requirement by hand and open the PR. It is built to be the best multi-agent workflow for one job: shipping backend changes you can trust without re-checking them yourself. It supports 15 backend languages.

<p align="center">
  <img src="docs/media/loops-demo.svg" alt="Sample loops run in a terminal: /loops:work #42 goes through intake, research, plan (reviewer sends round 1 back, approves round 2), parallel build, QA catches a failing claim and sends it back until verified, the gate passes with the race detector and 84% new-code coverage, all four acceptance criteria are proven, and PR #43 opens with proofs after 31 minutes and zero questions" width="100%">
</p>
<p align="center"><sub>A sample run.</sub></p>

https://github.com/user-attachments/assets/59ddd321-4561-44fb-afa1-a606ee473c51

## Quick start

From any terminal, with Node 18+:

```sh
npx ai-loops                        # Claude Code (runs the claude CLI for you)
npx ai-loops --target copilot       # or codex, cursor, gemini, opencode, amp, windsurf, cline, antigravity
```

Or inside Claude Code:

```sh
/plugin marketplace add arxdsilva/ai-loops
/plugin install loops@ai-loops
```

Then, in your repository:

```sh
/loops:init       # runs `loops init` (the committed .loops/config.json), adds rules to AGENTS.md, checks dependencies
/loops:work #42   # or a Jira/Linear key, a GitLab URL, or plain text: "add partial refunds"
```

That's it. Nothing else to install: the plugin downloads one checksummed `loops` binary on first use. You need `gh` or `glab` for tickets and PRs.

Rerun `npx ai-loops` to upgrade an existing install. It also takes `--scope user|project|local` (default `user`) and `--force`. `npx ai-loops bin` installs only the `loops` binary into `~/.local/bin`, and `npx ai-loops <command>` runs any `loops` command, such as `npx ai-loops report`.

<details>
<summary><b>Without npx: Copilot, Codex, Cursor, Gemini CLI, OpenCode, Amp, Windsurf, Cline, Google Antigravity</b></summary>

```sh
copilot plugin install arxdsilva/ai-loops                         # GitHub Copilot CLI (VS Code: "Chat: Install Plugin from Source")
codex plugin marketplace add arxdsilva/ai-loops                   # Codex, then install loops in the desktop app
curl -fsSL https://raw.githubusercontent.com/arxdsilva/ai-loops/main/install.sh | sh -s -- --target codex
gemini extensions install ./ai-loops/platforms/gemini             # Gemini CLI, after cloning this repo
agy plugin install ./platforms/antigravity                        # Google Antigravity, inside a clone of this repo
curl -fsSL https://raw.githubusercontent.com/arxdsilva/ai-loops/main/install.sh | sh -s -- --target opencode   # or amp, windsurf, cline, antigravity
```

Cursor: import `arxdsilva/ai-loops` from the marketplace. Every platform, its capabilities and how to update: [docs/GUIDE.md](docs/GUIDE.md#install).
</details>

## How it works

<p align="center">
  <img src="docs/media/loops-workflow.svg" alt="The loops workflow: Research, Plan, Build, Verify, Prove and Reflect, with review loops between plan and reviewer and between engineers and QA, ending in a pull request with proofs" width="100%">
</p>

1. **Research.** Agents read the web, best practices, your code and your machine's limits before anything is decided.
2. **Plan.** A planner writes the plan and a second agent challenges it until it holds up.
3. **Build.** An architect fixes the shared contracts, then specialist engineers work in parallel, each in its own files.
4. **Verify.** A separate QA agent per engineer re-runs every claim and sends failures back with a reproduction. Then the gate runs: build, lint, architecture rules, tests under the race detector, ≥70% coverage of new code.
5. **Prove.** A product reviewer tries every acceptance criteria by hand and opens the PR with the evidence attached.
6. **Reflect.** Lessons are saved for the next run, to ai-memory or to `.loops/memory/` (committed with the PR) after `loops memory init`. Nothing is written without one of them.

One **master agent** (your main session) runs all six. It keeps the scope in a charter, re-reads the run's recorded state at every phase, and decides instead of asking. Each decision is recorded and listed in the PR. You are asked only where you opt in, for example `--ask plan,pr`.

<p align="center">
  <img src="docs/media/loops-phases.svg" alt="loops in a nutshell: a ticket goes left to right through seven phases, each with a gate that must pass before the next. intake: the lead reads the ticket and sets the scope; gate: charter.md with the goal, ACs and scope. research: 3 researchers and a hardware probe; gate: the briefs triage kept are written. plan: planner and reviewer; gate: the reviewer says APPROVE. implement: architect and engineers in parallel lanes; gate: each lane reports claims with evidence. qa: a QA agent per lane re-runs every claim; gate: claims VERIFIED and loops gate green with the race detector and at least 70% coverage. product: the product reviewer tries every AC by hand and opens the PR; gate: every AC proven. reflect: lessons saved; gate: the run ends only on a green gate. Plan changes go back up to 3 times, failed claims up to 3 times, failed ACs up to 2 times" width="100%">
</p>

<p align="center">
  <a href="docs/media/loops-workflow-graph.svg"><img src="docs/media/loops-workflow-graph.svg" alt="loops workflow graph: inputs (GitHub and GitLab issues through gh and glab, Jira and Linear through MCP connectors, plain text, or a /loops:backlog lane) feed intake, where the lead fetches the ticket, triages it and writes charter.md. Three researchers run in parallel with WebSearch, the project's rules and loops lang detect, while the lead runs loops hw. The planner and plan-reviewer loop until APPROVE. The architect and toolchain engineer set up wave 0, then layer engineers work in parallel lanes. A qa-verifier per lane re-runs every claim and sends failures back up to 3 times; qa-quality runs crapper, dryer and mutator; the security-reviewer runs each pack's scanners; loops gate checks build, lint, arch, deps, tests with the race detector and coverage of at least 70%. The product-reviewer proves every AC against your app, then git push and gh pr create open the PR, which you review and merge; a failed AC goes back up to 2 times. The reflector writes reflection.md, posts rule overrides as a PR comment and saves lessons to ai-memory (MCP) or .loops/memory/, which the next run reads at intake. Hooks on every tool call log to events.jsonl, which feeds the status line, loops watch and loops report, and the session cannot stop while code is untested" width="100%"></a>
</p>
<p align="center"><sub>The same run as a workflow, with the tools and services it uses. Every role, command, hook and state: <a href="docs/media/loops-run-graph.svg">the full run graph</a>.</sub></p>

## Backlog mode: clear a whole issue list

```sh
/loops:backlog --human <your-github-login> --lanes 3
```

One session supervises, and every eligible open issue gets its own lane. A lane is a full `/loops:work` run by a headless agent in its own git worktree, and several lanes run side by side on one machine. Issues go in priority order (`P0` labels first). A lane that fails is retried once and then handed to you with a comment saying why. Anything a lane finds outside its ticket becomes a new issue assigned to you, deduplicated, and never worked until you triage it. Lanes open PRs and never merge, and at most 5 lane PRs are open at once (`--max-prs`). At the cap, lanes stop. Merging or closing PRs does not restart them on its own: `--watch` keeps the supervisor checking, and `loops backlog run --wait 30m` waits for room and carries on, watching until you stop it. Only issues from authors you allow are worked, because issue text is input to an agent that runs commands. For long unattended stretches, `loops backlog run` is the same loop without an agent. [Spec](specs/BACKLOG.md)

## Private advisories: work unpublished security advisories

```sh
/loops:backlog-advisory --human <your-github-login> --lanes 2
```

**Advisory work always happens in the advisory's temporary private fork, never in a branch of your repository.** The same lanes run for a repository's unpublished GitHub security advisories (triage or draft). Each lane creates the advisory's temporary private fork on GitHub if it is missing, clones that fork, works there and opens a pull request inside it. Nothing else is published: no issue, comment, label or pull request on the repository, and no change to the advisory. Each advisory is named `adv-<n>` in every command. Findings wait in `.loops/advisories/findings/` until you decide what may become public. You publish the advisory yourself.

<p align="center">
  <a href="docs/media/loops-advisory-graph.svg"><img src="docs/media/loops-advisory-graph.svg" alt="backlog-advisory workflow: loops backlog sync reads the repository's unpublished security advisories and their optional verdict files, queues the ones still to fix by severity and puts the rest on a skip list. Each lane claims one advisory, finds or creates its temporary private fork and clones it; with no usable fork the advisory goes to you. In the clone, /loops:work maps the broken guarantee, plans, implements with failing tests first, runs QA, and a separate bypass-tester attacks the fix; a bypass goes back to planning. The product-reviewer commits in neutral words. loops backlog then judges the ended lane: an unfinished run is queued again, 2 attempts by default, and a needs-human decision, a reporter's open pull request, a remaining risk, leftover files or advisory details in the text go to you. Otherwise it pushes to the private fork and opens the pull request inside it, and you review and merge on the advisory page. For a hand-off you queue the advisory again, accept the remaining risk or close it. Every lane runs without a forge login, git remotes, web or MCP tools, which is not an OS sandbox, and the public repository is never written" width="100%"></a>
</p>

- **Written to GitHub, every time:** the fork's creation when it is missing, the clone's push to that fork, and the pull request inside it. Nothing goes to `origin`, to issues or to the advisory itself.
- **Kept on your machine:** the clones, logs, findings and per-advisory output under `.loops/advisories/` and the clones directory. Git must ignore `.loops/`. Until it does, every command but `status`, `watch` and `summary` refuses before it writes anything (BACKLOG-ADVISORY §7); those three still run, and inside a lane `LOOPS_ADVISORY_LANE` makes every `loops backlog` command refuse.
- **No usable fork, no lane.** When GitHub will not create the fork (an advisory still in `triage` is the usual case), the advisory goes to you. Accept the report as a draft on GitHub, then run `loops backlog --source advisories finish adv-<n> --status queued`. If a fork exists but is not private, the hand-off says so: check its visibility first. A fork is used only if it is private, is not the base repository, belongs to the base repository's owner and has a name ending in the advisory's id.
- **Not an OS sandbox.** A lane's agent runs as your user and can reach what your account can reach, such as your `gh` login and `~/.ssh`. For advisories from reporters you do not know, run the lanes in a container or on a machine without those credentials.
- **Neutral text is checked, not judged.** Commits and `pr.md` are refused when they hold a known advisory id, title or vector. The check cannot see an exploit described in other words, or what the diff itself shows, so read the pull request in the fork before you publish.
- **Aims at the whole guarantee.** An advisory run does not stop at the example in the report. It searches the whole repository for every place that breaks the same guarantee or repeats the same mistake, from several angles, until a search adds nothing new, and records them in a map. Before it can end, a separate agent tries to bypass the fix; a bypass sends the run back to planning. The map shows what was searched, not that nothing was missed, and the attack is another agent's attempt, not an audit. Read both before you publish. A place that stays open is never hidden in a follow-up list: you fix it, accept it with a note, or track it as another private advisory and accept it here with that note.
- **Reporter's pull request.** When the reporter already opened one in the private fork, loops only reviews it and reports. It pushes nothing and opens no second pull request. Its code runs only if you set `--run-reporter-code` on `init`.
- **One advisory.** `/loops:work <advisory URL>` works only in a clone of the advisory's private fork, made with `loops advisory clone <advisory URL>`, never in a branch of your repository.
- **Long runs.** Nothing caps the number of searches. A backlog lane stops after 4 hours unless you set `--timeout` on `init`; `init --budget <USD>` and `--max-agents` cap it further. A direct run has no time limit: bound it with `--budget <phase>=<tokens>` and `--max-agents` ([optional limits](docs/GUIDE.md#optional-limits)).

The full rules are in [`specs/BACKLOG-ADVISORY.md`](specs/BACKLOG-ADVISORY.md) and [`specs/ADVISORY.md`](specs/ADVISORY.md).

## Interview mode: show how you think

For technical interviews where AI tools are allowed, with one command for each side of the table.

```sh
/loops:interview <task>             # you are the candidate: the questions, then the implementation
/loops:interviewer <task>           # you run the interview: a private question guide
/loops:interviewer <PR or branch>   # afterwards: review what the candidate decided and built
```

**The candidate.** loops reads the code the task touches and asks about real situations in it, in at most two short rounds. It recommends nothing: the candidate decides, and loops builds and tests exactly that.

<p align="center">
  <a href="docs/media/loops-interview-graph.svg"><img src="docs/media/loops-interview-graph.svg" alt="interview mode workflow: the lead reads the task and the code it touches, with no other agents, and keeps the situations that code allows (the same request twice, two at once, a failure halfway, late or out of order, no permission, old data, ten times the volume). Round 1 asks 1 to 4 neutral questions, for example: worker.go:88 retries three times, the e-mail went out and the job then failed, what should the retry do? The candidate picks to skip the e-mail. Round 2 is built from that answer: two workers pick up the same job and neither sees a sent e-mail yet, what happens? There is never a third round, and the candidate can say enough at any point. Decisions become acceptance criteria with a test, what is ruled out goes out of scope, and what is not decided is listed as left open. The lead or engineers build the choices as decided, loops gate must be green, and the pull request comes with a summary that has no score and no verdict" width="100%"></a>
</p>

**The interviewer.** Before the interview, loops turns the task and its code into a private guide: the situations to raise, follow-ups for each likely answer, and what strong and weak reasoning sounds like. Afterwards it compares the candidate's work with that guide and suggests what to ask next. It builds nothing and gives no hire or no-hire verdict.

Details: [Interview mode](docs/GUIDE.md#interview-mode) in the guide.

## What you get

**A PR you can review in minutes.** Each acceptance criteria links to its proof, each engineer's claims show who verified them and in which round, and every decision the agents took is listed.

<p align="center">
  <img src="docs/media/loops-report-proof.png" alt="loops run report: verdict table where a claim FAILED in round 1 and was VERIFIED in round 2, acceptance criteria AC-1 to AC-4 each linked to a proof file, and the gate table with build, format, vet, lint, arch, test and coverage all passing with 84.2% new-code coverage" width="85%">
</p>

**A run you can follow.** A status line, a live pane and `loops watch` show the phase, the agents running and their QA state. `loops report` writes one offline HTML file with the whole timeline. A backlog has its own board: the `/loops-backlog` pane and `loops backlog watch` show every lane's issue, phase, agents and gates, the queue, and the latest PRs and hand-offs.

<p align="center">
  <img src="docs/media/loops-report-lanes.png" alt="loops run report: phase durations from intake to reflect, and one swim lane per agent (researchers, planner, plan reviewer, architect, domain and persistence engineers) with model, tokens and QA status" width="85%">
</p>

<sub>Screenshots of a sample run's report (`loops report`).</sub>

## Why engineers trust it

AI code that is "almost right" is the top frustration of 66% of developers, and 45% say debugging AI code takes longer than writing it ([Stack Overflow 2025](https://survey.stackoverflow.co/2025/ai)). Google's DORA 2025 report finds AI raises throughput and instability together, so checks on what comes out matter more ([InfoQ summary](https://www.infoq.com/news/2025/09/dora-state-of-ai-in-dev-2025)). loops is designed around that:

- **Claims are re-tested, not trusted.** The engineer who wrote the code never verifies it. [ROLES.md](ROLES.md)
- **The gate cannot be talked past.** New code needs unit tests with ≥70% coverage, every test runs under the language's race detector or its substitute, and the session cannot end while sources changed since the last green gate. [specs/TESTING.md](specs/TESTING.md)
- **Make it work, then make it right.** Failing test first, data modelled before code, small ordered commits. After two failed fixes on one premise, the agent must name and drop that premise, adapted from Robert C. Martin's [ub-mode](https://github.com/unclebob/ub-mode). [specs/ENGINEERING.md](specs/ENGINEERING.md)
- **Security is scanned, not assumed.** Each language's security scanners run in the QA phase (`loops gate --security`). A missing tool is skipped with an install hint, never a failure. [specs/languages/go/RULES.md](specs/languages/go/RULES.md)
- **Your rules win.** AGENTS.md, CLAUDE.md, linter configs and your existing layout beat loops' defaults, and every override is reported on the PR.
- **Nothing hidden.** Every tool call, verdict, loop-back and decision lands in `.loops/runs/<id>/events.jsonl`.

## For product managers and leads

- **Acceptance criteria are the contract.** Each one is proven by hand before the PR opens. Unclear tickets go through the `clarify` skill at intake, and each inference is written down as an assumption you can see.
- **Predictable phases, visible progress.** The same phases every time, with a live status and a shareable HTML report.
- **Less back-and-forth.** No questions mid-run unless you ask for a checkpoint (`--ask plan` to approve the plan, `--ask pr` before the PR).
- **Cost under control when you want it.** Optional caps on tokens, agents and roles per phase (`--budget implement=2M`).
- **Cost that matches the task.** The lead triages each request, and a typo fix skips the researchers, reviewers and passes it doesn't need. On a small task it offers short mode, which skips every step but the gate and the PR. The gate always runs, and `--full` runs everything.

## What is the best multi-agent coding workflow? How loops compares

The tools below are the ones that, like loops, plan a change with several agents and loop between implementation and verification. Each cell is from the tool's own docs, as of November 2026. Every cell's source, the tools left out and why, and what loops costs per run are in [docs/COMPARISON.md](docs/COMPARISON.md). [Corrections welcome](https://github.com/arxdsilva/ai-loops/issues).

| | **loops** | GSD Core | Superpowers | oh-my-claudecode | BMAD-METHOD | gstack |
|---|---|---|---|---|---|---|
| Ticket in, PR out | ✅ | partial | — | partial | partial | partial |
| Second agent reviews the plan | ✅ | ✅ | not documented | ✅ | partial | ✅ |
| Parallel implementers, disjoint file ownership | ✅ | ✅ | — | partial | partial | partial |
| Separate agent re-runs each claim | ✅ | partial | partial | partial | partial | partial |
| Each acceptance criterion proven, proof in the PR | ✅ | opt-in | — | — | — | partial |
| Gates enforced by code, not the prompt | ✅ | partial | prompt-only | partial | prompt-only | partial |
| Run log of every call and verdict, HTML report | ✅ | partial | partial | partial | partial | partial |
| Evals of its own agents | ✅ | not documented | ✅ | not documented | ✅ | ✅ |
| Language rules and gates | 15 languages | — | — | — | — | — |
| Agent tools supported | 10 | 15+ | 15 | Claude Code | several | Claude Code (+10 experimental) |
| Community | new (Nov 2026) | 11.8k ⭐ | 325.8k ⭐ | 41.0k ⭐ | 55.7k ⭐ | 142.6k ⭐ |

**When to use something else.** For a one-line fix or a spike, a single agent is cheaper. For UI work, gstack drives a real browser; loops proves backend behaviour. For product discovery before there is a ticket, BMAD and GSD Core plan further upstream. For the biggest community and the most agent tools, Superpowers. loops is for the step after that: a ticket in, and a PR whose every acceptance criterion was proven by an agent that didn't write the code, behind gates the agents cannot talk past.

## Languages

Python, TypeScript/JavaScript, Java, C++, C#, PHP, Go, Ruby, Swift, Kotlin, Rust, Scala, Elixir, Erlang and Clojure. Each has its own engineer role, rule book, gate checks, coverage format and race policy, detected automatically (polyglot repos work). Every language was verified end to end in its official Docker image. [Details](docs/GUIDE.md#languages)

## Good to know

- **It spends more tokens than a single agent.** Several agents research, review and re-test. Set budgets if that matters to you.
- **It is built for backend services.** The proof step drives your service (HTTP, CLI, tests), not a browser UI.
- **Some tools get less.** Resumable subagents, hooks and the live pane depend on the platform; Windsurf and Cline run in solo mode. [Capability matrix](docs/GUIDE.md#capability-matrix-condensed)
- **It never pushes to main, force-pushes or merges.** It works on a branch and opens a PR (a draft when something is left open; private advisory lanes open theirs inside the advisory's private fork).

## What it runs on your machine

Everything goes through one file, `bin/loops`. It runs the `loops` binary that matches the plugin version: one on your PATH, a cached copy (`$CLAUDE_PLUGIN_DATA`, else `~/.cache/loops`), or one it downloads once from this repo's GitHub releases and checks against the release's `checksums.txt` before running. In a git checkout of this repo it builds `cmd/loops` with Go instead.

- **Hooks** (`hooks/hooks.json`). Each one runs `"${CLAUDE_PLUGIN_ROOT}/bin/loops" hook <name>` and fails open: no active run, bad input or an internal error means no effect. None of them sends anything off your machine. The [guide](docs/GUIDE.md#guardrails-hooks) has the details and the switches.

  | Hook | Event (matcher) | What it does | What it changes |
  |---|---|---|---|
  | session-start | SessionStart | Tells Claude where the plugin lives, which run is active, and when an update exists | Adds text to the session's context; no files |
  | read-guard | PreToolUse (Read, Bash) | Denies a whole-file read of a very large file; Claude reads it in ranges | Nothing; it can only deny the call |
  | test-guard | PreToolUse (Bash) | Denies a Go or Swift test run without its race flag, except a Go run that toolchain-env fixes | Nothing; it can only deny the call |
  | toolchain-env | PreToolUse (Bash) | Points the language toolchain at the run's cache directories (Go's build cache is shared across runs, in your temp dir); adds `-race` to a Go test run that lacks it | Rewrites that command's environment variables and, for `go test`, adds the `-race` flag; denies a Go command it cannot scope where the platform cannot rewrite it |
  | model-guard | PreToolUse (Agent, Task) | Denies a general subagent launched without a model, and a loops role launched above its model tier without a `Model reason:` line | Nothing; it can only deny the call |
  | post-edit | PostToolUse (Edit, Write, MultiEdit) | Runs the language's formatter and linter on the edited file | Formats that file in place; sends lint failures back to Claude |
  | trace | PostToolUse, PostToolUseFailure (every tool) | Records the tool call in the run's log, names each spawned agent's lane, and after `loops run start` reads the end of the session transcript to tell Claude when the session is already large | Appends lines to `.loops/runs/<id>/events.jsonl`; may add one line of text to the session's context |
  | trace-agent | SubagentStart, SubagentStop | Records each agent's start and stop | Appends one line to the same log |
  | stop-gate | Stop | Keeps Claude working while sources changed since the last green gate, and counts the session's own tokens since the run started, from its transcript | Appends a `lead-tokens` line to the run's log; otherwise it can only block the stop |

- **Live panes (mod, `mod/`)**. It adds the `/loops-pane` command, which shows the active run beside the chat, and `/loops-backlog`, which shows a backlog's lanes, queue and outcomes.
  - *What it reads:* `.loops/status.json` in your project (the active run's state, which the plugin's hooks keep up to date). When the project runs a backlog, it also reads `.loops/backlog/state.json` and each running lane's `.loops/status.json` in that lane's worktree, which sits beside your checkout. It reads them every 2 seconds and when you type either command. It starts no program.
  - *What it reads from Claude Code:* only that `/loops-pane` or `/loops-backlog` was typed (`command.run`). It reads no conversation text and no tool calls.
  - *What it sends, and where:* nothing leaves your machine. The command's output is drawn in the pane and kept nowhere else.
- **Status line** (`settings.json`): `bin/loops status --subagent`.
- **Programs**: `git`; `gh` or `glab` for tickets and PRs (`gh` also files the reflector's harness suggestions as issues, only on the loops plugin repo itself, searching open issues first; if `gh` fails the text stays in `reflection.md`); your language's formatter, linter and test runner during `loops gate` and post-edit; the language pack's security scanners (Go: govulncheck, gosec) when installed, in the QA security pass (`loops gate --security`); and, at the start of `/loops:work`, the `claude` or `copilot` plugin update commands (`claude plugin update`, `copilot plugin update`) through `loops update --apply`; in backlog mode only, `git worktree add/remove` beside your checkout, one headless agent per lane (`claude -p … --permission-mode auto` unless you pass `--agent`), and `gh` to list issues and open PRs, label issues, comment, assign and file findings, all in the repository you point it at. In private advisory mode only (`/loops:backlog-advisory`), each lane's advisory fork is created if missing, cloned, pushed to and given its pull request, every time. `gh` reads the repository's security advisories, creates and reads the fork and opens the pull request inside it, and lists the fork's open pull requests so that a reporter's is reviewed, not duplicated; `git` clones and pushes to that fork only, while the lane's own processes run with every git transport blocked, and the default agent denies web and MCP tools. For one advisory by hand, `loops advisory clone` uses `gh` and `git` the same way to create the fork if missing, clone it and list its pull requests; the `/loops:work` run in that clone pushes to the fork and, for a fix, opens a pull request inside it, only after you approve.
- **Network**: the one-time binary download from github.com; an update check against proxy.golang.org at most once a day, plus a fresh check and the plugin update at the start of `/loops:work` (turn both off with `"update_check": false` in `.loops/config.json` or `LOOPS_NO_UPDATE_CHECK=1`); and whatever your agents do in a run (ticket and PR APIs, web research). Private advisory mode reads the repository's unpublished security advisories through the GitHub API. For each lane it creates the advisory's private fork if missing, pushes the lane's branch to that fork and opens a pull request inside it. `loops advisory clone` creates the fork if missing, fetches it and lists its pull requests; the direct run in that clone pushes to the fork and, for a fix, opens a pull request inside it, only after you approve. Neither writes to the repository itself, its issues or the advisory. Run records stay in `.loops/runs/` in your repository, which git ignores (except `.loops/config.json`, the project settings `loops init` writes, and `.loops/memory/` once you run `loops memory init`; loops writes `.loops/.gitignore`).

## FAQ

### Is loops free?
Yes. MIT licensed. You pay only for your own agent's model usage.

### How is it different from Claude Code subagents?
Subagents are a building block. loops is the workflow on top: the roles, the order, the review loops, the gate, the proofs and the record of each run.

### Does it work without GitHub?
Yes. Tickets can come from GitLab, Jira, Linear or plain text, and PRs can be GitLab merge requests.

### Can I approve the plan or the PR myself?
Yes. Add `--ask plan`, `--ask pr` or `--ask all`, put `"ask"` in `.loops/config.json`, or just say so in the request.

### Can I use it in a technical interview?
Yes, where AI tools are allowed. Candidates use `/loops:interview <task>`, which asks about edge cases and builds what they decide, with no recommendations. Interviewers use `/loops:interviewer` to prepare the questions and review the result. See [Interview mode](#interview-mode-show-how-you-think).

### Does it follow my team's conventions?
Yes. Project rules always win, and each time one overrides a loops rule it is logged and posted as a PR comment.

### Which models does it use?
Planning, plan review, architecture and product review run on the strongest model your tool offers; engineers and QA on a faster one. An engineer whose work fails twice is relaunched one model tier up. [specs/WORKFLOW.md](specs/WORKFLOW.md)

## Learn more

- [docs/GUIDE.md](docs/GUIDE.md): install on every platform, updating, hooks, parallelism, limits, layout.
- [docs/COMPARISON.md](docs/COMPARISON.md): loops next to GSD Core, Superpowers, oh-my-claudecode, BMAD-METHOD and gstack, with sources and measured cost.
- [specs/WORKFLOW.md](specs/WORKFLOW.md): the full workflow spec. [ROLES.md](ROLES.md): the 33 agent roles.
- [specs/PLATFORMS.md](specs/PLATFORMS.md): how each agent tool is supported.
- [llms.txt](llms.txt): a map of this repo for AI assistants.

Contributions and issues are welcome. If loops saved you a review, a ⭐ helps others find it.

## License

[MIT](LICENSE) © 2026 Arthur Silva
