"""Read Office form controls and embedded media without executing external content."""
from __future__ import annotations

import posixpath
import re
from collections import defaultdict, deque

from lxml import etree

from checkboxes import ON, OFF, UNKNOWN, W, on_off

R = "{http://schemas.openxmlformats.org/officeDocument/2006/relationships}"
REL = R + "id"
MC = "{http://schemas.openxmlformats.org/markup-compatibility/2006}"
_FONT_ATTRS = ("ascii", "hAnsi", "eastAsia", "cs", "hint")
_CHOICE_WORD_TAGS = (
    W + "txbxContent",
    W + "p",
    W + "sdt",
    W + "sym",
    W + "fldChar",
    W + "fldSimple",
    W + "control",
)
_VECTOR_FORMATS = {
    ".emf": ("emf", "unsupported_vector_emf", "EMF 矢量图暂不支持离线直接识读"),
    ".wmf": ("wmf", "unsupported_vector_wmf", "WMF 矢量图暂不支持离线直接识读"),
    ".svg": ("svg", "unsupported_vector_svg", "SVG 矢量图暂不支持离线直接识读"),
}


def xml(package, path):
    return etree.fromstring(package.read(path), parser=etree.XMLParser(resolve_entities=False, no_network=True))


def relationships(package, path):
    base, filename = posixpath.split(path)
    rels = posixpath.join(base, "_rels", filename + ".rels")
    if rels not in package.NameToInfo:
        return {}
    return {r.get("Id"): posixpath.normpath(posixpath.join(base, r.get("Target", ""))).lstrip("/")
            for r in xml(package, rels) if r.get("TargetMode") != "External"}


def _cell_styles(package):
    # Cell checkboxes are booleans whose XF resolves via the feature bag
    # mapper to XFComplement -> XFControls -> Checkbox. Other booleans stay as-is.
    name = "xl/featurePropertyBag/featurePropertyBag.xml"
    if name not in package.namelist() or "xl/styles.xml" not in package.namelist():
        return {}
    bags = xml(package, name).findall("{*}bag")
    mapping = []
    for b in bags:
        if b.get("type") == "XFComplements":
            mapping.extend(b.findall("{*}a/{*}bagId"))
    styles = {}
    for idx, style in enumerate(xml(package, "xl/styles.xml").findall("{*}cellXfs/{*}xf")):
        xf = style.find(".//{*}xfComplement")
        if xf is None:
            continue
        try:
            ref = mapping[int(xf.get("i"))]
            for kind in ("XFComplement", "XFControls", "Checkbox"):
                if not (ref.text or "").isdigit():
                    raise ValueError
                bag = bags[int(ref.text)]
                if bag.get("type") != kind:
                    break
                if kind == "Checkbox":
                    styles[idx] = True
                else:
                    ref = bag.find("{*}bagId[@k='%s']" % ("XFControls" if kind == "XFComplement" else "CellControl"))
        except (AttributeError, TypeError, ValueError, IndexError):
            styles[idx] = False
    return styles


def _anchor(client):
    anchor = client.findtext("{*}Anchor") or ""
    values = anchor.split(",")
    if len(values) >= 3:
        col, row = values[0].strip(), values[2].strip()
    else:
        start = client.find(".//{*}from")
        if start is None:
            start = client
        row = start.findtext("{*}row") or start.findtext("{*}Row") or ""
        col = start.findtext("{*}col") or start.findtext("{*}Column") or ""
    if row.isdigit() and col.isdigit() and int(row) < 1048576 and int(col) < 16384:
        return int(row) + 1, int(col) + 1
    return None


