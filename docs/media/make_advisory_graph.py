#!/usr/bin/env python3
"""Generate the backlog-advisory workflow graph (static SVG).

Usage: make_advisory_graph.py <out_dir>   (Python 3.12+)
Writes loops-advisory-graph.svg: how /loops:backlog-advisory takes unpublished
GitHub security advisories through private lanes (specs/BACKLOG-ADVISORY.md).
Shapes, colours and edge routing come from make_workflow_graph.py.
"""
import sys

import make_workflow_graph as g
from make_workflow_graph import INK, MONO, MUTED, W, edge, group, node, txt

for shared in (g.N, g.ORDER, g.EDGES, g.GROUPS, g.LABELS):
    shared.clear()

QUEUE, FORK, LANE, SETTLE, PUBLISH, YOU = (
    "1 queue", "2 private fork", "3 lane: /loops:work in the clone", "4 settle", "5 publish", "you decide")
g.PH.update({QUEUE: "#334155", FORK: "#2563eb", LANE: "#7c3aed", SETTLE: "#0891b2", PUBLISH: "#16a34a", YOU: "#ea580c"})
HAND = g.PH[YOU]
g.EDGE["hand"] = (HAND, 1.8, "", "handed to you")
g.EDGE["loop"] = (g.RED, 1.8, "7 5", "sent back")

R1, R2, GH1, GH2 = 88, 528, 360, 316

# input
group("input", 16, R1, 196, GH1)
node("adv", "tool", 30, R1 + 44, 168, 62, "security advisories", "unpublished:|triage · draft")
node("verdict", "art", 30, R1 + 152, 168, 32, "verify/<GHSA>.md")
node("human", "human", 30, R1 + 238, 168, 36, "--human <login>")
NOTES = [(114, R1 + 202, "verdict files, optional"), (114, R1 + 292, "owns every hand-off")]

# 1 queue
group(QUEUE, 238, R1, 300, GH1)
node("sup", "agent", 254, R1 + 40, 268, 48, "supervisor", "your session: fills lanes, edits no code", g.PH[QUEUE])
node("sync", "loops", 254, R1 + 112, 268, 46, "loops backlog sync", "--source advisories")
node("todo", "art", 254, R1 + 186, 128, 30, "queue: adv-<n>")
node("skip", "art", 394, R1 + 186, 128, 30, "skip list")
NOTES += [(318, R1 + 234, "not fixed, partial"), (318, R1 + 250, "or unverified"),
          (458, R1 + 234, "fixed, invalid,"), (458, R1 + 250, "duplicate, unreadable")]
node("g1", "gate", 264, R1 + 292, 248, 42, "highest severity first")
edge("adv", "sync", "link", ("r", 0.5), ("l", 0.35), via=[("x", 225)])
edge("verdict", "sync", "data", ("r", 0.5), ("l", 0.75), via=[("x", 225)])
edge("sup", "sync", "flow", ("b", 0.5), ("t", 0.5))
edge("sync", "todo", "data", ("b", 64 / 268), ("t", 0.5))
edge("sync", "skip", "data", ("b", 204 / 268), ("t", 0.5))

# 2 private fork
group(FORK, 564, R1, 300, GH1)
node("work", "loops", 580, R1 + 40, 268, 48, "loops backlog work", "one process per lane, claims one adv-<n>")
node("fork", "tool", 580, R1 + 108, 268, 50, "temporary private fork", "found, or created on GitHub")
node("clone", "tool", 580, R1 + 178, 268, 50, "git clone", "origin is the fork, not your repository")
node("ticket", "art", 580, R1 + 246, 268, 30, "ticket.md (ids withheld)")
node("g2", "gate", 604, R1 + 294, 220, 42, "usable private fork")
edge("g1", "work", "flow", ("r", 0.5), ("l", 0.5), via=[("x", 551)])
edge("work", "fork", "flow", ("b", 0.5), ("t", 0.5))
edge("fork", "clone", "flow", ("b", 0.5), ("t", 0.5))
edge("clone", "ticket", "data", ("b", 0.5), ("t", 0.5))
edge("ticket", "g2", "flow", ("b", 0.5), ("t", 0.5))

