# ADVISORY: fix the whole broken guarantee

An advisory run restores the whole guarantee that a report shows broken, not only the path the report names. It finishes only when every place that can break the guarantee, or its root cause, is either fixed with a test, shown safe, or decided by a human. Sections are cited as `ADVISORY §n`. Each rule is stated here once; WORKFLOW, BACKLOG-ADVISORY, the skills, the agents and the templates cite it.

## 1. Scope and terms

- Applies to a private lane (`BACKLOG-ADVISORY`), to a direct `/loops:work <advisory URL>` run, and to a review run (§8).
- *Guarantee*: the security promise the report shows broken. Written in one sentence, without the reported endpoint, parameter or payload.
- *Root cause*: the mistake in the code that breaks the guarantee, written in one sentence, wherever it occurs.
- *Control*: one thing that stands between a caller and the protected data: authentication, an exposure setting, a table rule, a field rule, a tenant filter.
- *Check* and *use*: the code that decides, and the code that then acts on the same input (§19).
- *Surface map* (`surface.md`): every place with the guarantee or the root cause, and every way to observe its result (§5, §14).
- *Pass*: one search of the repository from one angle, recorded in the map.
- *Row*: one place in the map, with a kind and a state.
- *Residual*: a row that still breaks the guarantee. Only a human accepts it (§11).
- *Attack*: an independent search for bypasses of the fix, run after QA (§9).
- *Review run*: an advisory run that only reports on a pull request that loops did not create (§8).

## 2. Triage and the advisory signal

- `loops run triage --advisory` sets the advisory signal. It keeps code research, the planner, plan review, independent QA, the security pass, the attack and the product proof. It refuses `--short`. `--skip` cannot remove these steps. Private lanes still skip web research (`BACKLOG-ADVISORY §4`).
- The binary sets the signal itself in a private lane and for an advisory ticket. A later triage (including a recheck) cannot clear it.
- A review run (`--review`, §8) is the exception. It keeps code research only and skips the planner, plan review, QA, quality, security and product proof, because there is no change to judge. The attack still runs (§9). The floor is in `internal/domain/run/triage.go`, which `loops run triage --advisory --review` applies.
- Enforced by the binary (§16).

## 3. The guarantee and the root cause

- The charter states the broken guarantee in one sentence that names no reported endpoint, parameter or payload. Its first acceptance criterion (AC-1) is that guarantee. The reported proof of concept is one test of it, not the definition of it.
- The root cause sentence names the mistake in the code, not the reported path. A sentence that names only the reported path is a defect in the map, even when the binary accepts it. The binary checks that both lines are present and not blank; the wording is judged by the reader (§16).
- Write the guarantee about the data and the caller, not about the control that failed: "a caller never learns a column hidden from them", not "the list endpoint applies the field rule". The charter then lists every control the project puts in front of that data. Each `entry` row is compared with the whole list, because a route that lacked one control often lacks the next. A control that is missing there breaks the same guarantee: it is a row, not a vulnerability of another kind (§5).

## 4. History

- Before planning, search git history, tests and local notes for earlier fixes of the same guarantee, and record what each one missed.
- In a lane, the search covers git history and tests only. Notes about other advisories never enter a clone (§8, §12).
- If an earlier fix exists, the plan enforces the guarantee in one shared place, or explains in the plan's Design why that is impossible. One shared place that reads the input a second time is not enough (§19, F1).
- Look for what earlier work already knew: "by design", "skipped", "left open", "unrestricted", "follow-up" and "TODO" in the comments, tests, commit messages and docs near the check. Each one that concerns the guarantee is a row. A test that asserts the weak behaviour is one too: the fix changes it.
- The binary requires a `history` pass. Nothing observable proves that the search ran (§16).

## 5. The surface map and how far the search goes

- Code research writes the map. Each place is a row with a kind:
  - `entry`: a route or command that reaches the guarantee;
  - `operation`: an action on the protected data;
  - `input`: a form an input takes (header, query, body, format);
  - `config`: a setting that changes the result;
  - `role`: a class of caller;
  - `adapter`: an engine or storage implementation;
  - `extension`: a plugin or hook point;
  - `output`: a way to observe the result: body, status, errors, counts, timing, and side effects such as caches and logs;
  - `pattern`: a copy of the root cause;
  - `exemption`: a path that keeps or adds an exception (§6).
