# Shared by install.sh and auditctl on Kylin V10.
set +x
fail() { printf '%s\n' "$*" >&2; return 1; }
private_file() {
    [[ -f "$1" && ! -L "$1" && -O "$1" ]] && (( (8#$(stat -c %a -- "$1") & 0077) == 0 )) ||
        fail "需要当前用户持有的私有文件（权限 0600）：$1"
}
secure_log_file() {
    [[ -f "$1" && ! -L "$1" && -O "$1" ]] ||
        { fail "需要当前用户持有的日志文件：$1"; return 1; }
    chmod 0600 -- "$1"
}
prepare_logs() {
    local dir="$prefix/logs"
    [[ ! -L "$dir" ]] && mkdir -p -- "$dir" && [[ -O "$dir" ]] ||
        { fail "需要当前用户持有的日志目录：$dir"; return 1; }
    chmod 0700 -- "$dir" || return
    if [[ -e "$dir/service.log" || -L "$dir/service.log" ]]; then
        secure_log_file "$dir/service.log" || return
    fi
}
read_env_file() {
    local file=$1 line key
    private_file "$file" || return
    while IFS= read -r line || [[ -n "$line" ]]; do
        line=${line%$'\r'}
        case "$line" in ''|'#'*) continue ;; esac
        key=${line%%=*}
        [[ "$line" == *=* && "$key" =~ ^(AUDIT_|LDAP_)[A-Z0-9_]+$ ]] ||
            { fail "配置格式错误，请检查 $file 中的变量名"; return 1; }
        export "$key=${line#*=}"
    done < "$file"
}
load_config() {
    local release=$1 venv=${2:-"$1/venv"}
    read_env_file "$prefix/shared/service.env" || return
    read_env_file "$prefix/shared/secrets.env" || return
    [[ -n "${AUDIT_MYSQL_DSN:-}" ]] || { fail '请在 shared/service.env 填写 AUDIT_MYSQL_DSN'; return 1; }
    [[ "${AUDIT_MASTER_KEY:-}" =~ ^[a-fA-F0-9]{64}$ ]] || { fail '主密钥应为 64 位十六进制，请核对私有配置或备份'; return 1; }
    export AUDIT_STORAGE="$prefix/shared/storage" AUDIT_PARSER="$release/app/parser-py/parser_cli.py"
    export VIRTUAL_ENV="$venv" AUDIT_PYTHON="$venv/bin/audit-python"
    export PATH="$venv/bin:$release/runtime/bin:/usr/sbin:/usr/bin:/sbin:/bin"
}
prepare_parser_venv() {
    local base="$1/runtime/python/bin/python3.11" packages="$1/runtime/python-packages"
    [[ -x "$base" && -d "$packages" ]] || { fail '缺少随包的 CPython 3.11 或解析依赖'; return 1; }
    [[ -x "$AUDIT_PYTHON" && -x "$VIRTUAL_ENV/bin/python" ]] && return 0
    # venv embeds absolute paths. Build it only after the release has its final name.
    "$base" -I -B -X utf8 -m venv --without-pip "$VIRTUAL_ENV" || return
    printf '%s\n' "$packages" > "$VIRTUAL_ENV/lib/python3.11/site-packages/material-audit.pth" || return
    cat > "$AUDIT_PYTHON" <<'WRAPPER' || return
#!/bin/sh
exec "${0%/*}/python" -I -B -X utf8 "$@"
WRAPPER
    chmod 0700 -- "$AUDIT_PYTHON"
}
verify_runtime() {
    local release=$1 cmd
    for cmd in app/audit-server runtime/bin/python3 runtime/bin/openssl; do
        [[ -x "$release/$cmd" ]] || { fail "缺少可执行文件：$cmd"; return 1; }
    done
    [[ -r "$AUDIT_PARSER" ]] || { fail '缺少解析入口'; return 1; }
    "$AUDIT_PYTHON" - "$VIRTUAL_ENV" "$release/runtime/python-packages" <<'PYTHON' || return
import sys
from pathlib import Path
import docx, openpyxl, xlrd, pptx, pypdf, PIL, pypdfium2, doc2docx, ppt2pptx

venv, packages = (Path(arg).resolve() for arg in sys.argv[1:])
if (sys.prefix == sys.base_prefix or Path(sys.prefix).resolve() != venv
        or not (sys.flags.isolated and sys.flags.dont_write_bytecode and sys.flags.utf8_mode)
        or "include-system-site-packages = false" not in (venv / "pyvenv.cfg").read_text().splitlines()):
    sys.exit("解析器的 Python 虚拟环境隔离检查失败")
for module in (docx, openpyxl, xlrd, pptx, pypdf, PIL, pypdfium2, doc2docx, ppt2pptx):
    if not Path(module.__file__).resolve().is_relative_to(packages):
        sys.exit(f"解析依赖未从本版本加载：{module.__name__}")
PYTHON
    openssl version >/dev/null || return
    if [[ "${AUDIT_AUTH_MODE:-ad}" == ad ]]; then "$release/app/audit-server" check-directory; fi
}
proc_identity() {
    local stat rest
    local -a fields
    IFS= read -r stat 2>/dev/null < "/proc/$1/stat" || return 1
    rest=${stat##*) }
    read -ra fields <<< "$rest"
    [[ ${fields[0]} != Z ]] || return 1
    printf '%s %s\n' "${fields[19]}" "$(< /proc/sys/kernel/random/boot_id)"
}
live_pid() {
    local pid start boot instance extra actual
    [[ -r "$prefix/shared/server.pid" ]] || return 1
    read -r pid start boot instance extra < "$prefix/shared/server.pid" || return 1
    [[ "$pid" =~ ^[1-9][0-9]*$ && -r /proc/$pid/stat ]] || return 1
    [[ -z "$extra" && ( -z "$instance" || "$instance" =~ ^[0-9a-f]{48}$ ) ]] || return 1
    actual=$(proc_identity "$pid") || return 1
    [[ "$actual" == "$start $boot" ]] || return 1
    if [[ ${1:-} == with-instance ]]; then printf '%s %s\n' "$pid" "$instance"
    else printf '%s\n' "$pid"; fi
}
unit_registered() {
    grep -Fxq "# MaterialAuditPrefix=$prefix" /etc/systemd/system/material-audit.service 2>/dev/null
}
unit_control() {
    if [[ $EUID == 0 ]]; then systemctl "$1" material-audit.service
    else sudo systemctl "$1" material-audit.service; fi
}
wait_healthy() {
    local spawned=${1:-} pid record instance headers line name port host url deadline scheme=http
    local -a probe=(-q -fsS --max-time 3 --noproxy '*' --config - -D - -o /dev/null -w '\n%{http_code}')
    local listen=${AUDIT_LISTEN:-127.0.0.1:8080}
    port=${listen##*:}
    host=${listen%:*}
    case "$host" in ''|'0.0.0.0') host=127.0.0.1 ;; '[::]') host='[::1]' ;; esac
    [[ -z "${AUDIT_TLS_CERT:-}" ]] || scheme=https
    url=${AUDIT_HEALTH_URL:-$scheme://$host:$port/api/health}
    [[ -z "${AUDIT_HEALTH_CA:-}" ]] || probe+=(--cacert "$AUDIT_HEALTH_CA")
    deadline=$((SECONDS + 90))
    while (( SECONDS < deadline )); do
        [[ -z "$spawned" ]] || kill -0 "$spawned" 2>/dev/null || break
        if record=$(live_pid with-instance); then
            read -r pid instance <<< "$record"
            if [[ -z "$spawned" || "$spawned" == "$pid" ]]; then
                if [[ -z "$instance" ]]; then
                    fail '当前为旧版进程，可停服或升级。此版本未提供启动实例健康标识。'
                    return 1
                fi
                # Feed the header on stdin and compare inside Bash to keep the nonce out of argv.
                if headers=$(printf 'header = "X-Material-Audit-Instance: %s"\n' "$instance" |
                    curl "${probe[@]}" -- "$url" 2>/dev/null) && [[ "${headers##*$'\n'}" == 200 ]]; then
                    while IFS= read -r line; do
                        line=${line%$'\r'}
                        name=${line%%:*}
                        if [[ "${name,,}" == x-material-audit-instance && "${line#*:}" == " $instance" ]]; then return 0; fi
                    done <<< "$headers"
                fi
            fi
        fi
        sleep 1
    done
    fail "服务未就绪，请检查 $prefix/logs/service.log"
}
stop_service() {
    local pid deadline
    if unit_registered; then unit_control stop; return; fi
    pid=$(live_pid) || return 0
    kill -TERM "$pid" || return 1
    deadline=$((SECONDS + 120))
    while [[ "$(live_pid || :)" == "$pid" ]]; do
        (( SECONDS < deadline )) || { fail '服务等待退出超时'; return 1; }
        sleep 1
    done
}
start_service() {
    local spawned record pid instance
    check_restore_required || return
    if unit_registered; then unit_control start || return; wait_healthy; return; fi
    if live_pid >/dev/null; then wait_healthy; return; fi
    prepare_logs || return
    nohup "$prefix/auditctl" run </dev/null >>"$prefix/logs/service.log" 2>&1 9>&- &
    spawned=$!
    if ! wait_healthy "$spawned"; then
        if record=$(live_pid with-instance); then
            read -r pid instance <<< "$record"
            if [[ "$pid" == "$spawned" && -n "$instance" ]]; then stop_service || :; fi
        fi
        return 1
    fi
}
check_restore_required() {
    [[ ! -e "$prefix/shared/restore-required" ]] ||
        fail '数据库可能已经迁移，已暂停启动。请按 deploy/USAGE.md 的跨版本恢复步骤处理。'
}
