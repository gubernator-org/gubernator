package api

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/gubernator-org/gubernator/internal/db"
)

const (
	nodeData  = "node-test-data"
	nodeEmpty = "node-test-empty"
)

// initAffinityTest seeds two workers and a one-stack service whose data is on
// nodeData, which is also the busier of the two.
func initAffinityTest(t *testing.T, mode string) (db.Stack, db.Service) {
	t.Helper()
	initReconcilerTestDB(t)
	db.DB.Where("1 = 1").Delete(&db.DataPlacement{})
	seedWorkers(t, nodeData, nodeEmpty)

	stack := db.Stack{ID: "stack-aff", Name: "aff", NodeID: MultiHostNodeID}
	svc := db.Service{ID: "svc-db", StackID: stack.ID, Name: "db", Image: "postgres", DesiredReplicas: 1, Volumes: []string{"pgdata:/data"}}
	if mode != "" {
		svc.Constraints = []string{"gbnt.storage.affinity=" + mode}
	}
	db.DB.Create(&stack)
	db.DB.Create(&svc)
	for i := 0; i < 3; i++ {
		db.DB.Create(&db.Task{ID: fmt.Sprintf("t-load-%d", i), ServiceID: "svc-other", NodeID: nodeData, Status: "running"})
	}
	seedPlacement(t, stack.Name, svc.Name, nodeData, time.Hour)
	return stack, svc
}

func seedPlacement(t *testing.T, stack, service, node string, age time.Duration) {
	t.Helper()
	p := db.DataPlacement{StackName: stack, ServiceName: service, NodeID: node, LastSeenAt: time.Now().Add(-age)}
	if err := db.DB.Create(&p).Error; err != nil {
		t.Fatalf("seed placement: %v", err)
	}
}

func setNodeStatus(node, status string) {
	db.DB.Model(&db.Node{}).Where("id = ?", node).Update("status", status)
}

func liveTask(t *testing.T, serviceID string) db.Task {
	t.Helper()
	var tasks []db.Task
	db.DB.Where("service_id = ?", serviceID).Find(&tasks)
	if len(tasks) != 1 {
		t.Fatalf("expected one task for %s, got %+v", serviceID, tasks)
	}
	return tasks[0]
}

func TestScheduleStorageAffinity(t *testing.T) {
	for _, tt := range []struct {
		name, mode, want string
		volumes          []string
		dataStatus       string
	}{
		{name: "preferred returns to data", want: nodeData},
		{name: "required returns to data", mode: "required", want: nodeData},
		{name: "none ignores volumes", mode: "none", want: nodeEmpty},
		{name: "stateless unchanged", volumes: []string{}, want: nodeEmpty},
		{name: "preferred falls back", dataStatus: "down", want: nodeEmpty},
		{name: "required waits", mode: "required", dataStatus: "down", want: "none"},
		{name: "required waits while draining", mode: "required", dataStatus: "drain", want: "none"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, svc := initAffinityTest(t, tt.mode)
			if tt.volumes != nil {
				svc.Volumes = tt.volumes
			}
			if tt.dataStatus != "" {
				setNodeStatus(nodeData, tt.dataStatus)
			}
			if got := ScheduleSingleReplica(&svc, "auto"); got.NodeID != tt.want {
				t.Errorf("placed on %s, want %s (%s)", got.NodeID, tt.want, got.Error)
			}
		})
	}
}

func TestRequiredWaitsThenReturns(t *testing.T) {
	_, svc := initAffinityTest(t, "required")
	setNodeStatus(nodeData, "down")
	held := ScheduleSingleReplica(&svc, "auto")
	want := "waiting for node " + nodeData + " (down), which holds the data of: pgdata"
	if held.Status != "dead" || held.Error != want {
		t.Fatalf("status=%s error=%q, want dead %q", held.Status, held.Error, want)
	}
	setNodeStatus(nodeData, "active")
	if got := ScheduleSingleReplica(&svc, "auto"); got.NodeID != nodeData {
		t.Errorf("placed on %s once the node returned", got.NodeID)
	}
}

