"""SVG diagram helpers for the Phase 2 report (standard library only)."""
from html import escape

INK = "#1b2733"
QUIET = "#5b6b7a"
LINE = "#7a8896"
ACCENT = "#1f5f8b"
ACCENT_SOFT = "#e8f0f7"
PK = "#b7791f"
FK = "#2f855a"
UK = "#6b46c1"
FONT = "Helvetica Neue, Helvetica, Arial, sans-serif"
MONO = "Menlo, Consolas, monospace"

ROW_H = 16
HEAD_H = 24


def t(x, y, s, size=11, weight=400, fill=INK, anchor="start", family=FONT, italic=False):
    style = ' font-style="italic"' if italic else ""
    return (f'<text x="{x:.1f}" y="{y:.1f}" font-size="{size}" font-weight="{weight}" fill="{fill}" '
            f'text-anchor="{anchor}" font-family="{family}"{style}>{escape(s)}</text>')


def svg(w, h, body, label):
    return (f'<svg viewBox="0 0 {w} {h}" xmlns="http://www.w3.org/2000/svg" role="img" aria-label="{escape(label)}">'
            f'<defs><marker id="arr" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">'
            f'<path d="M0 0L10 5L0 10z" fill="{LINE}"/></marker>'
            f'<marker id="arrA" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">'
            f'<path d="M0 0L10 5L0 10z" fill="{ACCENT}"/></marker></defs>'
            f'{body}</svg>')


def box(x, y, w, h, title=None, lines=(), fill="#ffffff", stroke=LINE, accent=False, title_size=12.5, line_size=10.5, center=True):
    if accent:
        fill, stroke = ACCENT_SOFT, ACCENT
    out = [f'<rect x="{x}" y="{y}" width="{w}" height="{h}" rx="7" fill="{fill}" stroke="{stroke}" stroke-width="{2 if accent else 1.2}"/>']
    n = (1 if title else 0) + len(lines)
    total = (title_size + 4 if title else 0) + len(lines) * (line_size + 4)
    cy = y + (h - total) / 2 + (title_size if title else line_size) - 1
    ax = x + w / 2 if center else x + 10
    anchor = "middle" if center else "start"
    if title:
        out.append(t(ax, cy, title, title_size, 600, INK, anchor))
        cy += line_size + 6
    for ln in lines:
        out.append(t(ax, cy, ln, line_size, 400, QUIET, anchor))
        cy += line_size + 4
    return "".join(out)


def cylinder(cx, y, w, h, title, sub=None, accent=False):
    rx, ry = w / 2, 9
    fill = ACCENT_SOFT if accent else "#f4f7fa"
    stroke = ACCENT if accent else LINE
    x0, x1 = cx - rx, cx + rx
    body = (f'<path d="M{x0} {y + ry} V{y + h - ry} A{rx} {ry} 0 0 0 {x1} {y + h - ry} V{y + ry}" fill="{fill}" stroke="{stroke}" stroke-width="1.2"/>'
            f'<ellipse cx="{cx}" cy="{y + ry}" rx="{rx}" ry="{ry}" fill="{fill}" stroke="{stroke}" stroke-width="1.2"/>')
    body += t(cx, y + h / 2 + 7, title, 11.5, 600, INK, "middle", MONO)
    if sub:
        body += t(cx, y + h / 2 + 21, sub, 9.5, 400, QUIET, "middle")
    return body


def arrow(points, label=None, lx=None, ly=None, dashed=False, accent=False, anchor="middle", size=9.5):
    d = "M" + " L".join(f"{x:.1f} {y:.1f}" for x, y in points)
    col = ACCENT if accent else LINE
    dash = ' stroke-dasharray="5 4"' if dashed else ""
    out = f'<path d="{d}" fill="none" stroke="{col}" stroke-width="1.3"{dash} marker-end="url(#{"arrA" if accent else "arr"})"/>'
    if label:
        out += t(lx, ly, label, size, 400, QUIET, anchor, MONO if label.count(".") >= 2 else FONT)
    return out


# ---------------------------------------------------------------------------
# Entity-relationship diagrams
# ---------------------------------------------------------------------------

