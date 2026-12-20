# REVIEW: find it before the reviewer does

The checks a run makes on its own diff so that a reviewer, human or bot, has nothing left to ask for. Each one comes from findings reviewers left on real pull requests (the ai-loops repository keeps them in `research/reviews/`). R13 comes from security fixes that had to be done twice. Cite as `REVIEW R<n>` or `REVIEW §n`.

## 1. Who applies it, and when

| Who | When | Scope |
|---|---|---|
| planner, plan-reviewer | plan | R1, R2, R3 and R13: they are design decisions, and late ones cost a wave |
| every implementer | before the claims report (`ROLES.md` "Check before you report") | its own diff |
| `qa-verifier` | each lane, each round | the lane's diff; as `qa-all`, the whole diff |
| `qa-quality` | the quality pass | the whole diff, for what no single lane sees: R1, R8, R10, R11 |
| product-reviewer | before it opens the PR | R12 |
| the lead | when triage skipped `qa-verify` (WORKFLOW §2.8) | the whole diff |

Go through the checks in order. The **When** line says whether one applies; skip it when the diff has nothing of that kind. Where it applies, do the **Do** line and keep the evidence: a command, a test name or a `file:line`. Read the changed code for this, not the report.

A failed check is a failed claim. In a lane's QA file it takes the next free claim id (`### C<n>: REVIEW R4 <what is wrong> - FAILED`); in the quality file it is a `Q<n>` whose metric is `REVIEW R<n>`. `loops run ingest` then sends it to its lane like any other.

## 2. The checks

