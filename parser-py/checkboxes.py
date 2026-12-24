"""Read selection state without making business decisions about the option text."""
from __future__ import annotations

import re
import secrets

ON, OFF, UNKNOWN = "checked", "unchecked", "unknown"
DISPLAY = {ON: "☑", OFF: "☐", UNKNOWN: "【复选框待核】"}
GLYPH = {"☐": OFF, "□": OFF, "▢": OFF, "☑": ON, "☒": ON, "✓": ON, "✔": ON, "✅": ON,
         "🗹": ON, "🗷": ON, "🗵": ON, "❑": OFF, "❒": OFF, "⍰": UNKNOWN}
# Only map explicit ballot boxes and check marks. Other font-specific codes
# must retain a visible warning rather than being guessed from their byte value.
SYMBOL = {
    "wingdings": {0xA8: OFF, 0xFE: ON, 0xFD: ON, 0xFC: ON},
    "wingdings2": {0xA3: OFF, 0x51: ON, 0x52: ON, 0x53: ON, 0x54: ON, 0x50: ON},
}


def on_off(value):
    v = str(value).strip().lower()
    if v in ("1", "true", "on", "checked"):
        return ON
    if v in ("0", "false", "off", "unchecked"):
        return OFF
    return UNKNOWN


def font_key(name):
    return "".join((name or "").lower().split())


def symbol_state(font, number):
    if number in range(0xF000, 0xF100):
        number -= 0xF000
    key = font_key(font)
    if key in SYMBOL:
        return SYMBOL[key].get(number, UNKNOWN)
    if key == "symbol" and number == 0xD6:
        return ON
    return GLYPH.get(chr(number), UNKNOWN) if 0 <= number < 0x110000 else UNKNOWN


def select_symbol_font(fonts, ch):
    """Select an applicable symbol font for a single non-whitespace character."""
    if not fonts or not ch or ch.isspace():
        return ""
    code = ord(ch)
    if 0xF000 <= code <= 0xF0FF:
        order = ["ascii", "hAnsi", "eastAsia", "cs"]
        hint = (fonts.get("hint") or "").strip()
        if hint in order:
            order = [hint] + [slot for slot in order if slot != hint]
        for slot in order:
            fam = fonts.get(slot, "")
            key = font_key(fam)
            if key in SYMBOL or (key == "symbol" and code == 0xF0D6):
                return fam
        return ""
    if code < 256:
        ascii_f = fonts.get("ascii", "")
        hansi_f = fonts.get("hAnsi", "")
        east_f = fonts.get("eastAsia", "")
        cs_f = fonts.get("cs", "")
        hint = (fonts.get("hint") or "").strip()
        if hint == "eastAsia":
            fam = east_f
        elif hint == "cs":
            fam = cs_f
        elif ascii_f or hansi_f:
            fam = (ascii_f or hansi_f) if code < 128 else (hansi_f or ascii_f)
        else:
            fam = east_f or cs_f
        if font_key(fam) in SYMBOL:
            return fam
    return ""


def hex_number(code):
    try:
        return int(code, 16)
    except (ValueError, TypeError):
        return -1


class Checkboxes:
    def __init__(self):
        # Private placeholders keep native controls in order through the Office
        # paragraph/cell APIs. A document cannot inject one into the manifest.
        self.prefix = "⟦" + secrets.token_hex(10) + "-"
        self.pattern = re.compile(re.escape(self.prefix) + r"(\d+)⟧|[☐□▢][√✓✔]|[" + "".join(GLYPH) +
                                  r"\uf000-\uf0ff]|\[[ xX?✓✔√]\]|√(?![0-9.(])")
        self.pending = {}
        self.index = 0

    def mark(self, state, source, **location):
        self.index += 1
        self.pending[self.index] = dict(state=state, source=source, **location)
        return self.prefix + str(self.index) + "⟧"

    def symbol_text(self, text, font):
        if font_key(font) not in SYMBOL:
            return text
        return "".join(self.mark(symbol_state(font, ord(c)), "font", font=font, code="%04X" % ord(c))
                       if not c.isspace() and (ord(c) < 256 or 0xF000 <= ord(c) <= 0xF0FF)
                       else c for c in text)

    def symbol_text_for_fonts(self, text, fonts):
        if not fonts or not text:
            return text
        out = []
        changed = False
        for ch in text:
            fam = select_symbol_font(fonts, ch)
            if fam:
                out.append(self.mark(symbol_state(fam, ord(ch)), "font", font=fam, code="%04X" % ord(ch)))
                changed = True
            else:
                out.append(ch)
        return "".join(out) if changed else text

    def extract(self, text, label, meta, warnings):
        if any(c in text for c in "☐□▢") and "■" in text:
            text = re.sub("■", lambda _: self.mark(UNKNOWN, "filled_square"), text)
        items = []
        parts = []
        last, offset = 0, 0
        for match in self.pattern.finditer(text):
            raw = match[0]
            if match[1]:
                item = self.pending.pop(int(match[1]), dict(state=UNKNOWN, source="unbound"))
                value = DISPLAY[item["state"]]
            else:
                if len(raw) == 2:
                    state = ON
                elif raw.startswith("["):
                    state = {"[ ]": OFF, "[?]": UNKNOWN}.get(raw, ON)
                else:
                    state = GLYPH.get(raw, ON if raw == "√" else UNKNOWN)
                item = dict(state=state, source="text", symbol=raw)
                value = DISPLAY[state] if state == UNKNOWN or len(raw) == 2 else raw
            offset += match.start() - last
            item["offset"] = offset
            parts.extend((text[last:match.start()], value))
            items.append(item)
            offset += len(value)
            last = match.end()
        if not items:
            return text
        parts.append(text[last:])
        meta["checkboxes"] = items
        unknown = sum(item["state"] == UNKNOWN for item in items)
        if unknown:
            warnings.append("%s复选框待核（%d 处），请对照原件确认状态及对应选项" % (label, unknown))
        return "".join(parts)

    def finish(self, result):
        stats = dict(version=1, checked=0, unchecked=0, unknown=0)
        for seg in result["segments"]:
            for item in seg["locator_meta"].get("checkboxes", []):
                stats[item["state"]] += 1
        if self.pending:
            stats["unlocated"] = len(self.pending)
            stats[UNKNOWN] += len(self.pending)
            result["warnings"].append("复选框待核（%d 处），控件无法定位到正文，请核对原件" % len(self.pending))
        result["checkbox_review"] = stats


