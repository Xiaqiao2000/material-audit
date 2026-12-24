"""Offline rule workbook. Read cell values only, never evaluate a formula."""
import io
import json
import sys

from openpyxl import Workbook, load_workbook
from openpyxl.styles import Alignment, Font, PatternFill
from openpyxl.worksheet.datavalidation import DataValidation

from import_workbook import MAX_ROWS, MAX_BYTES, WorkbookError, check_package

SHEET = "审核规则"
# The first three columns are required. Keep widths and labels in sheet order.
FIELDS = {
    "要点编号": ("code", 255, 17),
    "要点标题": ("title", 255, 28),
    "判定标准": ("standard", 255, 58),
    "分类": ("category", 255, 16),
    "规则类型": ("rule_type", 16, 16),
    "严重程度": ("severity", 16, 14),
    "要求关联合同依据": ("requires_contract_basis", 8, 22),
    "合同依据说明": ("contract_basis", 2000, 30),
    "取证说明": ("evidence_guidance", 2000, 45),
    "整改建议": ("suggestion", 2000, 36),
}
ALIASES = {
    "编号": "要点编号", "规则编号": "要点编号", "审核点编号": "要点编号",
    "标题": "要点标题", "规则名称": "要点标题", "审核点": "要点标题", "审核要点": "要点标题",
    "审核标准": "判定标准", "检查标准": "判定标准", "核验标准": "判定标准",
    "类型": "规则类型", "严重等级": "严重程度", "合同依据": "合同依据说明",
    "需要合同依据": "要求关联合同依据", "不符时整改建议": "整改建议",
}
TYPES = {"": "custom", "自定义": "custom", "自定义可选": "custom", "强制": "mandatory", "强制必审": "mandatory"}
LEVELS = {"": "normal", "致命": "critical", "重大": "major", "一般": "normal", "提示": "info"}
FLAGS = {"": False, "否": False, "是": True, "true": True, "false": False, "0": False, "1": True}


def template():
    book = Workbook()
    sheet = book.active
    sheet.title = SHEET
    guide = book.create_sheet("示例与说明")
    for ws in (sheet, guide):
        ws.append(list(FIELDS))
        ws.freeze_panes = "C2"
        ws.row_dimensions[1].height = 30
        for cell, (_, _, width) in zip(ws[1], FIELDS.values()):
            ws.column_dimensions[cell.column_letter].width = width
            ws.column_dimensions[cell.column_letter].number_format = "@"
            cell.font = Font(bold=True, color="FFFFFF")
            cell.fill = PatternFill("solid", fgColor="234583" if cell.column <= 3 else "47658B")
            cell.alignment = Alignment(horizontal="center", vertical="center")
    for col, choices in [("E", "自定义,强制"), ("F", "致命,重大,一般,提示"), ("G", "是,否")]:
        validation = DataValidation(type="list", formula1='"' + choices + '"', allow_blank=True, showErrorMessage=True)
        validation.error = "请从下拉列表中选择有效值"
        sheet.add_data_validation(validation)
        validation.add(f"{col}2:{col}{MAX_ROWS + 1}")
    guide.append(["OPS-01", "巡检覆盖", "按合同约定频次逐期核对巡检记录，标出缺少记录的周期。",
                  "例行服务", "自定义", "重大", "是", "服务清单中的巡检频次", "对照巡检日期与服务周期。", "补充缺失周期的记录。"])
    guide.append(["OPS-02", "故障跟踪", "如发生故障，核对处理结果与未解决问题的后续安排。",
                  "应急服务", "自定义", "一般", "否", "", "核对工单与服务总结。", "补充处置记录。"])
    for row in (2, 3):
        guide.row_dimensions[row].height = 46
        for cell in guide[row]:
            cell.alignment = Alignment(vertical="center", wrap_text=True)
    for i, note in enumerate([
        "示例页不会导入。请在「审核规则」页从第 2 行填写，深蓝色的前三列为必填项，每列最多 255 字。",
        "只需保留要点编号、要点标题、判定标准三列也可导入。编号按文本填写，保留前导零。",
        "类型默认自定义，严重程度默认一般，关联合同依据默认否。取证说明等长文本最多 2000 字。",
        "每批最多 1000 条、2 MiB。请勿添加公式、外部链接、隐藏行列或其他字段。",
        "预览通过后方可写入草稿，不会覆盖同编号规则或自动发布。请另行确认发布范围。",
    ], 5):
        guide.merge_cells(start_row=i, start_column=1, end_row=i, end_column=5)
        guide.cell(i, 1, note).alignment = Alignment(vertical="center", wrap_text=True)
        guide.row_dimensions[i].height = 32
    buf = io.BytesIO()
    book.save(buf)
    return buf.getvalue()


