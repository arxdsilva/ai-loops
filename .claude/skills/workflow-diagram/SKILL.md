---
name: workflow-diagram
description: Use when asked to draw, document or visualise a multi-step workflow, pipeline or multi-agent process (phases, actors, review loops, quality gates) as a single diagram image. Produces one self-contained SVG, and a PNG on request, in a fixed visual language - phase groups, typed nodes, gates, red loop-backs and a legend - from whatever parts the target system actually has.
---

# Workflow diagram

## Goal

One image that answers, at a glance: what comes in, which phases it goes through, who or what works in each phase, what must be true to leave each phase, where work gets sent back, and what comes out. The style stays the same across systems; the content is whatever the system really has. Never invent structure to fill the template.

## Step 1. Build the model

Read the system's docs or code and fill this model. Every field is optional except `title` and `phases`. Drop what the system does not have; don't add placeholders.

```yaml
title: "<system> workflow"
inputs:            # what starts a run
  - { label: "GitHub issue", sub: "gh", kind: tool }
phases:            # in execution order; 2 to 8
  - name: plan
    nodes:         # top to bottom, in the order things happen
      - { id: planner,  label: "planner", kind: agent }
      - { id: reviewer, label: "plan-reviewer", kind: agent }
      - { id: planmd,   label: "plan.md", kind: artifact, side: true }
    parallel: false        # true: draw a fork bar and a join bar around the agents
    gate: "APPROVE"        # the exit condition, in a few words
loops:             # work sent back
  - { from: reviewer, to: planner, label: "CHANGES", max: 3 }
outputs:
  - { label: "PR", sub: "proofs · decisions", kind: tool }
  - { label: "you review, merge", kind: human }
stores:            # persistent state that phases read or write
  - { id: mem, label: "memory", sub: "lessons", reads: [intake], writes: [reflect] }
always_on:         # cross-cutting machinery: hooks, logging, monitoring
  - { label: "hooks on every tool call", sub: "guard · format · trace", kind: hook }
```

### Mapping concepts