func TestLatestPlacementWins(t *testing.T) {
	_, svc := initAffinityTest(t, "required")
	seedPlacement(t, "aff", "db", nodeEmpty, time.Minute)
	if got := ScheduleSingleReplica(&svc, "auto"); got.NodeID != nodeEmpty {
		t.Fatalf("placed on %s, want the latest data node", got.NodeID)
	}
	db.DB.Where("service_id = ?", svc.ID).Delete(&db.Task{})
	setNodeStatus(nodeEmpty, "down")
	if got := ScheduleSingleReplica(&svc, "auto"); got.NodeID != "none" {
		t.Errorf("fell back to an older copy on %s", got.NodeID)
	}
}

func TestDataNodeRemovedFromCluster(t *testing.T) {
	t.Run("preferred ignores it", func(t *testing.T) {
		_, svc := initAffinityTest(t, "preferred")
		seedPlacement(t, "aff", "db", "node-gone", time.Minute)
		if got := ScheduleSingleReplica(&svc, "auto"); got.NodeID != nodeData {
			t.Errorf("placed on %s, want %s", got.NodeID, nodeData)
		}
	})
	t.Run("required waits until the user picks a node", func(t *testing.T) {
		_, svc := initAffinityTest(t, "required")
		seedPlacement(t, "aff", "db", "node-gone", time.Minute)
		if got := ScheduleSingleReplica(&svc, "auto"); got.NodeID != "none" || !strings.Contains(got.Error, "node-gone (removed from the cluster)") {
			t.Errorf("got node %s (%s), want it to wait for node-gone", got.NodeID, got.Error)
		}
		if got := ScheduleSingleReplica(&svc, nodeEmpty); got.NodeID != nodeEmpty {
			t.Errorf("explicit target ignored: placed on %s", got.NodeID)
		}
	})
}

func TestAdditionalReplicaStillSpreads(t *testing.T) {
	_, svc := initAffinityTest(t, "required")
	svc.DesiredReplicas = 2
	ScheduleServiceWithSpread(&svc, "auto", true)
	var nodes []string
	db.DB.Model(&db.Task{}).Where("service_id = ?", svc.ID).Order("node_id").Pluck("node_id", &nodes)
	if len(nodes) != 2 || nodes[0] != nodeData || nodes[1] != nodeEmpty {
		t.Errorf("replicas on %v, want one per node", nodes)
	}
}

func TestRolloutSlotStartsNextToData(t *testing.T) {
	_, svc := initAffinityTest(t, "required")
	db.DB.Create(&db.Task{ID: "t-blue-old", ServiceID: svc.ID, NodeID: nodeData, Status: "running", Slot: "blue", TrafficState: db.TrafficServing})
	db.DB.Create(&db.Task{ID: "t-green-old", ServiceID: svc.ID, NodeID: nodeData, Status: "running", Slot: "green", TrafficState: db.TrafficStandby})
	got := ScheduleRolloutTask(&svc, "auto", "green", 2, db.TrafficVerifying, nil)
	if got.NodeID != nodeData {
		t.Errorf("green replica placed on %s, want %s", got.NodeID, nodeData)
	}
}

func TestExplicitTargetWins(t *testing.T) {
	_, svc := initAffinityTest(t, "required")
	if got := ScheduleSingleReplica(&svc, nodeEmpty); got.NodeID != nodeEmpty {
		t.Errorf("placed on %s, want the requested node", got.NodeID)
	}
}

func TestConstraintConflict(t *testing.T) {
	_, svc := initAffinityTest(t, "required")
	svc.Constraints = append(svc.Constraints, "node.hostname == "+nodeEmpty)
	held := ScheduleSingleReplica(&svc, "auto")
	if held.NodeID != "none" || !strings.Contains(held.Error, "placement constraints") {
		t.Fatalf("node=%s error=%q, want a constraint conflict hold", held.NodeID, held.Error)
	}
	db.DB.Where("service_id = ?", svc.ID).Delete(&db.Task{})
	svc.Constraints = []string{"node.hostname == " + nodeEmpty}
	if got := ScheduleSingleReplica(&svc, "auto"); got.NodeID != nodeEmpty {
		t.Errorf("preferred placed on %s, want the constrained node", got.NodeID)
	}
}

func TestAffinityLabelIsNotANodeConstraint(t *testing.T) {
	for _, c := range []string{"gbnt.storage.affinity=required", "gbnt.storage.affinity==none"} {
		if _, isNode := matchSingleNodeConstraint(&db.Node{}, c); isNode {
			t.Errorf("%q treated as a node constraint", c)
		}
	}
}

