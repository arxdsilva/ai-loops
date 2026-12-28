#!/usr/bin/env python3
"""Generate the interview mode workflow graph (static SVG).

Usage: make_interview_graph.py <out_dir>   (Python 3.12+)
Writes loops-interview-graph.svg: how /loops:work --interview asks two rounds of
neutral questions and builds what the candidate decided (skills/interview).
Shapes, colours and edge routing come from make_workflow_graph.py.
"""
import sys

import make_workflow_graph as g
from make_workflow_graph import INK, MUTED, W, edge, group, node, txt

for shared in (g.N, g.ORDER, g.EDGES, g.GROUPS, g.LABELS):
    shared.clear()
g.EDGE.pop("link")
g.EDGE["loop"] = (g.RED, 1.8, "7 5", "sent back")

READ, ONE, TWO, RECORD, BUILD = ("1 read the code", "2 round 1: the shape", "3 round 2: go deeper",
                                 "4 record the decisions", "5 build what was decided")
g.PH.update({READ: "#334155", ONE: "#2563eb", TWO: "#7c3aed", RECORD: "#0891b2", BUILD: "#16a34a"})
PICK = "#ea580c"

R1, R2, GH1, GH2 = 88, 548, 376, 292
NOTES = []

# input
group("input", 16, R1, 184, GH1)
node("task", "tool", 30, R1 + 40, 156, 58, "the task", "issue or plain text")
node("cand", "human", 30, R1 + 192, 156, 38, "candidate")
NOTES += [(108, R1 + 252, "works with AI tools,"), (108, R1 + 268, "makes every choice")]

# 1 read the code
C1 = g.PH[READ]
group(READ, 226, R1, 268, GH1)
node("triage", "loops", 242, R1 + 44, 236, 50, "loops run triage", "short where the task allows it")
node("lead", "agent", 242, R1 + 120, 236, 54, "lead", "a few reads, no other agents", C1)
node("lenses", "lenses", 242, R1 + 196, 236, 100, "situations this code allows")
node("g1", "gate", 248, R1 + 318, 224, 42, "worth asking")
edge("task", "triage", "flow", ("r", 0.5), ("l", 0.5))
edge("triage", "lead", "flow", ("b", 0.5), ("t", 0.5))
edge("lead", "lenses", "flow", ("b", 0.5), ("t", 0.5))
edge("lenses", "g1", "flow", ("b", 0.5), ("t", 0.5))

# 2 and 3: the rounds, each a sample question card
CARDS = {
    "q1": (["worker.go:88 retries three times. The e-mail went", "out and the job then failed.",
            "What should the retry do?"],
           ["Send the e-mail again", "Skip the e-mail, finish the job", "Stop and report the job"], 1),
    "q2": (["You chose to skip it. Two workers pick up the same", "job, and neither sees a sent e-mail yet.",
            "What happens?"],
           ["Both send it", "One sends it, the other waits", "One sends it, the other gives up"], 2),
}
for phase, x, q, h, gate, title in ((ONE, 520, "q1", "a1", "g2", "answers in"), (TWO, 1014, "q2", "a2", "g3", "never a third round")):
    group(phase, x, R1, 470, GH1)
    node(q, "card", x + 16, R1 + 40, 438, 236, "", color=g.PH[phase])
    node(h, "human", x + 16, R1 + 320, 190, 38, "candidate decides")
    node(gate, "gate", x + 232, R1 + 318, 222, 42, title)
    edge(q, h, "flow", ("b", 95 / 438), ("t", 0.5))
    edge(h, gate, "flow")
edge("g1", "q1", "flow", ("r", 0.5), ("l", 0.5), via=[("x", 507)])
edge("g2", "q2", "flow", ("r", 0.5), ("l", 0.5), via=[("x", 1002)])
NOTES += [(863, R1 + 301, "1 to 4 questions, sent together"), (1357, R1 + 301, "built from the answers to round 1")]

# 4 record
group(RECORD, 16, R2, 520, GH2)
node("rules", "table", 32, R2 + 40, 488, 142, "clarifications.md: who decided what")
RULES = [("decided", "an acceptance criterion with a test"),
         ("ruled out", "out of scope, nobody builds it"),
         ("not decided", "left open, with what the code does")]
node("g4", "gate", 146, R2 + 206, 260, 42, "decisions in the charter")
edge("rules", "g4", "flow", ("b", 0.5), ("t", 0.5))
NOTES.append((276, R2 + 272, "/loops:interview stops here: questions only"))

