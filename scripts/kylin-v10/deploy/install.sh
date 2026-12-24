#!/bin/bash
set -euo pipefail
umask 077
usage() { echo '用法：install.sh {init|preflight|deploy}，安装位置为 $HOME/appdata/aiops/material_audit' >&2; exit 2; }
[[ $# -ge 1 && $# -le 2 ]] || usage
action=$1
case "$action" in init|preflight|deploy) ;; *) usage ;; esac
package=$(cd -- "$(dirname -- "$(readlink -f -- "$0")")/.." && pwd -P)
source "$package/deploy/lib.sh"
[[ "$(uname -s)" == Linux && "$(uname -m)" == aarch64 && -r /etc/os-release ]] ||
    { fail '本包需要麒麟 V10 aarch64'; exit 1; }
if ! ( source /etc/os-release
       [[ "${ID:-}" == kylin && "${VERSION_ID:-}" =~ ^[vV]?10([.].*)?$ ]] ); then
    fail '请在麒麟 V10 aarch64 应用服务器执行'
    exit 1
fi
[[ ${HOME:-} == /* ]] || { fail '请登录应用运行账号，确认 HOME 为绝对路径'; exit 1; }
prefix="${HOME%/}/appdata/aiops/material_audit"
# Older commands may pass the destination explicitly.
if [[ $# == 2 ]]; then
    requested=$(realpath -m -- "$2") || exit 1
    [[ "$requested" == "$(realpath -m -- "$prefix")" ]] ||
        { fail "安装目录固定为 $prefix"; exit 1; }
fi
[[ -s "$package/SHA256SUMS" && -s "$package/VERSION" ]] || { fail '安装包缺少 SHA256SUMS 或 VERSION'; exit 1; }
(cd -- "$package" && sha256sum --quiet -c SHA256SUMS)
version=$(< "$package/VERSION")
[[ "$version" =~ ^[a-zA-Z0-9][a-zA-Z0-9._-]{0,79}$ ]] || { fail '安装包 VERSION 格式不正确'; exit 1; }
if [[ "$action" == init ]]; then mkdir -p -- "$prefix"; fi
prefix=$(cd -- "$prefix" && pwd -P) || { fail '请先执行 init 初始化安装目录'; exit 1; }
[[ "$prefix" != / && "$prefix/" != "$package/"* && "$package/" != "$prefix/"* && -O "$prefix" ]] ||
    { fail '安装目录须属于当前用户，并与解压目录分开'; exit 1; }
exec 9>"$prefix/.install.lock"
flock -x 9

# A previous package initialized AD installations with an empty directory block.
# Preserve configured sites, including those that intentionally use system trust.
fill_unconfigured_directory() (
    local file="$prefix/shared/service.env" tmp use_http=0
    unset AUDIT_AUTH_MODE LDAP_URL LDAP_BASE_DN LDAP_BIND_FORMAT LDAP_START_TLS LDAP_CA_FILE
    unset AUDIT_ALLOW_HTTP AUDIT_LISTEN AUDIT_TRUSTED_PROXIES AUDIT_TLS_KEY AUDIT_TLS_CERT
    read_env_file "$file" || exit 1
    [[ ${AUDIT_AUTH_MODE:-} == ad && -z "${LDAP_URL:-}${LDAP_BASE_DN:-}${LDAP_BIND_FORMAT:-}${LDAP_START_TLS:-}${LDAP_CA_FILE:-}" ]] || exit 0
    if [[ ${AUDIT_LISTEN:-} == 127.0.0.1:8080 && ${AUDIT_TRUSTED_PROXIES:-} == 127.0.0.1 &&
          ${AUDIT_ALLOW_HTTP:-} == false && -z "${AUDIT_TLS_KEY:-}${AUDIT_TLS_CERT:-}" ]]; then use_http=1; fi
    tmp=$(mktemp -- "$prefix/shared/.service.XXXXXXXX")
    trap 'rm -f -- "$tmp"' EXIT
    awk -F= -v use_http="$use_http" '
        NR == FNR {
            if ($1 ~ /^LDAP_(URL|BASE_DN|BIND_FORMAT|START_TLS|CA_FILE)$/ || (use_http && $1 == "AUDIT_ALLOW_HTTP"))
                defaults[$1] = $0
            next
        }
        $1 in defaults {print defaults[$1]; seen[$1]=1; next}
        {print}
        END {for (k in defaults) if (!(k in seen)) print defaults[k]}
    ' "$package/deploy/service.env.example" "$file" > "$tmp"
    mv -fT -- "$tmp" "$file"
)
if [[ "$action" == init ]]; then
    if [[ ! -e "$prefix/.material-audit" ]]; then
        [[ -z "$(find "$prefix" -mindepth 1 -maxdepth 1 ! -name .install.lock -print -quit)" ]] ||
            { fail "首次安装需要空目录，请核对 $prefix 中的已有内容"; exit 1; }
        touch "$prefix/.material-audit"
    fi
    mkdir -p -- "$prefix/releases" "$prefix/shared/storage"
    prepare_logs
    if [[ ! -e "$prefix/shared/service.env" ]]; then
        install -m 0600 "$package/deploy/service.env.example" "$prefix/shared/service.env"
    fi
    if [[ ! -e "$prefix/shared/secrets.env" ]]; then
        [[ ! -L "$prefix/current" && -z "$(find "$prefix/shared/storage" -mindepth 1 -print -quit)" ]] ||
            { fail '已有部署缺少主密钥，请先恢复 shared/secrets.env 备份'; exit 1; }
        secrets=$(mktemp -- "$prefix/shared/.secrets.XXXXXXXX")
        trap 'rm -f -- "$secrets"' EXIT
        key=$("$package/runtime/bin/openssl" rand -hex 32)
        pw=$("$package/runtime/bin/openssl" rand -hex 24)
        [[ "$key" =~ ^[0-9A-Fa-f]{64}$ && "$pw" =~ ^[0-9A-Fa-f]{48}$ ]]
        printf 'AUDIT_MASTER_KEY=%s\nAUDIT_ADMIN_PASSWORD=%s\n' "$key" "$pw" > "$secrets"
        mv -fT -- "$secrets" "$prefix/shared/secrets.env"
    fi
    private_file "$prefix/shared/service.env"
    private_file "$prefix/shared/secrets.env"
    fill_unconfigured_directory
    printf '配置已就绪，请填写 %s/shared/service.env。首次管理员口令保存在 shared/secrets.env。\n' "$prefix"
    exit 0
fi
[[ -f "$prefix/.material-audit" ]] || { fail '请先执行 init 初始化安装目录'; exit 1; }
fill_unconfigured_directory
if [[ "$action" == preflight ]]; then
    scratch=$(mktemp -d -- "$prefix/releases/.preflight.XXXXXXXX")
    trap 'rm -rf -- "$scratch"' EXIT
    trap 'exit 130' INT
    trap 'exit 143' TERM HUP
    load_config "$package" "$scratch/venv"
    prepare_parser_venv "$package"
    verify_runtime "$package"
    echo '离线运行环境及登录配置预检通过'
    exit 0
fi
target="$prefix/releases/$version"
check_restore_required
prepare_logs
migrate_service_log() {
    local old="$prefix/shared/service.log" dest="$prefix/logs/service.log"
    [[ -e "$old" || -L "$old" ]] || return 0
    secure_log_file "$old" || return
    if [[ -e "$dest" ]]; then dest="$prefix/logs/service.previous.log"; fi
    mv -T --backup=numbered -- "$old" "$dest"
}
manifest=$(sha256sum -- "$package/SHA256SUMS")
manifest=${manifest%% *}
incoming=''
rollback=0
candidate_started=0
previous=''
was_running=0
switch_to() {
    ln -s -- "$1" "$prefix/.current.new.$$"
    mv -fT -- "$prefix/.current.new.$$" "$prefix/current"
}
same_database_generation() {
    local prior next
    prior=$(sha256sum < "$prefix/$previous/deploy/database-generation") &&
        next=$(sha256sum < "$target/deploy/database-generation") &&
        [[ "$prior" == "$next" ]]
}
finish() {
    local status=$?
    trap - EXIT INT TERM HUP
    set +e
    rm -f -- "$prefix/.current.new.$$"
    if [[ -n "$incoming" ]]; then rm -rf -- "$incoming"; fi
    if (( rollback )); then
        echo '新版本未完成启动，恢复先前运行状态。' >&2
        if [[ "$(readlink -- "$prefix/current" 2>/dev/null)" != "$previous" ]] && ! stop_service; then
            echo '新服务尚未停止，请检查运行状态后恢复 current 链接。' >&2
        elif [[ -n "$previous" && $candidate_started == 1 ]] && ! same_database_generation 2>/dev/null; then
            printf '%s\n' "$previous" > "$prefix/shared/restore-required"
            echo '旧版使用不同或未知的数据表结构。已保持停服，恢复升级前一致备份后再切回旧版；见 deploy/USAGE.md。' >&2
        elif [[ -n "$previous" ]]; then
            switch_to "$previous"
            if (( was_running )); then
                (unset VIRTUAL_ENV; source "$prefix/current/deploy/lib.sh" &&
                    load_config "$prefix/current" && start_service) ||
                    echo '旧版本已回切，服务就绪状态未确认，请检查服务日志和数据库。' >&2
            fi
        else
            rm -f -- "$prefix/current"
        fi
    fi
    exit "$status"
}
trap finish EXIT
trap 'exit 130' INT
trap 'exit 143' TERM HUP
if [[ -d "$target" ]]; then
    [[ -f "$target/.manifest" && "$(< "$target/.manifest")" == "$manifest" ]] ||
        { fail '同名版本内容不同，请使用唯一 VERSION 重新打包'; exit 1; }
else
    incoming=$(mktemp -d -- "$prefix/releases/.incoming.XXXXXXXX")
    cp -a -- "$package/app" "$package/runtime" "$package/database" "$package/deploy" "$package/licenses" "$package/VERSION" "$incoming/"
    printf '%s\n' "$manifest" > "$incoming/.manifest"
    mv -T -- "$incoming" "$target"
    incoming=''
fi
load_config "$target"
prepare_parser_venv "$target"
verify_runtime "$target"
if [[ -L "$prefix/current" ]]; then previous=$(readlink -- "$prefix/current"); fi
if [[ ! -e "$prefix/auditctl" && ! -L "$prefix/auditctl" ]]; then ln -s current/deploy/auditctl "$prefix/auditctl"; fi
if [[ "$previous" == "releases/$version" ]]; then
    migrate_service_log
    start_service
else
    if live_pid >/dev/null; then was_running=1; fi
    rollback=1
    if [[ -n "$previous" ]]; then stop_service; fi
    migrate_service_log
    switch_to "releases/$version"
    candidate_started=1
    start_service
    rollback=0
fi
printf '已部署 %s，服务健康检查通过。管理命令：%s/auditctl\n' "$version" "$prefix"
