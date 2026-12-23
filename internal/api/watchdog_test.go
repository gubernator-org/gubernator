package api

import (
	"fmt"
	"sync"
	"testing"

	"github.com/gubernator-org/gubernator/internal/aqueducts"
	"github.com/gubernator-org/gubernator/internal/db"
)

// initReconcilerTestDB locks the shared test DB, re-initialises it and empties the
// node, task, service and stack tables. Worker IDs used by
// these tests must not contain "manager" so the reconciler never shells out to
// docker.
func initReconcilerTestDB(t *testing.T) {
	t.Helper()
	testDBMutex.Lock()
	t.Cleanup(func() {
		aqueducts.WG.Wait()
		testDBMutex.Unlock()
	})

	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())
	if err := db.Init(dsn); err != nil {
		t.Fatalf("db.Init failed: %v", err)
	}
	db.DB.Where("1 = 1").Delete(&db.Node{})
	db.DB.Where("1 = 1").Delete(&db.Task{})
	db.DB.Where("1 = 1").Delete(&db.Service{})
	db.DB.Where("1 = 1").Delete(&db.Stack{})
}

func seedWorkers(t *testing.T, ids ...string) {
	t.Helper()
	for i, id := range ids {
		n := db.Node{
			ID:     id,
			IP:     fmt.Sprintf("10.0.0.%d", i+1),
			Role:   "worker",
			Status: "active",
			Labels: map[string]string{"gbnt.node.hostname": id},
		}
		if err := db.DB.Create(&n).Error; err != nil {
			t.Fatalf("seed node %s: %v", id, err)
		}
	}
}

func TestReconcileMultiHostStackStaysDistributed(t *testing.T) {
	initReconcilerTestDB(t)
	seedWorkers(t, "w1", "w2", "w3")

	stack := db.Stack{ID: "stack-mh", Name: "mh", NodeID: MultiHostNodeID}
	db.DB.Create(&stack)
	web := db.Service{ID: "svc-web", StackID: stack.ID, Name: "web", Image: "nginx", DesiredReplicas: 2, Constraints: []string{"node.role == worker"}}
	pinned := db.Service{ID: "svc-db", StackID: stack.ID, Name: "db", Image: "postgres", DesiredReplicas: 1, Constraints: []string{"node.hostname == w3"}}
	db.DB.Create(&web)
	db.DB.Create(&pinned)
	db.DB.Create(&db.Task{ID: "t-web-1", ServiceID: web.ID, NodeID: "w1", Status: "running"})
	// Make w1 the least loaded node, so that without anti-affinity spread the scheduler
	// would put the missing web replica next to the surviving one on w1.
	for _, node := range []string{"w2", "w3"} {
		for i := 0; i < 3; i++ {
			db.DB.Create(&db.Task{ID: fmt.Sprintf("t-load-%s-%d", node, i), ServiceID: "svc-other", NodeID: node, Status: "running"})
		}
	}

	_, rescheduled := reconcileStackInternal(&stack, map[string]bool{})
	if rescheduled != 2 {
		t.Fatalf("expected 2 rescheduled replicas, got %d", rescheduled)
	}

	var stored db.Stack
	if err := db.DB.First(&stored, "id = ?", stack.ID).Error; err != nil {
		t.Fatalf("load stack: %v", err)
	}
	if stored.NodeID != MultiHostNodeID || stack.NodeID != MultiHostNodeID {
		t.Errorf("multi-host sentinel was overwritten: db=%q mem=%q", stored.NodeID, stack.NodeID)
	}

	var newWeb db.Task
	if err := db.DB.Where("service_id = ? AND id != ?", web.ID, "t-web-1").First(&newWeb).Error; err != nil {
		t.Fatalf("expected a new web task: %v", err)
	}
	if newWeb.NodeID != "w2" && newWeb.NodeID != "w3" {
		t.Errorf("spread failed: new web replica landed on %s next to the surviving one on w1", newWeb.NodeID)
	}

	var newDB db.Task
	if err := db.DB.Where("service_id = ?", pinned.ID).First(&newDB).Error; err != nil {
		t.Fatalf("expected a db task: %v", err)
	}
	if newDB.NodeID != "w3" || newDB.Status != "pending" {
		t.Errorf("hostname constraint not respected: node=%s status=%s", newDB.NodeID, newDB.Status)
	}
}

func TestReconcileDoesNotCountUnschedulableReplicas(t *testing.T) {
	initReconcilerTestDB(t)
	seedWorkers(t, "w1")

	stack := db.Stack{ID: "stack-u", Name: "u", NodeID: MultiHostNodeID}
	db.DB.Create(&stack)
	svc := db.Service{ID: "svc-u", StackID: stack.ID, Name: "u", Image: "nginx", DesiredReplicas: 1, Constraints: []string{"node.hostname == nowhere"}}
	db.DB.Create(&svc)

	_, rescheduled := reconcileStackInternal(&stack, map[string]bool{})
	if rescheduled != 0 {
		t.Errorf("unschedulable replica counted as rescheduled: %d", rescheduled)
	}
}

