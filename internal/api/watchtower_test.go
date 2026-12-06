package api

import (
	"testing"
	"time"

	"github.com/gubernator-org/gubernator/internal/db"
)

func TestSweepStaleWorkersOnlyKillsActiveTasks(t *testing.T) {
	initReconcilerTestDB(t)
	seedWorkers(t, "w-stale", "w-fresh")
	db.DB.Model(&db.Node{}).Where("id = ?", "w-stale").UpdateColumn("updated_at", time.Now().Add(-2*time.Minute))

	stack := db.Stack{ID: "stack-w", Name: "w", NodeID: "w-stale"}
	db.DB.Create(&stack)
	svc := db.Service{ID: "svc-w", StackID: stack.ID, Name: "w", Image: "nginx", DesiredReplicas: 3}
	db.DB.Create(&svc)
	for id, status := range map[string]string{"t-run": "running", "t-stop": "stopped", "t-pause": "paused"} {
		db.DB.Create(&db.Task{ID: id, ServiceID: svc.ID, NodeID: "w-stale", Status: status})
	}
	db.DB.Create(&db.Task{ID: "t-fresh", ServiceID: svc.ID, NodeID: "w-fresh", Status: "running"})

	sweepStaleWorkers(time.Now())

	var node db.Node
	db.DB.First(&node, "id = ?", "w-stale")
	if node.Status != "down" {
		t.Errorf("stale worker status = %q, want down", node.Status)
	}

	want := map[string]string{"t-run": "dead", "t-stop": "stopped", "t-pause": "paused", "t-fresh": "running"}
	for id, status := range want {
		var task db.Task
		if err := db.DB.First(&task, "id = ?", id).Error; err != nil {
			t.Fatalf("load task %s: %v", id, err)
		}
		if task.Status != status {
			t.Errorf("task %s status = %q, want %q", id, task.Status, status)
		}
	}

	var dead db.Task
	db.DB.First(&dead, "id = ?", "t-run")
	if dead.Error == "" {
		t.Error("dead task should carry an error message")
	}

	// A second sweep must not rewrite rows that are already dead.
	time.Sleep(10 * time.Millisecond)
	sweepStaleWorkers(time.Now())
	var again db.Task
	db.DB.First(&again, "id = ?", "t-run")
	if !again.UpdatedAt.Equal(dead.UpdatedAt) {
		t.Errorf("dead task updated_at changed on second sweep: %v -> %v", dead.UpdatedAt, again.UpdatedAt)
	}
}

func TestReconcileKeepsStoppedStackStoppedWhenWorkerDown(t *testing.T) {
	initReconcilerTestDB(t)
	seedWorkers(t, "w-stale", "w-other")
	db.DB.Model(&db.Node{}).Where("id = ?", "w-stale").UpdateColumn("updated_at", time.Now().Add(-2*time.Minute))

	stack := db.Stack{ID: "stack-s", Name: "s", NodeID: "w-stale"}
	db.DB.Create(&stack)
	svc := db.Service{ID: "svc-s", StackID: stack.ID, Name: "s", Image: "nginx", DesiredReplicas: 1}
	db.DB.Create(&svc)
	db.DB.Create(&db.Task{ID: "t-stopped", ServiceID: svc.ID, NodeID: "w-stale", Status: "stopped"})

	sweepStaleWorkers(time.Now())
	_, rescheduled := reconcileStackInternal(&stack, map[string]bool{})
	if rescheduled != 0 {
		t.Errorf("stopped stack was rescheduled %d times", rescheduled)
	}

	var tasks []db.Task
	db.DB.Where("service_id = ?", svc.ID).Find(&tasks)
	if len(tasks) != 1 || tasks[0].Status != "stopped" {
		t.Errorf("expected the single stopped task to remain, got %+v", tasks)
	}
}
