"""Sparse coordinates for native tables. No schema or business label inference."""
from __future__ import annotations


def rect(ref):
    from openpyxl.utils.cell import range_boundaries
    c, r, end_c, end_r = range_boundaries(ref)
    if not all((c, r, end_c, end_r)) or not (1 <= r <= end_r <= 1048576 and 1 <= c <= end_c <= 16384):
        raise ValueError("表格范围无效")
    return [r, c, end_r, end_c]


def percentage_format(number_format):
    """Only ordinary percentage formats are unambiguous, not escaped or quoted literals."""
    fmt = str(number_format).strip()
    return fmt == "0%" or (fmt.startswith("0.") and fmt.endswith("%") and
                           len(fmt) > 3 and set(fmt[2:-1]) == {"0"})


def formula_metadata(formula, uncached):
    """Keep only bounded, sheet-local SUM references. Never execute a formula."""
    result = {"uncached": True} if uncached else {}
    value = str(formula).strip().upper()
    if value.startswith("=SUM(") and value.endswith(")") and len(value) <= 8192:
        refs = value[5:-1].split(",")
        if 0 < len(refs) <= 512:
            try:
                result["sum"] = [rect(x.strip()) for x in refs]
                return result
            except (ValueError, TypeError):
                pass
    result["formula_pending"] = True
    return result


def span(rows, cols):
    loc = {}
    if rows > 1:
        loc["rowspan"] = rows
    if cols > 1:
        loc["colspan"] = cols
    return loc


def emit(parser, result, entries, kind, label, meta, ident, width, prefix=None, issue=""):
    """Store offsets after symbol decoding. Literal ' | ' in a cell is not a delimiter."""
    marked = any(parser.boxes.pattern.search(value) for _, value, _ in entries)
    both = any("■" in value for _, value, _ in entries) and any(
        any(ch in value for ch in "☐□▢") for _, value, _ in entries)
    parts, marks, cells = [], [], []
    pos = 0
    for col, value, cell in entries:
        value = value.strip()
        if not value and not cell:
            continue
        if value:
            if both:
                value = "".join(parser.boxes.mark("unknown", "filled_square") if x == "■" else x for x in value)
            unit = {}
            value = parser.boxes.extract(value, label, unit, result["warnings"])
            name = prefix(col) if marked and prefix else ""
            if parts:
                pos += 3
            pos += len(name)
            for box in unit.get("checkboxes", []):
                box["offset"] += pos
                marks.append(box)
            parts.append(name + value)
        cell.update(column=col, start=pos, end=pos + len(value))
        cells.append(cell)
        pos += len(value)
    if not parts:
        return False
    if marks:
        meta["checkboxes"] = marks
    grid = meta["table"] = dict(id=ident, row=meta["row"], width=width, cells=cells)
    if issue:
        grid["issue"] = issue
    parser.segment(result, " | ".join(parts), kind, label, meta)
    return True


def word_rows(table, boxes, read_cells):
    """Track contiguous vertical spans by their physical grid columns."""
    prev, rows, issue = {}, [], ""
    width = len(table.columns)
    for i, row in enumerate(table.rows, 1):
        values, merges = [], {}
        for col, value, tc, nested in read_cells(table, row, boxes):
            cols = int(tc.grid_span)
            if cols < 1 or col + cols - 1 > width:
                issue = "表格列超出布局范围"
            if nested:
                issue = "含嵌套表格，需核实层级"
            if tc.vMerge == "continue":
                cell = prev.get(col)
                if cell is not None and cell.get('colspan', 1) == cols and not value:
                    cell["rowspan"] = cell.get("rowspan", 1) + 1
                    merges[col] = cell
                    continue
                issue = "合并单元格缺少起点或内容冲突"
            cell = span(1, cols)
            if tc.vMerge == "restart":
                merges[col] = cell
            values.append((col, value, cell))
        rows.append((i, values))
        prev = merges
    return rows, width, issue


class HtmlTable:
    def __init__(self, ident):
        self.ident = ident
        self.rows = []
        self.active = {}
        self.col = self.width = 0
        self.issue = ""
        self.content = None

    def row(self):
        self.col = 0
        self.rows.append([])
        self.content = None

    def cell(self, attrs):
        if not self.rows:
            self.row()
        props = dict(attrs)
        try:
            w, h = int(props.get("colspan", "1")), int(props.get("rowspan", "1"))
            if not (1 <= w <= 1024 and 1 <= h <= 65536):
                raise ValueError
        except (ValueError, TypeError):
            w = h = 1
            self.issue = "HTML 表格合并范围无效"
        while self.active.get(self.col + 1, 0) >= len(self.rows):
            self.col += 1
        if self.col + w > 16384:
            raise ValueError("HTML 表格超出列数限制")
        self.content = []
        self.rows[-1].append((self.col + 1, self.content, span(h, w)))
        self.col += w
        self.width = max(self.width, self.col)
        if h > 1:
            for c in range(self.col - w + 1, self.col + 1):
                self.active[c] = len(self.rows) + h - 1

    def emit_rows(self, parser, result):
        if any(x > len(self.rows) for x in self.active.values()):
            self.issue = "HTML 合并行超出表格范围"
        for i, row in enumerate(self.rows, 1):
            entries = [(c, "".join(text), cell) for c, text, cell in row]
            emit(parser, result, entries, "text_line", "网页表 %d 第 %d 行" % (self.ident, i),
                 {"row": i}, "html:%d" % self.ident, self.width, issue=self.issue)
