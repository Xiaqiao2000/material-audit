-- AI 材料自动审核工具，ma_ 业务表初始化，迁移版本 v1–v6。
-- 用 mysql 客户端的批处理模式执行，显式选择目标库。命令见同目录 README.md。
-- SQL 出错即停止。本脚本与应用使用同一连接级命名锁。
SET @ma_lock_name = CONCAT('material-audit:', LEFT(SHA2(DATABASE(), 256), 40));
SET @ma_lock_held = GET_LOCK(@ma_lock_name, 0);

CREATE TEMPORARY TABLE _ma_dba_initialization_guard (
  named_lock_held TINYINT NOT NULL DEFAULT 1 CHECK (named_lock_held = 1),
  legacy_audit_schema_absent TINYINT NOT NULL DEFAULT 1 CHECK (legacy_audit_schema_absent = 1),
  prefix_available_or_installed TINYINT NOT NULL DEFAULT 1 CHECK (prefix_available_or_installed = 1),
  no_foreign_keys TINYINT NOT NULL DEFAULT 1 CHECK (no_foreign_keys = 1),
  current_migration_ledger TINYINT NOT NULL DEFAULT 1 CHECK (current_migration_ledger = 1)
) ENGINE=InnoDB;
INSERT INTO _ma_dba_initialization_guard (named_lock_held) VALUES (@ma_lock_held);

-- 以列集合识别旧审核库。共享库可以有其他应用自己的 users、sessions 等同名表。
CREATE TEMPORARY TABLE _ma_dba_signatures (
  base_name VARCHAR(32) PRIMARY KEY,
  v1_columns VARCHAR(255) NOT NULL,
  identity_types JSON NOT NULL
) ENGINE=InnoDB;
INSERT INTO _ma_dba_signatures VALUES
  ('schema_migrations','version,checksum,applied_at','{"version":"int unsigned","checksum":"char(64)","applied_at":"datetime(6)"}'),
  ('users','id,username,display_name,password_hash,role,status,created_at','{"id":"char(32)","username":"varchar(100)","password_hash":"varchar(100)"}'),
  ('sessions','token_hash,user_id,expires_at,absolute_at,revoked','{"token_hash":"char(64)","user_id":"char(32)"}'),
  ('entities','id,owner_id,kind,parent_id,name,body,created_at,updated_at','{"id":"char(32)","owner_id":"char(32)","body":"json"}'),
  ('parses','id,owner_id,material_id,sha256,body,created_at','{"id":"char(32)","owner_id":"char(32)","body":"longtext"}'),
  ('operations','id,owner_id,type,title,status,audit_id,parent_id,body,created_at,updated_at,deleted_at','{"id":"char(32)","owner_id":"char(32)","body":"json"}'),
  ('audits','id,owner_id,operation_id,parent_id,body,created_at','{"id":"char(32)","owner_id":"char(32)","body":"json"}'),
  ('submissions','owner_id,scope,request_key,digest,audit_id,operation_id','{"owner_id":"char(32)","request_key":"varchar(100)","digest":"char(64)"}');

CREATE TEMPORARY TABLE _ma_dba_recognized (
  object_name VARCHAR(64) PRIMARY KEY,
  base_name VARCHAR(32) NOT NULL
) ENGINE=InnoDB;
INSERT INTO _ma_dba_recognized (object_name, base_name)
WITH candidates AS (
  SELECT t.table_name, s.base_name, s.identity_types,
         CONCAT(s.v1_columns, CASE t.table_name
           WHEN 'ma_users' THEN ',auth_source' WHEN 'ma_sessions' THEN ',auth_method' ELSE '' END) AS required_columns
    FROM information_schema.tables AS t
    JOIN _ma_dba_signatures AS s
      ON CAST(t.table_name AS BINARY) IN (CAST(s.base_name AS BINARY), CAST(CONCAT('ma_', s.base_name) AS BINARY))
   WHERE t.table_schema = DATABASE() AND t.table_type = 'BASE TABLE' AND t.engine = 'InnoDB'
)
SELECT t.table_name, t.base_name
  FROM candidates AS t
  JOIN information_schema.columns AS c ON c.table_schema = DATABASE() AND c.table_name = t.table_name
 GROUP BY t.table_name, t.base_name, t.required_columns
HAVING SUM(FIND_IN_SET(c.column_name, t.required_columns) > 0)
         = MAX(1 + CHAR_LENGTH(t.required_columns) - CHAR_LENGTH(REPLACE(t.required_columns, ',', '')))
   AND SUM(c.column_type = JSON_UNQUOTE(JSON_EXTRACT(t.identity_types, CONCAT('$.', JSON_QUOTE(c.column_name)))))
         = MAX(JSON_LENGTH(t.identity_types));

