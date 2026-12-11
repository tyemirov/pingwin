// Package dbtest opens databases for tests through the GORM driver package.
//
// Tests in every package open databases here, so only the driver package knows the database engine.
package dbtest

import (
	"path/filepath"
	"testing"

	"github.com/tyemirov/pingwin/internal/db/driver"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const databaseName = "pingwin-test"

// NewLocation returns the location of a new, empty database that the test owns.
func NewLocation(t testing.TB) string {
	t.Helper()
	return filepath.Join(t.TempDir(), databaseName)
}

// Open opens a new, empty database that the test owns. The test cleanup closes it.
func Open(t testing.TB) *gorm.DB {
	t.Helper()
	return OpenAt(t, NewLocation(t))
}

// OpenAt opens the database at a location. The test cleanup closes it.
func OpenAt(t testing.TB, location string) *gorm.DB {
	t.Helper()
	database, err := driver.Open(location, logger.Discard)
	requireNoError(t, err, "open test database")
	t.Cleanup(func() { Close(t, database) })
	return database
}

// Close closes a test database. Closing a closed database has no effect.
func Close(t testing.TB, database *gorm.DB) {
	t.Helper()
	handle, err := database.DB()
	requireNoError(t, err, "get test database handle")
	requireNoError(t, handle.Close(), "close test database")
}

func requireNoError(t testing.TB, err error, action string) {
	t.Helper()
	if err != nil {
		t.Fatalf("%s: %v", action, err)
	}
}
