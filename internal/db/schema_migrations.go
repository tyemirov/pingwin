package db

import (
	"fmt"

	"github.com/go-gormigrate/gormigrate/v2"
	"gorm.io/gorm"
)

const (
	migrationHistoryTable    = "schema_migrations"
	migrationHistoryIDColumn = "id"
	migrationHistoryIDSize   = 255
	baselineMigrationID      = "202612100000_baseline_v1_2_0"
)

// schemaMigrationRecord is one migration history row. gormigrate writes these rows.
type schemaMigrationRecord struct {
	ID string `gorm:"primaryKey;column:id;size:255"`
}

func (schemaMigrationRecord) TableName() string { return migrationHistoryTable }

// schemaMigrations returns the ordered schema migrations for every database.
// Append new schema migrations. Do not change, move, or remove a released schema migration.
func schemaMigrations() []*gormigrate.Migration {
	return []*gormigrate.Migration{
		{ID: baselineMigrationID, Migrate: baselineSchemaMigration(baselineModels())},
	}
}

// baselineSchemaMigration makes the baseline tables in an empty database.
// It validates the baseline tables of a database that has no migration history.
func baselineSchemaMigration(models []interface{}) gormigrate.MigrateFunc {
	return func(transaction *gorm.DB) error {
		tables, err := databaseTables(transaction)
		if err != nil {
			return err
		}
		delete(tables, migrationHistoryTable)
		if len(tables) == 0 {
			if err := transaction.AutoMigrate(models...); err != nil {
				return fmt.Errorf("create baseline schema: %w", err)
			}
			return nil
		}
		if err := validateDatabaseSchemaWithModels(transaction, transaction.Migrator(), tables, models); err != nil {
			return fmt.Errorf("validate baseline schema: %w", err)
		}
		return nil
	}
}

// migrateSchema applies the pending schema migrations and validates the resulting schema against the models.
func migrateSchema(database *gorm.DB, migrations []*gormigrate.Migration, models []interface{}) error {
	if err := applySchemaMigrations(database, migrations); err != nil {
		return err
	}
	if err := validateSchema(database, models); err != nil {
		return fmt.Errorf("validate current schema: %w", err)
	}
	return nil
}

// applySchemaMigrations applies each schema migration that the migration history does not contain, in one transaction.
// The GORM transaction owns begin, commit, and rollback errors, so the runner does not open its own transaction.
func applySchemaMigrations(database *gorm.DB, migrations []*gormigrate.Migration) error {
	err := database.Transaction(func(transaction *gorm.DB) error {
		runner := gormigrate.New(transaction, &gormigrate.Options{
			TableName:    migrationHistoryTable,
			IDColumnName: migrationHistoryIDColumn,
			IDColumnSize: migrationHistoryIDSize,
		}, migrations)
		return runner.Migrate()
	})
	if err != nil {
		return fmt.Errorf("apply schema migrations: %w", err)
	}
	return nil
}