def html_control(attrs, boxes):
    attrs = dict(attrs)
    aria = attrs.get("aria-checked")
    if (attrs.get("type") or "").lower() in ("checkbox", "radio"):
        # In HTML a boolean attribute is true whenever it is present.
        state = ON if "checked" in attrs else OFF
        if aria is not None and state != on_off(aria):
            state = UNKNOWN
    elif (attrs.get("role") or "").lower() in ("checkbox", "radio"):
        state = on_off(aria)
    else:
        return ""
    label = attrs.get("aria-label") or attrs.get("title") or ""
    return boxes.mark(state, "html") + label


W = "{http://schemas.openxmlformats.org/wordprocessingml/2006/main}"
W14 = "{http://schemas.microsoft.com/office/word/2010/wordml}"


def _checked(box, ns):
    if box is None:
        return UNKNOWN
    nodes = box.findall(ns + "checked")
    if not nodes and ns == W:
        nodes = box.findall(W + "default")
    return on_off(nodes[0].get(ns + "val", "1")) if len(nodes) == 1 else UNKNOWN


def _set_text(node, value):
    from docx.oxml import OxmlElement
    t = OxmlElement("w:t")
    t.text = value
    node.getparent().replace(node, t)


def _sdt(node, content, box, boxes, font_resolver=None):
    from docx.oxml import OxmlElement
    # Ignore the cached glyph when it agrees with the stored state. Custom
    # display glyphs are defined by checkedState/uncheckedState in the SDT.
    state = _checked(box, W14)
    glyphs = dict(GLYPH)
    for tag, value in (("checkedState", ON), ("uncheckedState", OFF)):
        style = box.find(W14 + tag)
        if style is None:
            continue
        number = hex_number(style.get(W14 + "val"))
        if 0 <= number <= 0x10FFFF:
            glyphs[chr(number)] = value
            if 0xF000 <= number <= 0xF0FF:
                glyphs[chr(number - 0xF000)] = value
    cached = next(content.iter(W + "t"), None) if content is not None else None
    if cached is not None and cached.text:
        first = cached.text.lstrip()[:1]
        if first in glyphs:
            if glyphs[first] != state:
                state = UNKNOWN
            cached.text = cached.text.lstrip()[1:]
        elif first and 0xE000 <= ord(first) <= 0xF8FF:
            resolved_state = UNKNOWN
            if 0xF000 <= ord(first) <= 0xF0FF and font_resolver is not None:
                run = cached.getparent()
                while run is not None and run.tag != W + "r":
                    run = run.getparent()
                if run is not None:
                    fam = select_symbol_font(font_resolver.resolve(run), first)
                    if fam:
                        resolved_state = symbol_state(fam, ord(first))
            if resolved_state != state:
                state = UNKNOWN
            cached.text = cached.text.lstrip()[1:]
    if content is not None:
        for sym in list(content.iter(W + "sym")):
            if symbol_state(sym.get(W + "font"), hex_number(sym.get(W + "char"))) != state:
                state = UNKNOWN
            sym.getparent().remove(sym)
    run = OxmlElement("w:r")
    run.add_t(boxes.mark(state, "word_sdt"))
    if content is None:
        node.getparent().replace(node, run)
    else:
        content.insert(0, run)