func TestWatchdogMultiHostReturnsToData(t *testing.T) {
	stack, svc := initAffinityTest(t, "")
	db.DB.Where("1 = 1").Delete(&db.DataPlacement{})
	db.DB.Create(&db.Task{ID: "t-db-old1", ServiceID: svc.ID, NodeID: nodeData, Status: "running"})
	reconcileStackInternal(&stack, map[string]bool{}) // records the placement

	db.DB.Model(&db.Task{}).Where("id = ?", "t-db-old1").Update("status", "dead")
	reconcileStackInternal(&stack, map[string]bool{})
	if got := liveTask(t, svc.ID); got.NodeID != nodeData {
		t.Errorf("replacement on %s, want %s", got.NodeID, nodeData)
	}
}

func TestWatchdogSingleHostRequiredWaitsStatelessMoves(t *testing.T) {
	for _, order := range []string{"required first", "stateless first"} {
		t.Run(order, func(t *testing.T) {
			stack, svc := initAffinityTest(t, "required")
			stack.NodeID = nodeData
			db.DB.Model(&stack).Update("node_id", nodeData)
			web := db.Service{ID: "svc-web", StackID: stack.ID, Name: "web", Image: "nginx", DesiredReplicas: 1}
			if order == "stateless first" {
				db.DB.Where("id = ?", svc.ID).Delete(&db.Service{})
				db.DB.Create(&web)
				db.DB.Create(&svc)
			} else {
				db.DB.Create(&web)
			}
			db.DB.Create(&db.Task{ID: "t-db-old1", ServiceID: svc.ID, NodeID: nodeData, Status: "running"})
			db.DB.Create(&db.Task{ID: "t-web-old", ServiceID: web.ID, NodeID: nodeData, Status: "running"})

			setNodeStatus(nodeData, "down")
			reconcileStackInternal(&stack, map[string]bool{})
			if got := liveTask(t, web.ID); got.NodeID != nodeEmpty {
				t.Errorf("stateless on %s, want %s", got.NodeID, nodeEmpty)
			}
			if got := liveTask(t, svc.ID); got.NodeID != "none" || !strings.HasPrefix(got.Error, "waiting for node") {
				t.Errorf("required: node=%s error=%q, want waiting", got.NodeID, got.Error)
			}

			// The stack now lives on the other host; the data does not.
			setNodeStatus(nodeData, "active")
			reconcileStackInternal(&stack, map[string]bool{})
			if got := liveTask(t, svc.ID); got.NodeID != nodeData || got.Status != "pending" {
				t.Errorf("required: node=%s status=%s, want pending on %s", got.NodeID, got.Status, nodeData)
			}
		})
	}
}

func TestWatchdogRequiredAloneNeverMovesStack(t *testing.T) {
	stack, svc := initAffinityTest(t, "required")
	stack.NodeID = nodeData
	db.DB.Model(&stack).Update("node_id", nodeData)
	setNodeStatus(nodeData, "down")

	reconcileStackInternal(&stack, map[string]bool{})

	var stored db.Stack
	db.DB.First(&stored, "id = ?", stack.ID)
	if stored.NodeID != nodeData {
		t.Errorf("stack moved to %s", stored.NodeID)
	}
	if got := liveTask(t, svc.ID); got.NodeID != "none" {
		t.Errorf("required service started on %s", got.NodeID)
	}
}

func TestRecordPlacementsSkipsSystemStacks(t *testing.T) {
	_, _ = initAffinityTest(t, "")
	db.DB.Where("1 = 1").Delete(&db.DataPlacement{})
	stack := db.Stack{ID: "core-stack-x", Name: "core"}
	db.DB.Create(&stack)
	db.DB.Create(&db.Service{ID: "svc-core", StackID: stack.ID, Name: "c", Image: "x", Volumes: []string{"d:/d"}})
	db.DB.Create(&db.Task{ID: "t-core-1", ServiceID: "svc-core", NodeID: nodeData, Status: "running"})
	recordPlacements(&stack)
	var n int64
	db.DB.Model(&db.DataPlacement{}).Count(&n)
	if n != 0 {
		t.Errorf("system stack recorded %d placements", n)
	}
}

