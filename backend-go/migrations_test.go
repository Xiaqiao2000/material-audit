package main

import (
	"strings"
	"testing"
)

func TestBaselineMigrationLedger(t *testing.T) {
	db := freshMigrationFixture(t)
	// Rehearse a pre-ledger deployment that had created part of the baseline.
	_, business, _ := strings.Cut(historicalBaselineDDL(t), ";")
	first, _, _ := strings.Cut(business, ";")
	if db.Exec(first).Error != nil {
		t.Fatal("could not prepare baseline")
	}
	if db.Exec("ALTER TABLE users MODIFY username VARCHAR(100) CHARACTER SET utf8mb4 COLLATE utf8mb4_bin NOT NULL").Error != nil {
		t.Fatal("could not prepare case-sensitive legacy table")
	}
	const insertUser = "INSERT INTO users(id, username, display_name, password_hash, role, status, created_at) VALUES (?,?,?,'!','user','active',UTC_TIMESTAMP(6))"
	for _, name := range []string{"CaseUser", "CASEUSER"} {
		if db.Exec(insertUser, uid(), name, name).Error != nil {
			t.Fatal("could not seed legacy fixture")
		}
	}
	if err := migrateSchema(db); err == nil || !strings.Contains(err.Error(), "冲突") {
		t.Fatal("case-colliding old identities not detected")
	}
	if db.Exec("DELETE FROM ma_users WHERE BINARY username='CASEUSER'").Error != nil {
		t.Fatal("could not resolve fixture collision")
	}
	// Resume an interrupted nontransactional MySQL migration.
	if db.Exec(userSourceDDL).Error != nil {
		t.Fatal("could not stage first v2 column")
	}
	for i := 0; i < 2; i++ {
		if err := migrateSchema(db); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Exec(strings.Replace(insertUser, "INTO users", "INTO ma_users", 1), uid(), "CASEUSER", "second").Error; err == nil || !duplicate(err) {
		t.Fatal("username index is not case insensitive")
	}
	var migrated User
	if err := db.Where("username=?", "caseuser").Take(&migrated).Error; err != nil || migrated.Username != "CaseUser" || migrated.AuthSource != "local" {
		t.Fatal("existing local identity not retained")
	}
	var count int
	if err := db.Raw("SELECT COUNT(*) FROM ma_schema_migrations WHERE version=1 AND checksum=?", historicalChecksums[0]).Scan(&count).Error; err != nil || count != 1 {
		t.Fatal("baseline was not registered exactly once")
	}
	if db.Exec("UPDATE ma_schema_migrations SET checksum=? WHERE version=1", strings.Repeat("0", 64)).Error != nil {
		t.Fatal("could not prepare checksum test")
	}
	if err := migrateSchema(db); err == nil {
		t.Fatal("changed installed checksum was accepted")
	}
	if db.Exec("UPDATE ma_schema_migrations SET version=99,checksum=? WHERE version=1", historicalChecksums[0]).Error != nil {
		t.Fatal("could not prepare version test")
	}
	if err := migrateSchema(db); err == nil {
		t.Fatal("unknown database version was accepted")
	}
}