def _word_fields(root, boxes):
    stack = []
    for el in list(root.iter(W + "fldChar", W + "instrText", W + "fldSimple", W + "sym", W + "t")):
        if el.tag == W + "fldSimple":
            if re.match(r"\s*FORMCHECKBOX\b", el.get(W + "instr", ""), re.I):
                from docx.oxml import OxmlElement
                run = OxmlElement("w:r")
                run.add_t(boxes.mark(UNKNOWN, "word_field"))
                el.getparent().replace(el, run)
            continue
        if el.tag == W + "fldChar":
            action = el.get(W + "fldCharType")
            if action == "begin":
                stack.append(dict(node=el, box=el.find(W + "ffData/" + W + "checkBox"), code="", result=False))
            elif action == "separate" and stack:
                stack[-1]["result"] = True
            elif action == "end" and stack:
                stack.pop()
            box = el.find(W + "ffData/" + W + "checkBox")
            if box is not None:
                _set_text(el, boxes.mark(_checked(box, W), "word_field"))
                if action == "begin":
                    stack[-1]["record"] = boxes.pending[boxes.index]
        elif el.tag == W + "instrText":
            if stack:
                field = stack[-1]
                field["code"] += (el.text or "")
                if field["box"] is None and re.match(r"\s*FORMCHECKBOX\b", field["code"], re.I):
                    _set_text(field["node"], boxes.mark(UNKNOWN, "word_field"))
                    field["box"] = True
            elif re.search(r"\bFORMCHECKBOX\b", el.text or "", re.I):
                _set_text(el, boxes.mark(UNKNOWN, "word_field"))
        elif stack and stack[-1]["result"] and stack[-1]["box"] is not None:
            # The cached rendering belongs to this field. Never silently
            # certify a saved value when the displayed mark disagrees.
            state = GLYPH.get((el.text or "").strip())
            if el.tag == W + "sym":
                state = symbol_state(el.get(W + "font"), hex_number(el.get(W + "char")))
            if state is not None:
                record = stack[-1].get("record")
                if record and state != record["state"]:
                    record["state"] = UNKNOWN
                el.getparent().remove(el)
                stack[-1]["result"] = False


def prepare_word(root, boxes, font_resolver=None):
    """Unwrap SDTs in memory before python-docx skips their runs/rows."""
    from office_forms import WordFontResolver, prune_alternate_fallbacks

    prune_alternate_fallbacks(root)
    resolver = font_resolver if font_resolver is not None else WordFontResolver(None)
    for node in reversed(list(root.iter(W + "sdt"))):
        content = node.find(W + "sdtContent")
        box = node.find(W + "sdtPr/" + W14 + "checkbox")
        if box is not None:
            _sdt(node, content, box, boxes, font_resolver=resolver)
        if content is not None:
            for child in list(content):
                node.addprevious(child)
            node.getparent().remove(node)
    _word_fields(root, boxes)
    for el in list(root.iter(W + "sym", W + "control")):
        if el.tag == W + "control":
            _set_text(el, boxes.mark(UNKNOWN, "word_activex"))
        else:
            font, code = el.get(W + "font", ""), el.get(W + "char", "")
            number = hex_number(code)
            state = symbol_state(font, number)
            _set_text(el, boxes.mark(state, "word_symbol", font=font, code=code))
    for run in root.iter(W + "r"):
        texts = [t for t in run.findall(W + "t") if t.text and boxes.prefix not in t.text]
        if not texts:
            continue
        fonts = resolver.resolve(run)
        if not fonts:
            continue
        for t in texts:
            t.text = boxes.symbol_text_for_fonts(t.text, fonts)


def pdf_object(obj):
    # Both pypdf and the offline pdfrw adapter support PDF dictionaries.
    get_object = getattr(obj, "get_object", None)
    return get_object() if callable(get_object) else obj


def _pdf_label(value):
    decoded = getattr(value, "to_unicode", None)
    return (decoded() if callable(decoded) else str(value or "")).strip()


def _field_chain(widget):
    chain = {}
    node = widget
    for _ in range(16):
        for key in ("/FT", "/Ff", "/T", "/TU", "/V"):
            if key in node and key not in chain:
                chain[key] = pdf_object(node.get(key))
        if "/Parent" not in node:
            return chain
        node = pdf_object(node.get("/Parent"))
    raise ValueError("PDF 表单层级异常")


def _pdf_state(widget, fields, radio):
    appearance = pdf_object(widget.get("/AP")) or {}
    normal = pdf_object(appearance.get("/N")) or {}
    active = str(pdf_object(widget.get("/AS")) or "")
    value = str(fields.get("/V") or "")
    options = [str(k) for k in normal.keys() if str(k) != "/Off"] if hasattr(normal, "keys") else []
    export = options[0] if len(options) == 1 else ""
    if len(options) > 1 or (normal and active and active not in normal):
        return UNKNOWN, export
    if radio and value and export:
        value = value if value == export else "/Off"
    if active and value and active != value:
        return UNKNOWN, export
    chosen = active or value
    if chosen == "/Off":
        return OFF, export
    if not chosen.startswith("/") or (export and chosen != export) or (radio and not export and not active):
        return UNKNOWN, export
    return ON, export or chosen