def _controls(package, path, visited):
    rels = relationships(package, path)
    controls = {}
    for part in rels.values():
        if not part.lower().endswith(".vml") or part not in package.namelist():
            continue
        visited.add(part)
        for client in xml(package, part).iter("{*}ClientData"):
            if client.get("ObjectType", "").lower() not in ("checkbox", "radio"):
                continue
            shape = client.getparent()
            label = shape.find("{*}textbox")
            caption = "".join(label.itertext()).strip() if label is not None else ""
            shape_id = shape.get("{urn:schemas-microsoft-com:office:office}spid") or shape.get("id", "")
            number = re.sub("^_x0000_s", "", shape_id) or str(len(controls))
            checked = client.findtext("{*}Checked")
            # Legacy VML omits Checked for a cleared box.
            state = OFF if checked is None else on_off(checked)
            if number in controls:
                state = UNKNOWN
                number += "-" + str(len(controls))
            controls[number] = (state, _anchor(client), caption, "excel_vml")
    if not any("/ctrlProps/" in p or "/activeX/" in p for p in rels.values()):
        return controls
    for control in xml(package, path).iter("{*}control"):
        part = rels.get(control.get(REL))
        if not part or part not in package.namelist():
            continue
        visited.add(part)
        props = xml(package, part)
        if "/activeX/" in part:
            state = UNKNOWN
        elif props.get("objectType", "").lower() in ("checkbox", "radio"):
            state = on_off(props.get("checked", "Unchecked"))
        else:
            continue
        key = control.get("shapeId") or part
        pos = _anchor(control)
        name = control.get("name", "")
        if key in controls:
            previous, anchor, caption, _ = controls[key]
            if previous != state or (pos and anchor and pos != anchor):
                state = UNKNOWN
            pos = pos or anchor
            name = caption or name
        controls[key] = (state, pos, name, "excel_control")
    return controls


class ExcelForms:
    def __init__(self, package, boxes):
        self.boxes = boxes
        self.styles = _cell_styles(package)
        self.rows = defaultdict(lambda: defaultdict(dict))
        self.unplaced = []
        self.spans = defaultdict(lambda: defaultdict(dict))
        rels = relationships(package, "xl/workbook.xml")
        visited = set()
        for sheet in xml(package, "xl/workbook.xml").findall("{*}sheets/{*}sheet"):
            name = sheet.get("name")
            path = rels.get(sheet.get(REL))
            if not path:
                continue
            from table_grid import rect, span
            for merged in xml(package, path).findall("{*}mergeCells/{*}mergeCell"):
                r, c, last_r, last_c = rect(merged.get("ref", ""))
                self.spans[name][r][c] = span(last_r - r + 1, last_c - c + 1)
            for state, pos, caption, source in _controls(package, path, visited).values():
                if pos is None:
                    self.unplaced.append((name, boxes.mark(UNKNOWN, source) + caption))
                    continue
                row, col = pos
                by_col = self.rows[name][row]
                mark = boxes.mark(state, source, row=row, column=col)
                by_col[col] = (by_col.get(col, "") + " " + mark + caption).strip()
        for path in package.namelist():
            if path in visited:
                continue
            if path.startswith("xl/ctrlProps/") and path.endswith(".xml"):
                if xml(package, path).get("objectType", "").lower() in ("checkbox", "radio"):
                    self.unplaced.append(("未定位控件", boxes.mark(UNKNOWN, "excel_control")))
            elif path.endswith(".vml") and any(c.get("ObjectType", "").lower() in ("checkbox", "radio")
                                              for c in xml(package, path).iter("{*}ClientData")):
                self.unplaced.append(("未定位控件", boxes.mark(UNKNOWN, "excel_vml")))

    def cells(self, sheet, row, values, defs):
        result = self.rows[sheet].pop(row, {})
        for col, (value, cell) in enumerate(zip(values, defs), 1):
            style = getattr(cell, "_style_id", None)
            if style in self.styles:
                state = on_off(value) if self.styles[style] and type(value) is bool else UNKNOWN
                value = self.boxes.mark(state, "excel_cell", row=row, column=col)
            elif isinstance(value, str) and getattr(cell, "has_style", False):
                value = self.boxes.symbol_text(value, cell.font.name)
            if value is not None and str(value).strip():
                result[col] = (str(value) + " " + result.get(col, "")).strip()
        return result


def _legacy_object(record):
    import struct
    # BIFF8 Obj: FtCmo, FtCbls, optional links, FtCblsData. Some Calc
    # writers use the FtCbls id again on the 8-byte final structure.
    if len(record) < 8 or struct.unpack_from("<HH", record) != (0x15, 18):
        return None
    kind = struct.unpack_from("<H", record, 4)[0]
    if kind == 0x08:  # Pictures and unsupported embedded controls
        return UNKNOWN
    if kind not in (0x0B, 0x0C):
        return None
    offset, old, values = 22, None, []
    while offset + 4 <= len(record):
        kind, size = struct.unpack_from("<HH", record, offset)
        offset += 4
        if offset + size > len(record):
            return UNKNOWN
        if kind == 0:
            break
        if (kind, size) == (0x0A, 12):
            old = struct.unpack_from("<H", record, offset)[0]
        if kind in (0x12, 0x0A) and size == 8:
            value = struct.unpack_from("<H", record, offset)[0]
            if kind == 0x0A and value != old:
                return UNKNOWN
            values.append(on_off(value))
        offset += size
    return values[0] if len(values) == 1 else UNKNOWN


