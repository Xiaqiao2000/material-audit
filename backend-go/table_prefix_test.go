package main

import (
	"fmt"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"

	"gorm.io/gorm"
)

// These values came from the deployed v1–v4 binary, independently of the
// candidate's SQL and checksum calculation. Upgrades must accept its ledger.
var historicalChecksums = []string{
	"bcabafb32528ec55be41b0f0a24c481b3ee73aa76e1ca12b24c45db8d6b6618d",
	"930f7720e640c9ba73b0b6881d3ce90206653c2fc4da3e8f4c9800a8da611929",
	"a24bb0173fcc7db4b5b0153670fd76f3d89164d1472b007ac6004a16bb04050e",
	"84cd617d0d0650262b18fe7131979626a8d8867d2d50ea80865c5b6d3a85fd7a",
}

var oldTables = []string{"schema_migrations", "users", "sessions", "entities", "parses", "operations", "audits", "submissions"}

func historicalBaselineDDL(t *testing.T) string {
	t.Helper()
	b, err := os.ReadFile("testdata/schema_v1.sql")
	if err != nil {
		t.Fatal(err)
	}
	ddl := string(b)
	if digest([]byte(ddl)) != historicalChecksums[0] {
		t.Fatal("fixture does not reproduce the released v1 DDL")
	}
	return ddl
}

func physicalTables(t *testing.T, db *gorm.DB) []string {
	t.Helper()
	var names []string
	if err := db.Raw("SELECT table_name FROM information_schema.tables WHERE table_schema=DATABASE() ORDER BY table_name").Scan(&names).Error; err != nil {
		t.Fatal(err)
	}
	return names
}

func freshMigrationFixture(t *testing.T) *gorm.DB {
	t.Helper()
	db := openTestDatabase(t, "AUDIT_MIGRATION_TEST_DSN")
	if names := physicalTables(t, db); len(names) != 0 {
		t.Fatal("migration tests require an empty, dedicated database")
	}
	t.Cleanup(func() {
		// Only these named fixtures can be created, and the database was empty.
		// Drop children before parents so all checks run with FK enforcement on.
		names := []string{"fixture_guard"}
		for _, prefix := range []string{"", "ma_"} {
			for _, table := range []string{"sessions", "entities", "parses", "operations", "audits", "submissions", "users", "schema_migrations"} {
				names = append(names, prefix+table)
			}
		}
		if err := db.Exec("DROP TABLE IF EXISTS " + strings.Join(names, ", ")).Error; err != nil {
			t.Error(err)
		}
	})
	return db
}

func migrationExec(t *testing.T, db *gorm.DB, sql string, args ...any) {
	t.Helper()
	if err := db.Exec(sql, args...).Error; err != nil {
		t.Fatal(err)
	}
}

func fixtureLedger(t *testing.T, db *gorm.DB, table string) []map[string]any {
	t.Helper()
	var rows []map[string]any
	if err := db.Table(table).Order("version").Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	return rows
}

func prepareOldLedger(t *testing.T, db *gorm.DB, through int) {
	t.Helper()
	for _, stmt := range strings.Split(historicalBaselineDDL(t), ";") {
		if strings.TrimSpace(stmt) != "" {
			migrationExec(t, db, stmt)
		}
	}
	if through >= 2 {
		migrationExec(t, db, "ALTER TABLE users ADD auth_source VARCHAR(12) NOT NULL DEFAULT 'local'")
		migrationExec(t, db, "ALTER TABLE sessions ADD auth_method VARCHAR(12) NOT NULL DEFAULT 'local'")
	}
	for i := 0; i < through; i++ {
		migrationExec(t, db, "INSERT INTO schema_migrations VALUES (?,?,'2021-11-01 01:02:03.123456')", i+1, historicalChecksums[i])
	}
}

var businessColumns = map[string]string{
	"users":       "id,username,display_name,password_hash,role,status,created_at",
	"sessions":    "token_hash,user_id,expires_at,absolute_at,revoked",
	"entities":    "id,owner_id,kind,parent_id,name,body,created_at,updated_at",
	"parses":      "id,owner_id,material_id,sha256,body,created_at",
	"operations":  "id,owner_id,type,title,status,audit_id,parent_id,body,created_at,updated_at,deleted_at",
	"audits":      "id,owner_id,operation_id,parent_id,body,created_at",
	"submissions": "owner_id,scope,request_key,digest,audit_id,operation_id",
}