# 5 build
C5 = g.PH[BUILD]
group(BUILD, 566, R2, 584, GH2)
node("charter", "art", 584, R2 + 62, 148, 32, "charter.md")
node("eng", "agent", 774, R2 + 48, 166, 60, "lead or engineers", "the choice, as decided", C5)
node("gatecmd", "loops", 982, R2 + 48, 150, 60, "loops gate", "in full")
node("g5", "gate", 962, R2 + 206, 170, 42, "gate green")
edge("g4", "charter", "flow", ("r", 0.5), ("l", 0.5), via=[("x", 551)])
edge("charter", "eng", "flow")
edge("eng", "gatecmd", "flow")
edge("gatecmd", "g5", "flow", ("b", 0.5), ("t", (1057 - 962) / 170))
edge("gatecmd", "eng", "loop", ("b", 0.2), ("b", 0.5), via=[("y", R2 + 150)], label="red: fix", lpos=(934, R2 + 150))
NOTES += [(738, R2 + 212, "No role swaps a choice for a design it prefers."),
          (738, R2 + 230, "Bigger tasks run the full loops workflow.")]

# output
group("output", 1180, R2, 304, GH2)
node("pr", "tool", 1196, R2 + 48, 272, 54, "pull request", "tests prove each decision")
node("sum", "art", 1196, R2 + 130, 272, 32, "summary")
NOTES += [(1332, R2 + 186, "decisions, in the candidate's words"), (1332, R2 + 206, "points left open"),
          (1332, R2 + 226, "what follows from each choice, as facts"), (1332, R2 + 256, "no score, no verdict")]
edge("g5", "pr", "flow", ("r", 0.5), ("l", 0.5), via=[("x", 1165)])
edge("pr", "sum", "data", ("b", 0.5), ("t", 0.5))

GAP = R1 + GH1
edge("g3", "rules", "flow", ("b", 0.5), ("t", 0.84), via=[("y", GAP + 50)])
edge("a1", "rules", "flow", ("b", 0.5), ("t", 0.62), via=[("y", GAP + 22)], label="\"enough\", or nothing left to ask", lpos=(487, GAP + 22))

# always on
AY = R2 + GH2 + 48
node("neutral", "hook", 16, AY, 560, 52, "nothing is recommended",
     "no ranking, hints or praise · options are neutral, their consequences are not shown")
node("limit", "hook", 606, AY, 440, 52, "two rounds at most", "up to 4 questions each · \"enough\" ends it at any point")
node("owner", "gate", 1076, AY + 3, 408, 46, "every choice is the candidate's")
edge("neutral", "limit", "flow")
edge("limit", "owner", "flow")
LY = AY + 96
H = LY + 62


def draw_card(n):
    question, options, pick = CARDS[n.id]
    out = [f'<rect x="{n.x}" y="{n.y}" width="{n.w}" height="{n.h}" rx="10" fill="#fff" stroke="{n.color}" stroke-width="1.6"/>']
    for i, line in enumerate(question):
        out.append(txt(n.x + 18, n.y + 28 + i * 21, line, 15.5, INK, "700", "start"))
    for i, option in enumerate(options):
        y, picked = n.y + 88 + i * 47, i == pick
        stroke, width = (PICK, 2.2) if picked else ("#cbd5e1", 1.4)
        out.append(f'<rect x="{n.x + 16}" y="{y}" width="{n.w - 32}" height="37" rx="7" fill="#fff" stroke="{stroke}" stroke-width="{width}"/>'
                   f'<circle cx="{n.x + 37}" cy="{y + 18.5}" r="7" fill="#fff" stroke="{PICK if picked else "#94a3b8"}" stroke-width="1.8"/>')
        if picked:
            out.append(f'<circle cx="{n.x + 37}" cy="{y + 18.5}" r="3.6" fill="{PICK}"/>')
        out.append(txt(n.x + 56, y + 24, option, 14.5, INK, "500", "start"))
    return "".join(out)


def draw_lenses(n):
    out = [f'<rect x="{n.x}" y="{n.y}" width="{n.w}" height="{n.h}" rx="8" fill="#fff" stroke="#94a3b8" stroke-width="1.3"/>',
           txt(n.x + n.w / 2, n.y + 22, n.title, 13.5, INK, "700")]
    for i, line in enumerate(("same request twice · two at once", "fails halfway · late or out of order", "no permission · old data · 10×")):
        out.append(txt(n.x + n.w / 2, n.y + 45 + i * 20, line, 12.5, MUTED, "500"))
    return "".join(out)


