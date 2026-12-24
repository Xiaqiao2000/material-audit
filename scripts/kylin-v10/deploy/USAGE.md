# 麒麟 V10 aarch64 离线部署

用同一个普通账号安装、运行并升级。固定安装位置为 `$HOME/appdata/aiops/material_audit`。在单独的解压目录执行以下命令。系统自带的 Bash、coreutils、util-linux 和 curl 须可用，文档解析、旧版 DOC/PPT 正文提取和 OpenSSL 由包内运行时提供。

```sh
./deploy/install.sh init
vi "$HOME/appdata/aiops/material_audit/shared/service.env"
./deploy/install.sh preflight
./deploy/install.sh deploy
"$HOME/appdata/aiops/material_audit/auditctl" status
```

`deploy` 在各版本的 `releases/版本/venv` 中建立独立的 Python 解析环境，服务自动调用。包内提供 CPython 3.11 和离线依赖，安装时无需联网或手工激活。

1. 全新专库由 DBA 按包内 `database/README.md` 执行 `database/first-install.sql`，脚本同时授予运行账号所需的表级权限。在 `AUDIT_MYSQL_DSN` 填真实 DSN。配置一行一个 `KEY=value`，等号右边按字面读取，填写密码、带空格的 DN、URL 时均不加引号。
2. 默认 `AUDIT_AUTH_MODE=ad`。OPS 的 LDAPS 地址、搜索范围、账号格式和域 CA 路径已预填，现场账号须能读取该 CA。预检会实际握手并验证证书。旧签名兼容默认 `LDAP_TLS_ALLOW_LEGACY_SIGNATURES=false`。现场隔离测试需要本地账号时，设置 `AUDIT_AUTH_MODE=local` 并清空 LDAP 连接字段。
3. 默认监听 `127.0.0.1:8080`，复用现有内网 HTTP Nginx。将 `deploy/nginx-location.conf.example` 加入现有站点，检查并重载后访问 `http://现有站点/material-audit/`。无需网站证书。登录后在「模型管理」填写完整推理接口地址和 API Key，测试通过后保存。可设置默认视觉模型，扫描页由该模型识读。
4. `init` 只为首次部署生成权限 0600 的 `shared/secrets.env`，其中存放随机主密钥和首次本地管理员密码。用本机受控编辑器查看初始口令并单独备份密钥。既有实例请在首启前恢复原主密钥和原件目录。可在首次成功创建管理员后从此文件删除 `AUDIT_ADMIN_PASSWORD` 行。
5. `deploy` 校验清单、检查包内运行时，并通过 `/api/health` 核对服务及数据库连通。服务程序安装在 `releases/版本`，`current` 指向启用的版本。配置、凭据和原件保存在 `shared/`。普通后台和 systemd 的进程输出均追加到 `logs/service.log`，用 `tail -f "$HOME/appdata/aiops/material_audit/logs/service.log"` 查看。本次运行日志功能启用后，可用页面排查编号在同目录的 `audit-runtime-*.log` 中搜索具体请求、任务和模型尝试。日常命令为 `auditctl start|stop|restart|status|check-directory`。普通后台模式在主机重启后需手动执行 `auditctl start`。
6. 需开机自启和异常重启时，部署成功后在应用账号的 shell 执行 `sudo ./deploy/install-systemd.sh "$HOME/appdata/aiops/material_audit"`。服务仍以目录所属普通账号运行。使用 `systemctl status material-audit` 查看托管状态。在此模式下，普通账号用 `auditctl` 启停或切换版本需有该服务对应的 sudo systemctl 启停权限。
7. 升级前在维护窗口暂停写入，备份数据库、`shared/storage` 和私有配置。解压新包，对同一安装目录执行 `preflight`、`deploy`。升级会将旧 `shared/service.log` 移为 `logs/service.log`。若目标已有文件，旧日志另存为 `logs/service.previous.log`，同名历史文件按编号保留。同一版本的重复部署会检查并沿用已安装程序。新版本未就绪时，若新旧包的数据表代际一致，脚本回切先前版本，并恢复之前运行的服务。

**跨表名版本恢复。** 若旧版使用无前缀表或缺少代际标记，新程序启动失败后，脚本保持停服，在 `shared/restore-required` 记录旧版本相对路径，并阻止自动启动。先由 DBA 还原升级前一致备份，同时恢复对应的原件与私有配置。运维人员核对备份与目标旧版本后，在安装目录执行以下命令。

```sh
previous=$(cat shared/restore-required)
test -x "$previous/app/audit-server" && ln -s -- "$previous" current.restored &&
  mv -Tf -- current.restored current && rm -- shared/restore-required && ./auditctl start
```

## 通过反向代理查运行日志

若现场使用旧版 Nginx 白名单，在 `/material-audit/` 下增加 `proxy_set_header X-Audit-Action-ID $http_x_audit_action_id;`，保留 `proxy_pass_request_headers off;` 和响应头 `X-Request-ID`。由 Nginx 管理员检查配置并重载。应用升级不会修改现场代理。旧配置仍能按服务端请求编号、任务编号查日志，浏览器断线时的本地编号可能未转发。

## 从 20261209.9 升级

先停止旧版应用并备份数据库和 shared 目录。DBA 在已有业务库上执行新版 `database/init.sql`，使用同一连接并遇错停止。此次迁移需要 DBA 对 `ma_sessions`、`ma_entities` 的 ALTER 权限。完成后再由 oper 执行新版预检和部署。迁移版本应为 1–6，8 张应用表的外键数应为 0。应用运行账号继续使用原授权。若需回退，须先恢复升级前数据库和对应应用版本。
