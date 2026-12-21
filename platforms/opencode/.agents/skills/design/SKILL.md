---
name: design
description: Use when a loops run changes what a user sees - templates, CSS, HTML, components or page layout (triage touch `ui`) - to make a static mockup, desktop and phone screenshots and a fixed self-critique before any implementation, and to reuse the same screenshots as before/after proof.
---

# UI design

The place in the run is `specs/WORKFLOW.md §2.8` (triage step `mockup`, touch `ui`) and the proof is `§2.5`. This skill is the how-to. The lead runs it after the plan is approved and before `loops run phase implement`. It writes no production code: the output is a mockup, screenshots and a list of open points.

## Load

- The ticket and `charter.md`: the subject, the audience and the ACs the screen serves.
- The project's own CSS, templates and tokens (colours, type scale, spacing, breakpoints). Read only the files the change touches, plus the one stylesheet they share.
- The plan's lanes that own the UI files, so the mockup matches what will be built.
- `skills/lang-<id>` only when a template engine's escaping or build step changes how the page is rendered.

## Rules

- **Keep the look.** Do not redesign. Reuse the project's palette, type, spacing and components; a new token or font needs a written reason (step 2). A redesign is a charter item the user asked for, never an inference.
- **Real CSS.** The mockup links the project's real stylesheet, so a screenshot shows what the browser will draw. No framework, build step or CDN added for a mockup.
- **No invented content.** Use the real titles, images and copy of the ticket or of existing pages. Mark any placeholder as one in the mockup and in the notes.
- **One screen, one job.** Name the single thing a visitor should do or learn on the screen, and judge every choice against it.

## Procedure

0. **Tools.** Pick the screenshot tool as the Tools section says and name it.
1. **Brief.** Write `$RUN/research/design.md`: the subject, the audience, the one job of the screen, the ACs it serves and the states it must handle (empty, long title, missing image, error). At most 20 lines.
2. **Token plan.** In the same file, list the existing tokens and components the change reuses, as `name: value (file:line)`. List each new one with its reason, or write `none`.
3. **Before.** When the screen already exists, capture it from the unchanged code (step 5, same sizes) as `proofs/ui/AC-<n>-<screen>-before-{desktop,phone}.png`, `<screen>` as in `mockups/<screen>/`, so two screens of one AC never share a file. A new screen has no before pair.
4. **Mockup.** Write static HTML in `$RUN/mockups/<screen>/index.html` that links the project's stylesheet and shows the new layout with real content and each state from the brief. Variants (at most 2) sit side by side as `a.html` and `b.html`; name your pick in one sentence.
5. **Capture.** With Playwright (the browser tools of the session, or `npx playwright screenshot`), save `$RUN/mockups/<screen>/{desktop,phone}.png` at 1280 px and 390 px wide, full page. Look at each image; a file that exists proves nothing. No screenshot tool after the Tools section's steps: the fallback there applies. Never skip the self-critique, and the approval still needs a human looking at whatever there is to see, such as the HTML file.
6. **Self-critique.** Check every item against the screenshots; each is passed or listed as open with a one-line fix:
   - hierarchy: the first thing read is the subject, then the action, then the chrome;
   - image crop: the subject and the title are not cut; the crop holds at both widths;
   - overlap: text does not sit on a busy part of an image or run off its card;
   - contrast: text and controls meet the floor below, over images too;
   - wrapping: long titles, long words and numbers wrap or truncate on purpose at 390 px, with no horizontal scroll;
   - states: empty, long-title, missing-image and error are shown, not assumed;
   - consistency: spacing, radius and type match the neighbouring screens.
7. **Hand over.** Tell the lead the mockup path, the two screenshots and the open points. The lead shows them to the user, always, whatever the checkpoints say (WORKFLOW §2.2): the approval is human and never the lead's decision. The user approves or asks for changes, and a change is a new mockup, not a code edit. Record the answer with `loops run decide --by user --topic mockup --note "<answer>"`; `loops run phase implement` refuses without it. An unattended backlog lane cannot ask: it records `needs-human` and ends `abandoned` (BACKLOG §4).

## Accessibility floor

- Text contrast at least 4.5:1 (3:1 for text of 24 px or 19 px bold and above, and for icons and control borders) per WCAG 2.2 AA (`1.4.3`, `1.4.11`).
- Touch targets at least 44 by 44 CSS px (WCAG 2.2 AA asks 24 by 24, `2.5.8`; take the larger); visible keyboard focus (`2.4.7`).
- Every informative image has alt text that says what it shows; a decorative one has `alt=""`.
- The page works at 320 px wide and at 200 % zoom without losing content (`1.4.4`, `1.4.10`).
- Meaning never rests on colour alone; motion respects `prefers-reduced-motion`.

## After implement

The `product-reviewer` takes the same screenshots of the changed build with the same sizes, saves them as `proofs/ui/AC-<n>-<screen>-after-{desktop,phone}.png`, and shows each before and after pair side by side in `pr.md`, linked from where WORKFLOW §2.5 step 3 publishes them (`agents/product-reviewer.md`). A new screen's before cells say `new screen`. A difference from the approved mockup is named in the PR body, with the file path.

## Tools

Step 5 needs a tool that opens a page and saves a screenshot. In priority order:

| # | Tool | Used for | Detect | Install |
|---|---|---|---|---|
| 1 | A browser MCP the session already has: Playwright MCP (`@playwright/mcp`), the Chrome extension tools or another browser tool | open the mockup, resize, screenshot | the session's tool list has a screenshot action (for example `browser_take_screenshot`) | the user adds the MCP server to their own client; this plugin ships none |
| 2 | Playwright CLI | `npx playwright screenshot --viewport-size=1280,800 --full-page <url or file:///…/index.html> out.png`, then `390,844` | `npx playwright --version` | `npm i -D @playwright/test` or `npx playwright install chromium` (downloads a Chromium build) |
| 3 | A local static server, only when the browser refuses `file://` | serve `$RUN/mockups/` | `python3 --version` | `python3 -m http.server --directory <dir> <port>` (stdlib, nothing to install) |
| 4 | An editable design tool (Penpot, self-hosted with Docker) | only when the user asks for an editable design file | `docker --version` | the user's call; never proposed unasked |

Rules:
- Before step 1, check which of rows 1 and 2 exist and say which one the run uses (`loops run decide --topic design --note "screenshots: <tool>"`).
- None exists: ask the user whether to install row 2, naming the command and what it downloads. Install only after a yes. On no, continue with the fallback: the HTML mockup the user opens themselves, recorded as `loops run decide --topic design --note "screenshots: none, <reason>"`. That decision stands in for every screenshot of the run: the product-reviewer takes none either and the PR says so (WORKFLOW §2.5 step 3). The approval (step 7) is still required.
- An unattended backlog lane never installs and never asks: it records the missing tool in its `needs-human` note (BACKLOG §4).

## Optional inspiration

Anthropic's `frontend-design` skill (Apache-2.0, `anthropics/skills`) is a good source of aesthetic direction for a new look. Read it, do not copy it into a run: this skill keeps the project's existing design unless the charter asks for a new one.

## Done when

`research/design.md`, the mockup and both screenshots exist (or the `design` decision says `screenshots: none`), every critique item is passed or listed as open, and the user's approval is recorded.
