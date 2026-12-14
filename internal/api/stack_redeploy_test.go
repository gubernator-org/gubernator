package api

import (
	"strings"
	"testing"

	"github.com/gubernator-org/gubernator/internal/db"
)

const redeployCompose = `
version: "3.8"
services:
  web:
    image: nginx:alpine
  worker:
    image: busybox:latest
`

// isolateHome keeps stack compose files written under the home directory out of
// the real one.
func isolateHome(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
}

func seedRedeployWorkers(t *testing.T) (db.Node, db.Node) {
	t.Helper()
	w1 := db.Node{ID: "node-test-redeploy-1", IP: "192.168.253.101", Role: "worker", Status: "active", Labels: map[string]string{"gbnt.node.role": "worker"}}
	w2 := db.Node{ID: "node-test-redeploy-2", IP: "192.168.253.102", Role: "worker", Status: "active", Labels: map[string]string{"gbnt.node.role": "worker"}}
	if err := db.DB.Create(&w1).Error; err != nil {
		t.Fatalf("seed w1: %v", err)
	}
	if err := db.DB.Create(&w2).Error; err != nil {
		t.Fatalf("seed w2: %v", err)
	}
	return w1, w2
}

func countStackRows(t *testing.T, stackID string) (services, tasks int64) {
	t.Helper()
	db.DB.Model(&db.Service{}).Where("stack_id = ?", stackID).Count(&services)
	db.DB.Model(&db.Task{}).
		Joins("JOIN services ON services.id = tasks.service_id").
		Where("services.stack_id = ?", stackID).Count(&tasks)
	return services, tasks
}

func TestRedeployFailedSchedulingKeepsOldStack(t *testing.T) {
	setupRouter(t)
	isolateHome(t)
	seedRedeployWorkers(t)

	var stopped []string
	origStop := stopTaskOnNode
	stopTaskOnNode = func(task db.Task) error { stopped = append(stopped, task.ID); return nil }
	t.Cleanup(func() { stopTaskOnNode = origStop })

	old, err := DeployStackRaw("redeploy-safe", redeployCompose, "auto")
	if err != nil {
		t.Fatalf("initial deploy: %v", err)
	}
	oldServices, oldTasks := countStackRows(t, old.ID)
	if oldServices != 2 || oldTasks != 2 {
		t.Fatalf("unexpected initial rows: services=%d tasks=%d", oldServices, oldTasks)
	}

	unsatisfiable := `
version: "3.8"
services:
  web:
    image: nginx:alpine
    deploy:
      placement:
        constraints:
          - node.hostname == does-not-exist
`
	_, err = DeployStackRaw("redeploy-safe", unsatisfiable, "auto")
	if err == nil || !strings.Contains(err.Error(), "stack scheduling failed") {
		t.Fatalf("expected scheduling error for unsatisfiable constraint, got %v", err)
	}
	if len(stopped) != 0 {
		t.Errorf("containers were stopped despite failed scheduling: %v", stopped)
	}

	var kept db.Stack
	if err := db.DB.First(&kept, "id = ?", old.ID).Error; err != nil {
		t.Fatalf("old stack was removed after failed redeploy: %v", err)
	}
	if kept.RawComposeFile != old.RawComposeFile {
		t.Error("old stack compose was modified by failed redeploy")
	}
	if s, tk := countStackRows(t, old.ID); s != oldServices || tk != oldTasks {
		t.Errorf("old rows changed: services=%d tasks=%d, want %d/%d", s, tk, oldServices, oldTasks)
	}
	var stacks int64
	db.DB.Model(&db.Stack{}).Where("name = ?", "redeploy-safe").Count(&stacks)
	if stacks != 1 {
		t.Errorf("expected exactly 1 stack named redeploy-safe, got %d", stacks)
	}
}

