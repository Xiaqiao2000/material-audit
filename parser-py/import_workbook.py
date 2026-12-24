"""Size and package checks shared by the two offline Excel imports."""
from xml.parsers import expat
from zipfile import ZIP_DEFLATED, ZIP_STORED, ZipFile

MAX_ROWS = 1000
MAX_BYTES = 2 * 1024 * 1024


class WorkbookError(ValueError):
    pass


def check_package(stream):
    # Read-only mode still loads styles and shared strings. Bound these, XML
    # nesting and cell coordinates before any worksheet is opened.
    with ZipFile(stream) as archive:
        parts = archive.infolist()
        if len(parts) > 128 or sum(p.file_size for p in parts) > 8 * 1024 * 1024:
            raise WorkbookError("表格解压后过大或组件过多，请使用导入模板")
        if len({p.filename for p in parts}) != len(parts):
            raise WorkbookError("工作簿包含重复组件，请重新保存为 .xlsx")
        count = 0
        standard = False

        def reject_dtd(*_):
            raise WorkbookError("不支持包含文档类型声明的表格")

        def start(tag, attrs):
            nonlocal count, depth, standard
            count += 1
            depth += 1
            if depth > 64 or count > 100000:
                raise WorkbookError("表格结构过于复杂，请使用导入模板")
            if attrs.get("TargetMode", "").lower() == "external":
                raise WorkbookError("请移除工作簿外部链接")
            if part.filename == "[Content_Types].xml" and attrs.get("ContentType") == (
                    "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet.main+xml"):
                standard = True
            kind = tag.rsplit("}", 1)[-1]
            if kind == "col" and attrs.get("hidden") in ("1", "true"):
                raise WorkbookError("请取消隐藏列并检查全部待导入数据")
            if kind == "row":
                if attrs.get("hidden") in ("1", "true"):
                    raise WorkbookError("请取消隐藏行并检查全部待导入数据")
                if int(attrs.get("r", "0")) > MAX_ROWS + 1:
                    raise WorkbookError("导入范围为第 2 至 1001 行，请删除范围外的行")

        def end(_):
            nonlocal depth
            depth -= 1

        for part in parts:
            if part.is_dir():
                continue
            if (part.flag_bits & 1 or part.compress_type not in (ZIP_STORED, ZIP_DEFLATED)
                    or not part.filename.lower().endswith((".xml", ".rels"))):
                raise WorkbookError("请使用不含宏、附件和加密内容的 .xlsx 模板")
            depth = 0
            parser = expat.ParserCreate(namespace_separator="}")
            parser.StartDoctypeDeclHandler = reject_dtd
            parser.StartElementHandler = start
            parser.EndElementHandler = end
            with archive.open(part) as xml:
                parser.ParseFile(xml)
        if not standard:
            raise WorkbookError("请上传标准 .xlsx 工作簿")