def pdf_fields(page, boxes):
    lines, ink = [], False
    for i, ref in enumerate(pdf_object(page.get("/Annots")) or [], 1):
        widget = pdf_object(ref)
        kind = str(widget.get("/Subtype"))
        if kind in ("/Ink", "/Square", "/Stamp", "/FreeText"):
            ink = True
        if kind != "/Widget":
            continue
        fields = _field_chain(widget)
        if str(fields.get("/FT")) != "/Btn":
            continue
        flags = int(fields.get("/Ff", 0))
        if flags & (1 << 16):  # push button
            continue
        radio = bool(flags & (1 << 15))
        state, export = _pdf_state(widget, fields, radio)
        name = _pdf_label(fields.get("/TU")) or _pdf_label(fields.get("/T"))
        if not name:
            state, name = UNKNOWN, "未命名控件 %d" % i
        if radio and export:
            name += " / " + export.lstrip("/")
        rect = [round(float(n), 2) for n in (pdf_object(widget.get("/Rect")) or [])]
        lines.append(boxes.mark(state, "pdf_widget", widget=i, rect=rect) + name)
    return lines, ink


def pdf_missing_fields(root, pages):
    """Do not certify a form that lacks its page widgets or uses XFA only."""
    form = pdf_object(root.get("/AcroForm")) if root else None
    if not form:
        return False
    if "/XFA" in form:
        return True
    stack = list(pdf_object(form.get("/Fields")) or [])
    seen, expected = set(), set()
    while stack:
        node = pdf_object(stack.pop())
        key = id(node)
        if key in seen:
            continue
        seen.add(key)
        children = pdf_object(node.get("/Kids"))
        if children:
            stack.extend(children)
            continue
        fields = _field_chain(node)
        if str(fields.get("/FT")) == "/Btn" and not int(fields.get("/Ff", 0)) & (1 << 16):
            expected.add(key)
    if expected:
        for page in pages:
            for ref in pdf_object(page.get("/Annots")) or []:
                expected.discard(id(pdf_object(ref)))
    return bool(expected)


# The raster pass locates regions only. A labelled visual inventory remains
# mandatory even if no contours survive (e.g. incomplete or rotated frames).
_FRAME_RUN = re.compile(rb"(?<!\x01)\x01{8,128}(?!\x01)")
_MAX_CANDIDATES = 512