# 3 lane
C = g.PH[LANE]
group(LANE, 890, R1, 594, GH1)
node("code", "agent", 908, R1 + 44, 172, 54, "code-researcher", "maps the broken guarantee", C)
node("plan", "agent", 1101, R1 + 44, 172, 54, "planner", "then plan-reviewer", C)
node("eng", "stack", 1294, R1 + 44, 168, 54, "engineers ×n", "failing tests first", C)
node("surface", "art", 922, R1 + 114, 144, 28, "surface.md")
node("prod", "agent", 908, R1 + 186, 172, 54, "product-reviewer", "proof, neutral commit", C)
node("bypass", "agent", 1101, R1 + 186, 172, 54, "bypass-tester", "fresh attacker per round", C)
node("qa", "agent", 1294, R1 + 186, 168, 54, "QA agents", "claims · quality · security", C)
node("prmd", "art", 922, R1 + 256, 144, 28, "pr.md · out.md")
node("g3", "gate", 1094, R1 + 294, 270, 42, "every place decided, no bypass")
edge("g2", "code", "flow", ("r", 0.5), ("l", 0.5), via=[("x", 877)])
edge("code", "plan", "flow")
edge("plan", "eng", "flow")
edge("eng", "qa", "flow", ("b", 0.5), ("t", 0.5))
edge("qa", "bypass", "flow", ("l", 0.5), ("r", 0.5))
edge("bypass", "prod", "flow", ("l", 0.5), ("r", 0.5))
edge("bypass", "plan", "loop", ("t", 0.5), ("b", 0.5), label="bypass found: replan", lpos=(1187, R1 + 142))
edge("code", "surface", "data", ("b", 0.5), ("t", 0.5))
edge("prod", "prmd", "data", ("b", 0.5), ("t", 0.5))
edge("prmd", "g3", "flow", ("r", 0.5), ("l", 0.5), via=[("x", 1080)])

# 4 settle (row 2 reads right to left)
group(SETTLE, 974, R2, 510, GH2)
node("rules", "table", 990, R2 + 36, 478, 204, "loops backlog judges the ended lane")
RULES = [("needs-human decision, or the lane opened a PR", "you", HAND),
         ("the reporter has an open PR, or a risk remains", "you", HAND),
         ("run not done, or no commit", "retry, 2 attempts by default", g.RED),
         ("leftover uncommitted files", "you", HAND),
         ("an advisory id, title or exploit in the text", "you", HAND)]
node("g4", "gate", 1104, R2 + 256, 250, 42, "none of these found")
edge("g3", "rules", "flow", ("b", 0.5), ("t", (1229 - 990) / 478))
edge("rules", "g4", "flow", ("b", 0.5), ("t", 0.5))

# 5 publish
group(PUBLISH, 700, R2, 248, GH2)
node("push", "tool", 716, R2 + 44, 216, 54, "git push to the fork", "the checked commit, never forced")
node("pr", "tool", 716, R2 + 128, 216, 54, "open the pull request", "inside the private fork")
node("g5", "gate", 730, R2 + 256, 188, 42, "adv-<n> done")
edge("g4", "push", "flow", ("l", 0.5), ("r", 0.5), via=[("x", 961)])
edge("push", "pr", "flow", ("b", 0.5), ("t", 0.5))
edge("pr", "g5", "flow", ("b", 0.5), ("t", 0.5))

NOTES.append((824, R2 + 206, "an error here is handed to you"))

# output
group("output", 450, R2, 224, GH2)
node("merge", "human", 464, R2 + 40, 196, 38, "review and merge")
node("o1", "art", 464, R2 + 138, 196, 28, "out/<GHSA>.md")
node("o2", "art", 464, R2 + 174, 196, 28, "findings/<GHSA>.md")
node("o3", "loops", 464, R2 + 254, 196, 46, "loops backlog summary", "15 lines at most")
NOTES += [(562, R2 + 96, "on the advisory page;"), (562, R2 + 112, "merging discloses the issue"),
          (562, R2 + 222, "kept in .loops/advisories/")]
