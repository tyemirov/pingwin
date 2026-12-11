// Package driver connects GORM to the database engine.
//
// This package is the only database-engine-specific code in Pingwin.
// To change the database engine, change this package and nothing else.
package driver

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const (
	busyTimeoutMilliseconds = 10000
	journalMode             = "WAL"
	pragmaQueryKey          = "_pragma"
)

// ownedTables lists tables that the driver itself manages.
var ownedTables = map[string]struct{}{
	"sqlite_sequence": {},
}

// Open opens the database at a location through the GORM driver.
func Open(location string, gormLogger logger.Interface) (*gorm.DB, error) {
	if err := os.MkdirAll(filepath.Dir(location), 0o755); err != nil {
		return nil, fmt.Errorf("create database directory failed: %w", err)
	}
	database, err := gorm.Open(sqlite.Open(dataSourceName(location)), &gorm.Config{Logger: gormLogger})
	if err != nil {
		return nil, fmt.Errorf("open database failed: %w", err)
	}
	return database, nil
}

// OwnsTable reports whether the driver itself manages a table. Schema validation ignores these tables.
func OwnsTable(tableName string) bool {
	_, owned := ownedTables[tableName]
	return owned
}

func dataSourceName(location string) string {
	separator := "?"
	if strings.Contains(location, "?") {
		separator = "&"
	}
	return fmt.Sprintf(
		"%s%s%s=busy_timeout(%d)&%s=journal_mode(%s)",
		location,
		separator,
		pragmaQueryKey,
		busyTimeoutMilliseconds,
		pragmaQueryKey,
		journalMode,
	)
}
