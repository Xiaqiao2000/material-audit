package main

import (
	"errors"
	"fmt"
	"strings"

	"gorm.io/gorm"
)

// Keep the historical v1 column signatures and the v5 rename order stable.
// AuthSource and AuthMethod were added in v2.
var auditTableLayouts = []struct{ name, columns string }{
	{"schema_migrations", "version checksum applied_at"},
	{"users", "id username display_name password_hash role status created_at"},
	{"sessions", "token_hash user_id expires_at absolute_at revoked"},
	{"entities", "id owner_id kind parent_id name body created_at updated_at"},
	{"parses", "id owner_id material_id sha256 body created_at"},
	{"operations", "id owner_id type title status audit_id parent_id body created_at updated_at deleted_at"},
	{"audits", "id owner_id operation_id parent_id body created_at"},
	{"submissions", "owner_id scope request_key digest audit_id operation_id"},
}

func tableRenameSQL(names []string) string {
	pairs := make([]string, 0, len(names))
	for _, name := range names {
		pairs = append(pairs, name+" TO ma_"+name)
	}
	return "RENAME TABLE " + strings.Join(pairs, ", ")
}

func migrationChecksums() []string {
	var replacements, names []string
	for _, layout := range auditTableLayouts {
		replacements = append(replacements, "ma_"+layout.name, layout.name)
		names = append(names, layout.name)
	}
	// v1-v4 were shipped with unprefixed identifiers. Retain their exact
	// ledger hashes while keeping executable SQL exclusively in the new namespace.
	historical := strings.NewReplacer(replacements...).Replace
	return []string{
		"bcabafb32528ec55be41b0f0a24c481b3ee73aa76e1ca12b24c45db8d6b6618d", // immutable v1 ledger checksum
		digest([]byte(historical(strings.Join([]string{userSourceDDL, sessionMethodDDL, usernameCollationDDL}, ";")))),
		digest([]byte(historical(singleManagerApprovalsSQL + ";" + singleManagerProjectsSQL))),
		digest([]byte(historical(componentTagUsageSQL))),
		digest([]byte(tableRenameSQL(names))),
		digest([]byte(removeUserForeignKeysSQL)),
	}
}

func installedVersions(db *gorm.DB, table string, sums []string) (int, error) {
	var rows []struct {
		Version  int
		Checksum string
	}
	if err := db.Table(table).Select("version,checksum").Order("version").Find(&rows).Error; err != nil {
		return 0, errors.New("数据库迁移登记读取失败")
	}
	for i, row := range rows {
		if i >= len(sums) || row.Version != i+1 || row.Checksum != sums[i] {
			return 0, errors.New("数据库迁移版本或校验值与本程序不符")
		}
	}
	return len(rows), nil
}

type physicalTable struct {
	innoDB  bool
	columns map[string]string
}

func (t *physicalTable) matches(name, required string) bool {
	if t == nil || !t.innoDB {
		return false
	}
	for _, column := range strings.Fields(required) {
		if t.columns[column] == "" {
			return false
		}
	}
	switch name {
	case "users":
		return t.columns["id"] == "char(32)" && t.columns["username"] == "varchar(100)" && t.columns["password_hash"] == "varchar(100)"
	case "schema_migrations":
		return t.columns["version"] == "int unsigned" && t.columns["checksum"] == "char(64)" && t.columns["applied_at"] == "datetime(6)"
	case "sessions":
		return t.columns["token_hash"] == "char(64)" && t.columns["user_id"] == "char(32)"
	case "submissions":
		return t.columns["owner_id"] == "char(32)" && t.columns["request_key"] == "varchar(100)" && t.columns["digest"] == "char(64)"
	case "parses":
		return t.columns["id"] == "char(32)" && t.columns["owner_id"] == "char(32)" && t.columns["body"] == "longtext"
	default: // entities, operations and audits
		return t.columns["id"] == "char(32)" && t.columns["owner_id"] == "char(32)" && t.columns["body"] == "json"
	}
}

