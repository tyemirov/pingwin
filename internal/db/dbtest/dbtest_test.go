package dbtest

import (
	"errors"
	"fmt"
	"testing"
)

type dbtestRecord struct {
	ID      uint `gorm:"primaryKey"`
	Message string
}

// recordingTB records a fatal failure instead of stopping the test.
type recordingTB struct {
	testing.TB
	failure string
}

func (recorder *recordingTB) Fatalf(format string, args ...any) {
	recorder.failure = fmt.Sprintf(format, args...)
}

func TestOpenGivesEachTestAnEmptyDatabase(t *testing.T) {
	first := Open(t)
	if err := first.AutoMigrate(&dbtestRecord{}); err != nil {
		t.Fatalf("create test table: %v", err)
	}
	if err := first.Create(&dbtestRecord{Message: "first"}).Error; err != nil {
		t.Fatalf("store test record: %v", err)
	}

	second := Open(t)
	if second.Migrator().HasTable(&dbtestRecord{}) {
		t.Fatal("second test database contains the first database table")
	}
}

func TestOpenAtReopensTheSameDatabase(t *testing.T) {
	location := NewLocation(t)
	writer := OpenAt(t, location)
	if err := writer.AutoMigrate(&dbtestRecord{}); err != nil {
		t.Fatalf("create test table: %v", err)
	}
	if err := writer.Create(&dbtestRecord{Message: "kept"}).Error; err != nil {
		t.Fatalf("store test record: %v", err)
	}
	Close(t, writer)

	reader := OpenAt(t, location)
	var stored dbtestRecord
	if err := reader.First(&stored).Error; err != nil || stored.Message != "kept" {
		t.Fatalf("read reopened record = %+v, %v", stored, err)
	}
}

func TestRequireNoErrorFailsTheTest(t *testing.T) {
	recorder := &recordingTB{TB: t}
	requireNoError(recorder, nil, "open test database")
	if recorder.failure != "" {
		t.Fatalf("unexpected failure %q", recorder.failure)
	}
	requireNoError(recorder, errors.New("storage unavailable"), "open test database")
	if recorder.failure != "open test database: storage unavailable" {
		t.Fatalf("failure = %q", recorder.failure)
	}
}
