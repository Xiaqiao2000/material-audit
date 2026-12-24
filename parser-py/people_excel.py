"""Administrator workbook I/O. No database, directory or network access."""
import io
import json
import sys
from openpyxl import Workbook, load_workbook
from openpyxl.styles import Alignment, Font, PatternFill
from openpyxl.worksheet.datavalidation import DataValidation

from import_workbook import MAX_ROWS, MAX_BYTES, WorkbookError, check_package

SHEET = "人员导入"
FIELDS = {"账号": "username", "姓名": "display_name", "角色": "role", "部门": "department"}
LIMITS = {"账号": 100, "姓名": 150, "角色": 20, "部门": 80}


def template(mode):
    book = Workbook()
    sheet = book.active
    sheet.title = SHEET
    sheet.append(list(FIELDS))
    sheet.freeze_panes = "A2"
    for key in "ABCD":
        sheet.column_dimensions[key].width = 26
        sheet.column_dimensions[key].number_format = "@"
    roles = DataValidation(type="list", formula1='"普通成员,项目经理,系统管理员"', showErrorMessage=True)
    roles.error = "请选择普通成员、项目经理或系统管理员"
    sheet.add_data_validation(roles)
    roles.add(f"C2:C{MAX_ROWS + 1}")
    guide = book.create_sheet("示例与说明")
    guide.append(["填写示例（本页不会导入）", "姓名", "角色", "部门"])
    guide.append(["example.member", "示例成员", "普通成员", "示例运维组"])
    guide.append(["example.manager", "示例经理", "项目经理", "示例服务组"])
    for key in "ABCD":
        guide.column_dimensions[key].width = 32
    notes = [
        "请在「人员导入」页填写，保留表头。账号、角色必填，每批最多 1000 人，文件不超过 2 MiB。",
        "请将账号填成文本。不要添加密码、公式、隐藏行或其他列。账号不区分大小写。",
        ("使用域短账号。姓名由企业目录维护，表中姓名不会写入。新账号首次域认证成功后生效。"
         if mode == "ad" else "新增本地用户须填写姓名，导入后通过「重置密码」设置初始密码。已有用户姓名留空则保留。"),
        "部门选填，仅供管理查询。留空保留原部门。部门不影响权限或项目归属。",
        "项目经理可自助登记本人创建且未指派的项目。授予资格不会自动指派任何项目。",
        "系统管理员可维护账号和指派经理。更改管理员权限需单独确认。本人和应急账号不可导入。",
        "上传后逐行检查变更。有错误时整批不写入。修正后请重新上传。",
    ]
    for i, note in enumerate(notes, 5):
        guide.merge_cells(start_row=i, start_column=1, end_row=i, end_column=4)
        guide.cell(i, 1, note).alignment = Alignment(vertical="center", wrap_text=True)
        guide.row_dimensions[i].height = 34
    for ws in (sheet, guide):
        ws.row_dimensions[1].height = 27
        for cell in ws[1]:
            cell.fill = PatternFill("solid", fgColor="244681")
            cell.font = Font(bold=True, color="FFFFFF")
            cell.alignment = Alignment(horizontal="center", vertical="center")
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
        if SHEET not in book.sheetnames or book[SHEET].sheet_state != "visible":
            raise WorkbookError("缺少可见的「人员导入」工作表，请使用模板")
        sheet = book[SHEET]
        sheet.reset_dimensions()
        cells = sheet.iter_rows()
        columns = {}
        for i, cell in enumerate(next(cells, [])):
            if cell.value is None:
                continue
            name = str(cell.value).strip()
            if name not in FIELDS or name in columns.values() or cell.data_type == "f":
                raise WorkbookError("表头重复或无效。仅支持账号、姓名、角色、部门，不接收密码")
            columns[i] = name
        if not {"账号", "角色"}.issubset(columns.values()):
            raise WorkbookError("第 1 行须包含账号和角色表头")
        rows = []
        for number, cells_in_row in enumerate(cells, 2):
            if number > MAX_ROWS + 1:
                raise WorkbookError("每批最多导入 1000 人")
            row = {}
            errors = []
            for i, cell in enumerate(cells_in_row):
                value = cell.value
                if value is None or isinstance(value, str) and not value.strip():
                    continue
                label = columns.get(i)
                if not label:
                    errors.append("请删除没有表头的内容")
                elif cell.data_type == "f":
                    errors.append(label + "不能使用公式")
                elif cell.data_type == "e" or not isinstance(value, str):
                    errors.append(label + "须使用文本格式")
                elif len(value.strip()) > LIMITS[label] or any(ord(c) < 32 for c in value):
                    errors.append(f"{label}包含控制字符或超过 {LIMITS[label]} 字")
                else:
                    row[FIELDS[label]] = value.strip()
            if row or errors:
                rows.append(dict(row, row=number, error="，".join(dict.fromkeys(errors))))
        if not rows:
            raise WorkbookError("「人员导入」页没有数据，请从第 2 行开始填写")
        return rows
    finally:
        book.close()


if __name__ == "__main__":
    if sys.argv[1] == "template":
        sys.stdout.buffer.write(template(sys.argv[2]))
    else:
        try:
            result = {"rows": read_rows(sys.stdin.buffer.read(MAX_BYTES + 1))}
        except WorkbookError as exc:
            result = {"error": str(exc)}
        except Exception:
            result = {"error": "工作簿无效，请使用人员模板另存为 .xlsx 后重试"}
        print(json.dumps(result, ensure_ascii=False))