class Table:
    def __init__(self, name, x, y, w, cols):
        self.name, self.x, self.y, self.w, self.cols = name, x, y, w, cols
        self.h = HEAD_H + ROW_H * len(cols) + 6

    def side(self, s, f=0.5):
        if s == "l":
            return self.x, self.y + self.h * f
        if s == "r":
            return self.x + self.w, self.y + self.h * f
        if s == "t":
            return self.x + self.w * f, self.y
        return self.x + self.w * f, self.y + self.h

    def draw(self):
        x, y, w = self.x, self.y, self.w
        out = [f'<rect x="{x}" y="{y}" width="{w}" height="{self.h}" rx="5" fill="#ffffff" stroke="{ACCENT}" stroke-width="1.2"/>',
               f'<path d="M{x} {y + HEAD_H} V{y + 5} Q{x} {y} {x + 5} {y} H{x + w - 5} Q{x + w} {y} {x + w} {y + 5} V{y + HEAD_H} Z" fill="{ACCENT}"/>',
               t(x + 8, y + 16.5, self.name, 11.5, 600, "#ffffff", "start", MONO)]
        cy = y + HEAD_H + 13
        for key, name, typ in self.cols:
            if key:
                colr = {"PK": PK, "FK": FK, "UK": UK}.get(key.split(",")[0].strip(), QUIET)
                out.append(t(x + 7, cy, key, 8.5, 700, colr))
            out.append(t(x + 38, cy, name, 10.5, 600 if key and "PK" in key else 400, INK, "start", MONO))
            out.append(t(x + w - 7, cy, typ, 9.5, 400, QUIET, "end"))
            cy += ROW_H
        return "".join(out)


def rel(a, b, sa, sb, ca, cb, fa=0.5, fb=0.5, label=None, dashed=False, mid=None):
    """Orthogonal connector from side sa of table a to side sb of table b, with cardinalities."""
    x1, y1 = a.side(sa, fa)
    x2, y2 = b.side(sb, fb)
    if sa in "lr" and sb in "lr":
        mx = mid if mid is not None else (x1 + x2) / 2
        pts = [(x1, y1), (mx, y1), (mx, y2), (x2, y2)]
    elif sa in "tb" and sb in "tb":
        my = mid if mid is not None else (y1 + y2) / 2
        pts = [(x1, y1), (x1, my), (x2, my), (x2, y2)]
    elif sa in "lr":
        pts = [(x1, y1), (x2, y1), (x2, y2)]
    else:
        pts = [(x1, y1), (x1, y2), (x2, y2)]
    d = "M" + " L".join(f"{x:.1f} {y:.1f}" for x, y in pts)
    dash = ' stroke-dasharray="5 4"' if dashed else ""
    out = [f'<path d="{d}" fill="none" stroke="{LINE}" stroke-width="1.2"{dash}/>']

    def card(px, py, s, txt):
        dx = {"l": -6, "r": 6, "t": 6, "b": 6}[s]
        dy = {"l": -4, "r": -4, "t": -6, "b": 14}[s]
        anchor = "end" if s == "l" else "start"
        return t(px + dx, py + dy, txt, 9.5, 700, ACCENT, anchor)

    out.append(card(x1, y1, sa, ca))
    out.append(card(x2, y2, sb, cb))
    if label:
        lx = (pts[1][0] + pts[2][0]) / 2
        ly = (pts[1][1] + pts[2][1]) / 2
        w = len(label) * 5.6 + 8
        out.append(f'<rect x="{lx - w / 2:.1f}" y="{ly - 9:.1f}" width="{w:.1f}" height="13" fill="#ffffff"/>')
        out.append(t(lx, ly + 1, label, 9, 400, QUIET, "middle", FONT, italic=True))
    return "".join(out)


def legend(x, y):
    items = [("PK", PK, "primary key"), ("FK", FK, "foreign key"), ("UK", UK, "unique")]
    out = []
    for i, (k, c, s) in enumerate(items):
        out.append(t(x + i * 120, y, k, 8.5, 700, c))
        out.append(t(x + i * 120 + 18, y, s, 9.5, 400, QUIET))
    out.append(f'<path d="M{x + 370} {y - 3} h28" stroke="{LINE}" stroke-dasharray="5 4"/>')
    out.append(t(x + 404, y, "logical reference (no FK, kept in sync by events)", 9.5, 400, QUIET))
    out.append(t(x + 700, y, "1 / N / 0..1 = cardinality", 9.5, 400, QUIET))
    return "".join(out)
