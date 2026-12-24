#!/bin/sh
# Build the Go service with the production PC frontend embedded for Kylin aarch64.
set -eu
if [ "$#" -ne 1 ]; then
    echo '用法：build-app.sh 输出文件' >&2
    exit 2
fi
root=$(CDPATH= cd -- "$(dirname -- "$0")/../.." && pwd)
mkdir -p -- "$(dirname -- "$1")"
output=$(CDPATH= cd -- "$(dirname -- "$1")" && pwd)/$(basename -- "$1")
stage=$(mktemp -d)
trap 'rm -rf -- "$stage"' EXIT
(cd "$root/frontend" && npm ci --no-audit --no-fund && npm run build -- --base=/material-audit/)
test -s "$root/frontend/dist/index.html"
mkdir -p "$stage/web"
cp "$root/backend-go/"*.go "$root/backend-go/go.mod" "$root/backend-go/go.sum" "$stage/"
cp -R "$root/backend-go/roles" "$stage/roles"
cp "$root/docs/schema.sql" "$stage/schema.sql"
cp -R "$root/frontend/dist" "$stage/web/dist"
(cd "$stage" && CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -mod=readonly -trimpath -ldflags='-s -w' -o "$output" .)