-- 单独一个同名登记表须包含本工具 v1 校验值，才是可识别的旧账本。
-- 表可能不存在或属于其他应用，仅在列集合匹配后读取。
SET @ma_probe_ledger = IF(EXISTS(
  SELECT 1 FROM _ma_dba_recognized WHERE object_name = 'schema_migrations'),
  'SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version = 1 AND CAST(checksum AS BINARY) = CAST(''bcabafb32528ec55be41b0f0a24c481b3ee73aa76e1ca12b24c45db8d6b6618d'' AS BINARY)) INTO @ma_legacy_ledger',
  'SET @ma_legacy_ledger = 0');
PREPARE ma_probe_ledger FROM @ma_probe_ledger;
EXECUTE ma_probe_ledger;
DEALLOCATE PREPARE ma_probe_ledger;

INSERT INTO _ma_dba_initialization_guard (legacy_audit_schema_absent)
SELECT @ma_legacy_ledger = 0 AND COUNT(*) = 0 FROM _ma_dba_recognized
 WHERE object_name = base_name AND base_name <> 'schema_migrations';

SELECT COUNT(*) INTO @ma_target_count FROM information_schema.tables AS t
  JOIN _ma_dba_signatures AS s ON CAST(t.table_name AS BINARY) = CAST(CONCAT('ma_',s.base_name) AS BINARY)
 WHERE t.table_schema = DATABASE();
SET @ma_fresh = (@ma_target_count = 0);
INSERT INTO _ma_dba_initialization_guard (prefix_available_or_installed)
SELECT @ma_fresh OR (@ma_target_count = 8 AND COUNT(*) = 8)
  FROM _ma_dba_recognized WHERE object_name <> base_name;

-- 应用启动时校验每一版迁移内容的 SHA-256。已登记的技术记录保持原值。
CREATE TEMPORARY TABLE _ma_dba_expected_migrations (
  version INT UNSIGNED PRIMARY KEY,
  checksum CHAR(64) CHARACTER SET ascii COLLATE ascii_bin NOT NULL
) ENGINE=InnoDB;
INSERT INTO _ma_dba_expected_migrations (version, checksum) VALUES
  (1, 'bcabafb32528ec55be41b0f0a24c481b3ee73aa76e1ca12b24c45db8d6b6618d'),
  (2, '930f7720e640c9ba73b0b6881d3ce90206653c2fc4da3e8f4c9800a8da611929'),
  (3, 'a24bb0173fcc7db4b5b0153670fd76f3d89164d1472b007ac6004a16bb04050e'),
  (4, '84cd617d0d0650262b18fe7131979626a8d8867d2d50ea80865c5b6d3a85fd7a'),
  (5, '7f0ab2b05341a047d1711dd5c2670b99dcc3587ed99e10d4076531e209173960'),
  (6, '6b9c5b7263fca4f5c42f07ec62341ee0a3ad9535acf26fe0387a9b8bbe9017ad');