- The search goes as far as it can, with no cap on rows, passes, lanes or waves. In scope is every place where the same guarantee or the same root cause can break anywhere in the repository. That includes sibling entry points, other engines and adapters, other input forms, roles and configurations, copies of the pattern, and code that shares no caller with the reported path. Each one is a row.
- The search covers both every way to reach the guarantee and every way to observe its result (the `output` rows). Code research and the attack (§9) each search for both.
- Passes run from different angles until a pass adds no row. The five named angles (`guarantee`, `root-cause`, `data`, `entry-points`, `history`) are each used at least once. Each pass states what it searched, before the map was read where the angle allows.
- Take the places from the code's own lists, not from the report: the registered routes, the parameters and suffixes the builder accepts, the operations on the data (read, create, replace, change, delete, count, export), the registered adapters. The pass names the list, where it is and how many items it has.
- Every kind is accounted for: it has a row, or a line that says how it was searched (§14). `exemption` has its own line (§6).
- Attack passes count as passes. After one that adds rows, another search pass is required.
- A vulnerability of another kind found on the way is a private finding, not a row: in a lane through the findings path of `BACKLOG-ADVISORY §5`, in a direct run in the report to the user. It is never dropped, never public, and never a row.
- Limit, stated plainly: recorded passes prove that searches were recorded and that the last one added nothing. They do not prove that the map is complete. The attack's own search and the human reading the map are the second look.
- Every row ends in one state: `fix` (plan stage only, with a named test), `fixed` (with a test that exists), `safe` (with evidence), `residual` (with the text of what remains), or `open` (review runs only).

## 6. Exemptions

- List every exemption the fix keeps or adds (an internal header, an admin path, a trusted caller, a legacy mode). Each is a row of kind `exemption`, or the map states that there is none, with how that was searched.
- Try to break the guarantee through each exemption. Code that cannot decide must refuse, not allow.

## 7. Clarify wording

- For advisories, the recommended reading is "the reading that fully restores the guarantee", not "the narrowest reading".
- A question that offers a weaker option says what an attacker could still do through it, and does not recommend that option.

## 8. The reporter's pull request and review runs

- Finding the reporter's pull request. In a lane, the supervisor lists the fork's open pull requests that loops did not create and writes each one's number, branch, head commit and the command that reads its diff (`git diff <base>...<sha>`) into the item's review note (`BACKLOG-ADVISORY §10`); lanes have no forge access. In a direct run, `loops advisory clone` prints the same list for every open pull request loops did not create; running it again on an existing clone prints it again. If the list cannot be read, stop and tell the user. Never assume there is none.
- An open reporter pull request makes the run a review run by default. Only the user's own request to improve or to replace it makes a fix run.
- A review run makes no code change, no push and no pull request. The diff under review is the reporter's pull request's diff, not the working tree: the clone stays on the base commit, and the code is read with `git show` and `git diff`, never checked out. It is run only when `--run-reporter-code` is on, and the report says whether it was run. The attack (§9) reads the same diff. The human gets a report: whether the pull request restores the full guarantee, which paths or exemptions it leaves open, which tests are missing, and a recommendation (merge, improve or replace).
- Replace: a new pull request cannot merge while the reporter's is open, because GitHub merges all open pull requests of the fork together (§13). Tell the user this before any replace run; the reporter's pull request must be closed first.
- Improve: a normal fix run (`--advisory`, without `--review`) on the reporter's branch in the clone of the private fork. It starts only when the user asks to improve that pull request. It ends by pushing to that same branch after the user's approval (§12) and opens no pull request, because the reporter's pull request is the one that merges. If the push is refused, it hands over to the user. It never falls back to a new branch or a new pull request.
- A review run does the same search (§5) and reports its rows. A review run cannot be accepted with `--accept` (§11); it always ends with the human.
- The pull request's code is not run unless the opt-in setting `init --run-reporter-code` is on. The report says whether it was run.
- Related advisories with the same files or CWE are named in the supervisor's output, not in a lane's clone. The history search in a lane does not read them.

## 9. Independent attack

- After QA (in a review run, which has no QA, after code research, §2), a fresh agent (`bypass-tester`) gets the guarantee, the diff and the surface map, not the implementer's reasoning. In a review run the diff is the reporter's pull request's diff (§8), read with `git show` and `git diff`; the attack runs none of its code unless `--run-reporter-code` is on. It searches on its own before it reads the map, then attempts to bypass the fix on a running service, including variants the map lacks. Where no service can run, its verdict says why it read only.
- A bypass sends the run back to plan, not only to implement (`loops run verdict`, ingest; §15).
- A row the attack adds (`missing`) goes back to plan as a new row with any decision.
- One attacker works at a time, and each round gets a fresh one: never two at once, never an earlier one resumed (§15).
- Attack rounds that find new rows have no limit. The same row failing three rounds hands over. An unattended lane is still bounded by its timeout and budget.

