#!/bin/bash
set -euo pipefail
umask 077
[[ $EUID == 0 && $# == 1 ]] || { echo '用法：以 root 运行 install-systemd.sh 已部署的安装目录' >&2; exit 2; }
prefix=$(cd -- "$1" && pwd -P)
owner=$(stat -c %U -- "$prefix")
[[ "$prefix" =~ ^/[a-zA-Z0-9._/-]+$ && "$owner" =~ ^[a-zA-Z_][a-zA-Z0-9_.-]*$ && "$owner" != root ]] ||
    { echo '请选择普通服务用户持有的部署目录。systemd 安装路径可使用字母、数字、点、下划线、横线和斜线。' >&2; exit 1; }
owner_home=$(getent passwd "$owner" | cut -d: -f6)
[[ "$owner_home" == /* && "$prefix" == "$(realpath -m -- "${owner_home%/}/appdata/aiops/material_audit")" ]] ||
    { echo '请从应用账号的家目录选择 appdata/aiops/material_audit 安装目录' >&2; exit 1; }
[[ -f "$prefix/.material-audit" && -x "$prefix/auditctl" ]] || { echo '请先以服务用户完成 deploy' >&2; exit 1; }
deploy=$(cd -- "$(dirname -- "$(readlink -f -- "$0")")" && pwd -P)
unit=material-audit.service
file=/etc/systemd/system/$unit
candidate=$(mktemp /run/material-audit-unit.XXXXXXXX)
trap 'rm -f -- "$candidate"' EXIT
sed -e "s|@PREFIX@|$prefix|g" -e "s|@USER@|$owner|g" "$deploy/material-audit.service.in" > "$candidate"
if [[ -e "$file" ]]; then
    expected=$(sha256sum < "$candidate")
    installed=$(sha256sum < "$file")
    [[ "$expected" == "$installed" ]] || { echo "已有不同的 $file，请先核对服务归属。" >&2; exit 1; }
    systemctl daemon-reload
    systemctl enable "$unit"
    systemctl start "$unit"
    runuser -u "$owner" -- "$prefix/auditctl" status
    exit 0
fi
existing=$(systemctl show -p FragmentPath "$unit" 2>/dev/null || true)
[[ -z "$existing" || "$existing" == FragmentPath= ]] ||
    { echo '系统已有同名服务，请先核对现有 unit。' >&2; exit 1; }
was_running=0
if runuser -u "$owner" -- "$prefix/auditctl" status; then was_running=1
else rc=$?; [[ $rc == 3 ]] || exit "$rc"; fi
if (( was_running )); then runuser -u "$owner" -- "$prefix/auditctl" stop; fi
recover() {
    local rc=$?
    trap - EXIT
    set +e
    if (( rc )); then
        systemctl stop "$unit" 2>/dev/null
        systemctl disable "$unit" 2>/dev/null
        rm -f -- "$file"
        systemctl daemon-reload
        if (( was_running )); then runuser -u "$owner" -- "$prefix/auditctl" start; fi
    fi
    rm -f -- "$candidate"
    exit "$rc"
}
trap recover EXIT
install -m 0644 "$candidate" "$file"
systemctl daemon-reload
systemctl start "$unit"
runuser -u "$owner" -- "$prefix/auditctl" status
systemctl enable "$unit"
printf '已由 systemd 托管，运行用户为 %s。\n' "$owner"