def _legacy_anchor(record):
    import struct
    # Walk the OfficeArt headers, never search for a byte pattern in arbitrary data.
    pos, anchor = 0, None
    while pos + 8 <= len(record):
        opt, kind, size = struct.unpack_from("<HHI", record, pos)
        pos += 8
        if opt & 15 == 15:
            continue
        if pos + size > len(record):
            break
        if kind == 0xF010 and size == 18:
            col, _, row = struct.unpack_from("<HHH", record, pos+2)
            anchor = (row+1, col+1) if col < 256 else None
        pos += size
    return anchor


def legacy_excel_controls(path, boxes):
    import struct
    import sys
    raw = path.read_bytes()
    if raw[:8] == bytes.fromhex("D0CF11E0A1B11AE1"):
        if sys.version_info >= (3, 10):
            from doc2docx.cfb import CompoundFile
            book = CompoundFile(raw)
            name = next(e.path for e in book.entries if e.path.casefold() in ("workbook", "book"))
            raw = book.open_stream(name)
        else:
            from xlrd.compdoc import CompDoc
            book = CompDoc(raw)
            raw = book.get_named_stream("Workbook") or book.get_named_stream("Book")
    controls, sheets = [], {}
    pos, sheet, anchor, current, caption_size = 0, "", None, None, 0
    while pos + 4 <= len(raw):
        kind, size = struct.unpack_from("<HH", raw, pos)
        if pos in sheets:
            sheet = sheets[pos]
        data = raw[pos+4:pos+4+size]
        pos += 4 + size
        if kind == 0 and size == 0:
            break
        if kind == 0x85 and len(data) >= 8:  # BoundSheet8
            wide = data[7] & 1
            name = data[8:8 + data[6] * (1+wide)].decode("utf-16-le" if wide else "latin-1", "replace")
            sheets[struct.unpack_from("<I", data)[0]] = name
        elif kind == 0xEC:  # MsoDrawing
            anchor = _legacy_anchor(data)
        elif kind == 0x5D:
            current = None
            state = _legacy_object(data)
            if state:
                current = dict(sheet=sheet, anchor=anchor, state=state, caption="")
                controls.append(current)
            anchor = None
            caption_size = 0
        elif kind == 0x1B6 and current and len(data) >= 12:  # TxO
            caption_size = struct.unpack_from("<H", data, 10)[0]
        elif kind == 0x3C and current and caption_size and data:  # Continue
            wide = data[0] & 1
            count = caption_size * (1+wide)
            if len(data) >= count+1:
                current["caption"] = data[1:count+1].decode("utf-16-le" if wide else "latin-1", "replace")
            else:
                current["state"] = UNKNOWN
            current = None
        elif kind == 0x0A:
            sheet, anchor, current = "", None, None
    rows = defaultdict(dict)
    for control in controls:
        name, anchor = control["sheet"], control["anchor"]
        if not name or not anchor:
            boxes.mark(UNKNOWN, "xls_object")
            continue
        row, col = anchor
        cell = rows[(name, row)]
        mark = boxes.mark(control["state"], "xls_object", row=row, column=col)
        cell[col] = (cell.get(col, "")+" "+mark+control["caption"]).strip()
    return rows


def merge_legacy_row(sheet, row, values, controls):
    result = controls.pop((sheet, row), {})
    if not result:
        return values
    for col, value in enumerate(values, 1):
        if value is not None and str(value).strip():
            result[col] = (str(value)+" "+result.get(col, "")).strip()
    return result


def _extract_rfonts(rfonts):
    if rfonts is None:
        return {}
    out = {}
    for attr in _FONT_ATTRS:
        val = rfonts.get(W + attr)
        if val:
            out[attr] = val
    return out


def _merge_fonts(target, source):
    for attr in _FONT_ATTRS:
        if not target.get(attr) and source.get(attr):
            target[attr] = source[attr]


