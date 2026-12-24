#!/bin/sh
set -eu
{ test "$#" -eq 3 || test "$#" -eq 4; } || { echo "用法: build.sh linux|darwin amd64|arm64 输出文件 [网页基础路径]" >&2; exit 2; }
target_os=$1
target_arch=$2
web_base=${4:-/}
case "$target_os/$target_arch" in linux/amd64|linux/arm64|darwin/amd64|darwin/arm64) ;; *) echo "不支持的构建目标" >&2; exit 2;; esac
root=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
mkdir -p "$(dirname -- "$3")"
output=$(CDPATH= cd -- "$(dirname -- "$3")" && pwd)/$(basename -- "$3")
stage=$(mktemp -d)
trap 'rm -rf -- "$stage"' EXIT
(cd "$root/frontend" && npm ci --no-audit --no-fund && npm run build -- --base="$web_base")
test -s "$root/frontend/dist/index.html"
cp -R "$root/backend-go/." "$stage/"
cp "$root/docs/schema.sql" "$stage/schema.sql"
cp -R "$root/frontend/dist/." "$stage/web/dist/"
(cd "$stage" && CGO_ENABLED=0 GOOS="$target_os" GOARCH="$target_arch" go build -mod=readonly -trimpath -o "$output" .)

