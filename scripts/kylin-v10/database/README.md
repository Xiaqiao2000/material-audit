# AI 材料自动审核工具 · DBA 执行步骤

## 全新环境

目标为 MySQL 8.0.32 上的专库 `material_audit`。由可建库、建表、开账号、授权及查询 `mysql.user` 的 DBA 执行。准备 `first-install.sql` 和数据库实际看到的应用服务器源 IP。

1. **改一处参数。** 在 SQL 副本中将 `APP_SOURCE_IP` 全部替换为实际 IP。应用账号默认为 `ma_app`。
2. **执行整份脚本。** 连接目标实例，以 DBA 身份在同一连接执行脚本，选择遇错停止。在命令行客户端可用下列命令，将主机、端口和 DBA 账号替换为现场值。密码按提示输入。

   ```sh
   mysql --raw --default-character-set=utf8mb4 -h 数据库地址 -P 3306 -u DBA账号 -p < first-install.sql
   ```

3. **核对并交接。** 最终结果应为 `db_name=material_audit`、`audit_tables=8`、`migrations=1,2,3,4,5,6`、`foreign_keys=0`。将地址、端口和账号交给 `oper`。新账号的密码见 `CREATE USER` 的 `generated password` 列，按现场凭据渠道交接。已有同名同来源账号沿用原密码。遇错时保留第一条错误，密码单独保管。

脚本创建数据库、8 张正式表和迁移记录，并按应用机 IP 授权。7 张业务表可读写，迁移登记表有 `SELECT` 和 `CREATE` 权限。当前应用每次启动都会检查并尝试创建登记表。

## 表名和用途

| 表名 | 保存内容 |
| --- | --- |
| `ma_schema_migrations` | 已完成的迁移版本、SHA-256、执行时间 |
| `ma_users`、`ma_sessions` | 用户、认证来源与登录会话 |
| `ma_entities`、`ma_parses` | 材料、规则、项目、审批等业务对象及解析结果 |
| `ma_operations`、`ma_audits` | 任务、操作记录和审核快照 |
| `ma_submissions` | 提交请求的幂等记录 |

## 已分配数据库或分开执行脚本

在本目录运行。把示例主机和账号替换为现场值，`-p` 会交互读取密码。新建独立库时先运行第一行。使用已分配的共享库时直接运行第二行，并替换末尾的库名。使用默认遇错终止的批处理模式，去掉客户端配置中可能设置的 `--force`。

```sh
mysql -h db.example.internal -u audit_dba -p < create-database.sql
mysql -h db.example.internal -u audit_dba -p material_audit < init.sql
```

`create-database.sql` 为默认库名 `material_audit` 建库。执行 `init.sql` 的 DBA 账号需要在目标库查看表、视图和列的元数据，并拥有 `SELECT`、`CREATE`、`CREATE TEMPORARY TABLES` 和 `INSERT`。临时表用于识别旧审核库、检查表名占用及核对版本。脚本与应用共用数据库启动锁，请在服务启动前执行。

执行结束时 `initialization_lock_released` 应为 `1`。可在目标库查询迁移账本，预期从 1 到 5 连续五条。

```sql
SELECT version, checksum, applied_at
FROM ma_schema_migrations
ORDER BY version;
```

空的新安装只写入上述 6 条技术记录。首次启动时由应用读取 `AUDIT_ADMIN_USER`、`AUDIT_ADMIN_PASSWORD` 创建管理员，再按认证模式初始化工作区和基线规则。在已完成 DBA 初始化的库，当前版本运行账号可按 8 张应用表分别授予 `SELECT`、`INSERT`、`UPDATE`、`DELETE`，并在 `ma_schema_migrations` 上另授 `CREATE`。应用每次启动都会执行登记表的 `CREATE TABLE IF NOT EXISTS`。以后升级涉及 DDL 时，按对应版本的迁移另行准备权限。

## 重跑与旧库迁移

成功初始化后，可在停服状态对同一库重跑 `init.sql`。脚本核对已有表和迁移校验值，保留业务数据和原登记时间。共享库里的异构同名 `users` 或其他应用的迁移账本可继续使用。

已有无前缀审核表的安装，应先备份，在当前审核库上启动新版应用完成原地改名。遇到可识别的旧版审核表、部分 `ma_` 表、目标名被视图占用、校验值不符或应用持锁时，脚本会报错退出。若新库建表中途因磁盘或权限失败，请保留错误信息并核对现有表和账本后恢复。MySQL 会逐条提交 DDL。

## 从 20261209.9 升级

先停止旧版应用并备份数据库和 shared 目录。DBA 在已有业务库上执行新版 `database/init.sql`，使用同一连接并遇错停止。此次迁移需要 DBA 对 `ma_sessions`、`ma_entities` 的 ALTER 权限。完成后再由 oper 执行新版预检和部署。迁移版本应为 1–6，8 张应用表的外键数应为 0。应用运行账号继续使用原授权。若需回退，须先恢复升级前数据库和对应应用版本。
