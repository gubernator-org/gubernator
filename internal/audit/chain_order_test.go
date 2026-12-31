package audit

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/gubernator-org/gubernator/internal/db"
)

func setupChainDB(t *testing.T) {
	t.Helper()
	testDB, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "audit.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if err := testDB.AutoMigrate(&db.AuditLog{}, &db.SecurityConfig{}); err != nil {
		t.Fatal(err)
	}
	previous := db.DB
	db.DB = testDB
	t.Cleanup(func() {
		db.DB = previous
		if sqlDB, err := testDB.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
}

func assertChainValid(t *testing.T, records int) {
	t.Helper()
	res, err := VerifyChainIntegrity()
	if err != nil {
		t.Fatal(err)
	}
	if !res.Valid || res.VerifiedRecords != records {
		t.Errorf("untouched chain of %d records reported as %+v", records, res)
	}
}

func TestChainStaysValidWhateverTheClockDoes(t *testing.T) {
	start := time.Date(2026, 3, 1, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name string
		at   func(i int) time.Time
	}{
		{"same timestamp", func(int) time.Time { return start }},
		{"clock set back", func(i int) time.Time {
			if i >= 5 {
				return start.Add(-time.Hour + time.Duration(i)*time.Second)
			}
			return start.Add(time.Duration(i) * time.Second)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			setupChainDB(t)
			next := 0
			timeNow = func() time.Time { next++; return tt.at(next - 1) }
			t.Cleanup(func() { timeNow = time.Now })

			for i := 0; i < 10; i++ {
				if _, err := RecordEvent("admin", "LOCAL", "127.0.0.1", "STACK_DEPLOY", "SUCCESS", "deploy"); err != nil {
					t.Fatal(err)
				}
			}
			assertChainValid(t, 10)

			// Removing a record from the middle must still be detected.
			var logs []db.AuditLog
			if err := db.DB.Order("rowid").Find(&logs).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.DB.Delete(&logs[4]).Error; err != nil {
				t.Fatal(err)
			}
			res, err := VerifyChainIntegrity()
			if err != nil {
				t.Fatal(err)
			}
			if res.Valid || res.CompromisedID != logs[5].ID {
				t.Errorf("deleted record not detected at %s: %+v", logs[5].ID, res)
			}
		})
	}
}

func TestChainStaysValidWithUnnormalizedActionAndStatus(t *testing.T) {
	setupChainDB(t)
	entry, err := RecordEvent("admin", "LOCAL", "127.0.0.1", " update_cluster_domain ", "success", "domain changed")
	if err != nil {
		t.Fatal(err)
	}
	if entry.Action != "UPDATE_CLUSTER_DOMAIN" || entry.Status != "SUCCESS" {
		t.Errorf("stored action %q and status %q are not normalized", entry.Action, entry.Status)
	}
	assertChainValid(t, 1)
}