// Called with the application's database startup lock held. A multi-table
// RENAME is atomic in InnoDB, including foreign-key updates. A restart after
// the rename but before recording v5 will find only the prefixed tables.
func prepareTableNames(db *gorm.DB, sums []string) error {
	var names []string
	for _, layout := range auditTableLayouts {
		names = append(names, layout.name, "ma_"+layout.name)
	}
	var rows []struct {
		TableName, TableType, Engine, ColumnName, ColumnType string
	}
	err := db.Raw(`SELECT t.table_name AS table_name, t.table_type AS table_type,
 COALESCE(t.engine,'') AS engine, c.column_name AS column_name, c.column_type AS column_type
FROM information_schema.tables t JOIN information_schema.columns c USING (table_schema,table_name)
WHERE t.table_schema=DATABASE() AND t.table_name IN ?`, names).Scan(&rows).Error
	if err != nil {
		return errors.New("无法核对审核工具数据库表名")
	}
	tables := make(map[string]*physicalTable)
	for _, row := range rows {
		if row.TableName == "" || row.ColumnName == "" || row.ColumnType == "" || row.TableType == "" {
			return errors.New("数据库表结构元数据不完整，停止迁移")
		}
		t := tables[row.TableName]
		if t == nil {
			t = &physicalTable{row.TableType == "BASE TABLE" && row.Engine == "InnoDB", make(map[string]string)}
			tables[row.TableName] = t
		}
		t.columns[row.ColumnName] = row.ColumnType
	}

	var sources []string
	targetCount := 0
	for _, layout := range auditTableLayouts {
		name := layout.name
		if target := tables["ma_"+name]; target != nil {
			if !target.matches(name, layout.columns) {
				return fmt.Errorf("目标表 ma_%s 已被其他结构占用，请核对后重试", name)
			}
			targetCount++
		}
		if tables[name].matches(name, layout.columns) {
			sources = append(sources, name)
		}
	}
	// A shared schema may contain another application's migration ledger.
	// Its name alone is insufficient evidence of audit-tool ownership.
	if len(sources) == 1 && sources[0] == "schema_migrations" {
		var known bool
		if err := db.Raw("SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version=1 AND BINARY checksum=?)", sums[0]).Scan(&known).Error; err != nil {
			return err
		}
		if !known {
			sources = nil
		}
	}
	if len(sources) == 0 {
		if targetCount < len(auditTableLayouts) && tables["ma_schema_migrations"] != nil {
			count, err := installedVersions(db, "ma_schema_migrations", sums)
			if err != nil {
				return err
			}
			if count > 0 {
				return errors.New("审核工具迁移已登记，但 ma_ 业务表不完整")
			}
		}
		return nil
	}
	if targetCount != 0 {
		return errors.New("新旧审核表名冲突，请核对两套数据的归属后重试")
	}
	versionCount := 0
	if sources[0] == "schema_migrations" {
		versionCount, err = installedVersions(db, "schema_migrations", sums[:4])
		if err != nil {
			return err
		}
	}
	if versionCount > 0 && len(sources) != len(auditTableLayouts) {
		return errors.New("已登记的旧审核数据库表不完整或结构不符，无法改名")
	}
	if versionCount == 0 {
		// Old pre-ledger (or interrupted v1) deployments used a dedicated DB.
		// Never infer ownership of a partial, unmarked schema in a shared DB.
		var total int
		if err := db.Raw("SELECT COUNT(*) FROM information_schema.tables WHERE table_schema=DATABASE()").Scan(&total).Error; err != nil {
			return err
		}
		if total != len(sources) {
			return errors.New("旧审核表缺少迁移标记，且库中含其他对象，请核对表归属")
		}
	}
	if err := db.Exec(tableRenameSQL(sources)).Error; err != nil {
		return errors.New("审核工具表原地改名失败，请核对权限和目标名称")
	}
	return nil
}
