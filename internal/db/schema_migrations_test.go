package db

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/go-gormigrate/gormigrate/v2"
	"github.com/tyemirov/pingwin/internal/tenant"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

const (
	testMigrationTenantID           = "tenant-migration"
	testMigrationNotificationID     = "notification-migration"
	testAddDeliveryChannelID        = "209901010000_test_add_delivery_channel"
	testFailedDeliveryChannelID     = "209901010001_test_failed_delivery_channel"
	testDeliveryChannelColumn       = "DeliveryChannel"
	testDeliveryChannelIndex        = "idx_test_notification_tenant_delivery_channel"
	testMigrationAttachmentFilename = "invoice.pdf"
)

var (
	errTestMigrationBlocked  = errors.New("test migration blocked")
	schemaMigrationIDPattern = regexp.MustCompile(`^[0-9]{12}_[a-z0-9_]+$`)
)

// notificationWithDeliveryChannel is a frozen test model for a schema migration that changes notifications.
type notificationWithDeliveryChannel struct {
	ID              uint    `gorm:"primaryKey"`
	TenantID        string  `gorm:"uniqueIndex:idx_test_notification_tenant_delivery_channel,priority:1"`
	DeliveryChannel *string `gorm:"uniqueIndex:idx_test_notification_tenant_delivery_channel,priority:2"`
}

func (notificationWithDeliveryChannel) TableName() string { return "notifications" }

// duplicateIndexFirst and duplicateIndexSecond use one index name, which SQLite rejects for the second table.
type duplicateIndexFirst struct {
	ID   uint   `gorm:"primaryKey"`
	Code string `gorm:"index:idx_test_duplicate"`
}

func (duplicateIndexFirst) TableName() string { return "duplicate_index_first" }

type duplicateIndexSecond struct {
	ID   uint   `gorm:"primaryKey"`
	Code string `gorm:"index:idx_test_duplicate"`
}

func (duplicateIndexSecond) TableName() string { return "duplicate_index_second" }

func addDeliveryChannelMigration() *gormigrate.Migration {
	return &gormigrate.Migration{
		ID: testAddDeliveryChannelID,
		Migrate: func(transaction *gorm.DB) error {
			if err := transaction.Migrator().AddColumn(&notificationWithDeliveryChannel{}, testDeliveryChannelColumn); err != nil {
				return err
			}
			return transaction.Migrator().CreateIndex(&notificationWithDeliveryChannel{}, testDeliveryChannelIndex)
		},
	}
}

func failedDeliveryChannelMigration() *gormigrate.Migration {
	return &gormigrate.Migration{
		ID: testFailedDeliveryChannelID,
		Migrate: func(transaction *gorm.DB) error {
			if err := transaction.Migrator().AddColumn(&notificationWithDeliveryChannel{}, testDeliveryChannelColumn); err != nil {
				return err
			}
			return errTestMigrationBlocked
		},
	}
}

func TestSchemaMigrationsBuildTheCurrentModelSchema(t *testing.T) {
	migratedDatabase := newMemoryDatabase(t)
	modelDatabase := openTestDatabase(t, ":memory:")
	if err := modelDatabase.AutoMigrate(currentModels()...); err != nil {
		t.Fatalf("create schema from current models: %v", err)
	}

	migratedSchema := describeSchema(t, migratedDatabase, currentModels())
	modelSchema := describeSchema(t, modelDatabase, currentModels())
	if !slices.Equal(migratedSchema, modelSchema) {
		t.Fatalf("schema migrations differ from the current models\nmigrated:\n%s\nmodels:\n%s", strings.Join(migratedSchema, "\n"), strings.Join(modelSchema, "\n"))
	}
	if history := migrationHistory(t, migratedDatabase); !slices.Equal(history, registeredMigrationIDs()) {
		t.Fatalf("migration history = %v, want %v", history, registeredMigrationIDs())
	}
}

func TestSchemaMigrationIDsAreOrderedAndUnique(t *testing.T) {
	migrationIDs := registeredMigrationIDs()
	if len(migrationIDs) == 0 || migrationIDs[0] != baselineMigrationID {
		t.Fatalf("first schema migration = %v, want %s", migrationIDs, baselineMigrationID)
	}
	for index, migrationID := range migrationIDs {
		if !schemaMigrationIDPattern.MatchString(migrationID) {
			t.Fatalf("schema migration ID %q does not match %s", migrationID, schemaMigrationIDPattern)
		}
		if index > 0 && migrationID <= migrationIDs[index-1] {
			t.Fatalf("schema migration %q is not after %q", migrationID, migrationIDs[index-1])
		}
	}
}