def draw_table(n):
    out = [f'<rect x="{n.x}" y="{n.y}" width="{n.w}" height="{n.h}" rx="3" fill="#f8fafc" stroke="{INK}" stroke-width="1.4"/>',
           txt(n.x + 14, n.y + 26, n.title, 14.5, INK, "700", "start")]
    for i, (what, becomes) in enumerate(RULES):
        y = n.y + 40 + i * 33
        out.append(f'<line x1="{n.x + 10}" y1="{y}" x2="{n.x + n.w - 10}" y2="{y}" stroke="#e2e8f0"/>'
                   + txt(n.x + 14, y + 22, what, 14, INK, "700", "start") + txt(n.x + 126, y + 22, becomes, 14, INK, "500", "start"))
    return "".join(out)


def legend(y):
    out, x = [f'<line x1="16" y1="{y - 24}" x2="{W - 16}" y2="{y - 24}" stroke="#e2e8f0"/>'], 16
    box = lambda fill, stroke, rx, extra="": (f'<rect x="{x}" y="{y - 9}" width="26" height="18" rx="{rx}" fill="{fill}" '
                                              f'stroke="{stroke}" stroke-width="1.5"{extra}/>')
    for kind, name in (("agent", "agent"), ("loops", "loops command"), ("pick", "the candidate's pick"), ("gate", "gate: must pass"),
                       ("art", "file or record"), ("tool", "outside loops"), ("human", "the candidate"), ("hook", "rule")):
        out.append({
            "agent": lambda: box(g.tint(C5, 0.1), C5, 4) + f'<rect x="{x}" y="{y - 7}" width="5" height="14" fill="{C5}"/>',
            "loops": lambda: box("#f8fafc", INK, 2),
            "pick": lambda: box("#fff", PICK, 5) + f'<circle cx="{x + 13}" cy="{y}" r="3.6" fill="{PICK}"/>',
            "gate": lambda: f'<polygon points="{x + 6},{y - 9} {x + 20},{y - 9} {x + 26},{y} {x + 20},{y + 9} {x + 6},{y + 9} {x},{y}" '
                            f'fill="#fff" stroke="{INK}" stroke-width="1.8"/>',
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
    alt = ("interview mode workflow: the lead reads the task and the code it touches and keeps the situations that code allows. "
           "Round 1 asks 1 to 4 neutral questions; round 2 is built from the answers; there is never a third. The candidate "
           "decides, nothing is recommended. Decisions become tested acceptance criteria, the run builds them as decided, and "
           "the summary lists the decisions and what was left open, with no score.")
    p = [f'<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 {W} {H}" width="{W}" height="{H}" role="img" aria-label="{alt}">',
         "<title>interview mode workflow</title><defs>"]
    for k, (color, *_r) in g.EDGE.items():
        p.append(f'<marker id="m-{k}" viewBox="0 0 10 10" refX="8.5" refY="5" markerWidth="7" markerHeight="7" '
                 f'orient="auto-start-reverse"><path d="M0 0 L10 5 L0 10 z" fill="{color}"/></marker>')
    p.append(f'</defs><rect width="{W}" height="{H}" fill="{g.BG}"/>')
    p.append(txt(16, 40, "/loops:work --interview workflow", 26, INK, "800", "start"))
    p.extend(g.draw_group(*x) for x in g.GROUPS)
    drawn = [g.edge_svg(e) for e in g.EDGES]
    p.extend(d for d, _ in drawn)
    special = {"card": draw_card, "lenses": draw_lenses, "table": draw_table}
    p.extend(special.get(n.kind, g.draw)(n) for n in g.ORDER)
    p.extend(txt(x, y, s, 12.5, MUTED, "500") for x, y, s in NOTES)
    p.extend(l for _, l in drawn)
    p.append(txt(16, AY - 14, "always on", 14, MUTED, "800", "start"))
    p.append(legend(LY))
    p.append("</svg>")
    return "\n".join(p)


if __name__ == "__main__":
    out = sys.argv[1] if len(sys.argv) > 1 else "."
    with open(f"{out}/loops-interview-graph.svg", "w") as f:
        f.write(render())
    print(f"{out}/loops-interview-graph.svg  {W}x{H}")
