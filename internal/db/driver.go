package db

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// This file is the only database-engine-specific code in Pingwin.
// To change the database engine, change the GORM driver here and nothing else.

const (
	sqliteBusyTimeoutMilliseconds = 10000
	sqliteJournalMode             = "WAL"
	sqlitePragmaQueryKey          = "_pragma"
)

// driverOwnedTables lists tables that the driver itself manages. Schema validation ignores them.
var driverOwnedTables = map[string]struct{}{
	"sqlite_sequence": {},
}

// openDatabase opens the database at a location through the GORM driver.
func openDatabase(location string, gormLogger logger.Interface) (*gorm.DB, error) {
	directory := filepath.Dir(location)
	if directory != "." && directory != "" {
		if err := os.MkdirAll(directory, 0o755); err != nil {
			return nil, fmt.Errorf("create database directory failed: %w", err)
		}
	}
	database, err := gorm.Open(sqlite.Open(dataSourceName(location)), &gorm.Config{Logger: gormLogger})
	if err != nil {
		return nil, fmt.Errorf("open database failed: %w", err)
	}
	return database, nil
}

func dataSourceName(dbPath string) string {
	separator := "?"
	if strings.Contains(dbPath, "?") {
		separator = "&"
	}
	return fmt.Sprintf(
		"%s%s%s=busy_timeout(%d)&%s=journal_mode(%s)",
		dbPath,
		separator,
		sqlitePragmaQueryKey,
		sqliteBusyTimeoutMilliseconds,
		sqlitePragmaQueryKey,
		sqliteJournalMode,
	)
}