func TestInitDBAdoptsBaselineDatabaseWithoutMigrationHistory(t *testing.T) {
	databasePath := filepath.Join(t.TempDir(), "pingwin.db")
	baselineDatabase := openTestDatabase(t, databasePath)
	if err := baselineDatabase.AutoMigrate(baselineModels()...); err != nil {
		t.Fatalf("create v1.2.0 baseline schema: %v", err)
	}
	seedBaselineRows(t, baselineDatabase)
	closeTestDatabase(t, baselineDatabase)

	database, err := InitDB(databasePath, discardLogger())
	if err != nil {
		t.Fatalf("start on v1.2.0 database: %v", err)
	}
	t.Cleanup(func() { closeTestDatabase(t, database) })

	if history := migrationHistory(t, database); !slices.Equal(history, registeredMigrationIDs()) {
		t.Fatalf("migration history = %v, want %v", history, registeredMigrationIDs())
	}
	assertBaselineRowsKept(t, database)
}

func TestInitDBRejectsUnknownSchemaWithoutMigrationHistory(t *testing.T) {
	testCases := []struct {
		name          string
		models        []interface{}
		expectedError string
	}{
		{
			name:          "extra table",
			models:        append(baselineModels(), &extraApplicationTable{}),
			expectedError: "application tables",
		},
		{
			name:          "partial baseline",
			models:        []interface{}{&baselineTenant{}},
			expectedError: "missing table notifications",
		},
		{
			name:          "extra column",
			models:        append(baselineModels(), &tenantWithExtraColumn{}),
			expectedError: "columns, expected",
		},
	}
	for _, testCase := range testCases {
		t.Run(testCase.name, func(t *testing.T) {
			databasePath := filepath.Join(t.TempDir(), "pingwin.db")
			unknownDatabase := openTestDatabase(t, databasePath)
			if err := unknownDatabase.AutoMigrate(testCase.models...); err != nil {
				t.Fatalf("create unknown schema: %v", err)
			}
			closeTestDatabase(t, unknownDatabase)

			_, err := InitDB(databasePath, discardLogger())
			if err == nil || !strings.Contains(err.Error(), "validate baseline schema") || !strings.Contains(err.Error(), testCase.expectedError) {
				t.Fatalf("start on unknown schema error = %v, want %q", err, testCase.expectedError)
			}

			inspectedDatabase := openTestDatabase(t, databasePath)
			if inspectedDatabase.Migrator().HasTable(migrationHistoryTable) {
				t.Fatalf("rejected startup left the %s table", migrationHistoryTable)
			}
		})
	}
}

func TestSchemaMigrationAddsColumnAndUniqueIndexAndKeepsRows(t *testing.T) {
	database := openTestDatabase(t, ":memory:")
	if err := applySchemaMigrations(database, schemaMigrations()); err != nil {
		t.Fatalf("apply baseline schema migration: %v", err)
	}
	seedBaselineRows(t, database)

	migrations := append(schemaMigrations(), addDeliveryChannelMigration())
	if err := applySchemaMigrations(database, migrations); err != nil {
		t.Fatalf("apply test schema migration: %v", err)
	}
	if err := applySchemaMigrations(database, migrations); err != nil {
		t.Fatalf("apply recorded schema migrations again: %v", err)
	}

	if !database.Migrator().HasColumn(&notificationWithDeliveryChannel{}, testDeliveryChannelColumn) {
		t.Fatalf("test schema migration did not add %s", testDeliveryChannelColumn)
	}
	if !database.Migrator().HasIndex(&notificationWithDeliveryChannel{}, testDeliveryChannelIndex) {
		t.Fatalf("test schema migration did not add %s", testDeliveryChannelIndex)
	}
	expectedHistory := append(registeredMigrationIDs(), testAddDeliveryChannelID)
	if history := migrationHistory(t, database); !slices.Equal(history, expectedHistory) {
		t.Fatalf("migration history = %v, want %v", history, expectedHistory)
	}
	assertBaselineRowsKept(t, database)
}