func TestMigrateStackAutoKeepsRequiredOnData(t *testing.T) {
	stack, svc := initAffinityTest(t, "required")
	if _, err := MigrateStack(stack.ID, "auto"); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	if got := liveTask(t, svc.ID); got.NodeID != nodeData {
		t.Errorf("auto migration started the database on %s", got.NodeID)
	}
}

const statefulCompose = `
services:
  db:
    image: postgres
    volumes:
      - pgdata:/var/lib/postgresql/data
    labels:
      gbnt.storage.affinity: MODE
`

func initDeployAffinityTest(t *testing.T, mode string) (compose string, stopped *[]string) {
	t.Helper()
	initReconcilerTestDB(t)
	db.DB.Where("1 = 1").Delete(&db.DataPlacement{})
	isolateHome(t)
	t.Setenv("GBNT_DATA_DIR", t.TempDir())
	seedWorkers(t, nodeData, nodeEmpty)
	for i := 0; i < 3; i++ {
		db.DB.Create(&db.Task{ID: fmt.Sprintf("t-load-%d", i), ServiceID: "svc-other", NodeID: nodeData, Status: "running"})
	}
	stopped = new([]string)
	orig := stopTaskOnNode
	stopTaskOnNode = func(task db.Task) error { *stopped = append(*stopped, task.ID); return nil }
	t.Cleanup(func() { stopTaskOnNode = orig })
	return strings.ReplaceAll(statefulCompose, "MODE", mode), stopped
}

func stackTaskNode(t *testing.T, stackID string) string {
	t.Helper()
	var task db.Task
	if err := db.DB.Joins("JOIN services ON services.id = tasks.service_id").Where("services.stack_id = ?", stackID).First(&task).Error; err != nil {
		t.Fatalf("task of %s: %v", stackID, err)
	}
	return task.NodeID
}

func TestDeployRemovedStackGoesBackToData(t *testing.T) {
	compose, _ := initDeployAffinityTest(t, "preferred")
	seedPlacement(t, "shop", "db", nodeData, time.Hour)
	stack, err := DeployStackRaw("shop", compose, "auto")
	if err != nil {
		t.Fatalf("deploy: %v", err)
	}
	if stack.NodeID != nodeData || stackTaskNode(t, stack.ID) != nodeData {
		t.Errorf("stack on %s, task on %s, want %s", stack.NodeID, stackTaskNode(t, stack.ID), nodeData)
	}
}

func TestDeployRequiredDataNodeDown(t *testing.T) {
	compose, stopped := initDeployAffinityTest(t, "required")
	old, err := DeployStackRaw("shop", compose, nodeData)
	if err != nil {
		t.Fatalf("deploy: %v", err)
	}
	seedPlacement(t, "shop", "db", nodeData, time.Minute)
	setNodeStatus(nodeData, "down")

	for _, target := range []string{"auto", "", "multi-host"} {
		_, err = DeployStackRaw("shop", compose, target)
		if err == nil || !strings.Contains(err.Error(), nodeData) || !strings.Contains(err.Error(), "target node explicitly") {
			t.Fatalf("target %q: error = %v", target, err)
		}
	}
	// The git sync and rollback paths pass the stack's current node.
	if _, err = redeployStack("shop", compose, nodeData); err == nil || !strings.Contains(err.Error(), "explicitly") {
		t.Fatalf("redeploy: error = %v", err)
	}
	if services, tasks := countStackRows(t, old.ID); services != 1 || tasks != 1 || len(*stopped) != 0 {
		t.Errorf("old stack touched: services=%d tasks=%d stopped=%v", services, tasks, *stopped)
	}

	forced, err := DeployStackRaw("shop", compose, nodeEmpty)
	if err != nil {
		t.Fatalf("explicit target: %v", err)
	}
	if got := stackTaskNode(t, forced.ID); got != nodeEmpty {
		t.Errorf("explicit target ignored, task on %s", got)
	}
}

func TestRedeployStackFollowsData(t *testing.T) {
	compose, _ := initDeployAffinityTest(t, "required")
	seedPlacement(t, "shop", "db", nodeData, time.Minute)
	// The stack sits on the other node, e.g. after its stateless services failed over.
	stack, err := redeployStack("shop", compose, nodeEmpty)
	if err != nil {
		t.Fatalf("redeploy: %v", err)
	}
	if got := stackTaskNode(t, stack.ID); got != nodeData {
		t.Errorf("database started on %s", got)
	}
}
