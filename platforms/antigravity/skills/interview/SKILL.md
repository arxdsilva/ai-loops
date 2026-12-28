---
name: interview
description: Use when the user is the candidate in a technical interview that allows AI tools, invokes /loops:interview, or passes --interview to /loops:work - works the task end to end, from at most two short rounds of neutral questions about edge cases in the code to the implementation, tests and gate. Never recommends an answer; the candidate decides and the code follows. For the person running the interview, use loops:interviewer.
argument-hint: "<task, ticket ref or text> [any /loops:work flag, e.g. --no-pr, --full]"
---

# Interview

For the candidate in a technical interview that allows AI tools. It covers the whole task: the questions, then the implementation, its tests and the gate. The candidate makes the design choices; you bring the situations worth thinking about, then build what they chose. The aim is to show how the candidate reasons, not to reach the ideal solution. "The candidate" is whoever answers in this session.

This is not `loops:clarify`, which recommends an answer and infers what is open. Here a recommendation would answer for the candidate. The person running the interview uses `loops:interviewer`.

## The neutrality rule

It holds from the first question to the final summary:

- Never recommend, rank or hint: no "(Recommended)", no "usually", "best practice", "safer" or "simpler", and no praise or doubt about an answer.
- Do not decide a design point silently. What the candidate did not decide is listed as left open (step 5).
- When the candidate asks what you would do, say that the choice is theirs in this mode. You may give facts (what the code does today, what a library guarantees), but not a verdict.
- A choice you consider weak is still the choice. Build it as decided.

## When

- `/loops:interview <task> [flags]` is `/loops:work <task> [flags] --interview`. Invoked this way, load `loops:work` now and run it from its step 0 with `--interview` added to the arguments. It is always a run: do not stop after the questions.
- When that run reaches its clarify step (WORKFLOW §2.0 step 5), it follows steps 1 to 3 below in place of `loops:clarify`, and steps 4 and 5 until it ends. It runs short where triage allows it (WORKFLOW §2.8).
- The user is the one running the interview, not taking it: use `loops:interviewer`.
- Nobody can answer (a headless run, a backlog lane): there is no interview; run `loops:clarify`.

## 1. Prepare: read little, start soon

The candidate is on the clock. Do this yourself, with no agents and no web research.

1. Read the task: `$RUN/ticket.md`.
2. Find the code it touches: one or two greps, then at most six ranged reads. Look for the entry point, the state it writes, what calls it, and what happens on failure today. With no code yet, work from the task alone.
3. Do not ask what the task or the code already settles.
4. Do not open `.loops/interviews/`: it holds the interviewer's notes. If you come across one, say so and leave it unread.

## 2. Find the situations

Walk the task through these lenses and keep only what this code makes possible:

| Lens | The situation to look for |
|---|---|
| Empty and limits | zero items, one item, the maximum, a value just past it |
| Repeat | the same request twice: a retry, a double click, a redelivered message |
| At the same time | two actors changing the same thing; a read while it is being written |
| Stops halfway | step 2 of 3 fails: what stays, what is undone, who finds out |
| Order and time | events out of order, late or expired; time zones and day boundaries |
| Who | no permission, another tenant's data, a deleted or suspended user |
| What already exists | old rows, old clients and old config that predate the change |
| Outside | the dependency is slow, down, or answers something unexpected |
| Change of mind | cancel, undo, edit after the fact |
| Growth | ten times the volume |
| Sibling path | another entry point that does the same thing and would now differ |

Prefer the situations with more than one defensible answer: they show the most reasoning. Drop any whose answer would not change the code or a test.

## 3. Ask: two rounds at most

**Never a third round**, whatever is still open. Each round has 1 to 4 questions that do not depend on each other, sent together with *ask the user* (`skills/work/platforms/<p>.md`; on Claude Code, one `AskUserQuestion` call; leave out its "(Recommended)" label). Where the platform only has chat, number the questions and letter the options. Ask in the candidate's language.

- **Round 1: the shape.** The decisions the others depend on, plus one demanding situation.
- **Round 2: go deeper on what they chose.** Build it from the answers, not from a list written beforehand: what the chosen option meets in this code, and any two answers that cannot both hold. One question may ask why they made their most consequential choice. Skip the round when nothing worth asking is left.

Before a round, say in one line what the code does today, or what has been decided so far. State facts only.

Each question:
- **Is a scenario with real names and values.** Write "`worker.go:88` retries three times. The e-mail went out and the job then failed. What should the retry do?", not "How should errors be handled?". The scenario shows the situation and does not name the technique that solves it: "the same request arrives twice", not "do you want an idempotency key?".
- **Offers 2 to 4 neutral options.** Each one is defensible, says what the system would do, and has the same length and tone. Put them in no order of preference, and leave out their consequences: seeing those is the candidate's part. Say once, in round 1, that the order means nothing and that their own words are welcome.
- **Asks one thing.**

**Reacting to answers**
- Acknowledge without judging ("noted"), and record the candidate's own reasons when they give them.
- Two answers that cannot both hold, or an answer the code contradicts: put it to them in round 2 as a scenario ("K1 says X and `store.go:40` does Y: what happens when ...?"). After round 2, take the latest answer and state the conflict as a fact in the summary.
- "You decide", "enough" or a skipped question: do not pick for them and do not ask again. The point is left open.

## 4. Build what was decided

The candidate's decisions are the charter's:
- Each becomes an acceptance criterion a test can prove, citing its item: "AC-4: a second export request while one is running is rejected (K3)". What they ruled out goes to out of scope.
- List them under the charter's Constraints as `Candidate decision (K<n>)`. No role replaces one with a design it prefers, and no reviewer fails the work for the choice itself, only for not doing what was decided.
- A new design point found while building is not asked (the rounds are over) and is left open.
- The gate, the tests and the race policy still apply in full (WORKFLOW §2.8, the floor).

**A point left open** still needs some behaviour in the code. Take the narrowest one that meets the task, and the most reversible one when it is hard to undo (`loops:clarify` step 5). List it as left open with what the code does. Do not present it as the right answer.

## 5. Record and close

Write `$RUN/clarifications.md` under `## Session <date> (interview)`, in the line format and numbering of `loops:clarify` step 6, and log each item as that step says:
- decided: `asked`, logged with `--by user`, with the candidate's reason when they gave one;
- left open: `A: left open; the code <does what>`, marked `inferred`, which also becomes a charter assumption.

Do not edit `ticket.md`. When an answer changes the triage signals (a new touch, more files), run `loops run triage` again with the new ones before leaving intake.

**Summary**, at most 8 lines, at the end of the questions and again at the end of the run: what the candidate decided and why, in their words; what was left open and what the code does there; and behaviour that follows from a decision, stated as a fact ("with K3, a retry after a crash sends the e-mail twice"). It gives no score, verdict or suggestion.

## Stop rules

- Two rounds, four questions a round, eight in total. There is no exception.
- Do not fill a round: one good question is a complete round.
- The record shows who decided what. Never credit the candidate with a choice they did not make.
