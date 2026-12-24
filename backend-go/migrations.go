package main

import (
	"context"
	"errors"
	"strings"

	"gorm.io/gorm"
)

const (
	userSourceDDL    = "ALTER TABLE ma_users ADD COLUMN auth_source VARCHAR(12) NOT NULL DEFAULT 'local'"
	sessionMethodDDL = "ALTER TABLE ma_sessions ADD COLUMN auth_method VARCHAR(12) NOT NULL DEFAULT 'local'"
	// For older installations using a binary or case-sensitive username column.
	usernameCollationDDL = "ALTER TABLE ma_users MODIFY COLUMN username VARCHAR(100) CHARACTER SET utf8mb4 COLLATE utf8mb4_0900_as_ci NOT NULL"
	// Reopen only unsigned cases. Keep the saved dispositions and original
	// request_review event so the assigned manager can make the final decision.
	singleManagerApprovalsSQL = `UPDATE ma_entities AS a
LEFT JOIN ma_entities AS p ON p.id=a.parent_id AND p.kind='dc_project'
LEFT JOIN ma_users AS u ON u.id=p.body->>'$.manager_id' AND u.role='manager' AND u.status='active'
 AND u.auth_source=IF(a.owner_id=?, 'ad', 'local')
SET a.body=JSON_ARRAY_APPEND(
 JSON_SET(JSON_REMOVE(a.body,'$.ledger_revision'),
  '$.status', IF(u.id IS NULL,'pending_assignment','pending_approval'),
  '$.assignee_id', COALESCE(u.id,''), '$.assignee_name', COALESCE(u.display_name,''),
  '$.version', CAST(a.body->>'$.version' AS UNSIGNED)+1),
 '$.history', JSON_OBJECT('action','resume_approval','at',DATE_FORMAT(UTC_TIMESTAMP(6),'%Y-%m-%dT%H:%i:%s.%fZ'),
  'note','改为由项目经理直接签批，保留原处置意见。')),
 a.updated_at=UTC_TIMESTAMP(6)
WHERE a.kind='approval' AND a.body->>'$.status'='pending_review'`
	singleManagerProjectsSQL = `UPDATE ma_entities SET body=JSON_REMOVE(body,'$.alternate_id','$.alternate_name')
WHERE kind='dc_project' AND JSON_CONTAINS_PATH(body,'one','$.alternate_id','$.alternate_name')`
)

const removeUserForeignKeysSQL = `SET @ma_fk_name = (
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
DEALLOCATE PREPARE ma_fk_stmt;`

const auditForeignKeyCountSQL = `SELECT COUNT(*) FROM information_schema.REFERENTIAL_CONSTRAINTS
WHERE CONSTRAINT_SCHEMA=DATABASE() AND TABLE_NAME IN ('ma_schema_migrations','ma_users','ma_sessions','ma_entities',
  'ma_parses','ma_operations','ma_audits','ma_submissions')`

// The per-database startup lock serializes migrations. Keep the original SQL
// checksum stable so pre-ledger and deployed v1 databases can both upgrade.
func migrateSchema(db *gorm.DB) error {
	sums := migrationChecksums()
	if err := prepareTableNames(db, sums); err != nil {
		return err
	}
	ledger, baseline, ok := strings.Cut(schema, ";")
	if !ok || db.Exec(ledger).Error != nil {
		return errors.New("数据库迁移登记表初始化失败")
	}
	versionCount, err := installedVersions(db, "ma_schema_migrations", sums)
	if err != nil {
		return err
	}
	for version := versionCount + 1; version <= len(sums); version++ {
		if version == 1 {
			for _, ddl := range strings.Split(baseline, ";") {
				if strings.TrimSpace(ddl) != "" && db.Exec(ddl).Error != nil {
					return errors.New("数据库基线迁移失败")
				}
			}
		} else if version == 2 {
			if err := migrateIdentity(db); err != nil {
				return err
			}
		} else if version == 3 {
			err := db.Transaction(func(d *gorm.DB) error {
				if err := d.Exec(singleManagerApprovalsSQL, sharedWorkspaceID).Error; err != nil {
					return err
				}
				return d.Exec(singleManagerProjectsSQL).Error
			})
			if err != nil {
				return errors.New("项目经理审批流程迁移失败")
			}
		} else if version == 4 {
			if err := db.Exec(componentTagUsageSQL).Error; err != nil {
				return errors.New("组件标签历史引用迁移失败")
			}
		} else if version == 6 {
			if err := removeUserForeignKeys(db); err != nil {
				return err
			}
		}
		if db.Exec("INSERT INTO ma_schema_migrations (version,checksum,applied_at) VALUES (?,?,UTC_TIMESTAMP(6))", version, sums[version-1]).Error != nil {
			return errors.New("数据库迁移登记写入失败")
		}
	}
	return nil
}

func migrateIdentity(db *gorm.DB) error {
	// MySQL DDL commits independently. Check each completed step on restart.
	var collation string
	if db.Raw("SELECT collation_name FROM information_schema.columns WHERE table_schema=DATABASE() AND table_name='ma_users' AND column_name='username'").Scan(&collation).Error != nil || collation == "" {
		return errors.New("数据库账号字段校验失败")
	}
	if !strings.HasSuffix(collation, "_ci") {
		var duplicates int
		err := db.Raw("SELECT EXISTS (SELECT 1 FROM ma_users GROUP BY CONVERT(username USING utf8mb4) COLLATE utf8mb4_0900_as_ci HAVING COUNT(*)>1)").Scan(&duplicates).Error
		if err != nil {
			return errors.New("数据库账号唯一性检查失败")
		}
		if duplicates > 0 {
			return errors.New("数据库中存在忽略大小写后冲突的账号，请核对归属再迁移")
		}
		if db.Exec(usernameCollationDDL).Error != nil {
			return errors.New("数据库账号大小写索引迁移失败")
		}
	}
	for _, step := range []struct{ table, col, ddl string }{{"ma_users", "auth_source", userSourceDDL}, {"ma_sessions", "auth_method", sessionMethodDDL}} {
		var count, matching int
		err := db.Raw("SELECT COUNT(*), COALESCE(SUM(column_type='varchar(12)' AND is_nullable='NO' AND column_default='local'),0) FROM information_schema.columns WHERE table_schema=DATABASE() AND table_name=? AND column_name=?", step.table, step.col).Row().Scan(&count, &matching)
		if err != nil {
			return errors.New("数据库认证字段校验失败")
		}
		if count == 0 {
			if db.Exec(step.ddl).Error != nil {
				return errors.New("数据库认证字段迁移失败")
			}
		} else if matching != 1 {
			return errors.New("数据库已有认证字段与迁移定义不一致")
		}
	}
	return nil
}

// Session variables and PREPARE must execute on the same MySQL connection.
func removeUserForeignKeys(db *gorm.DB) error {
	pool, err := db.DB()
	if err != nil {
		return err
	}
	ctx := context.Background()
	conn, err := pool.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	for _, statement := range strings.Split(removeUserForeignKeysSQL, ";") {
		if strings.TrimSpace(statement) == "" {
			continue
		}
		if _, err := conn.ExecContext(ctx, statement); err != nil {
			return errors.New("外键迁移失败，请 DBA 在停服后对当前库执行 database/init.sql")
		}
	}
	var count int
	if err := conn.QueryRowContext(ctx, auditForeignKeyCountSQL).Scan(&count); err != nil {
		return err
	}
	if count != 0 {
		return errors.New("应用表仍有非标准外键，请 DBA 核对")
	}
	return nil
}