class WordFontResolver:
    """Resolve effective rFonts slots for a Word run using word/styles.xml."""

    def __init__(self, styles_root=None):
        self._doc_defaults = {}
        self._styles = {}
        self._defaults = {}
        self._cache = {}
        if styles_root is None:
            return
        defaults = styles_root.find(W + "docDefaults/" + W + "rPrDefault/" + W + "rPr/" + W + "rFonts")
        self._doc_defaults = _extract_rfonts(defaults)
        for style in styles_root.findall(W + "style"):
            style_id = style.get(W + "styleId")
            if not style_id:
                continue
            stype = style.get(W + "type", "")
            based_el = style.find(W + "basedOn")
            based_on = based_el.get(W + "val", "") if based_el is not None else ""
            rfonts = style.find(W + "rPr/" + W + "rFonts")
            self._styles[style_id] = {
                "type": stype,
                "based_on": based_on,
                "fonts": _extract_rfonts(rfonts),
            }
            if style.get(W + "default") in ("1", "true") and stype and stype not in self._defaults:
                self._defaults[stype] = style_id

    @classmethod
    def from_package(cls, package):
        if "word/styles.xml" not in package.NameToInfo:
            return cls(None)
        try:
            return cls(xml(package, "word/styles.xml"))
        except Exception:
            return cls(None)

    def _style_fonts(self, style_id):
        if not style_id:
            return {}
        if style_id in self._cache:
            return self._cache[style_id]
        merged = {}
        seen = set()
        current = style_id
        for _ in range(16):
            if not current or current in seen or current not in self._styles:
                break
            seen.add(current)
            entry = self._styles[current]
            _merge_fonts(merged, entry["fonts"])
            current = entry["based_on"]
        self._cache[style_id] = merged
        return merged

    def resolve(self, run):
        """Merge r/rPr -> rStyle -> pPr/rPr -> pStyle -> tblStyle -> docDefaults."""
        fonts = {}
        r_pr = run.find(W + "rPr")
        if r_pr is not None:
            _merge_fonts(fonts, _extract_rfonts(r_pr.find(W + "rFonts")))
            r_style = r_pr.find(W + "rStyle")
            if r_style is not None:
                _merge_fonts(fonts, self._style_fonts(r_style.get(W + "val")))

        para = None
        tbl = None
        crossed_txbx = False
        node = run.getparent()
        while node is not None:
            if node.tag == W + "p" and para is None:
                para = node
            elif node.tag == W + "txbxContent":
                crossed_txbx = True
            elif node.tag == W + "tbl" and tbl is None and not crossed_txbx:
                tbl = node
            node = node.getparent()

        if para is not None:
            p_pr = para.find(W + "pPr")
            p_style_id = ""
            if p_pr is not None:
                p_rpr = p_pr.find(W + "rPr")
                if p_rpr is not None:
                    _merge_fonts(fonts, _extract_rfonts(p_rpr.find(W + "rFonts")))
                    pr_style = p_rpr.find(W + "rStyle")
                    if pr_style is not None:
                        _merge_fonts(fonts, self._style_fonts(pr_style.get(W + "val")))
                p_style = p_pr.find(W + "pStyle")
                if p_style is not None:
                    p_style_id = p_style.get(W + "val", "")
            if not p_style_id:
                p_style_id = self._defaults.get("paragraph", "")
            if p_style_id:
                _merge_fonts(fonts, self._style_fonts(p_style_id))

        if tbl is not None:
            tbl_style = tbl.find(W + "tblPr/" + W + "tblStyle")
            if tbl_style is not None:
                _merge_fonts(fonts, self._style_fonts(tbl_style.get(W + "val")))

        _merge_fonts(fonts, self._doc_defaults)
        return fonts


def prune_alternate_fallbacks(root):
    """Remove mc:Fallback when mc:Choice already carries Word text/controls."""
    for alt in reversed(list(root.iter(MC + "AlternateContent"))):
        if alt.getparent() is None:
            continue
        choices = alt.findall(MC + "Choice")
        if any(choice.find(".//" + tag) is not None for choice in choices for tag in _CHOICE_WORD_TAGS):
            for fallback in alt.findall(MC + "Fallback"):
                alt.remove(fallback)


def vector_format_info(path_or_name):
    ext = posixpath.splitext(path_or_name or "")[1].lower()
    return _VECTOR_FORMATS.get(ext)


def _is_decodable_raster(package, target):
    if not target or vector_format_info(target) is not None:
        return False
    try:
        from PIL import Image
        available = set(Image.registered_extensions().values())
        formats = [fmt for fmt in ("BMP", "JPEG", "PNG", "TIFF", "WEBP", "GIF") if fmt in available]
        with package.open(target) as stream, Image.open(stream, formats=formats) as picture:
            return getattr(picture, "n_frames", 1) == 1 and min(picture.size) >= 4
    except Exception:
        return False