edge("g5", "merge", "flow", ("l", 0.5), ("r", 0.5), via=[("x", 682)])
edge("pr", "o1", "data", ("l", 0.5), ("r", 0.5))

# you decide
group(YOU, 16, R2, 408, GH2)
node("read", "human", 32, R2 + 42, 376, 38, "read the reason in out/<GHSA>.md")
node("fix", "loops", 32, R2 + 110, 376, 48, "finish adv-<n> --status queued --note", "fix it: the note reaches the next lane's ticket")
node("accept", "loops", 32, R2 + 172, 376, 48, "finish adv-<n> --accept S2 --note", "accept the remaining risk: checks repeat, then publish")
node("close", "loops", 32, R2 + 234, 376, 48, "finish adv-<n> --status done | skipped", "you handled it by hand, or it needs no work")
edge("read", "fix", "flow", ("b", 0.5), ("t", 0.5))

GAP = R2 - 13
edge("g2", "read", "hand", ("b", 0.5), ("t", 0.93), via=[("y", GAP - 14)], label="no usable fork", lpos=(560, GAP - 14))
edge("rules", "g1", "loop", ("t", 0.34), ("b", 0.5), via=[("y", GAP - 42)])
g.LABELS.append((880, GAP - 42, "failed: queued again", g.RED, "middle"))
edge("fix", "g1", "loop", ("r", 0.5), ("b", 0.2), via=[("x", 416), ("y", GAP - 26)])
edge("rules", "read", "hand", ("l", 0.5), ("l", 0.5), via=[("x", 982), ("y", R2 + GH2 + 40), ("x", 8)], label="handed to you",
     lpos=(560, R2 + GH2 + 40))
edge("accept", "push", "flow", ("r", 0.5), ("l", 0.5), via=[("x", 437), ("y", R2 + GH2 + 16), ("x", 692)])

# always on
AY = R2 + GH2 + 88
node("env", "hook", 16, AY, 560, 52, "every lane runs closed off",
     "no forge login · git can't reach any remote · no web or MCP tools · not an OS sandbox")
node("allow", "hook", 606, AY, 470, 52, "allow-list on every gh call",
     "read advisories · create the fork · open the PR inside it")
node("never", "gate", 1106, AY + 3, 378, 46, "your public repository is never written")
edge("env", "allow", "flow")
edge("allow", "never", "flow")
LY = AY + 96
H = LY + 62


def draw_table(n):
    out = [f'<rect x="{n.x}" y="{n.y}" width="{n.w}" height="{n.h}" rx="3" fill="#f8fafc" stroke="#0f172a" stroke-width="1.4"/>',
           txt(n.x + 14, n.y + 25, n.title, 14.5, INK, "700", "start"),
           txt(n.x + n.w - 14, n.y + 25, "goes to", 12.5, MUTED, "600", "end")]
    for i, (found, goes, color) in enumerate(RULES):
        y = n.y + 38 + i * 32
        out.append(f'<line x1="{n.x + 10}" y1="{y}" x2="{n.x + n.w - 10}" y2="{y}" stroke="#e2e8f0"/>'
                   + txt(n.x + 14, y + 21, f"{i + 1}  {found}", 13.5, INK, "500", "start")
                   + txt(n.x + n.w - 14, y + 21, goes, 13.5, color, "700", "end"))
    return "".join(out)