func seedHistoricalRows(t *testing.T, db *gorm.DB) {
	t.Helper()
	for _, stmt := range []string{
		"INSERT INTO users(id,username,display_name,password_hash,role,status,created_at) VALUES ('uid','legacy','经理','fixture','manager','active',NOW(6))",
		"INSERT INTO sessions(token_hash,user_id,expires_at,absolute_at,revoked) VALUES ('token','uid',NOW(6),NOW(6),0)",
		"INSERT INTO entities VALUES ('eid','uid','material','','合同',JSON_OBJECT('marker','原件'),NOW(6),NOW(6))",
		"INSERT INTO parses VALUES ('pid','uid','eid','checksum','已解析文本',NOW(6))",
		"INSERT INTO operations VALUES ('oid','uid','audit','审核','completed','aid','',JSON_OBJECT('n',2),NOW(6),NOW(6),NULL)",
		"INSERT INTO audits VALUES ('aid','uid','oid','',JSON_OBJECT('frozen','原结论'),NOW(6))",
		"INSERT INTO submissions VALUES ('uid','audit','req','digest','aid','oid')",
	} {
		migrationExec(t, db, stmt)
	}
}

func snapshotHistoricalRows(t *testing.T, db *gorm.DB, prefix string, withAuth bool) map[string][]map[string]any {
	t.Helper()
	snapshot := make(map[string][]map[string]any)
	for table, fields := range businessColumns {
		if withAuth && table == "users" {
			fields += ",auth_source"
		}
		if withAuth && table == "sessions" {
			fields += ",auth_method"
		}
		var rows []map[string]any
		if err := db.Table(prefix + table).Select(fields).Find(&rows).Error; err != nil || len(rows) != 1 {
			t.Fatalf("read %s%s fixture: rows=%d err=%v", prefix, table, len(rows), err)
		}
		snapshot[table] = rows
	}
	return snapshot
}

func requireNewTables(t *testing.T, db *gorm.DB, extra ...string) {
	t.Helper()
	var foreignKeys int
	if err := db.Raw(auditForeignKeyCountSQL).Scan(&foreignKeys).Error; err != nil || foreignKeys != 0 {
		t.Fatalf("application foreign keys=%d, err=%v", foreignKeys, err)
	}
	want := append([]string(nil), extra...)
	for _, name := range oldTables {
		want = append(want, "ma_"+name)
	}
	sort.Strings(want)
	if got := physicalTables(t, db); !reflect.DeepEqual(got, want) {
		t.Fatalf("tables=%v want %v", got, want)
	}
}

func requireMigration(t *testing.T, db *gorm.DB) {
	t.Helper()
	if err := migrateSchema(db); err != nil {
		t.Fatal(err)
	}
}