func TestFailedSchemaMigrationChangesNoData(t *testing.T) {
	database := openTestDatabase(t, ":memory:")
	if err := applySchemaMigrations(database, schemaMigrations()); err != nil {
		t.Fatalf("apply baseline schema migration: %v", err)
	}
	seedBaselineRows(t, database)

	err := applySchemaMigrations(database, append(schemaMigrations(), failedDeliveryChannelMigration()))
	if !errors.Is(err, errTestMigrationBlocked) || !strings.Contains(err.Error(), "apply schema migrations") {
		t.Fatalf("failed schema migration error = %v", err)
	}

	if database.Migrator().HasColumn(&notificationWithDeliveryChannel{}, testDeliveryChannelColumn) {
		t.Fatalf("failed schema migration kept %s", testDeliveryChannelColumn)
	}
	if history := migrationHistory(t, database); !slices.Equal(history, registeredMigrationIDs()) {
		t.Fatalf("migration history = %v, want %v", history, registeredMigrationIDs())
	}
	assertBaselineRowsKept(t, database)
}

func TestModelChangeWithoutSchemaMigrationStopsStartup(t *testing.T) {
	database := openTestDatabase(t, ":memory:")
	changedModels := make([]interface{}, 0, len(managedSchemaModels()))
	for _, schemaModel := range managedSchemaModels() {
		if _, isTenant := schemaModel.(*tenant.Tenant); isTenant {
			schemaModel = &tenantWithExtraColumn{}
		}
		changedModels = append(changedModels, schemaModel)
	}

	err := migrateSchema(database, schemaMigrations(), changedModels)
	if err == nil || !strings.Contains(err.Error(), "validate current schema") || !strings.Contains(err.Error(), "table tenants has 7 columns, expected 8") {
		t.Fatalf("model change without schema migration error = %v", err)
	}
}

func TestBaselineSchemaMigrationReportsFailures(t *testing.T) {
	t.Run("table inspection failure", func(t *testing.T) {
		database := openTestDatabase(t, ":memory:")
		closeTestDatabase(t, database)
		err := baselineSchemaMigration(baselineModels())(database)
		if err == nil || !strings.Contains(err.Error(), "inspect database schema") {
			t.Fatalf("baseline table inspection error = %v", err)
		}
	})
	t.Run("schema creation failure", func(t *testing.T) {
		database := openTestDatabase(t, ":memory:")
		err := baselineSchemaMigration([]interface{}{&duplicateIndexFirst{}, &duplicateIndexSecond{}})(database)
		if err == nil || !strings.Contains(err.Error(), "create baseline schema") {
			t.Fatalf("baseline creation error = %v", err)
		}
	})
}

func seedBaselineRows(t *testing.T, database *gorm.DB) {
	t.Helper()
	createdAt := time.Date(2026, time.December, 1, 12, 0, 0, 0, time.UTC)
	tenantRow := baselineTenant{
		ID:          testMigrationTenantID,
		OwnerUserID: "owner-migration",
		DisplayName: "Migration Tenant",
		Version:     1,
		CreatedAt:   createdAt,
		UpdatedAt:   createdAt,
	}
	if err := database.Create(&tenantRow).Error; err != nil {
		t.Fatalf("seed tenant: %v", err)
	}
	notificationRow := baselineNotification{
		TenantID:         testMigrationTenantID,
		NotificationID:   testMigrationNotificationID,
		NotificationType: "email",
		Recipient:        "user@example.com",
		Subject:          "Invoice",
		Message:          "Body",
		Status:           "sent",
		CreatedAt:        createdAt,
		UpdatedAt:        createdAt,
		Attachments: []baselineNotificationAttachment{{
			TenantID:       testMigrationTenantID,
			NotificationID: testMigrationNotificationID,
			Filename:       testMigrationAttachmentFilename,
			ContentType:    "application/pdf",
			Data:           []byte("attachment bytes"),
			CreatedAt:      createdAt,
			UpdatedAt:      createdAt,
		}},
	}
	if err := database.Create(&notificationRow).Error; err != nil {
		t.Fatalf("seed notification: %v", err)
	}
}

