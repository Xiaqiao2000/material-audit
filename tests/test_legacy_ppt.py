"""Binary PPT regression. The fixture is a three-slide synthetic Chinese presentation,
written by LibreOffice 7.4.7.2 in PowerPoint 97 format. The thumbnail and summary
property streams were stripped. No Office installation is required by the tests.
"""
import importlib.util
import struct
import sys
import tempfile
import unittest
from dataclasses import replace
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
FIXTURE = ROOT / "tests/fixtures/legacy-ppt-cn.ppt"
sys.path.insert(0, str(ROOT / "parser-py"))
AVAILABLE = all(importlib.util.find_spec(name) for name in ("ppt2pptx", "doc2docx"))
if AVAILABLE:
    import legacy_ppt
    from doc2docx.cfb import CompoundFile, ObjectType
    from doc2docx.cfb.writer import write_compound_storage
    from ppt2pptx.errors import InvalidPpt


def record(kind, payload, version=0):
    return struct.pack("<HHI", version, kind, len(payload)) + payload


def slide_ref(ref):
    return record(1011, struct.pack("<IIIII", ref, 0, 0, 256 + ref, 0))


def outline(text):
    return record(3999, bytes(4)) + record(4000, text.encode("utf-16-le"))


@unittest.skipUnless(AVAILABLE, "requires binary Office parsers")
class LegacyPpt(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        compound = CompoundFile.from_path(FIXTURE)
        cls.stream = compound.open_stream("PowerPoint Document")
        cls.current = compound.open_stream("Current User")

    def edit(self, slide_list, slide=None, objects=b""):
        # Append a valid incremental edit. The current document gets a different
        # persist ID; old page and document records remain physically present.
        stream = bytearray(self.stream)
        previous = struct.unpack_from("<I", self.current, 16)[0]
        document_offset = len(stream)
        stream.extend(record(1000, objects + record(4080, slide_list, 15), 15))
        offsets = [document_offset]
        if slide is not None:
            offsets.append(len(stream))
            stream.extend(record(1006, slide, 15))
        directory_offset = len(stream)
        entries = [len(offsets) << 20 | 15, *offsets]
        stream.extend(record(6002, struct.pack(f"<{len(entries)}I", *entries)))
        edit_offset = len(stream)
        atom = bytearray(28)
        struct.pack_into("<III", atom, 8, previous, directory_offset, 15)
        stream.extend(record(4085, atom))
        current = bytearray(self.current)
        struct.pack_into("<I", current, 16, edit_offset)
        return bytes(stream), bytes(current)

    def test_chinese_slide_order_table_and_font_runs(self):
        self.assertEqual(legacy_ppt.read_ppt_slides(FIXTURE), [
            ["第一页合同核验", "履约金额￥１２３.45\n次行已核签\v同段软换行"],
            ["第二页验收表", "序号 | 凭证名称", "一 | 培训签到", "二 | 回执记录"],
            ["第三页完成记录"],
        ])

    def test_fast_save_reorders_and_removes_old_slide(self):
        stream, current = self.edit(slide_ref(7) + slide_ref(5))
        pages = legacy_ppt._slides(stream, current)
        self.assertEqual([p[0] for p in pages], ["第三页完成记录", "第一页合同核验"])

    def test_unreadable_picture_and_activex_are_reported(self):
        picture = record(0xF004, record(0xF00A, bytes(8), 0x4B2), 15)
        controls = record(0x0409, record(0x0FEE, b"", 15), 15)
        stream, current = self.edit(slide_ref(16), record(1036, picture, 15), controls)
        self.assertEqual(legacy_ppt._slides(stream, current),
                         [[{"source": "ppt_picture"}, {"source": "ppt_activex"}]])

    def test_missing_active_slide_or_damaged_edit_is_an_error(self):
        stream, current = self.edit(slide_ref(999))
        with self.assertRaises(InvalidPpt):
            legacy_ppt._slides(stream, current)
        stream = bytearray(stream)
        offset = struct.unpack_from("<I", current, 16)[0]
        struct.pack_into("<I", stream, offset + 16, offset)
        with self.assertRaisesRegex(InvalidPpt, "编辑链"):
            legacy_ppt._slides(stream, current)

    def test_encrypted_current_user(self):
        current = bytearray(self.current)
        struct.pack_into("<I", current, 12, 0xF3D1C4DF)
        with self.assertRaisesRegex(InvalidPpt, "加密"):
            legacy_ppt._slides(self.stream, bytes(current))

    def test_current_outline_with_empty_placeholder_and_repeated_text(self):
        slide_list = slide_ref(16) + outline("") + outline("同一文字") * 3 + outline("仅存在于本页大纲")
        by_ref = record(3998, struct.pack("<I", 1))
        inline = record(3999, bytes(4)) + record(4000, "同一文字".encode("utf-16-le"))
        shapes = b"".join(record(0xF004, record(0xF00D, text, 15), 15) for text in [by_ref, inline])
        stream, current = self.edit(slide_list, record(1036, record(0xF002, shapes, 15), 15))
        self.assertEqual(legacy_ppt._slides(stream, current), [["同一文字"] * 3 + ["仅存在于本页大纲"]])

    def test_bad_outline_index_never_falls_back_to_previous_placeholder(self):
        box = record(0xF00D, record(3998, struct.pack("<I", 1)), 15)
        stream, current = self.edit(slide_ref(16) + outline("不能错引"), record(1036, record(0xF004, box, 15), 15))
        with self.assertRaisesRegex(InvalidPpt, "引用越界"):
            legacy_ppt._slides(stream, current)

    def test_truncated_shape_tail_is_an_error(self):
        stream, current = self.edit(slide_ref(16), record(1036, record(0xF004, b"", 15) + b"x", 15))
        with self.assertRaises(InvalidPpt):
            legacy_ppt._slides(stream, current)

    def test_nested_presentation_does_not_replace_root_streams(self):
        compound = CompoundFile.from_path(FIXTURE)
        root = compound.get_entry("")
        nested = replace(root, object_type=ObjectType.STORAGE)
        doc = compound.get_entry("PowerPoint Document")
        user = compound.get_entry("Current User")
        file = write_compound_storage(root, (
            (doc.name, doc, self.stream), (user.name, user, self.current), ("Object", nested, None),
            ("Object/" + doc.name, doc, b"embedded"), ("Object/" + user.name, user, b"embedded"),
        ))
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "nested.ppt"
            path.write_bytes(file)
            self.assertEqual(legacy_ppt.read_ppt_slides(path), legacy_ppt.read_ppt_slides(FIXTURE))


if __name__ == "__main__":
    unittest.main()