func TestRedeployKeepsCurrentNode(t *testing.T) {
	setupRouter(t)
	isolateHome(t)
	seedRedeployWorkers(t)

	var stopped []string
	origStop := stopTaskOnNode
	stopTaskOnNode = func(task db.Task) error { stopped = append(stopped, task.ID); return nil }
	t.Cleanup(func() { stopTaskOnNode = origStop })

	first, err := DeployStackRaw("redeploy-sticky", redeployCompose, "auto")
	if err != nil {
		t.Fatalf("initial deploy: %v", err)
	}

	// Make the current node look busier than the other worker, so a fresh
	// least-loaded selection would move the stack away from it.
	for _, name := range []string{"filler-a", "filler-b"} {
		if err := db.DB.Create(&db.Stack{ID: name, Name: name, NodeID: first.NodeID}).Error; err != nil {
			t.Fatalf("seed filler stack: %v", err)
		}
	}

	second, err := DeployStackRaw("redeploy-sticky", redeployCompose, "auto")
	if err != nil {
		t.Fatalf("redeploy: %v", err)
	}
	if second.NodeID != first.NodeID {
		t.Errorf("redeploy moved stack from %s to %s, expected sticky placement", first.NodeID, second.NodeID)
	}
	if second.ID == first.ID {
		t.Error("expected a new stack record after redeploy")
	}

	var tasks []db.Task
	db.DB.Joins("JOIN services ON services.id = tasks.service_id").Where("services.stack_id = ?", second.ID).Find(&tasks)
	if len(tasks) != 2 {
		t.Fatalf("expected 2 tasks after redeploy, got %d", len(tasks))
	}
	for _, tk := range tasks {
		if tk.NodeID != first.NodeID {
			t.Errorf("task %s on %s, expected %s", tk.ID, tk.NodeID, first.NodeID)
		}
	}
	if len(stopped) != 2 {
		t.Errorf("expected 2 old tasks to be stopped after redeploy, got %d", len(stopped))
	}
	if s, _ := countStackRows(t, first.ID); s != 0 {
		t.Errorf("old stack services were not removed (%d left)", s)
	}
}

func TestRedeployFallsBackWhenCurrentNodeDrained(t *testing.T) {
	setupRouter(t)
	isolateHome(t)
	seedRedeployWorkers(t)

	first, err := DeployStackRaw("redeploy-drained", redeployCompose, "auto")
	if err != nil {
		t.Fatalf("initial deploy: %v", err)
	}
	if err := db.DB.Model(&db.Node{}).Where("id = ?", first.NodeID).Update("status", "drain").Error; err != nil {
		t.Fatalf("drain node: %v", err)
	}

	second, err := DeployStackRaw("redeploy-drained", redeployCompose, "auto")
	if err != nil {
		t.Fatalf("redeploy: %v", err)
	}
	if second.NodeID == first.NodeID {
		t.Errorf("stack stayed on drained node %s", first.NodeID)
	}
}

func TestRedeployExplicitTargetOverridesSticky(t *testing.T) {
	setupRouter(t)
	isolateHome(t)
	w1, w2 := seedRedeployWorkers(t)

	first, err := DeployStackRaw("redeploy-explicit", redeployCompose, w1.ID)
	if err != nil {
		t.Fatalf("initial deploy: %v", err)
	}
	if first.NodeID != w1.ID {
		t.Fatalf("expected %s, got %s", w1.ID, first.NodeID)
	}
	second, err := DeployStackRaw("redeploy-explicit", redeployCompose, w2.ID)
	if err != nil {
		t.Fatalf("redeploy: %v", err)
	}
	if second.NodeID != w2.ID {
		t.Errorf("explicit target ignored: got %s, want %s", second.NodeID, w2.ID)
	}
}

func TestRedeployFallsBackWhenCurrentNodeViolatesConstraint(t *testing.T) {
	setupRouter(t)
	isolateHome(t)
	w1, w2 := seedRedeployWorkers(t)

	first, err := DeployStackRaw("redeploy-constraint", redeployCompose, "auto")
	if err != nil {
		t.Fatalf("initial deploy: %v", err)
	}
	// Label only the node the stack is not on.
	other := w1
	if first.NodeID == w1.ID {
		other = w2
	}
	other.Labels = map[string]string{"gbnt.node.role": "worker", "zone": "b"}
	if err := db.DB.Save(&other).Error; err != nil {
		t.Fatalf("label node: %v", err)
	}

	constrained := `
version: "3.8"
services:
  web:
    image: nginx:alpine
    deploy:
      placement:
        constraints:
          - node.labels.zone == b
`
	second, err := DeployStackRaw("redeploy-constraint", constrained, "auto")
	if err != nil {
		t.Fatalf("redeploy: %v", err)
	}
	if second.NodeID != other.ID {
		t.Errorf("stack on %s, expected it to move to %s", second.NodeID, other.ID)
	}
}

