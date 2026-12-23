package monitor

import (
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/gubernator-org/gubernator/internal/db"
)

func TestRegisterInDB_Deduplication(t *testing.T) {
	testDB, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("failed to open sqlite in-memory db: %v", err)
	}

	if err := testDB.AutoMigrate(&db.Stack{}, &db.Service{}, &db.Task{}, &db.Node{}); err != nil {
		t.Fatalf("failed to auto migrate: %v", err)
	}

	// Seed duplicate/legacy tasks and services
	legacySvc := db.Service{
		ID:      "sre-monitor-stack-gbnt-monitor-cadvisor",
		StackID: SREStackID,
		Name:    "gbnt-monitor-cadvisor",
	}
	testDB.Create(&legacySvc)

	legacyTask := db.Task{
		ID:        "task-gbnt-monitor-cadvisor",
		ServiceID: legacySvc.ID,
		NodeID:    "node-local-manager",
		Status:    "running",
	}
	testDB.Create(&legacyTask)

	if err := RegisterInDB(testDB); err != nil {
		t.Fatalf("RegisterInDB failed: %v", err)
	}

	// Verify legacy task and service are deleted
	var legacyTasksCount int64
	testDB.Model(&db.Task{}).Where("id LIKE ?", "task-gbnt-monitor-%").Count(&legacyTasksCount)
	if legacyTasksCount != 0 {
		t.Errorf("expected 0 legacy tasks, got %d", legacyTasksCount)
	}

	var legacySvcsCount int64
	testDB.Model(&db.Service{}).Where("id LIKE ?", SREStackID+"-%").Count(&legacySvcsCount)
	if legacySvcsCount != 0 {
		t.Errorf("expected 0 legacy services, got %d", legacySvcsCount)
	}

	// Verify exactly 7 services and 7 tasks exist on manager
	var services []db.Service
	testDB.Where("stack_id = ?", SREStackID).Find(&services)
	if len(services) != 7 {
		t.Errorf("expected 7 services, got %d", len(services))
	}

	var tasks []db.Task
	testDB.Where("id LIKE ?", "sre-task-mgr-%").Find(&tasks)
	if len(tasks) != 7 {
		t.Errorf("expected 7 manager tasks, got %d", len(tasks))
	}
}
