package driver

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gorm.io/gorm/logger"
)

type driverTestRecord struct {
	ID      uint `gorm:"primaryKey"`
	Message string
}

func TestDataSourceNameAppendsDriverSettings(t *testing.T) {
	plainDataSource := dataSourceName("pingwin.db")
	if plainDataSource != "pingwin.db?_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)" {
		t.Fatalf("unexpected driver configuration %s", plainDataSource)
	}

	existingQueryDataSource := dataSourceName("file:pingwin.db?cache=shared")
	if existingQueryDataSource != "file:pingwin.db?cache=shared&_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)" {
		t.Fatalf("unexpected driver configuration %s", existingQueryDataSource)
	}
}

func TestOpenCreatesMissingDirectoriesAndStoresRecords(t *testing.T) {
	location := filepath.Join(t.TempDir(), "nested", "pingwin")
	database, err := Open(location, logger.Discard)
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() {
		handle, _ := database.DB()
		_ = handle.Close()
	})
	if info, err := os.Stat(filepath.Dir(location)); err != nil || !info.IsDir() {
		t.Fatalf("expected database directory, stat error %v", err)
	}
	if err := database.AutoMigrate(&driverTestRecord{}); err != nil {
		t.Fatalf("create test table: %v", err)
	}
	if err := database.Create(&driverTestRecord{Message: "stored"}).Error; err != nil {
		t.Fatalf("store test record: %v", err)
	}
	var stored driverTestRecord
	if err := database.First(&stored).Error; err != nil || stored.Message != "stored" {
		t.Fatalf("read test record = %+v, %v", stored, err)
	}
}

func TestOpenReportsFailures(t *testing.T) {
	t.Run("directory creation failure", func(t *testing.T) {
		blockingFile := filepath.Join(t.TempDir(), "not-a-directory")
		if err := os.WriteFile(blockingFile, []byte("block"), 0o600); err != nil {
			t.Fatalf("write blocking file: %v", err)
		}
		_, err := Open(filepath.Join(blockingFile, "pingwin"), logger.Discard)
		if err == nil || !strings.Contains(err.Error(), "create database directory failed") {
			t.Fatalf("directory creation error = %v", err)
		}
	})
	t.Run("open failure", func(t *testing.T) {
		_, err := Open(t.TempDir(), logger.Discard)
		if err == nil || !strings.Contains(err.Error(), "open database failed") {
			t.Fatalf("open error = %v", err)
		}
	})
}

func TestOwnsTableReportsDriverTables(t *testing.T) {
	for tableName := range ownedTables {
		if !OwnsTable(tableName) {
			t.Fatalf("driver does not own %s", tableName)
		}
	}
	if OwnsTable("notifications") {
		t.Fatal("driver owns an application table")
	}
}
