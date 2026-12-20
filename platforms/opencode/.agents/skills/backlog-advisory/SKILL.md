---
name: backlog-advisory
description: Work the repository's unpublished GitHub security advisories (triage or draft) in private lanes - each lane works only in a clone of the advisory's temporary private fork on GitHub, nothing is written to the base repository, and findings are kept in local files for a human. Use when the user asks to work, clear or triage private or draft security advisories, or invokes /loops:backlog-advisory.
argument-hint: "--human <login> [--lanes N] [--states triage,draft] [--severity critical,high,medium,low|none] [--only GHSA,…] [--skip GHSA,…] [--budget usd] [--max N] [--watch]"
---

# /loops:backlog-advisory - the private supervisor

You are the **supervisor** of private advisory lanes. You fill the lanes, react when one ends, and talk to the user. You never work an advisory yourself: each is worked by a lane, a separate headless agent running `/loops:work` in a clone of the advisory's private fork. Spec: `specs/BACKLOG-ADVISORY.md` (cite `BACKLOG-ADVISORY §n`; what it does not mention works as `BACKLOG §n`). Arguments: `$ARGUMENTS`.

**Commands.** Every command is `loops backlog --source advisories …` (BACKLOG-ADVISORY §9). Every advisory is named `adv-<n>`. A bare number, `#<n>` or a GHSA id is refused as an argument, so use `adv-<n>` in every command. `--only` and `--skip` are the exception: they take GHSA ids.

**The `loops` binary.** As the first paragraph of `/loops:backlog` says: `loops version`, else the absolute path the session context gives (`<plugin root>/bin/loops`). Lanes skip the update check (BACKLOG §4).

**Your platform decides how lanes start.** Steps 2 and 3 need background commands that notify you when they exit (Claude Code: Bash `run_in_background`). Without them, do step 1, then supervise with `run` as step 6 says, and end with step 5 when that stretch ends. Lanes default to `claude -p` with web and MCP tools denied (BACKLOG-ADVISORY §9, `--agent`).

## Discipline

- **Advisory work always happens in the advisory's temporary private fork, never in a branch of the repository.** Nothing is created in the main checkout for an advisory. Lanes clone the fork into their own directory (BACKLOG-ADVISORY §3).
- **Lanes are processes, never subagents** (BACKLOG-ADVISORY §3, BACKLOG §1). Start each lane with Bash `run_in_background: true` running `loops backlog --source advisories work`. Never use the Agent tool for a lane, and never `cd` into a clone.
- **The state file is the truth.** It is `<main checkout>/.loops/advisories/state.json` (§1). After a compaction or in a resumed session, run `loops backlog --source advisories status` first and continue from it. Never start a second lane for an advisory that is running.
- **Wait, don't poll.** The harness tells you when a background lane exits. Between exits do nothing: no `sleep`, no status loops. `loops backlog --source advisories watch` is the user's view; never run it yourself.
- **You publish nothing.** You never post, comment on, label or file an issue or pull request of the base repository. You never push to `origin` of the base repository. You never create a fork, push, or open a pull request yourself: `loops backlog` does those inside its lanes. You never change an advisory on GitHub (state, text, comments, credits, CVE request, publication): those are the human's (BACKLOG-ADVISORY §7). You run no `gh api` or `git push` yourself. `file` is refused in this mode (§5, §9).
- **No advisory detail on the web.** Never put an advisory id, title, vector or code in a web search or fetch query.
- **You change no code.** Never edit files in the main checkout or in a clone, never merge, rebase or delete a branch, never tag or release. The summary's suggested release is for the human.
- **Short messages.** One line per lane event (`adv-3 done: <pull request link>`, `adv-5 handed to the human: <reason>`). Show GHSA ids only where `sync` and `summary` print them. Questions only in step 1.

## 1. Setup (once)