// A watchdog tick that lands while the old containers are being stopped must not
// see the new services without tasks and repair them with replicas of its own.
func TestRedeployWatchdogDuringTeardownDoesNotDuplicateReplicas(t *testing.T) {
	setupRouter(t)
	isolateHome(t)
	seedRedeployWorkers(t)

	first, err := DeployStackRaw("redeploy-watchdog", redeployCompose, "auto")
	if err != nil {
		t.Fatalf("initial deploy: %v", err)
	}

	origStop := stopTaskOnNode
	stopTaskOnNode = func(task db.Task) error {
		var stacks []db.Stack
		db.DB.Where("name = ?", "redeploy-watchdog").Find(&stacks)
		for i := range stacks {
			reconcileStackInternal(&stacks[i], map[string]bool{})
		}
		return nil
	}
	t.Cleanup(func() { stopTaskOnNode = origStop })

	second, err := DeployStackRaw("redeploy-watchdog", redeployCompose, "auto")
	if err != nil {
		t.Fatalf("redeploy: %v", err)
	}
	if second.ID == first.ID {
		t.Fatal("expected a new stack record after redeploy")
	}
	services, tasks := countStackRows(t, second.ID)
	if services != 2 || tasks != 2 {
		t.Errorf("redeployed stack has services=%d tasks=%d, want 2/2 (no duplicate replicas)", services, tasks)
	}
}

// A replica the watchdog creates for an old service while the old containers are
// being stopped is collected as a late task. Stopping it must not leave the new
// services without tasks, or the watchdog would repair them with extra replicas.
func TestRedeployLateTaskStopDoesNotDuplicateReplicas(t *testing.T) {
	setupRouter(t)
	isolateHome(t)
	seedRedeployWorkers(t)

	first, err := DeployStackRaw("redeploy-late", redeployCompose, "auto")
	if err != nil {
		t.Fatalf("initial deploy: %v", err)
	}
	var oldTasks []db.Task
	db.DB.Joins("JOIN services ON services.id = tasks.service_id").
		Where("services.stack_id = ?", first.ID).Find(&oldTasks)
	if len(oldTasks) == 0 {
		t.Fatal("no tasks from initial deploy")
	}
	firstTask := oldTasks[0]

	var lateTask *db.Task
	stoppedCount := map[string]int{}
	calls := 0
	origStop := stopTaskOnNode
	stopTaskOnNode = func(task db.Task) error {
		calls++
		stoppedCount[task.ID]++
		if calls == 1 {
			// The watchdog purges the stopped task and replaces it on the old service.
			db.DB.Delete(&db.Task{}, "id = ?", task.ID)
			var oldSvc db.Service
			if err := db.DB.First(&oldSvc, "id = ?", firstTask.ServiceID).Error; err != nil {
				t.Errorf("load old service: %v", err)
				return nil
			}
			lateTask = ScheduleSingleReplica(&oldSvc, firstTask.NodeID)
			return nil
		}
		var stacks []db.Stack
		db.DB.Where("name = ?", "redeploy-late").Find(&stacks)
		for i := range stacks {
			reconcileStackInternal(&stacks[i], map[string]bool{})
		}
		return nil
	}
	t.Cleanup(func() { stopTaskOnNode = origStop })

	second, err := DeployStackRaw("redeploy-late", redeployCompose, "auto")
	if err != nil {
		t.Fatalf("redeploy: %v", err)
	}
	services, tasks := countStackRows(t, second.ID)
	if services != 2 || tasks != 2 {
		t.Errorf("redeployed stack has services=%d tasks=%d, want 2/2 (no duplicate replicas)", services, tasks)
	}
	if lateTask == nil {
		t.Fatal("watchdog replica was not created")
	}
	if stoppedCount[lateTask.ID] != 1 {
		t.Errorf("late task %s stopped %d times, want 1", lateTask.ID, stoppedCount[lateTask.ID])
	}
	if s, tk := countStackRows(t, first.ID); s != 0 || tk != 0 {
		t.Errorf("old stack rows left: services=%d tasks=%d", s, tk)
	}
}
