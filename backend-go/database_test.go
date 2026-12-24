package main

import (
	"os"
	"testing"
	"time"

	driver "github.com/go-sql-driver/mysql"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func openTestDatabase(t *testing.T, variable string) *gorm.DB {
	t.Helper()
	dsn := os.Getenv(variable)
	if dsn == "" {
		t.Skipf("requires a dedicated test database in %s", variable)
	}
	cfg, err := driver.ParseDSN(dsn)
	if err != nil || cfg.DBName == "" {
		t.Fatal("invalid test database configuration")
	}
	cfg.ParseTime = true
	cfg.Loc = time.UTC
	db, err := gorm.Open(mysql.Open(cfg.FormatDSN()), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal("test database unavailable")
	}
	conn, err := db.DB()
	if err != nil {
		t.Fatal("test connection unavailable")
	}
	t.Cleanup(func() { _ = conn.Close() })
	return db
}