### R1. Replaced behaviour is kept or declared
**When** the diff replaces, upgrades, moves or rewrites something that already worked: a library, a middleware, a store, a config key, a procedure.
**Do** list what the old one did before judging the new one. Read its source and defaults, not its README: settings it accepted, defaults it applied, headers and metrics it emitted, limits, exemptions, formats it stored, permissions it needed, inputs it accepted. Each row ends as *kept* (with a test), *changed* (in the PR's Breaking changes, with what the user must do) or *dropped* (the same). A setting that used to work never turns into an error, and is never ignored in silence. Cover every way in: config file, environment, and callers that use the exported API directly. Old and new versions running side by side, and a rollback, are rows too.

### R2. Failure and recovery paths
**When** the code calls something that can fail: a database, a cache, the network, a file, a child process.
**Do** walk four moments: it is down at start, it fails midway, it comes back, and it answers "no" to something we thought valid. For each, say what the caller gets. State written to a fallback still counts after recovery. A failing dependency is not retried by every waiting request: there is a cooldown, and a wait ends when its request is cancelled. A mode that promises not to reject (passive, dry run, fail open) holds on the error branches too. A script returns the failure of its cleanup.

### R3. Everything that grows has a limit
**When** the diff adds a map, cache, queue, buffer, key or name built from input.
**Do** name its maximum and what happens there. Expired entries leave without their owner coming back. At the limit, nothing that protects the system (a ban, a lock, a session) is evicted to make room for something that does not. A name built from input fits the place that stores it (a file name is 255 bytes, a Postgres identifier 63).

### R4. Accepted input, at its edges
**When** the diff parses, validates, rounds, truncates or compares a value, or two implementations share an interface.
**Do** try zero, negative, empty, the largest accepted value, one past each limit, and numbers above 2^53 where JSON is involved. A value is either handled or refused before anything is written. The same input gets the same verdict on both sides of a size limit, on every runtime, and in every implementation of the port: one shared test table runs against all of them. An empty or zero value is never also the marker for "not found". When one path is fixed, grep for its siblings and fix them in the same change.

### R5. Atomic updates and owned resources
**When** the diff reads then writes shared state, or opens a client, connection, file or goroutine.
**Do** ask what a second caller sees between the two steps, and what is left when the second step fails. Use one atomic operation or a conditional write. Whatever the code opens, its caller can close.

### R6. Errors and diagnostics
**When** the diff returns, wraps or logs an error.
**Do** check that the message names what failed (which database, which attempt) without the secret it was given: a rejected URL, token or DSN is reported by key and type, never by value. A response or error is matched to its request before it is used. A deliberate exception to the pattern around it (the one value left unquoted) is explained where the project keeps such notes.

### R7. Assertions prove the claim
**When** the diff adds or changes a test.
**Do** name a wrong result this test would let through. Typical ones: any error accepted where one error is meant; an upper bound with no lower bound; a write whose affected-row count is never checked; a check that runs on a placeholder before the real value arrives; a poll that also succeeds on the bug. A test never depends on two steps finishing inside a short time window. Integration tests that the run did not execute are not evidence: run them, or record the claim as unproven.

### R8. Tests own their data and clean it up
**When** a test writes to anything that outlives it: a shared database or cache, a process-wide registry, the environment, the disk.
**Do** check that it writes only what it created, under a name from the project's unique-name helper. A timestamp or a 32-bit suffix is not unique. Cleanup is registered before the write, checks its own result, and works for every name the test uses. A write to a shared row is a finding even when it writes the same value back. Run the changed tests twice in one process (Go: `-count=2`) and in parallel.

### R9. The project's written rules
**When** always.
**Do** open the project's rule file for each kind of file in the diff (`AGENTS.md` names them) and check the diff line by line against it. Reviewers quote these rules back: the parallel or serial marker on every test, a comment on each request, the test file's name, an integration test for every behaviour change. A rule the run itself adds applies to the run's own diff.

### R10. It works from a clean checkout
**When** the diff adds, moves or generates files, or changes a build, test or compose file.
**Do** run `git status --ignored` on the new paths: a file the code needs and `.gitignore` hides is missing for everyone else. Committed generated output is rebuilt when its source or a dependency changes. Every documented way to start the project works on a fresh machine, not only the make target that prepares it. A missing file that something needs stops it with the path, never with defaults.

### R11. Docs say what the code does
**When** the diff adds or changes a README, a guide, agent rules, a comment or the PR text, or adds a setting or a limit.
**Do** check each statement against the code, and run each command exactly as written. Look for the mode where the statement is false (another storage, another OS, the other database) and either name it or narrow the sentence. A security claim says no more than the mechanism gives. A quick start is safe when pasted as is. Every new setting, and every limit a user can hit, is documented in the same change or in a linked one.

### R12. The PR itself
**When** the run opens a PR.
**Do** check that the title names the change, not the goal. The body follows the project's PR template. Every changed file serves the charter, and an unrelated one (a `.gitignore` line for our own tools included) goes elsewhere. Two changes that could merge separately are two PRs. A red check is fixed or explained in the body. A new dependency on an experimental or test-only API says why.

### R13. A new way in passes the old checks
**When** the diff adds a route, a parameter, an operator or suffix, a join, a tool, an adapter, a cache or an output over data that already has rules.
**Do** list the controls its siblings have (authentication, exposure, table rule, field rule, tenant, limits) and show each one on the new way in, with a test that is refused. Do it for each operation: a rule on reads says nothing about writes, filters, counts or error texts. The check decides on the value the code then uses, what it cannot read is refused, and a missing secret or rule never switches a protection off (`ADVISORY §19`).

## 3. No finding dies in a note

A verifier that notices something has found it, and the next reviewer will find it too. So every line under `## Unclaimed problems` ends with one of these:
- **in this diff:** it becomes a failed claim (§1), whatever its size;
- **out of the charter or already there before the run:** `follow-up`, which the product-reviewer lists under Open follow-ups. In an advisory run, one that concerns the guarantee or the root cause is a row of the map instead (`ADVISORY §11`);
- **not a problem:** `refuted`, with the command or `file:line` that shows it.

"Harmless", "optional hardening" and "unique enough" are none of these. A judgement that a broken rule does no harm today is a failed claim: following the rule is cheaper than defending the exception.

## 4. A fix is a new diff

A fix gets the checks again, on the lines it changed and on what calls them. This holds for a QA loop-back and for a comment on an open PR. For a PR comment, also look for the same problem in the rest of the diff and fix every instance at once, so the next review round has nothing of that kind left.