def _resolve_media_ref(item, rels, known):
    ref = (item.get(R + "embed") or item.get(REL) or item.get(R + "link")
           or item.get("{urn:schemas-microsoft-com:office:office}relid"))
    if not ref:
        return None, False
    target = rels.get(ref)
    if not target or target not in known or not target.startswith(("word/media/", "xl/media/", "ppt/media/")):
        return None, True
    return target, True


def _collect_node_pictures(node, rels, known, package):
    if not isinstance(node.tag, str):
        return []
    tag = etree.QName(node).localname
    if tag == "AlternateContent":
        choice_pics = []
        fallback_pics = []
        for child in node:
            if not isinstance(child.tag, str):
                continue
            child_tag = etree.QName(child).localname
            if child_tag == "Choice":
                choice_pics.extend(_collect_node_pictures(child, rels, known, package))
            elif child_tag == "Fallback":
                fallback_pics.extend(_collect_node_pictures(child, rels, known, package))
        if any(_is_decodable_raster(package, t) for t in choice_pics):
            return choice_pics
        if any(_is_decodable_raster(package, t) for t in fallback_pics):
            return fallback_pics
        return choice_pics if choice_pics else fallback_pics

    if tag == "blip":
        target, has_ref = _resolve_media_ref(node, rels, known)
        svg_targets = []
        for desc in node.iter():
            if desc is not node and isinstance(desc.tag, str) and etree.QName(desc).localname == "svgBlip":
                st, sh = _resolve_media_ref(desc, rels, known)
                if sh:
                    svg_targets.append(st)
        if target is not None:
            return [target]
        if svg_targets:
            return svg_targets
        return [None]

    if tag == "svgBlip":
        target, has_ref = _resolve_media_ref(node, rels, known)
        return [target] if has_ref else [None]

    if tag == "imagedata":
        target, _ = _resolve_media_ref(node, rels, known)
        return [target]

    if tag == "blipFill":
        pics = []
        for child in node:
            pics.extend(_collect_node_pictures(child, rels, known, package))
        if any(_is_decodable_raster(package, t) for t in pics):
            return [t for t in pics if not (t and vector_format_info(t) and vector_format_info(t)[0] == "svg")]
        return pics

    if tag == "drawing":
        direct_raster = False
        entries = []
        for child in node:
            if not isinstance(child.tag, str):
                continue
            child_tag = etree.QName(child).localname
            pics = _collect_node_pictures(child, rels, known, package)
            if child_tag == "blip" and any(_is_decodable_raster(package, t) for t in pics):
                direct_raster = True
            entries.append((child_tag, pics))
        out = []
        for child_tag, pics in entries:
            if direct_raster and child_tag == "svgBlip":
                continue
            out.extend(pics)
        return out

    out = []
    for child in node:
        out.extend(_collect_node_pictures(child, rels, known, package))
    return out


def office_pictures(package, extension):
    """Follow document references only. Never resolve an external URL."""
    root = {".docx": "word/document.xml", ".xlsx": "xl/workbook.xml", ".pptx": "ppt/presentation.xml"}[extension]
    queue, seen = deque([(root, "")]), set()
    known = set(package.namelist())
    children = {"headerReference", "footerReference", "sheet", "sldId", "drawing", "legacyDrawing"}
    images = set()
    while queue:
        part, location = queue.popleft()
        if part in seen or part not in known:
            continue
        seen.add(part)
        rels = relationships(package, part)
        if part.startswith("xl/worksheets/") and not rels:
            continue  # Do not load large sheets which have no drawing relationships.
        tree = xml(package, part)
        page = 0
        for item in tree.iter():
            if not isinstance(item.tag, str):
                continue
            tag = etree.QName(item).localname
            if tag in children:
                target = rels.get(item.get(REL))
                if target and target.endswith((".xml", ".vml")):
                    label = location
                    if tag == "sldId":
                        page += 1
                        label = "幻灯片 %d" % page
                    if tag == "sheet":
                        label = item.get("name", "")
                    if tag in ("headerReference", "footerReference"):
                        label = "页眉" if tag == "headerReference" else "页脚"
                    queue.append((target, label))
        for target in _collect_node_pictures(tree, rels, known, package):
            if target is None:
                yield None, location
            elif target not in images:
                images.add(target)
                yield package.getinfo(target), location