func TestAuditTablePrefix(t *testing.T) {
	t.Run("fresh and restart", func(t *testing.T) {
		db := freshMigrationFixture(t)
		requireMigration(t, db)
		requireNewTables(t, db)
		ledger := fixtureLedger(t, db, "ma_schema_migrations")
		if len(ledger) != len(migrationChecksums()) {
			t.Fatalf("ledger has %d rows", len(ledger))
		}
		requireMigration(t, db)
		if !reflect.DeepEqual(ledger, fixtureLedger(t, db, "ma_schema_migrations")) {
			t.Fatal("restart changed the migration ledger")
		}
	})
	t.Run("direct schema import", func(t *testing.T) {
		db := freshMigrationFixture(t)
		for _, ddl := range strings.Split(schema, ";") {
			if strings.TrimSpace(ddl) != "" {
				migrationExec(t, db, ddl)
			}
		}
		requireNewTables(t, db)
		requireMigration(t, db)
		requireNewTables(t, db)
		if len(fixtureLedger(t, db, "ma_schema_migrations")) != len(migrationChecksums()) {
			t.Fatal("a manually imported schema did not initialize its ledger")
		}
	})
	t.Run("missing registered prefixed table", func(t *testing.T) {
		db := freshMigrationFixture(t)
		requireMigration(t, db)
		migrationExec(t, db, "DROP TABLE ma_operations")
		before := physicalTables(t, db)
		ledger := fixtureLedger(t, db, "ma_schema_migrations")
		if err := migrateSchema(db); err == nil {
			t.Fatal("an incomplete installed schema was accepted")
		}
		if !reflect.DeepEqual(physicalTables(t, db), before) || !reflect.DeepEqual(ledger, fixtureLedger(t, db, "ma_schema_migrations")) {
			t.Fatal("failed startup altered the incomplete schema")
		}
	})
	for through := 1; through <= 4; through++ {
		t.Run(fmt.Sprintf("legacy v%d", through), func(t *testing.T) {
			db := freshMigrationFixture(t)
			prepareOldLedger(t, db, through)
			seedHistoricalRows(t, db)
			if through >= 2 {
				migrationExec(t, db, "UPDATE users SET auth_source='ad'")
				migrationExec(t, db, "UPDATE sessions SET auth_method='ad'")
			}
			oldLedger := fixtureLedger(t, db, "schema_migrations")
			before := snapshotHistoricalRows(t, db, "", through >= 2)
			requireMigration(t, db)
			requireNewTables(t, db)
			ledger := fixtureLedger(t, db, "ma_schema_migrations")
			if len(ledger) != len(migrationChecksums()) || !reflect.DeepEqual(oldLedger, ledger[:through]) {
				t.Fatal("old checksums, versions or timestamps changed")
			}
			if got := snapshotHistoricalRows(t, db, "ma_", through >= 2); !reflect.DeepEqual(before, got) {
				t.Fatal("old business records changed")
			}
			if through == 4 {
				// Simulate a stopped process after RENAME committed but before its v5 ledger write.
				migrationExec(t, db, "DELETE FROM ma_schema_migrations WHERE version>=5")
				requireMigration(t, db)
				requireNewTables(t, db)
				ledger = fixtureLedger(t, db, "ma_schema_migrations")
				if len(ledger) != len(migrationChecksums()) || !reflect.DeepEqual(ledger[:4], oldLedger) {
					t.Fatal("rename recovery rewrote old history")
				}
			}
			requireMigration(t, db)
			if !reflect.DeepEqual(ledger, fixtureLedger(t, db, "ma_schema_migrations")) {
				t.Fatal("repeated startup changed history")
			}
		})
	}
	t.Run("foreign tables coexist", func(t *testing.T) {
		db := freshMigrationFixture(t)
		migrationExec(t, db, "CREATE TABLE users (foreign_id BIGINT PRIMARY KEY, marker VARCHAR(30)) ENGINE=InnoDB")
		migrationExec(t, db, "INSERT INTO users VALUES (7,'other system')")
		migrationExec(t, db, strings.Split(historicalBaselineDDL(t), ";")[0])
		migrationExec(t, db, "INSERT INTO schema_migrations VALUES (1,REPEAT('a',64),NOW(6))")
		oldLedger := fixtureLedger(t, db, "schema_migrations")
		requireMigration(t, db)
		requireMigration(t, db)
		requireNewTables(t, db, "users", "schema_migrations")
		var marker string
		if err := db.Raw("SELECT marker FROM users WHERE foreign_id=7").Scan(&marker).Error; err != nil || marker != "other system" {
			t.Fatal("other system's user changed")
		}
		if !reflect.DeepEqual(oldLedger, fixtureLedger(t, db, "schema_migrations")) {
			t.Fatal("other system's ledger changed")
		}
	})
	for _, tc := range []struct{ name, ddl string }{
		{"occupied target", "CREATE TABLE ma_entities LIKE entities"},
		{"incompatible target", "CREATE TABLE ma_users(unrelated INT PRIMARY KEY)"},
		{"damaged registered baseline", "DROP TABLE submissions"},
		{"untrusted old ledger", "UPDATE schema_migrations SET checksum=REPEAT('0',64) WHERE version=4"},
		{"engine rejects generated FK rename", "CREATE TABLE fixture_guard (id CHAR(32), CONSTRAINT ma_entities_ibfk_1 FOREIGN KEY(id) REFERENCES users(id)) ENGINE=InnoDB"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			db := freshMigrationFixture(t)
			prepareOldLedger(t, db, 4)
			seedHistoricalRows(t, db)
			migrationExec(t, db, tc.ddl)
			before := physicalTables(t, db)
			ledger := fixtureLedger(t, db, "schema_migrations")
			if err := migrateSchema(db); err == nil {
				t.Fatal("expected migration to reject conflict")
			}
			if got := physicalTables(t, db); !reflect.DeepEqual(got, before) {
				t.Fatalf("partial rename %v -> %v", before, got)
			}
			if !reflect.DeepEqual(ledger, fixtureLedger(t, db, "schema_migrations")) {
				t.Fatal("failed migration changed old ledger")
			}
			var name string
			if err := db.Raw("SELECT display_name FROM users WHERE id='uid'").Scan(&name).Error; err != nil || name != "经理" {
				t.Fatal("failed migration changed old user")
			}
		})
	}
}