func assertBaselineRowsKept(t *testing.T, database *gorm.DB) {
	t.Helper()
	var tenantRow baselineTenant
	if err := database.Where(&baselineTenant{ID: testMigrationTenantID}).First(&tenantRow).Error; err != nil {
		t.Fatalf("load seeded tenant: %v", err)
	}
	if tenantRow.DisplayName != "Migration Tenant" {
		t.Fatalf("seeded tenant display name = %q", tenantRow.DisplayName)
	}
	var notificationRow baselineNotification
	err := database.
		Preload("Attachments").
		Where(&baselineNotification{TenantID: testMigrationTenantID, NotificationID: testMigrationNotificationID}).
		First(&notificationRow).Error
	if err != nil {
		t.Fatalf("load seeded notification: %v", err)
	}
	if notificationRow.Subject != "Invoice" || notificationRow.Status != "sent" {
		t.Fatalf("seeded notification changed: %+v", notificationRow)
	}
	if len(notificationRow.Attachments) != 1 {
		t.Fatalf("seeded attachments = %d, want 1", len(notificationRow.Attachments))
	}
	attachment := notificationRow.Attachments[0]
	if attachment.Filename != testMigrationAttachmentFilename || !bytes.Equal(attachment.Data, []byte("attachment bytes")) {
		t.Fatalf("seeded attachment changed: %+v", attachment)
	}
}

func registeredMigrationIDs() []string {
	migrationIDs := make([]string, 0, len(schemaMigrations()))
	for _, migration := range schemaMigrations() {
		migrationIDs = append(migrationIDs, migration.ID)
	}
	return migrationIDs
}

func migrationHistory(t *testing.T, database *gorm.DB) []string {
	t.Helper()
	var records []schemaMigrationRecord
	if err := database.Find(&records).Error; err != nil {
		t.Fatalf("load migration history: %v", err)
	}
	migrationIDs := make([]string, 0, len(records))
	for _, record := range records {
		migrationIDs = append(migrationIDs, record.ID)
	}
	sort.Strings(migrationIDs)
	return migrationIDs
}

// describeSchema lists column, index, and foreign key details for each model table in a stable order.
func describeSchema(t *testing.T, database *gorm.DB, models []interface{}) []string {
	t.Helper()
	migrator := database.Migrator()
	var description []string
	for _, schemaModel := range models {
		statement := &gorm.Statement{DB: database}
		if err := statement.Parse(schemaModel); err != nil {
			t.Fatalf("parse %T: %v", schemaModel, err)
		}
		tableName := statement.Schema.Table
		columnTypes, err := migrator.ColumnTypes(schemaModel)
		if err != nil {
			t.Fatalf("inspect columns of %s: %v", tableName, err)
		}
		for _, columnType := range columnTypes {
			nullable, _ := columnType.Nullable()
			primaryKey, _ := columnType.PrimaryKey()
			unique, _ := columnType.Unique()
			defaultValue, _ := columnType.DefaultValue()
			description = append(description, fmt.Sprintf(
				"column %s.%s type=%s nullable=%t primary=%t unique=%t default=%q",
				tableName, columnType.Name(), columnType.DatabaseTypeName(), nullable, primaryKey, unique, defaultValue,
			))
		}
		indexes, err := migrator.GetIndexes(schemaModel)
		if err != nil {
			t.Fatalf("inspect indexes of %s: %v", tableName, err)
		}
		for _, index := range indexes {
			unique, _ := index.Unique()
			primaryKey, _ := index.PrimaryKey()
			description = append(description, fmt.Sprintf(
				"index %s.%s columns=%v unique=%t primary=%t",
				tableName, index.Name(), index.Columns(), unique, primaryKey,
			))
		}
		for _, relationship := range statement.Schema.Relationships.Relations {
			constraint := relationship.ParseConstraint()
			if constraint != nil && constraint.ReferenceSchema.Table == tableName {
				description = append(description, fmt.Sprintf(
					"constraint %s present=%t",
					constraint.Name, migrator.HasConstraint(schemaModel, relationship.Name),
				))
			}
		}
	}
	sort.Strings(description)
	return description
}

func openTestDatabase(t *testing.T, databasePath string) *gorm.DB {
	t.Helper()
	database, err := gorm.Open(sqlite.Open(sqliteDSN(databasePath)), &gorm.Config{Logger: gormlogger.Discard})
	if err != nil {
		t.Fatalf("open test database: %v", err)
	}
	handle, err := database.DB()
	if err != nil {
		t.Fatalf("get test database handle: %v", err)
	}
	handle.SetMaxOpenConns(1)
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

func discardLogger() *slog.Logger {
	return slog.New(slog.NewTextHandler(io.Discard, nil))
}