def _edge_status(ink, stride, top, bottom, size):
    margin = max(3, min(6, size//6))
    noise = 0
    for d in range(2, margin+1):
        noise += (ink[top-d*stride-d:top-d*stride+size+d].count(1) +
                  ink[bottom+d*stride-d:bottom+d*stride+size+d].count(1) +
                  ink[top-(d-1)*stride-d:bottom+d*stride-d:stride].count(1) +
                  ink[top-(d-1)*stride+size+d-1:bottom+d*stride+size+d-1:stride].count(1))
        if noise > (1 if size >= 14 else 0):
            break
    else:
        return "frame"
    if size < 10:
        return None
    # A single empty column is enough when the neighbouring text is very
    # close. Require clean baselines and full-length border support.
    if ink[top:top+size].count(1) < size*.9 or ink[bottom:bottom+size].count(1) < size*.9:
        return None
    above = ink[top-stride:top-stride+size]
    below = ink[bottom+stride:bottom+stride+size]
    left = ink[top-1:bottom:stride]
    right = ink[top+size:bottom+size+1:stride]
    if 1 in below or 1 in left:
        # A slightly rotated box projects through opposite corners of
        # the fitted rectangle. Only admit it with interior diagonal ink.
        sides = (above, below, left, right)
        if all(1 in side and 1 not in side[len(side)//3:-len(side)//3] for side in sides):
            return "tilted"
        return None
    if 1 not in right and 1 not in above:
        return "close"
    if 1 not in right[len(right)//3:] and 1 not in above[:-size//3]:
        return "overrun"
    return None


def _frames(ink, width):
    """Propose rectangles from either intact horizontal edge, then fit the
    opposite edge and both sides. Counting vector paths alone is unsafe:
    a filled logo, a table cell and a border may each be a square path.
    """
    for edge in _FRAME_RUN.finditer(ink):
        start, stop = edge.span()
        size = stop - start
        # A run on a glyph often starts one pixel inside the true contour.
        # Permit a little bleed on the immediate border, but no connected
        # text, tabular rules or descenders outside that band.
        for step in (width, -width):
            if ink[start-step:stop-step].count(1) > size * .25:
                continue
            tolerance = max(1, size // 8)
            for height in range(size - tolerance, size + tolerance + 1):
                end = start + (height - 1) * step
                if height < 8 or end < 0 or end + size > len(ink) or ink[end:end+size].count(1) < size * .75:
                    continue
                top, bottom = min(start, end), max(start, end)
                if ink[end+2*step:end+2*step+size].count(1) > size//4:
                    continue
                if any(max(ink[top+k:bottom+k+1:width].count(1) for k in range(j-1, j+2)) < height * .75
                       for j in (0, size-1)):
                    continue
                source = _edge_status(ink, width, top, bottom, size)
                if source:
                    y, x = divmod(top, width)
                    yield x, y, size, height, source
                    break


def _frame_state(ink, stride, x, y, w, h):
    # Ignore the border itself. Internal axis-aligned bars, vertical
    # descenders and joint strokes distinguish many boxed ideographs.
    pad = max(2, min(w, h)//6)
    p = (y+pad)*stride + x+pad
    width, height = w-2*pad, h-2*pad
    rows = [ink[i:i+width] for i in range(p, p+stride*height, stride)]
    total = sum(row.count(1) for row in rows)
    if not total:
        return OFF
    if total >= width * height * .85:
        return UNKNOWN
    if (any(row.count(1) >= width*.75 for row in rows) or
            any(ink[p+i:p+i+height*stride:stride].count(1) >= height*.75 for i in range(width))):
        return None
    if total < .05 * width*height or total > .58 * width*height:
        return UNKNOWN
    # Mark or cross must have a rising diagonal. Isolated dots, blobs and
    # horizontal dashes are unresolved rather than evidence of a check.
    diagonal = 0
    for j, row in enumerate(rows):
        expected = (1 - j / max(1, height-1)) * (width-1)
        radius = max(1.0, width*.27)
        if 1 in row[max(0, round(expected-radius)):round(expected+radius)+1]:
            diagonal += 1
    return ON if diagonal >= height*.55 else UNKNOWN


def _glyph_extensions(light, stride, x, y, w, h):
    # Descenders on both ends of a baseline are common on 口 and on the
    # outside of 回/图/田. Look at faint pixels too before treating these
    # strokes as edges of a form control.
    n = max(2, w//4)
    bottom = x + (y+h)*stride
    for i in (bottom, bottom+stride):
        if 1 in light[i:i+n] and 1 in light[i+w-n:i+w] and 1 not in light[i+n:i+w-n]:
            return True
    # The inner square of a larger ideograph is enclosed by short bars.
    # A line continuing into an adjacent table cell is not such a bar.
    limit = min(w, h)
    rows = len(light) // stride
    outer = []
    for step, start in ((-1, x-2), (1, x+w+1)):
        for j in range(limit):
            column = start + j*step
            if not 0 <= column < stride:
                return False
            i = y*stride + column
            if light[i:i+stride*h:stride].count(1) >= h*.8:
                if ((y >= 2*h and light[i-2*stride*h:i:stride].count(1) >= h*1.8) or
                        light[i+stride*h:i+3*stride*h:stride].count(1) >= h*1.8):
                    return False
                outer.append(column)
                break
        else:
            return False
    left, right = outer
    # A half enclosure has two short uprights, a cap joined to one
    # upright and a short inward hook below the inner square. Check
    # the open space beside the hook to exclude a table's lower rule.
    span = right-left+1
    if span >= w*1.5:
        cap, foot = max(w, span//2), max(3, w//3)
        above = [light[row*stride+left:row*stride+right+1]
                 for row in range(max(0, y-limit), y-1)]
        below = [light[row*stride+left:row*stride+right+1]
                 for row in range(y+h+max(1, h//4), min(rows, y+h+limit))]
        for direction in (1, -1):
            if (any(line[::direction].endswith(b"\x01"*cap) for line in above)
                    and any(line[::direction].endswith(b"\x01"*foot) and
                            1 not in line[span//3:2*span//3] for line in below)):
                return True
    for step, start in ((-1, y-2), (1, y+h+1)):
        for j in range(limit):
            row = start + j*step
            if not 0 <= row < rows:
                return False
            i = row*stride + x
            if light[row*stride+left:row*stride+right+1].count(1) >= (right-left+1)*.75:
                if ((x >= 2*w and light[i-2*w:i].count(1) >= w*1.8) or
                        (x+3*w <= stride and light[i+w:i+3*w].count(1) >= w*1.8)):
                    return False
                break
        else:
            return False
    return True


# Bottom of a detached stroke or loop. A generous clear band prevents
# ordinary words, adjacent table rules and crossing lines from qualifying.
_TIP = re.compile(rb"(\x01(?<=\x00{7}\x01)\x01{0,47}(?:\x00{1,5}\x01{1,12})?)(?=\x00{7})")


def _loose_marks(ink, stride):
    for tip in _TIP.finditer(ink):
        start, stop = tip.span(1)
        if 1 in ink[start+stride-4:stop+stride+4]:
            continue
        bottom, left = divmod(start, stride)
        right = left + stop-start
        for h in range(1, min(128, bottom)):
            offset = (bottom-h)*stride
            row = ink[offset+left-3:offset+right+3]
            first = row.find(1)
            if first < 0:
                break
            right = max(right, left-2+row.rfind(1))
            left = min(left, left-3+first)
            while ink[offset+left-1]:
                left -= 1
            while ink[offset+right]:
                right += 1
            if right-left > 128:
                break
        else:
            continue
        w = right-left
        if h < 9 or w < 10 or w > 128 or not .78 <= w/h <= 2:
            continue
        top = bottom-h+1
        p = top*stride+left
        if any(1 in ink[i-4:i] or 1 in ink[i+w:i+w+4] for i in range(p, p+h*stride, stride)):
            continue
        if any(1 in ink[i-4:i+w+4] for y in range(1, 5) for i in (p-y*stride, p+(h+y-1)*stride)):
            continue
        columns = [ink[p+i:p+h*stride+i:stride] for i in range(w)]
        # A handwritten tick descends to a low joint left of centre,
        # then rises to the upper right. Do not infer selection from it.
        if all(1 in col and col.rfind(1)-col.find(1) < h*.42 for col in columns):
            tip_x = ((start+stop)/2 - bottom*stride-left) / w
            if (.13 <= tip_x <= .58 and .15*h < columns[w//10].find(1) < .75*h
                    and columns[-1-w//10].find(1) <= .28*h):
                yield left, top, w, h, "stroke"
        # Require actual curvature on the top, bottom, left and right.
        elif w >= 15 and .8 < w/h < 1.25:
            if all(1 in col for col in columns):
                outline = []
                for i, col in enumerate(columns):
                    for j in (col.find(1), col.rfind(1)):
                        outline.append((2*i/(w-1)-1)**2 + (2*j/(h-1)-1)**2)
                if all(.82 < radius < 1.18 for radius in outline):
                    yield left, top, w, h, "circle"


def _slanted_frames(ink, stride):
    """Trace a gently sloping lower edge from its lowest horizontal run.
    Test all four projected sides and the interior of the square.
    The right upper corner may be crossed by the pen or touch a label.
    """
    for edge in _TIP.finditer(ink):
        start, stop = edge.span(1)
        if 0 in ink[start:stop] or 1 in ink[start+stride-3:stop+stride+3]:
            continue
        # A resampled corner may have one isolated pixel hanging below
        # both neighbours. Follow the longer run immediately above it.
        if ink[start-stride-1] == ink[stop-stride]:
            if stop-start != 1 or not ink[start-stride]:
                continue
            start, stop = start-stride, stop-stride
            while ink[start-1] and stop-start <= 48:
                start -= 1
            while ink[stop] and stop-start <= 48:
                stop += 1
            if ink[start-stride-1] == ink[stop-stride]:
                continue
        step = 1 if ink[stop-stride] else -1
        end = stop-1 if step == 1 else start
        origin = start if step == 1 else stop-1
        rise, width = 0, stop-start-1
        while width < 128 and rise <= 14:
            end += step
            if not ink[end]:
                if not ink[end-stride]:
                    break
                end -= stride
                rise += 1
            width += 1
        if not 19 <= width < 128 or not 2 <= rise <= width*.13:
            continue
        y, x = divmod(origin, stride)
        if step == -1:
            x, y = x-width, y-rise
        delta = -step*rise
        left, top = x+min(delta, 0), y-width+min(delta, 0)
        size = width+rise+1
        if left < 8 or top < 8 or left+size+8 > stride or (top+size+8)*stride > len(ink):
            continue

        def pixel(u, v):
            return ink[round(y+delta*u-width*v)*stride + round(x+width*u+delta*v)]

        def supported(edge):
            misses = 0
            for j in range(2, 19):
                u = j / 20
                if edge(u, -2/width) or not any(edge(u, k/width) for k in (0, 1, 2)):
                    misses += 1
                    if misses > 3:
                        return False
            return True

        sides = (pixel, lambda u, d: pixel(d, u), lambda u, d: pixel(u, 1-d),
                 lambda u, d: pixel(1-d, u))
        if not all(supported(side) for side in sides):
            continue
        # A cross or tick rises into the upper right. Exclude filled
        # regions and grid cells carrying a central horizontal rule.
        radius = max(2, width//7)
        hits = sum(any(pixel(j/20, j/20+k/width) for k in range(-radius, radius+1))
                   for j in range(9, 17))
        if hits >= 6 and sum(pixel(j/20, .5) for j in range(4, 17)) <= 8:
            yield left, top, size, size, "tilted"
        elif (not any(side(j/20, -3/width) for side in sides for j in range(21)) and
              not any(pixel(i/width, j/width) for i in range(width//5, width-width//5)
                      for j in range(width//5, width-width//5))):
            # An isolated, hollow contour can be a blank option. Reject
            # grid lines projecting past its corners. Require visual review.
            yield left, top, size, size, "tilted"


def _contours(ink, stride):
    """Locate closed rectangular ink contours at their actual rotation.
    A small overlap keeps forms at tile boundaries intact. Negative area
    distinguishes the outer contour of ink from a hole in a grid or glyph.
    """
    try:
        import cv2 as cv
    except ModuleNotFoundError as error:
        # Older offline environments can still use the stroke detector.
        # Do not hide a broken installation or a missing transitive library.
        if error.name != "cv2":
            raise
        return
    import numpy as np

    bitmap = np.frombuffer(ink, np.uint8).reshape(-1, stride)
    step, overlap = 512, 144
    for y0 in range(0, len(bitmap), step):
        for x0 in range(0, stride, step):
            left, top = max(0, x0-1), max(0, y0-1)
            tile = bitmap[top:y0+step+overlap, left:x0+step+overlap]
            contours, _ = cv.findContours(tile, cv.RETR_LIST, cv.CHAIN_APPROX_SIMPLE)
            for c in contours:
                x, y, w, h = cv.boundingRect(c)
                if (x == 0 or y == 0 or x+left >= x0+step or y+top >= y0+step or
                        not 8 <= min(w, h) <= max(w, h) <= 128):
                    continue
                area = -cv.contourArea(c, oriented=True)
                if area < (w-1)*(h-1)*.63 or not .83 <= w/h <= 1.2:
                    continue
                rect = cv.minAreaRect(c)
                a, b = rect[1]
                if min(a, b) < max(a, b)*.84 or area < a*b*.87:
                    continue
                poly = cv.approxPolyDP(c, max(1.25, min(w, h)*.05), True)
                if len(poly) != 4 or not cv.isContourConvex(poly):
                    continue
                x, y = x+left, y+top
                first = y*stride+x
                last = first+(h-1)*stride
                if min(rect[2] % 90, 90-rect[2] % 90) < 1:
                    edges = (ink[first:first+w], ink[last:last+w],
                             ink[first:last+1:stride], ink[first+w-1:last+w:stride])
                    if any(line.count(1) < len(line)*.75 for line in edges):
                        continue
                    source = _edge_status(ink, stride, first, last, w)
                    if source:
                        yield x, y, w, h, source
                elif .9 <= a/b <= 1.11 and min(w, h) >= 14 and area >= a*b*.89:
                    yield x, y, w, h, "rotated"


def _reading_order(regions):
    """Align slightly displaced frames on the same line before sorting by x."""
    line = []
    for box in sorted(regions, key=lambda r: r[1] + r[3] / 2):
        if line:
            top, height = line[0][1], line[0][3]
            if box[1] + box[3] / 2 > top + height:
                yield from sorted(line)
                line = []
        line.append(box)
    yield from sorted(line)


def _flat_center(image, box):
    x, y, w, h = box[:4]
    inset = min(w, h) // 5
    region = image.crop((x+inset, y+inset, x+w-inset, y+h-inset))
    colors = region.getcolors(2)
    if colors and len(colors) == 1:
        return colors[0][1]
    return None


def _status_dots(image, boxes):
    """Repeated solid coloured dots with aligned text of the same hue."""
    x0, _, width, height = boxes[0][:4]
    shade = _flat_center(image, boxes[0])
    if not shade or max(shade)-min(shade) < 72:
        return False
    for box in boxes:
        x, y, w, h = box[:4]
        if (max(abs(x-x0), abs(w-width), abs(h-height)) > 2 or _flat_center(image, box) != shade):
            return False
        # A ring, an outlined radio, or a coloured tick is not a solid dot.
        colors = image.crop((x, y, x+w, y+h)).getcolors(512)
        if not colors or sum(n for n, rgb in colors if rgb == shade) < .6*w*h:
            return False
        right = image.crop((x+w, y-h//2, x+7*w, y+h+h//2)).getcolors(1024)
        if not right or sum(n for n, rgb in right if max(rgb)-min(rgb) >= 55 and
                            max(abs(a-b) for a, b in zip(rgb, shade)) <= 45) < .25*w*h:
            return False
    return True


def _chart_keys(image, boxes):
    """Require a solid/hollow pair and both corresponding outlined bars."""
    (x, y, w, h), (u, v, a, b) = (box[:4] for box in boxes)
    if (min(w, h) < 14 or max(abs(y-v), abs(w-a), abs(h-b)) > 2 or not 2*w < u-x < 14*w):
        return False
    first, second = [_flat_center(image, box) for box in boxes]
    if not first or not second:
        return False
    fill, blank = sorted((first, second), key=sum)
    pixels = image.load()
    border = pixels[x+w//2, y+1]
    if (min(blank) < 240 or max(fill)-min(fill) < 45 or max(border)-min(border) < 15 or
            border == fill or border != pixels[u+a//2, v+1]):
        return False
    # Match a long stretch of the identical edge colour, then both the
    # upper and lower edge and uniform interior of each bar below the key.
    width = 5*w
    edge = bytes(border)*width
    bars = set()
    for top in range(y+h, image.height-h//2):
        length = image.crop((0, top, image.width, top+1)).tobytes().find(edge)
        if length < 0 or length % 3:
            continue
        left = length//3
        for bottom in range(top+h//2, min(top+2*h, image.height)):
            if pixels[left, bottom] != border or pixels[left+width-1, bottom] != border:
                continue
            color = pixels[left+w, (top+bottom)//2]
            if color != fill and min(color) < 240:
                continue
            if all(pixels[p, bottom] == border and pixels[p, (top+bottom)//2] == color
                   for p in range(left+w, left+width-w, w//2)):
                bars.add("solid" if color == fill else "hollow")
                if len(bars) == 2:
                    return True
    return False


def _embedded_symbols(image, boxes):
    # Never discard a location. These are weak hints; the Go validator
    # also requires an explicit empty inventory and matching visible text.
    if image.mode != "RGB" or not 2 <= len(boxes) <= 32:
        return boxes
    if all(b[6] == "circle" and b[4] == UNKNOWN for b in boxes) and _status_dots(image, boxes):
        source = "status_dot"
    elif (len(boxes) == 2 and all(b[6] == "frame" for b in boxes)
          and {b[4] for b in boxes} == {UNKNOWN, OFF} and _chart_keys(image, boxes)):
        source = "chart_key"
    else:
        return boxes
    return [b[:4] + (UNKNOWN, "weak", source) for b in boxes]


def detect_boxes(image, embedded=False):
    """Return normalized auxiliary evidence, never a final form inventory."""
    from itertools import chain
    from PIL import ImageChops, ImageOps
    margin = 8
    gray = image.convert("L")
    # For a red seal over black print, locate the underlying border using
    # the red channel. No state may be derived from the obscured pixels.
    seal = None
    if image.mode == "RGB":
        red = image.getchannel("R")
        color = ImageChops.subtract(red, gray)
        if color.getextrema()[1] > 65:
            seal = color.point([255 if v > 65 else 0 for v in range(256)])
            gray.paste(255, mask=seal)
    hist = gray.histogram()
    gray = ImageOps.expand(gray, border=margin, fill=255)
    stride = gray.width
    found = {}
    # The ordinary and pale passes adapt to the paper's white point.
    paper = max(range(128, 256), key=hist.__getitem__)

    def mask(fraction):
        return gray.point([int(v < paper*fraction) for v in range(256)]).tobytes()

    light = mask(.82)
    dark = mask(.4)
    normal = .57
    for fraction in (normal, .65, .88):
        ink = mask(fraction)
        # Prefer complete contours. Supplement them with stroke evidence
        # for crossed borders, touching letters and damaged scans.
        regions = chain(_contours(ink, stride), _frames(ink, stride))
        for x, y, w, h, source in regions:
            key = ((x + w//2)//4, (y + h//2)//4)
            if any((key[0]+i, key[1]+j) in found for i in (-1, 0, 1) for j in (-1, 0, 1)):
                continue
            state = _frame_state(ink, stride, x, y, w, h)
            if state is None or (source in ("overrun", "tilted") and state != ON):
                continue
            first = y*stride+x
            faint = sum(dark[p:p+w].count(1) for p in range(first, first+h*stride, stride)) < 2*w
            if _glyph_extensions(ink if faint and state == ON else light, stride, x, y, w, h):
                continue
            # A dark border can surround an almost erased mark. Do not
            # call it empty on the strength of the first pass alone.
            if (source in ("rotated", "tilted") or faint or
                    (state == OFF and _frame_state(light, stride, x, y, w, h) != OFF)):
                state = UNKNOWN
            x, y = x-margin, y-margin
            if seal is not None and seal.crop((x, y, x+w, y+h)).getbbox():
                state, source = UNKNOWN, "overlay"
            tier = "strong" if state in (ON, OFF) and source == "frame" and fraction == normal else "weak"
            found[key] = (x, y, w, h, state, tier, source)
        if fraction == normal:
            for x, y, w, h, source in _loose_marks(ink, stride):
                key = ((x + w//2)//4, (y + h//2)//4)
                found.setdefault(key, (x-margin, y-margin, w, h, UNKNOWN, "weak", source))
            for x, y, w, h, source in _slanted_frames(ink, stride):
                key = ((x + w//2)//4, (y + h//2)//4)
                if not any((key[0]+i, key[1]+j) in found for i in (-1, 0, 1) for j in (-1, 0, 1)):
                    found[key] = (x-margin, y-margin, w, h, UNKNOWN, "weak", source)
    candidates = []
    minimum = 0
    regions = _reading_order(found.values())
    if embedded:
        regions = _embedded_symbols(image, list(regions))
    for x, y, w, h, state, tier, source in regions:
        minimum += tier == "strong"
        if len(candidates) < _MAX_CANDIDATES:
            bbox = [x/image.width, y/image.height, (x+w)/image.width, (y+h)/image.height]
            candidates.append(dict(bbox=[round(v, 6) for v in bbox], state=state, tier=tier, source=source))
    return dict(detector_version=2, check_selections=True, min_checkboxes=minimum, candidates=candidates,
                detector_truncated=len(found) > _MAX_CANDIDATES)


def possible_boxes(image):
    """Compatibility for callers that only consume the geometric lower bound."""
    return detect_boxes(image)["min_checkboxes"]