CREATE TABLE IF NOT EXISTS ma_schema_migrations (
  version INT UNSIGNED PRIMARY KEY,
  checksum CHAR(64) NOT NULL,
  applied_at DATETIME(6) NOT NULL
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

INSERT INTO _ma_dba_initialization_guard (current_migration_ledger)
SELECT @ma_fresh OR (COUNT(*) IN (5,6) AND COUNT(e.version) = COUNT(*) AND MAX(m.version) = COUNT(*))
  FROM ma_schema_migrations AS m
  LEFT JOIN _ma_dba_expected_migrations AS e
    ON e.version = m.version AND CAST(e.checksum AS BINARY) = CAST(m.checksum AS BINARY);

CREATE TABLE IF NOT EXISTS ma_users (
  id CHAR(32) PRIMARY KEY,
  username VARCHAR(100) NOT NULL UNIQUE,
  display_name VARCHAR(150) NOT NULL,
  password_hash VARCHAR(100) NOT NULL,
  role VARCHAR(12) NOT NULL,
  status VARCHAR(12) NOT NULL,
  created_at DATETIME(6) NOT NULL,
  auth_source VARCHAR(12) NOT NULL DEFAULT 'local'
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS ma_sessions (
  token_hash CHAR(64) PRIMARY KEY,
  user_id CHAR(32) NOT NULL,
  expires_at DATETIME(6) NOT NULL,
  absolute_at DATETIME(6) NOT NULL,
  revoked BOOLEAN NOT NULL DEFAULT FALSE,
  auth_method VARCHAR(12) NOT NULL DEFAULT 'local',
  INDEX (user_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS ma_entities (
  id CHAR(32) PRIMARY KEY,
  owner_id CHAR(32) NOT NULL,
  kind VARCHAR(20) NOT NULL,
  parent_id CHAR(32) NOT NULL DEFAULT '',
  name VARCHAR(255) NOT NULL,
  body JSON NOT NULL,
  created_at DATETIME(6) NOT NULL,
  updated_at DATETIME(6) NOT NULL,
  INDEX (owner_id,kind,parent_id),
  INDEX (owner_id,kind,name)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS ma_parses (
  id CHAR(32) PRIMARY KEY,
  owner_id CHAR(32) NOT NULL,
  material_id CHAR(32) NOT NULL,
  sha256 CHAR(64) NOT NULL,
  body LONGTEXT NOT NULL,
  created_at DATETIME(6) NOT NULL,
  INDEX (owner_id,material_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS ma_operations (
  id CHAR(32) PRIMARY KEY,
  owner_id CHAR(32) NOT NULL,
  type VARCHAR(16) NOT NULL,
  title VARCHAR(255) NOT NULL,
  status VARCHAR(20) NOT NULL,
  audit_id CHAR(32) NOT NULL DEFAULT '',
  parent_id CHAR(32) NOT NULL DEFAULT '',
  body JSON NOT NULL,
  created_at DATETIME(6) NOT NULL,
  updated_at DATETIME(6) NOT NULL,
  deleted_at DATETIME(6) NULL,
  INDEX (status,created_at),
  INDEX (owner_id,deleted_at,created_at),
  INDEX (owner_id,audit_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS ma_audits (
  id CHAR(32) PRIMARY KEY,
  owner_id CHAR(32) NOT NULL,
  operation_id CHAR(32) NOT NULL UNIQUE,
  parent_id CHAR(32) NOT NULL DEFAULT '',
  body JSON NOT NULL,
  created_at DATETIME(6) NOT NULL,
  INDEX (owner_id,parent_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

CREATE TABLE IF NOT EXISTS ma_submissions (
  owner_id CHAR(32) NOT NULL,
  scope VARCHAR(80) NOT NULL,
  request_key VARCHAR(100) NOT NULL,
  digest CHAR(64) NOT NULL,
  audit_id CHAR(32) NOT NULL,
  operation_id CHAR(32) NOT NULL,
  PRIMARY KEY (owner_id,scope,request_key),
  INDEX (operation_id)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;

-- 仅移除旧版本业务外键。受限运行账号的现场由 DBA 先执行本迁移。
SET @ma_fk_name = (
  SELECT CONSTRAINT_NAME FROM information_schema.KEY_COLUMN_USAGE
  WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME='ma_sessions' AND COLUMN_NAME='user_id'
    AND REFERENCED_TABLE_SCHEMA=DATABASE() AND REFERENCED_TABLE_NAME='ma_users' AND REFERENCED_COLUMN_NAME='id'
);
SET @ma_drop_fk = IF(@ma_fk_name IS NULL, 'SELECT 1', CONCAT('ALTER TABLE ma_sessions DROP FOREIGN KEY ',
  CHAR(96), REPLACE(@ma_fk_name, CHAR(96), REPEAT(CHAR(96),2)), CHAR(96)));
PREPARE ma_fk_stmt FROM @ma_drop_fk;
EXECUTE ma_fk_stmt;
DEALLOCATE PREPARE ma_fk_stmt;
SET @ma_fk_name = (
  SELECT CONSTRAINT_NAME FROM information_schema.KEY_COLUMN_USAGE
  WHERE TABLE_SCHEMA=DATABASE() AND TABLE_NAME='ma_entities' AND COLUMN_NAME='owner_id'
    AND REFERENCED_TABLE_SCHEMA=DATABASE() AND REFERENCED_TABLE_NAME='ma_users' AND REFERENCED_COLUMN_NAME='id'
);
SET @ma_drop_fk = IF(@ma_fk_name IS NULL, 'SELECT 1', CONCAT('ALTER TABLE ma_entities DROP FOREIGN KEY ',
  CHAR(96), REPLACE(@ma_fk_name, CHAR(96), REPEAT(CHAR(96),2)), CHAR(96)));
PREPARE ma_fk_stmt FROM @ma_drop_fk;
EXECUTE ma_fk_stmt;
DEALLOCATE PREPARE ma_fk_stmt;
INSERT INTO _ma_dba_initialization_guard (no_foreign_keys)
SELECT (SELECT COUNT(*) FROM information_schema.REFERENTIAL_CONSTRAINTS
WHERE CONSTRAINT_SCHEMA=DATABASE() AND TABLE_NAME IN ('ma_schema_migrations','ma_users','ma_sessions','ma_entities',
  'ma_parses','ma_operations','ma_audits','ma_submissions')) = 0;

-- 新安装直接采用 v5 表名和 v2 认证字段；v3/v4 历史回填没有待处理的审核数据。
SET @ma_has_v6 = EXISTS(SELECT 1 FROM ma_schema_migrations WHERE version=6);
INSERT INTO ma_schema_migrations (version, checksum, applied_at)
SELECT version, checksum, UTC_TIMESTAMP(6)
  FROM _ma_dba_expected_migrations AS expected
 WHERE @ma_fresh OR (expected.version=6 AND @ma_has_v6=0);

DROP TEMPORARY TABLE _ma_dba_expected_migrations, _ma_dba_recognized,
                     _ma_dba_signatures, _ma_dba_initialization_guard;
SELECT RELEASE_LOCK(@ma_lock_name) AS initialization_lock_released;