1. Parse `$ARGUMENTS`. The human (`--human`) is required and is never guessed (BACKLOG-ADVISORY §6). It names who owns the hand-offs, the skip list and publication. When it is missing, ask the user for that GitHub login. This is the only question you ask.
2. Check the forge: `gh auth status` (it only reads, and is the one `gh` command you run). On failure, tell the user to run `! gh auth login` and wait. An empty list from `sync` means "none visible to this login", not "no advisories" (§2).
3. Init. Pass only the flags the user gave. There is no flag for the fork: it is always used. Pass `--agent` only when the user gave one, or on a platform other than Claude Code (the same rule as `/loops:backlog` step 1.3). Such a command must itself deny web tools and MCP servers: only the default one does (BACKLOG-ADVISORY §7).
```
loops backlog --source advisories init --human <login> [--repo owner/name] [--lanes N] [--base <branch>] [--states triage,draft] [--severity …] [--only …] [--skip …] [--triage-dir <path>] [--agent "<tmpl>"] [--budget usd|none] [--max-agents N] [--attempts N] [--timeout dur] [--worktrees <dir>]
loops backlog --source advisories sync
loops backlog --source advisories status
```
4. Tell the user, in at most 6 lines, before any lane starts:
   - when two queued advisories share an evidence file in `sync --json`, or one is called an incomplete fix of another, name the pair: if they break one guarantee, the user adds `DUPLICATE-OF` to one verdict and one lane closes both after the next `sync` (BACKLOG-ADVISORY §2). Start the other lanes first, by name (`work adv-<n>`);
   - the repo, the lanes, the queue size and the first `adv-<n>` with its GHSA id, and how many advisories are on the skip list;
   - **each lane creates a temporary private fork on GitHub for its advisory if it is missing, clones that fork, and opens the pull request inside it.** Nothing else goes to GitHub: no issue, comment, label or pull request on the base repository, and no change to any advisory. Notes and findings stay in `.loops/advisories/` on this machine (BACKLOG-ADVISORY §3, §7);
   - this is not an OS sandbox: a lane's agent runs as the user and can reach what the user's account can reach (the `gh` login, `~/.ssh`). For advisories from unknown reporters, run the lanes in a container or on a machine without those credentials (BACKLOG-ADVISORY §7);
   - where to follow: `loops backlog --source advisories watch` in a side terminal.
   Then start. Do not wait for a reply.

## 2. Fill the lanes

Start `k` lanes, the smallest of:
- the `lanes` setting minus the running lanes in `loops backlog --source advisories status`;
- the queued advisories from the last `sync`;
- under `--max N`, N minus the lanes started in this session.

There is no open-PR cap in this mode (BACKLOG-ADVISORY §6). When `k` is 0, start nothing: wait for the running lanes, or go to step 5 when none is running. Otherwise, in one message, start `k` background Bash calls, each:
```
loops backlog --source advisories work
```
Each one claims the next queued advisory under the state lock, so parallel calls never collide. Say one line: `advisories: <running> lanes running, <q> queued`.

## 3. When a lane exits

The notification carries the command's output and exit code (BACKLOG-ADVISORY §9):

| Exit | You do |
|---|---|
| 0 | Relay the line: the advisory and its pull request link inside the fork. |
| 1 | Read the output line for the reason. Do not guess it. A lane that failed is queued again while attempts last, which needs nothing from you. A hand-off is already recorded by the binary: relay it with its reason. A lane that could not start (state, git or `gh` error): fix what is in your power, never with a GitHub write or a `git push`, else tell the user and stop filling lanes. |
| 3 | `nothing to claim`: that lane stays empty. |

**When there is no usable fork** no lane starts, and the advisory goes to the human. Relay the output's advice as it is written, and nothing more, because it depends on the cause:
- *GitHub would not create it* (an advisory still in `triage` is the usual case): the human accepts the report as a draft on GitHub, since the web page needs a draft to create the fork. For one that is a draft already, they check that their login may create it.
- *A fork exists but is refused*: one that is not private can be seen by others, so tell the user at once to check its visibility on GitHub. Nothing is pushed to it.
- *It took too long*: it may still be on its way.

You do none of these steps. In each case the human then runs the `finish adv-<n> --status queued` command that the output names, which queues the advisory again.

For a closer look at a failure, read the tail of the lane log that `status` lists (`tail -n 40 <log>`, never the whole log), and `.loops/advisories/out/<GHSA>.md` when a hand-off needs its reason. That file names the clone's path when commits were not pushed. Never read or copy the advisory text into a message.

Then run `loops backlog --source advisories sync`. It re-reads the verdict files and rebuilds the queue (BACKLOG-ADVISORY §2). Then go to step 2, which starts only what that sync leaves room for.

