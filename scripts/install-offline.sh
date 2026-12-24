#!/bin/sh
set -eu
test "$#" -eq 4 || { echo "用法: install-offline.sh Go二进制 wheel目录 Python解释器 新版本安装目录" >&2; exit 2; }
root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
binary=$1
wheels=$2
py=$3
dest=$4
test -f "$binary" && test -s "$wheels/manifest.json"
"$py" "$root/scripts/wheel_manifest.py" verify "$wheels"
mkdir -p "$(dirname -- "$dest")"
mkdir "$dest"
dest=$(CDPATH= cd -- "$dest" && pwd)
complete=no
trap 'if [ "$complete" != yes ]; then rm -rf -- "$dest"; fi' EXIT
install -m 0755 "$binary" "$dest/audit-server"
mkdir "$dest/parser-py"
install -m 0644 "$root/parser-py/parser_cli.py" "$dest/parser-py/parser_cli.py"
install -m 0644 "$root/parser-py/checkboxes.py" "$root/parser-py/office_forms.py" "$root/parser-py/table_grid.py" "$dest/parser-py/"
install -m 0644 "$root/parser-py/people_excel.py" "$root/parser-py/rules_excel.py" "$root/parser-py/import_workbook.py" "$dest/parser-py/"
install -m 0644 "$root/parser-py/legacy_doc.py" "$root/parser-py/legacy_ppt.py" "$dest/parser-py/"
install -m 0644 "$root/parser-py/requirements.txt" "$dest/parser-py/requirements.txt"
"$py" -m venv "$dest/venv"
PIP_NO_INDEX=1 "$dest/venv/bin/python" -m pip --disable-pip-version-check install --no-index --find-links "$wheels" -r "$dest/parser-py/requirements.txt"
"$dest/venv/bin/python" -m pip check
"$dest/venv/bin/python" -c 'import docx,openpyxl,xlrd,pptx,pypdf,PIL,pypdfium2'
complete=yes
echo "已安装到 $dest"