func TestReconcileSingleHostStackFailsOver(t *testing.T) {
	initReconcilerTestDB(t)
	seedWorkers(t, "w1", "w2")
	db.DB.Model(&db.Node{}).Where("id = ?", "w1").Update("status", "down")

	stack := db.Stack{ID: "stack-sh", Name: "sh", NodeID: "w1"}
	db.DB.Create(&stack)
	svc := db.Service{ID: "svc-a", StackID: stack.ID, Name: "a", Image: "nginx", DesiredReplicas: 1}
	db.DB.Create(&svc)

	_, rescheduled := reconcileStackInternal(&stack, map[string]bool{})
	if rescheduled != 1 {
		t.Fatalf("expected 1 rescheduled replica, got %d", rescheduled)
	}

	var stored db.Stack
	db.DB.First(&stored, "id = ?", stack.ID)
	if stored.NodeID != "w2" {
		t.Errorf("single-host stack should fail over to w2, got %q", stored.NodeID)
	}
}

// This is a regression guard (best run with -race), not a deterministic reproducer.
func TestReconcileSingleStackConcurrentCallsDoNotOverschedule(t *testing.T) {
	initReconcilerTestDB(t)
	seedWorkers(t, "w1", "w2")

	stack := db.Stack{ID: "stack-c", Name: "conc", NodeID: "w1"}
	db.DB.Create(&stack)
	svc := db.Service{ID: "svc-c", StackID: stack.ID, Name: "c", Image: "nginx", DesiredReplicas: 3}
	db.DB.Create(&svc)
	db.DB.Create(&db.Task{ID: "t-c-1", ServiceID: svc.ID, NodeID: "w1", Status: "running"})

	const callers = 8
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if _, _, err := ReconcileSingleStack(stack.ID); err != nil {
				t.Errorf("ReconcileSingleStack: %v", err)
			}
		}()
	}
	close(start)
	wg.Wait()

	var active int64
	db.DB.Model(&db.Task{}).Where("service_id = ? AND status IN ?", svc.ID, []string{"running", "pending"}).Count(&active)
	if active != 3 {
		t.Errorf("expected exactly 3 active tasks, got %d", active)
	}
}

func TestReconcileSkipsActiveRolloutAndPreservesStandby(t *testing.T) {
	initReconcilerTestDB(t)
	seedWorkers(t, "w1")

	// 1. Active rollout stack is skipped and its containers marked valid
	rolloutStack := db.Stack{ID: "stack-ro", Name: "ro", NodeID: "w1", RolloutStatus: "verifying"}
	db.DB.Create(&rolloutStack)
	roSvc := db.Service{ID: "svc-ro", StackID: rolloutStack.ID, Name: "web", Image: "nginx", DesiredReplicas: 1}
	db.DB.Create(&roSvc)
	db.DB.Create(&db.Task{ID: "t-ro-1", ServiceID: roSvc.ID, NodeID: "w1", Status: "running", Slot: "blue", TrafficState: db.TrafficServing, ContainerName: "gbnt-t-ro-1"})
	db.DB.Create(&db.Task{ID: "t-ro-2", ServiceID: roSvc.ID, NodeID: "w1", Status: "running", Slot: "green", TrafficState: db.TrafficVerifying, ContainerName: "gbnt-t-ro-2"})

	valid := map[string]bool{}
	pruned, rescheduled := reconcileStackInternal(&rolloutStack, valid)
	if pruned != 0 || rescheduled != 0 {
		t.Fatalf("expected active rollout stack skipped, got pruned=%d rescheduled=%d", pruned, rescheduled)
	}
	if !valid["gbnt-t-ro-1"] || !valid["gbnt-t-ro-2"] {
		t.Fatalf("expected both slot containers preserved in validContainerNames, got %v", valid)
	}

	// 2. Idle stack preserves warm standby task without pruning it as excess replica
	idleStack := db.Stack{ID: "stack-sb", Name: "sb", NodeID: "w1", RolloutStatus: "idle"}
	db.DB.Create(&idleStack)
	sbSvc := db.Service{ID: "svc-sb", StackID: idleStack.ID, Name: "web", Image: "nginx", DesiredReplicas: 1}
	db.DB.Create(&sbSvc)
	db.DB.Create(&db.Task{ID: "t-sb-live", ServiceID: sbSvc.ID, NodeID: "w1", Status: "running", Slot: "green", TrafficState: db.TrafficServing, ContainerName: "gbnt-t-sb-live"})
	db.DB.Create(&db.Task{ID: "t-sb-warm", ServiceID: sbSvc.ID, NodeID: "w1", Status: "running", Slot: "blue", TrafficState: db.TrafficStandby, ContainerName: "gbnt-t-sb-warm"})

	valid2 := map[string]bool{}
	pruned2, rescheduled2 := reconcileStackInternal(&idleStack, valid2)
	if pruned2 != 0 || rescheduled2 != 0 {
		t.Fatalf("expected standby task preserved, got pruned=%d rescheduled=%d", pruned2, rescheduled2)
	}
	if !valid2["gbnt-t-sb-live"] || !valid2["gbnt-t-sb-warm"] {
		t.Fatalf("expected both live and standby containers valid, got %v", valid2)
	}
}