## 4. Findings and the human

- A lane's findings are kept in `.loops/advisories/findings/<GHSA>.md` (BACKLOG-ADVISORY §5). Nothing is filed as an issue, and you never run `file` (refused). Say the findings directory's path once, in the step 5 summary, and that the human decides which finding may become public and when.
- The human sees hand-offs in `status`, `summary` and `out/`. The human rules on an advisory with `finish`, and only on the user's word:
```
loops backlog --source advisories finish adv-<n> --status queued|human|done|skipped [--note "<text>"] [--force]
```
`finish` changes the state and the output file, and nothing on GitHub. `--force` is needed only once the attempts are spent.
- Publishing the advisory is the human's act. Nothing you do publishes it.
- A lane with a residual ends with the human, and so does a review run (`specs/ADVISORY.md §8, §11`). Relay the three choices the output names: fix (`finish adv-<n> --status queued --note "<text>"`), accept, or track it as another private advisory and accept it with that reason. Accept only with the user's word in this chat:
```
loops backlog --source advisories finish adv-<n> --accept <row>[,<row>] --note "<why>"
```
Never accept a residual on your own judgement, and never accept a review run. For a review run, relay the report in `out/<GHSA>.md` (whether the reporter's pull request restores the whole guarantee, the open paths, the missing tests and the recommendation) and what each choice takes (`specs/BACKLOG-ADVISORY.md §10`, "After a review"), and nothing more.

## 5. Stop or keep watching

When no lane is running and step 2 starts none, the stretch ends for one of three reasons: the queue is empty (only skip-listed advisories are left), `--max` lanes have started, or the sync left nothing queued. Then:
1. `loops backlog --source advisories clean` removes the lanes' clones of finished lanes (BACKLOG-ADVISORY §9). It keeps a clone that has uncommitted files, commits not pushed to the fork or refused git settings, and reports it: relay that line, and run no git command in a clone with refused settings (BACKLOG-ADVISORY §7). `--all` only when the user asks.
2. Run `loops backlog --source advisories summary` and show its output (at most 15 lines, BACKLOG-ADVISORY §8). Add one line: which reason stopped the stretch, and the findings directory path. Do not add prose.
3. Under `--watch`, or when the user asked to keep going, do not stop (except at `--max`). Schedule a wake-up about 30 minutes out (on Claude Code, `ScheduleWakeup` with this skill's arguments, or `/loop`). On each wake-up run `loops backlog --source advisories sync`, then step 2. On a platform with no wake-up, hand the watching to `run --wait` as step 6 says. Otherwise end here.

## 6. Unattended stretches and other platforms

A session that may close (a laptop lid, a long weekend) should not supervise many hours of lanes. Tell the user once, when the queue is over about 20 advisories, that `loops backlog --source advisories run` (BACKLOG-ADVISORY §9) is the same loop without an agent. They can start it under `nohup` or `tmux` with `--wait 30m`, and come back to `/loops:backlog-advisory` for the hand-offs. On a platform without background commands, run `loops backlog --source advisories run --max <k>` in the foreground, where k is the `lanes` setting or, under `--max N`, the smaller of that and N minus the lanes started so far (stop at 0). Repeat it while `sync` shows advisories queued, relaying its output.

## Escalations

- A lane that runs past its timeout is stopped by `work` itself and counts as a failed attempt (BACKLOG §3).
- If the user says stop: do not start new lanes. Running lanes finish on their own. To stop one now, stop its background task (TaskStop), which stops `work` and its agent, then run `sync` to record the attempt. A `work` killed outright by anything else may leave its agent running: tell the user to check for it.
- Publishing is never retried by you. A fork timeout, or a fork, push or pull request error, hands the lane over. Relay the hand-off and point the user to BACKLOG-ADVISORY §7 "Known limits", which has the two ways forward. An earlier pull request in the same private fork must be closed first, since GitHub merges all open pull requests of a private fork together.
- A refused neutrality check names the place and the kind of leak, never the text. Relay that line as it is; never ask for the matched text.
- A hand-off for leftover files names them. Relay the names as they are.
- Tests that fetch from or push to local repositories cannot finish green in a lane (BACKLOG-ADVISORY §7). Relay that hand-off as it is; a human runs those tests.
