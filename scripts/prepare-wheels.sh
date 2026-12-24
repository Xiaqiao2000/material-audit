#!/bin/sh
set -eu
test "$#" -eq 2 || { echo "用法: prepare-wheels.sh Python解释器 新的wheel目录" >&2; exit 2; }
root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
py=$1
dest=$2
"$py" -c 'import sys; assert sys.version_info[:2] in ((3,8),(3,9)), "需要目标环境的 Python 3.8/3.9"'
mkdir -p "$(dirname -- "$dest")"
mkdir "$dest"
"$py" -m pip --disable-pip-version-check download --only-binary=:all: -r "$root/parser-py/requirements.txt" -d "$dest"
"$py" "$root/scripts/wheel_manifest.py" create "$dest"

