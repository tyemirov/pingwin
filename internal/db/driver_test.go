package db

import (
	"path/filepath"
	"testing"

	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

// This file holds the test side of the GORM driver. Change it together with driver.go.

const testDatabaseName = "pingwin-test"

func TestDataSourceNameAppendsDriverPragmas(t *testing.T) {
	t.Helper()

	plainDSN := dataSourceName("pingwin.db")
	if plainDSN != "pingwin.db?_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)" {
		t.Fatalf("unexpected driver configuration %s", plainDSN)
	}

	existingQueryDSN := dataSourceName("file:pingwin.db?cache=shared")
	if existingQueryDSN != "file:pingwin.db?cache=shared&_pragma=busy_timeout(10000)&_pragma=journal_mode(WAL)" {
		t.Fatalf("unexpected driver configuration %s", existingQueryDSN)
	}
}

// newTestDatabaseLocation returns the location of a new, empty database that the test owns.
func newTestDatabaseLocation(t *testing.T) string {
	t.Helper()
	return filepath.Join(t.TempDir(), testDatabaseName)
}

// openTestDatabase opens a new, empty database without schema migrations.
func openTestDatabase(t *testing.T) *gorm.DB {
	t.Helper()
	return openTestDatabaseAt(t, newTestDatabaseLocation(t))
}

// openTestDatabaseAt opens the database at a location without schema migrations.
func openTestDatabaseAt(t *testing.T, location string) *gorm.DB {
	t.Helper()
	database, err := openDatabase(location, gormlogger.Discard)
	if err != nil {
		t.Fatalf("open test database: %v", err)
	}
	handle, err := database.DB()
	if err != nil {
		t.Fatalf("get test database handle: %v", err)
	}
	t.Cleanup(func() { _ = handle.Close() })
	return database
}

func closeTestDatabase(t *testing.T, database *gorm.DB) {
	t.Helper()
	handle, err := database.DB()
	if err != nil {
		t.Fatalf("get test database handle: %v", err)
	}
	if err := handle.Close(); err != nil {
		t.Fatalf("close test database: %v", err)
	}
}