| The system has… | Model it as |
|---|---|
| An AI agent, a person doing a step, a CI job, a service | `agent` (use `human` when it's the end user making a choice) |
| A CLI command, a script, a slash command | `command` |
| An external tool, API or CLI the actors call | `tool` |
| A connector or plugin protocol (MCP, webhooks) | `mcp` |
| A file or document a step produces | `artifact` |
| A database, log, memory or cache | `store` |
| A checkpoint, approval, test suite or "definition of done" | the phase's `gate` |
| Several copies of one actor running in parallel | `agent` with `stack: true` and "×n" in the label |
| A review that can reject | a `loops` entry, with its max rounds if there is a limit |

If a phase has no explicit exit condition, use its main output ("plan written") as the gate. If nothing is ever sent back, draw no loops. Merge phases rather than going past 8.

## Step 2. Lay it out

- **Canvas:** 1500 px wide; height follows from the rows. White background, flat, with no shadows or gradients.
- **Title:** top-left, bold, 26 px.
- **Rows:**
  - 4 phases or fewer: one row, with inputs on the left and outputs on the right.
  - 5 to 8: two rows. Inputs plus the first half of the phases go in row 1 (plus stores on the far right); the rest go in row 2 (plus outputs before the last phase).
- **Group:** one per phase. It is a rounded container with a pale tint of the phase color, a 1.5 px border in that color, and a pill tab on its top-left edge holding the phase name (monospace, white on the phase color). `inputs`, `outputs` and `stores` use neutral gray dashed containers.
- **Inside a group:**
  - Nodes stack vertically in order. `side: true` nodes (artifacts, tools, human checkpoints) go to the right of the node they belong to.
  - The gate always sits at the bottom.
  - Leave at least 12 px between nodes and 8 px padding inside boxes.
- **Main flow:**
  - Each gate connects to the first node of the next phase.
  - Between rows, route the edge horizontally through the gap between the rows.
- **Loops:** red dashed edges going back. Label each one "<label> · max <n>" (or just "<label>"), bold red on a white patch, placed near the loop's midpoint. A loop that spans phases routes below the row.
- **Stores:** dotted gray edges to the phases that read or write them, labeled with the verb or the call name.
- **Always-on:** a strip under the last row with a small gray heading "always on", chained left to right (for example hook → log store → views → a global gate).
- **Legend:** last, after a thin divider. List **only the node and edge kinds the diagram uses**. Each entry has a small sample shape and a label.

## Step 3. Style tokens

Phase colors go to phases in order: `#334155 #2563eb #7c3aed #0891b2 #16a34a #ea580c #db2777 #0f766e`.
Other colors: ink `#0f172a`, muted text `#475569`, tool `#0d9488`, mcp `#0369a1`, store `#64748b`, hook `#b45309`, loop `#dc2626`.
Fonts: system sans (`-apple-system, Inter, Helvetica, Arial`) for names; monospace (`ui-monospace, SFMono-Regular, Menlo`) for commands, file names and group tabs.

| Kind | Shape |
|---|---|
| agent | Rounded rect, fill = phase color at ~10% tint, a 5 px left bar in the phase color, bold title, optional subtitle. With `stack`, add 2 offset copies behind it. |
| command | White rounded rect, dark 1.5 px border, monospace text. |
| gate | Elongated hexagon, white, dark 2 px border, a shield-with-check icon at left, bold text. |
| artifact | Light gray rect with a folded top-right corner, monospace text. |
| store | Gray cylinder. |
| tool | Rounded rect, dashed teal border, teal bold title. |
| mcp | Rounded rect, dashed blue border, small filled "MCP" badge on its top-right corner (rename the badge to the protocol). |
| human | Pill with a person icon at left. |
| hook | Pale yellow rect with a thick amber top bar. |

| Edge | Style |
|---|---|
| flow | Solid `#334155`, 1.8 px |
| loop (sent back) | Dashed `#dc2626` (7 5), 1.8 px |
| uses a tool / service | Dash-dot teal (8 3 2 3), 1.5 px |
| reads / writes | Dotted `#94a3b8` (2 3), 1.5 px |

All edges have arrowheads in their own color, take orthogonal routes with rounded corners, and never cross a node's text.

## Step 4. Render

- **Preferred:** write a small script (Python, JS or Go, stdlib only) that holds the model and the coordinates and writes the SVG. Re-running it after a change keeps the layout stable, and diffs stay readable.
- **For a one-off:** write the SVG by hand from the model.
- **PNG on request:** screenshot the SVG at 2x with headless Chrome (`--headless=new --screenshot --window-size=<w>,<h> --force-device-scale-factor=2`), or use `rsvg-convert -z 2`.
- **Alt text:** write a one-paragraph description of the whole flow wherever the image is embedded.

## Step 5. Check before you hand it over

- Every label matches the model exactly, and no text overflows its box (shrink the font to fit, never below 10 px).
- Every phase has a gate, and every gate has an edge out (except the last one).
- Every loop has a label and points backwards.
- The legend lists exactly the kinds in use, no more and no fewer.
- Nothing in the diagram is absent from the system. If you had to guess, say which parts in your reply.
- Look at the rendered PNG once before handing it over: a layout bug is obvious in the image and invisible in the code.

## Minimal example (3 phases, no stores, no always-on)

```yaml
title: "content pipeline"
inputs: [{ label: "brief", kind: human }]
phases:
  - name: draft
    nodes: [{ id: writer, label: "writer", kind: agent }, { id: d, label: "draft.md", kind: artifact, side: true }]
    gate: "draft complete"
  - name: review
    nodes: [{ id: editor, label: "editor", kind: agent }, { id: lint, label: "style check", kind: command }]
    gate: "approved"
  - name: publish
    nodes: [{ id: cms, label: "CMS", kind: tool }]
    gate: "live"
loops: [{ from: editor, to: writer, label: "edits", max: 2 }]
outputs: [{ label: "article URL", kind: tool }]
```

This gives one row: input → three phase groups → output, with one red loop from editor to writer labeled "edits · max 2", and a legend showing human, agent, artifact, command, tool, gate, flow and sent back.