## 10. Lasting guard

- Every `fixed` row has a test that fails before the fix. The test must exist as a regular file in the judged commit and hold the named test (§14, §16).
- Where the code allows it, add a test that fails when someone adds a new entry point without the check.

## 11. Definition of done

- `loops run end --outcome done` is refused in an advisory run while any of these holds: a row is blank or `fix`; a `fixed` row has no test; a residual has no human decision; the newest attack verdict is missing, FAILED or stale (§15); no plan approval is recorded (§15); the run does not know its advisory, or a direct run is not in the clone of that advisory's private fork (§12). Enforced by the binary (§16).
- A residual is decided by the human only, with `run decide --topic residual:<row> --by user` in a direct run, or `finish adv-<n> --accept S2[,S3] --note "<why>"` after a lane (`BACKLOG-ADVISORY §9`). A lane never accepts its own residual. A residual that breaks the same guarantee is never only an "open follow-up".
- What the run knows, the map holds. Before the attack, the lead compares the map with every "out of scope", "by design", "pre-existing", "known" and "follow-up" line of the charter, the clarifications, the decisions, the reports and the QA files. One that concerns the guarantee or the root cause becomes a row, whatever its reason; a scope decision does not close it. The product-reviewer repeats this on `pr.md`. An attacker reads the fix and finds what it left.
- An accepted residual has a next step: its note names the private advisory, or the private local note, that tracks it. "Another report covers it" is a residual too, until that fix is in the same release.
- A lane with a residual ends with the human (`BACKLOG-ADVISORY §6`). Accepting a row records the decision, repeats the end and privacy checks, and opens the pull request in the private fork.
- The human has three choices, and the output names each command: fix it (`finish adv-<n> --status queued --note "…"`; the note reaches the next lane's ticket), accept it (above), or track it as another private advisory and accept it here with that reason.
- In a direct run the agent asks the same three questions in the chat.
- `LOOPS_GATE=off` never skips this section (§17).

## 12. Privacy and the private fork

- Advisory work happens only in a clone of the advisory's temporary private fork. Never in a branch of the base repository, never in the main checkout, and never on `origin`.
- A direct `/loops:work <advisory URL>` run follows the same privacy rules as a private lane: no public issue, branch, web query, shared memory page or harness issue may reveal the advisory.
- A direct run refuses to leave intake outside a clone of its private fork (`loops ticket fetch <advisory URL>` names this). `loops advisory clone <url|GHSA> [--dir <path>]`, run in a checkout of the base repository, creates that clone with the same code a lane's clone uses, and the fork too when it is missing. The clone is then the place of the run; the run starts again inside it. `loops run end --outcome done` makes the same check, with `LOOPS_GATE=off` too; `failed` and `abandoned` end a run anywhere. Run these commands from the clone's root: a subdirectory or a linked worktree of it is refused (exit 2) with the root to use.
- Direct-run pull request, `PR: local`, for a fresh fix: the lead creates a branch with a neutral name in the clone (`git switch -c`) before any commit. The branch is never made in the base repository or the main checkout. After the user approves, push to `origin` (the fork) and open the pull request with `gh pr create --repo <fork>`. No memory commit.
- Improve (§8): the run stays on the reporter's branch in the clone. After the user approves, it pushes to that branch and opens no pull request. If the push is refused, it hands over to the user, with no new branch or pull request.
- `--by user` is refused inside a private lane (the binary). In a direct run it is a rule: the agent records a user decision only when the user said so in the chat. The binary cannot check that (§16).
- With the user's approval a direct fix run may push and open a pull request in the private fork. An improve run only pushes (above). Without approval the run still ends `done` with the branch local.

## 13. Hand-off

- A hand-off gives the human: the comment text (neutral; `out/<GHSA>.md`), the advisory page link, the breaking changes, the residual rows and what an attacker could still do through each, and a reminder that merging discloses the issue.
- It also says that a fix protects nobody before it is released: until then every user runs the hole, the public diff points at it, and the same report arrives again from others. It names the next release, and the other fixes of the same guarantee that should ship in it.
- Merging the fork's pull requests happens on the advisory page. GitHub documents that several open pull requests to the base branch block the merge, and that all open pull requests of the fork are merged together from the advisory. So a second pull request beside a reporter's blocks the merge (`BACKLOG-ADVISORY §3`).
- Merging through the API, and commenting on a pull request in an advisory fork, have been refused in observed use. GitHub's documentation does not say this. Do not retry a refused merge or comment and do not work around it. Give the human the text instead. (Loops has no command that merges or comments.)

## 14. File formats

`surface.md` (run dir, written by code research; read by `loops surface check`):
- `Guarantee:` and `Root cause:` lines, one sentence each, neither blank.
- A `## Passes` table (`pass | angle | searched | added`) and a `## Surface` table (`id | kind | where | form | state | evidence`), with an `Exemptions:` line.
- One line `No rows of kind <kind>: <how they were searched>` for each kind without a row, except `exemption`. A kind with neither, with both, or with the line twice is an error.
- Passes are `P1`, `P2`, … with no gap; the last pass adds `none` and is not an `attack` pass; each of the five named angles occurs; two passes in a row never share an angle.
- Row ids are `S` and a number from 1, without a leading zero, each used once; gaps are fine. A `fix` or `fixed` row's evidence is `path::Name` (a relative path without `..`, not under `.loops/` or `.git/`, and a one-word name). The placeholders `-`, `?`, `n/a`, `none`, `todo` and `tbd` count as blank.
- Any breach is an error with its line number, and any error refuses the file. Size cap 1 MiB.
- Stages: `plan` refuses blank rows and `open` rows; `end` also refuses `fix`; `review` refuses blank rows, `fix` and `fixed` (its `open` rows are the report).

`qa/attack.r<N>.md` (template `templates/ATTACK.md`): `Round`, `Own search` with at least one item, `Attempts` with at least one item, `Findings` headed `S<n> bypass: <title>` or `S<n> missing: <title>`, and exactly one `Verdict: VERIFIED | FAILED`. FAILED needs a finding; VERIFIED has none. The round in the file name and in the header agree. A re-attack uses a higher round.

## 15. Staleness and event order

Decided by event order in the run's events, not by time or by the lane's word.
- An `attack` verdict is stale after any later entry into `plan` or `implement`, a `plan` verdict, or a source edit. Where the run has recorded an agent start that carries a role, a round counts only when a fresh attacker started after the previous attack verdict, and nothing changed after the first attacker start since that verdict, the map included. An attacker is an agent that its start, its label or a later event of its own names as `bypass-tester`; it is fresh when its agent id never started before. So an attack file with no attacker behind it, an edit during the attack, or a resumed attacker makes the result stale. When two attackers run at once and nothing changed, the first file counts and the second is stale. Labels alone are not recorded starts. A stale VERIFIED does not count for `done`; the way forward is a fresh attacker.
- Outside review runs, `implement` and later phases need an approved plan: the newest `plan` verdict is APPROVE, or CHANGES once the plan rounds are exhausted and the lead ruled. After a FAILED attack they need a new one, called a replan. Plan approval then needs every open bypass row to be `fix` or `residual`, and every open missing row to be in the map.
- Outside review runs, a VERIFIED after a FAILED counts only when a replan lies between them. A false bypass becomes `fix` with a test.
- An attack is bound to the map it saw: its `attack` event carries `map:<sha256 of surface.md>`. `done` is refused when the map has changed since, review runs excepted. Set `fixed` before the attack, not after.
- `fixed` rows count only with an existing test and a VERIFIED attack that is not stale.
- Known limits: where the platform records no agent start, only edits after the attack is ingested make it stale. Edits made through Bash, to source files or to the map, leave no edit event, so they do not make an attack stale. Phase entries do.

## 16. What the binary enforces and what is only a rule

The binary (`loops`) enforces what it can check from the run's files and events. Each item is listed with its reason.
- Triage keeps the advisory steps and refuses `--short` and `--skip` of them (§2). Reason: a skipped step cannot be checked later.
- Map format, passes, a word on every kind, row states and test existence (§14). Reason: these are checkable text.
- `run end --outcome done` refusals (§11, including a run with no approved plan), `plan` and `implement` refusals (§15). Reason: the finish line must not depend on the agent's word.
- `--by user` refused in a private lane (§12). Reason: a lane must not record a human's decision.
- `loops run event` refuses the kinds that decide. Reason: a lane still can write its events file directly, so the supervisor judges for itself.

Only rules, with reasons:
- Whether a sentence names only the reported path (§3). Reason: judgement.
- That a history or other search actually ran, and that the map is complete (§4, §5). Reason: a recorded pass is text; nothing observable proves a search.
- That the rows hold every item of the code's own lists, and every control (§3, §5). Reason: the binary cannot read the project's lists.
- That the check sees what the use sees, and the rest of §19. Reason: judgement on the design.
- That every known gap became a row, and that an accepted one is tracked (§11). Reason: prose.
- That every exemption is listed and every way through it was tried (§6). Reason: the same as for the map.
- The wording of clarify questions and of the clarify recommendation (§7). Reason: prose.
- That the attacker was independent, searched before reading the map, and ran a service (§9). Reason: the binary sees only its file.
- That tests failed before the fix (§10), and whether a new-entry-point guard exists. Reason: not derivable from the final commit.
- Honest use of `--by user` in a direct run (§12). Reason: a direct run has a normal shell and web access.
- No retry of refused merges or comments (§13). Reason: loops has no such call; a direct-run agent is told not to.
- Another kind of vulnerability as a private finding (§5). Reason: the binary cannot know what the agent noticed and did not write.
- Privacy beyond the checkout check (§12). Reason: a direct run has a normal shell.

The supervisor (`BACKLOG-ADVISORY §10`) judges a lane's files itself and does not trust the lane's signal alone. It reports that the passes, the attack and the gate were "reported by the lane", not verified.

## 17. LOOPS_GATE=off

- `LOOPS_GATE=off` skips the gate only, and only when set in the user's or the supervisor's own environment. A lane's clone, its config or its events cannot set it.
- It never skips the map, residual or attack checks of §11. The supervisor applies the gate's end checks to a lane unless the supervisor itself runs with `LOOPS_GATE=off`.

## 18. Known limits

- Recorded passes prove only that passes were recorded (§5). So does a `No rows of kind` line.
- The map reader does not see a row written outside the tables when it has no id and no pass names it.
- The test check finds the name as a word in the named file. A comment, a string or a file that is not a test passes it. That the test exists, runs and fails without the fix is for QA, the gate and the attack to show.
- A lane that rebuilds its environment can reach what the user's account reads (`BACKLOG-ADVISORY §7`).
- A lane restarted after an upgrade has no map and is handed over once. Queue it again.
- A direct run is known as an advisory run by where it runs: the project root is in a clone that loops made of the private fork. A run recorded in another project (`CLAUDE_PROJECT_DIR` pointing elsewhere) that edits the clone, or one started after the clone's marker was deleted, is an ordinary run to the binary. Run from the clone's root.
- Who attacked is what the run's own events say. A direct run that labels another agent as the attacker, or records a false start, can pass the staleness check (§15). In a backlog lane the supervisor still judges the files itself (§16).
- Edits through Bash, of source files or of the map before the attack is ingested, do not make an attack stale (§15).
- A pull request opened after the supervisor's last look at the fork and before the push is not seen (§8).
- The supervisor finds an open reporter pull request only. A reporter's patch that has no pull request in the fork is not found (§8).

## 19. What the fix itself must do

A complete map does not help when the fix is of the wrong kind. The plan's Design says how the fix meets each of these, the plan-reviewer blocks on it, and the attack tries to break it. Cite as `ADVISORY F<n>`.

- **F1. One reading.** The check decides on the value the use will act on: the parsed request, the resolved name, the statement that was built. It does not read the raw input again with code of its own, because two readers of one input differ somewhere, and every difference is a bypass. Names are resolved once, in full (database, schema, table, column, default search path, alias), and the resolved name goes to both.
- **F2. When a second reading cannot be avoided**, the Design says why, and a test proves the safe direction: everything the use touches was seen by the check. The other direction (everything the check lists appears in the result) passes while the check misses things. The test takes its inputs from a generator over the accepted grammar (a fuzz or property test), not only from a list of known forms.
- **F3. What is not understood is refused.** Never skipped, ignored, taken as a literal, or left for a later step to reject. This holds for an input form, for a name that matches no rule, for a lookup that fails, and for an adapter that cannot answer.
- **F4. A protection is never switched off to keep running.** A missing or weak secret, an unreadable rule or a value that does not parse stops the start, or refuses the request, with the reason. A log line is not a refusal.
- **F5. Close the sink, not the source.** Where data becomes code (SQL, a shell, a path, a template), the sink takes it as data: a bound parameter, or a name from a fixed list. Escaping, quote doubling, a list of bad words and a filter at one entry are not fixes, because the next entry or the next quoting mode reaches the same sink. Every sink of that kind is a `pattern` row.
- **F6. The fix adds no hole.** Its own new behaviour (a fallback, a new error text, a new exemption, a changed default) is attacked like the old one, errors and counts included.