def legend(y):
    out, x = [f'<line x1="16" y1="{y - 24}" x2="{W - 16}" y2="{y - 24}" stroke="#e2e8f0"/>'], 16
    box = lambda fill, stroke, rx, extra="": (f'<rect x="{x}" y="{y - 9}" width="26" height="18" rx="{rx}" fill="{fill}" '
                                              f'stroke="{stroke}" stroke-width="1.5"{extra}/>')
    for kind, name in (("agent", "agent"), ("loops", "loops command"), ("gate", "gate: must pass"), ("art", "file"),
                       ("tool", "git / GitHub"), ("human", "you"), ("hook", "guard")):
        out.append({
            "agent": lambda: box(g.tint(C, 0.1), C, 4) + f'<rect x="{x}" y="{y - 7}" width="5" height="14" fill="{C}"/>',
            "loops": lambda: box("#f8fafc", "#0f172a", 2),
            "gate": lambda: f'<polygon points="{x + 6},{y - 9} {x + 20},{y - 9} {x + 26},{y} {x + 20},{y + 9} {x + 6},{y + 9} {x},{y}" '
                            'fill="#fff" stroke="#0f172a" stroke-width="1.8"/>',
            "art": lambda: f'<path d="M{x} {y - 9} H{x + 20} L{x + 26} {y - 3} V{y + 9} H{x} Z" fill="#f1f5f9" stroke="#94a3b8" stroke-width="1.3"/>',
            "tool": lambda: box("#fff", g.TOOL, 9, ' stroke-dasharray="4 2"'),
            "human": lambda: box("#fff", "#111827", 9),
            "hook": lambda: box("#fffbeb", g.HOOK, 2) + f'<rect x="{x}" y="{y - 9}" width="26" height="4" fill="{g.HOOK}"/>',
        }[kind]() + txt(x + 34, y + 5, name, 14, INK, "500", "start"))
        x += 34 + len(name) * 7.6 + 22
    x, y = 16, y + 32
    for kind, (color, width, dash, name) in g.EDGE.items():
        da = f' stroke-dasharray="{dash}"' if dash else ""
        out.append(f'<path d="M{x} {y} H{x + 40}" stroke="{color}" stroke-width="{width}"{da} marker-end="url(#m-{kind})"/>'
                   + txt(x + 50, y + 5, name, 14, INK, "500", "start"))
        x += 50 + len(name) * 7.6 + 30
    return "".join(out)


def render():
    alt = ("backlog-advisory workflow: unpublished GitHub security advisories are queued by severity. Each lane finds or creates "
           "the advisory's temporary private fork, clones it and runs /loops:work there: research, plan, implement, QA, an "
           "independent bypass attack and a neutral commit. loops backlog then judges the lane, pushes to the private fork and "
           "opens a pull request inside it. A failed lane is queued again, at most 2 attempts; every other problem is handed to "
           "you. The public repository is never written, and you merge and publish.")
    p = [f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {W} {H}" width="{W}" height="{H}" role="img" aria-label="{alt}">',
         "<title>backlog-advisory workflow</title><defs>"]
    for k, (color, *_r) in g.EDGE.items():
        p.append(f'<marker id="m-{k}" viewBox="0 0 10 10" refX="8.5" refY="5" markerWidth="7" markerHeight="7" '
                 f'orient="auto-start-reverse"><path d="M0 0 L10 5 L0 10 z" fill="{color}"/></marker>')
    p.append(f'</defs><rect width="{W}" height="{H}" fill="{g.BG}"/>')
    p.append(txt(16, 40, "/loops:backlog-advisory workflow", 26, INK, "800", "start"))
    p.extend(g.draw_group(*x) for x in g.GROUPS)
    drawn = [g.edge_svg(e) for e in g.EDGES]
    p.extend(d for d, _ in drawn)
    p.extend(draw_table(n) if n.kind == "table" else g.draw(n) for n in g.ORDER)
    p.append(f'<rect x="729" y="{R2 + 195}" width="190" height="15" fill="{g.tint(g.PH[PUBLISH], 0.05)}"/>')  # clears the edge behind the note
    p.extend(txt(x, y, s, 12.5, MUTED, "500") for x, y, s in NOTES)
    p.extend(l for _, l in drawn)
    p.extend(g.label_svg(*l) for l in g.LABELS)
    p.append(txt(16, AY - 14, "always on", 14, MUTED, "800", "start"))
    p.append(legend(LY))
    p.append("</svg>")
    return "\n".join(p)


if __name__ == "__main__":
    out = sys.argv[1] if len(sys.argv) > 1 else "."
    with open(f"{out}/loops-advisory-graph.svg", "w") as f:
        f.write(render())
    print(f"{out}/loops-advisory-graph.svg  {W}x{H}")