def read_rows(data):
    if len(data) > MAX_BYTES:
        raise WorkbookError("文件大小不能超过 2 MiB")
    stream = io.BytesIO(data)
    check_package(stream)
    book = load_workbook(stream, read_only=True, data_only=False, keep_links=False)
    try:
        if SHEET in book.sheetnames:
            sheet = book[SHEET]
        elif len(book.worksheets) == 1 and book.active.title != "示例与说明":
            sheet = book.worksheets[0]
        else:
            raise WorkbookError("含多个工作表时，请将目标页命名为「审核规则」")
        if sheet.sheet_state != "visible":
            raise WorkbookError("请取消隐藏「审核规则」工作表")
        sheet.reset_dimensions()
        lines = sheet.iter_rows()
        headers = {}
        for pos, cell in enumerate(next(lines, [])):
            if cell.value is None:
                continue
            name = str(cell.value).strip()
            name = ALIASES.get(name, name)
            if cell.data_type == "f" or name not in FIELDS or name in headers.values():
                raise WorkbookError(f"第 {pos + 1} 列表头重复或不支持，请参照模板检查")
            headers[pos] = name
        if not {"要点编号", "要点标题", "判定标准"}.issubset(headers.values()):
            raise WorkbookError("第 1 行须包含要点编号、要点标题和判定标准")
        rows = []
        for number, cells in enumerate(lines, 2):
            if number > MAX_ROWS + 1:
                raise WorkbookError("每批最多导入 1000 条规则")
            row, errors = {}, []
            for pos, cell in enumerate(cells):
                value = cell.value
                if value is None or isinstance(value, str) and not value.strip():
                    continue
                label = headers.get(pos)
                if not label:
                    errors.append("请删除没有表头的内容")
                    continue
                field, limit, _ = FIELDS[label]
                if cell.data_type in ("e", "f"):
                    errors.append(label + "不能使用公式或错误值")
                    continue
                if (field == "code" and type(value) is int) or (
                    field == "requires_contract_basis" and isinstance(value, (int, bool))
                ):
                    value = str(value)
                if not isinstance(value, str):
                    errors.append(label + "须使用文本格式")
                    continue
                value = value.strip()
                if len(value) > limit or any(ord(c) < 32 and c not in "\n\r\t" for c in value):
                    errors.append(f"{label}包含控制字符或超过 {limit} 字")
                elif field == "code" and any(c.isspace() for c in value):
                    errors.append("编号不能包含空白字符")
                else:
                    row[field] = value
            if not row and not errors:
                continue
            for field, choices in (("rule_type", TYPES), ("severity", LEVELS), ("requires_contract_basis", FLAGS)):
                value = row.get(field, "").lower()
                row[field] = choices.get(value, value)
            rows.append(dict(row, row=number, error="，".join(dict.fromkeys(errors))))
        if not rows:
            raise WorkbookError("表中没有规则，请从第 2 行开始填写")
        return rows
    finally:
        book.close()


if __name__ == "__main__":
    if sys.argv[1] == "template":
        sys.stdout.buffer.write(template())
    else:
        try:
            result = json.dumps({"rows": read_rows(sys.stdin.buffer.read(MAX_BYTES + 1))}, ensure_ascii=False)
            if len(result.encode("utf-8")) > 4 * 1024 * 1024:
                raise WorkbookError("表格内容过多，请分批导入")
        except WorkbookError as exc:
            result = json.dumps({"error": str(exc)}, ensure_ascii=False)
        except Exception:
            result = json.dumps({"error": "工作簿无效，请使用审核规则导入模板"}, ensure_ascii=False)
        print(result)
