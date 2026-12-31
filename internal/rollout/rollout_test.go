package rollout

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/gubernator-org/gubernator/internal/db"
	"github.com/gubernator-org/gubernator/internal/docker"
)

func setupRolloutTestDB(t *testing.T) {
	t.Helper()
	if err := db.Init(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())); err != nil {
		t.Fatalf("db.Init: %v", err)
	}
	node := db.Node{ID: "node-local-manager", IP: "127.0.0.1", Role: "manager", Status: "active"}
	db.DB.FirstOrCreate(&node, "id = ?", node.ID)

	// Reset seams
	ScheduleTaskFn = func(svc *db.Service, targetNode, slot string, revision int, trafficState string, volOverrides map[string]string) *db.Task {
		task := db.Task{
			ID:            "t-" + uuid.New().String()[:8],
			ServiceID:     svc.ID,
			NodeID:        "node-local-manager",
			Runtime:       db.RuntimeDocker,
			Status:        "running",
			Revision:      revision,
			Slot:          slot,
			TrafficState:  trafficState,
			ContainerIP:   "172.18.0.10",
			ContainerName: "gbnt-" + uuid.New().String()[:8],
		}
		if len(volOverrides) > 0 {
			SetTaskVolumeOverrides(task.ID, volOverrides)
		}
		db.DB.Create(&task)
		return &task
	}
	StopTaskFn = func(task db.Task) error { return nil }
	GenerateIngressSyncFn = func() error { return nil }
	GenerateHostsFn = func() {}
	ProbeHealthFn = func(ctx context.Context, task db.Task, svc db.Service, policy DeployPolicy) error { return nil }
	RegistryDigestFn = func(image string) (string, error) { return "sha256:abc", nil }
}

const caddyComposeV1 = `
services:
  web:
    image: nginx:1.25
    labels:
      - "ingress.host=app.gbnt.local"
      - "gbnt.caddy.port=80"
      - "gbnt.deploy.drain_grace=0s"
`

const caddyComposeV2 = `
services:
  web:
    image: nginx:1.26
    labels:
      - "ingress.host=app.gbnt.local"
      - "gbnt.caddy.port=80"
      - "gbnt.deploy.drain_grace=0s"
`

func TestDeployPolicyAutoResolution(t *testing.T) {
	// With ingress.host and no static ports -> automatic blue-green, keep_standby=false (kill old after switch), auto_promote=true
	p := ParseComposeDeployPolicy(caddyComposeV1, "", false)
	if p.Strategy != StrategyBlueGreen {
		t.Fatalf("expected blue-green, got %s", p.Strategy)
	}
	if p.KeepStandby || !p.AutoPromote {
		t.Fatalf("expected keep_standby=false & auto_promote=true by default, got %+v", p)
	}

	// With static host port on single node -> safe fallback to recreate
	staticCompose := `
services:
  web:
    image: nginx:alpine
    ports:
      - "8080:80"
    labels:
      - "ingress.host=app.gbnt.local"
      - "gbnt.deploy.strategy=blue-green"
`
	pStatic := ParseComposeDeployPolicy(staticCompose, "", false)
	if pStatic.Strategy != StrategyRecreate || pStatic.Warning == "" {
		t.Fatalf("expected recreate fallback with warning for static port, got %+v", pStatic)
	}

	// Same static host port on multi-host -> blue-green allowed
	pMulti := ParseComposeDeployPolicy(staticCompose, "", true)
	if pMulti.Strategy != StrategyBlueGreen {
		t.Fatalf("expected blue-green on multi-host, got %s", pMulti.Strategy)
	}
}

func TestBlueGreenWarmStandbyAndInstantRollbackRollforward(t *testing.T) {
	setupRolloutTestDB(t)
	warmV1 := `
services:
  web:
    image: nginx:1.25
    labels:
      - "ingress.host=app.gbnt.local"
      - "gbnt.caddy.port=80"
      - "gbnt.deploy.drain_grace=0s"
      - "gbnt.deploy.keep_standby=true"
`
	warmV2 := `
services:
  web:
    image: nginx:1.26
    labels:
      - "ingress.host=app.gbnt.local"
      - "gbnt.caddy.port=80"
      - "gbnt.deploy.drain_grace=0s"
      - "gbnt.deploy.keep_standby=true"
`
	stack := db.Stack{ID: "stk-bg", Name: "bg-app", NodeID: "node-local-manager", RawComposeFile: warmV1}
	db.DB.Create(&stack)
	svc := db.Service{ID: "svc-bg", StackID: stack.ID, Name: "web", Image: "nginx:1.25", DesiredReplicas: 1}
	db.DB.Create(&svc)
	t1 := db.Task{ID: "t-v1", ServiceID: svc.ID, NodeID: "node-local-manager", Status: "running", Revision: 1, Slot: "blue", TrafficState: db.TrafficServing}
	db.DB.Create(&t1)
	_, err := RecordRevision(&stack, warmV1, map[string]string{"web": "nginx:1.25"}, nil, RevisionOptions{Strategy: StrategyBlueGreen, Slot: "blue"})
	if err != nil {
		t.Fatalf("record v1: %v", err)
	}

	// Deploy v2 (Green)
	res, err := ExecuteRollout(context.Background(), RolloutRequest{
		StackIDOrName: stack.ID,
		ComposeRaw:    warmV2,
		TriggerSource: "redeploy",
		Actor:         "admin",
	})
	if err != nil {
		t.Fatalf("blue-green v2: %v", err)
	}
	if res.RevisionNumber != 2 || res.ActiveSlot != "green" {
		t.Fatalf("unexpected v2 result: %+v", res)
	}

	// Verify v1 task is kept warm in standby
	var oldTask db.Task
	db.DB.First(&oldTask, "id = ?", t1.ID)
	if oldTask.TrafficState != db.TrafficStandby {
		t.Fatalf("expected old v1 task in standby, got %s", oldTask.TrafficState)
	}

	// Instant Rollback v2 -> v1
	rb, err := NavigateRevision(context.Background(), stack.ID, "rollback", 0, "", false, "admin")
	if err != nil {
		t.Fatalf("rollback: %v", err)
	}
	if !rb.InstantSwitch || rb.RevisionNumber != 1 || rb.ActiveSlot != "blue" {
		t.Fatalf("expected instant standby rollback to rev 1 blue, got %+v", rb)
	}

	// Instant Rollforward v1 -> v2
	rf, err := NavigateRevision(context.Background(), stack.ID, "rollforward", 0, "", false, "admin")
	if err != nil {
		t.Fatalf("rollforward: %v", err)
	}
	if !rf.InstantSwitch || rf.RevisionNumber != 2 || rf.ActiveSlot != "green" {
		t.Fatalf("expected instant standby rollforward to rev 2 green, got %+v", rf)
	}

	// Prune Standby removes v1 warm container
	pruned, err := PruneStandby(stack.ID)
	if err != nil || pruned != 1 {
		t.Fatalf("expected 1 pruned standby task, got %d (%v)", pruned, err)
	}
}

func TestBlueGreenHealthFailureKeepsProductionIntact(t *testing.T) {
	setupRolloutTestDB(t)
	stack := db.Stack{ID: "stk-fail", Name: "fail-app", NodeID: "node-local-manager", ActiveSlot: "blue", RawComposeFile: caddyComposeV1}
	db.DB.Create(&stack)
	svc := db.Service{ID: "svc-fail", StackID: stack.ID, Name: "web", Image: "nginx:1.25", DesiredReplicas: 1}
	db.DB.Create(&svc)
	t1 := db.Task{ID: "t-prod", ServiceID: svc.ID, NodeID: "node-local-manager", Status: "running", Revision: 1, Slot: "blue", TrafficState: db.TrafficServing}
	db.DB.Create(&t1)
	_, _ = RecordRevision(&stack, caddyComposeV1, map[string]string{"web": "nginx:1.25"}, nil, RevisionOptions{Strategy: StrategyBlueGreen, Slot: "blue"})

	ProbeHealthFn = func(ctx context.Context, task db.Task, svc db.Service, policy DeployPolicy) error {
		return errors.New("HTTP 500")
	}

	_, err := ExecuteRollout(context.Background(), RolloutRequest{
		StackIDOrName: stack.ID,
		ComposeRaw:    caddyComposeV2,
		TriggerSource: "redeploy",
	})
	if err == nil {
		t.Fatal("expected rollout failure when health probe fails")
	}

	var kept db.Task
	db.DB.First(&kept, "id = ?", t1.ID)
	if kept.TrafficState != db.TrafficServing {
		t.Fatalf("production task must remain serving, got %s", kept.TrafficState)
	}
	var st db.Stack
	db.DB.First(&st, "id = ?", stack.ID)
	if st.CurrentRevision != 1 || st.ActiveSlot != "blue" {
		t.Fatalf("stack pointer must remain rev 1 blue, got rev=%d slot=%s", st.CurrentRevision, st.ActiveSlot)
	}
}

func TestBlueGreenPreviewURLPromoteAndAbort(t *testing.T) {
	setupRolloutTestDB(t)
	manualCompose := `
services:
  web:
    image: nginx:1.26
    labels:
      - "ingress.host=shop.gbnt.local"
      - "gbnt.caddy.port=80"
      - "gbnt.deploy.auto_promote=false"
      - "gbnt.deploy.drain_grace=0s"
`
	stack := db.Stack{ID: "stk-prev", Name: "shop", NodeID: "node-local-manager", ActiveSlot: "blue", RawComposeFile: caddyComposeV1}
	db.DB.Create(&stack)
	svc := db.Service{ID: "svc-prev", StackID: stack.ID, Name: "web", Image: "nginx:1.25", DesiredReplicas: 1}
	db.DB.Create(&svc)
	db.DB.Create(&db.Task{ID: "t-shop-v1", ServiceID: svc.ID, NodeID: "node-local-manager", Status: "running", Revision: 1, Slot: "blue", TrafficState: db.TrafficServing})
	_, _ = RecordRevision(&stack, caddyComposeV1, nil, nil, RevisionOptions{Strategy: StrategyBlueGreen, Slot: "blue"})

	res, err := ExecuteRollout(context.Background(), RolloutRequest{
		StackIDOrName: stack.ID,
		ComposeRaw:    manualCompose,
	})
	if err != nil {
		t.Fatalf("preview deploy: %v", err)
	}
	if res.RolloutStatus != "awaiting_promotion" || res.PreviewHost != "green.shop.gbnt.local" {
		t.Fatalf("unexpected preview result: %+v", res)
	}

	prom, err := PromoteRollout(stack.ID, "admin")
	if err != nil {
		t.Fatalf("promote: %v", err)
	}
	if prom.ActiveSlot != "green" || prom.RolloutStatus != "idle" {
		t.Fatalf("unexpected promote result: %+v", prom)
	}

	// Start another preview and abort it
	if _, err := ExecuteRollout(context.Background(), RolloutRequest{StackIDOrName: stack.ID, ComposeRaw: manualCompose}); err != nil {
		t.Fatalf("second preview: %v", err)
	}
	if err := AbortRollout(stack.ID); err != nil {
		t.Fatalf("abort: %v", err)
	}
	var st db.Stack
	db.DB.First(&st, "id = ?", stack.ID)
	if st.RolloutStatus != "idle" || st.ActiveSlot != "green" || st.PreviewHost != "" {
		t.Fatalf("abort did not restore idle state: %+v", st)
	}
}

func TestRollingUpdateBatchAndRollbackOnFailure(t *testing.T) {
	setupRolloutTestDB(t)
	rollingCompose := `
services:
  api:
    image: myapi:v2
    deploy:
      replicas: 2
    labels:
      - "ingress.host=api.gbnt.local"
      - "gbnt.caddy.port=8080"
      - "gbnt.deploy.strategy=rolling"
      - "gbnt.deploy.batch_size=1"
      - "gbnt.deploy.delay=0s"
      - "gbnt.deploy.drain_grace=0s"
      - "gbnt.deploy.failure_action=rollback"
`
	stack := db.Stack{ID: "stk-roll", Name: "api", NodeID: "node-local-manager", ActiveSlot: "blue", RawComposeFile: rollingCompose}
	db.DB.Create(&stack)
	svc := db.Service{ID: "svc-roll", StackID: stack.ID, Name: "api", Image: "myapi:v1", DesiredReplicas: 2}
	db.DB.Create(&svc)
	db.DB.Create(&db.Task{ID: "t-r1", ServiceID: svc.ID, NodeID: "node-local-manager", Status: "running", Revision: 1, Slot: "blue", TrafficState: db.TrafficServing})
	db.DB.Create(&db.Task{ID: "t-r2", ServiceID: svc.ID, NodeID: "node-local-manager", Status: "running", Revision: 1, Slot: "blue", TrafficState: db.TrafficServing})
	_, _ = RecordRevision(&stack, rollingCompose, map[string]string{"api": "myapi:v1"}, nil, RevisionOptions{Strategy: StrategyRolling, Slot: "blue"})

	// Happy path rolling
	res, err := ExecuteRollout(context.Background(), RolloutRequest{StackIDOrName: stack.ID, ComposeRaw: rollingCompose})
	if err != nil || res.Strategy != StrategyRolling {
		t.Fatalf("rolling happy path failed: %+v (%v)", res, err)
	}

	// Second wave failure triggers automatic rollback
	calls := 0
	ProbeHealthFn = func(ctx context.Context, task db.Task, svc db.Service, policy DeployPolicy) error {
		calls++
		if calls == 2 {
			return errors.New("wave 2 unhealthy")
		}
		return nil
	}
	if _, err := ExecuteRollout(context.Background(), RolloutRequest{StackIDOrName: stack.ID, ComposeRaw: rollingCompose}); err == nil {
		t.Fatal("expected rolling update failure on wave 2")
	}
	var servingCount int64
	db.DB.Model(&db.Task{}).Where("service_id = ? AND traffic_state = ?", svc.ID, db.TrafficServing).Count(&servingCount)
	if servingCount != 2 {
		t.Fatalf("expected 2 serving tasks restored after rollback, got %d", servingCount)
	}
}

func TestRevisionDiffAndPinnedDigestsAndUpdateCheck(t *testing.T) {
	setupRolloutTestDB(t)
	stack := db.Stack{ID: "stk-diff", Name: "diff-app", NodeID: "node-local-manager", RawComposeFile: caddyComposeV1}
	db.DB.Create(&stack)
	svc := db.Service{ID: "svc-diff", StackID: stack.ID, Name: "web", Image: "nginx:1.25", DesiredReplicas: 1}
	db.DB.Create(&svc)

	r1, _ := RecordRevision(&stack, caddyComposeV1, map[string]string{"web": "nginx@sha256:1111"}, []db.GitVolumeSnapshot{{
		Service: "web", Path: "/var/contenedores/diff/www", Repo: "https://example.com/r.git", CommitSHA: "aaa111", CommitMsg: "v1", SyncedAt: time.Now(),
	}}, RevisionOptions{Strategy: StrategyBlueGreen, Slot: "blue"})
	r2, _ := RecordRevision(&stack, caddyComposeV2, map[string]string{"web": "nginx@sha256:2222"}, []db.GitVolumeSnapshot{{
		Service: "web", Path: "/var/contenedores/diff/www", Repo: "https://example.com/r.git", CommitSHA: "bbb222", CommitMsg: "v2", SyncedAt: time.Now(),
	}}, RevisionOptions{Strategy: StrategyBlueGreen, Slot: "green"})

	diff := ComputeRevisionDiff(r1, r2)
	if len(diff.ImageChanges) != 1 || len(diff.GitChanges) != 1 {
		t.Fatalf("expected 1 image change & 1 git change, got %+v", diff)
	}

	pinned := ApplyPinnedDigests(caddyComposeV1, r1.ImageDigests)
	if pinned == caddyComposeV1 {
		t.Fatal("expected ApplyPinnedDigests to rewrite image line")
	}

	RegistryDigestFn = func(image string) (string, error) { return "sha256:9999", nil }
	report, err := CheckStackUpdates(stack.ID)
	if err != nil || !report.HasAnyUpdate {
		t.Fatalf("expected image digest update detected, got %+v (%v)", report, err)
	}
}

func TestZeroDowntimeKillsOldContainersByDefault(t *testing.T) {
	setupRolloutTestDB(t)
	stopped := 0
	StopTaskFn = func(task db.Task) error {
		stopped++
		return nil
	}
	stack := db.Stack{ID: "stk-zd", Name: "zd-app", NodeID: "node-local-manager", RawComposeFile: caddyComposeV1}
	db.DB.Create(&stack)
	svc := db.Service{ID: "svc-zd", StackID: stack.ID, Name: "web", Image: "nginx:1.25", DesiredReplicas: 1}
	db.DB.Create(&svc)
	t1 := db.Task{ID: "t-zd-v1", ServiceID: svc.ID, NodeID: "node-local-manager", Status: "running", Revision: 1, Slot: "blue", TrafficState: db.TrafficServing}
	db.DB.Create(&t1)
	_, err := RecordRevision(&stack, caddyComposeV1, map[string]string{"web": "nginx:1.25"}, nil, RevisionOptions{Strategy: StrategyBlueGreen, Slot: "blue"})
	if err != nil {
		t.Fatalf("record v1: %v", err)
	}

	// Deploy v2 with default policy (KeepStandby=false)
	res, err := ExecuteRollout(context.Background(), RolloutRequest{
		StackIDOrName: stack.ID,
		ComposeRaw:    caddyComposeV2,
		TriggerSource: "update",
		Actor:         "admin",
	})
	if err != nil || res.RevisionNumber != 2 {
		t.Fatalf("deploy v2 failed: %+v (%v)", res, err)
	}
	// Old task must be stopped and removed
	if stopped != 1 {
		t.Fatalf("expected old v1 container to be stopped, stopped=%d", stopped)
	}
	var allTasks []db.Task
	db.DB.Where("service_id = ?", svc.ID).Find(&allTasks)
	if len(allTasks) != 1 || allTasks[0].Revision != 2 || allTasks[0].TrafficState != db.TrafficServing {
		t.Fatalf("expected only v2 serving task after default switch, got %+v", allTasks)
	}

	// Cold Zero-Downtime Rollback v2 -> v1 must restore CurrentRevision=1, keep LatestRevision=2, and kill v2 container
	rb, err := NavigateRevision(context.Background(), stack.ID, "rollback", 0, "", false, "admin")
	if err != nil {
		t.Fatalf("cold rollback failed: %v", err)
	}
	if rb.RevisionNumber != 1 {
		t.Fatalf("expected rollback revision 1, got %d", rb.RevisionNumber)
	}
	var st db.Stack
	db.DB.First(&st, "id = ?", stack.ID)
	if st.CurrentRevision != 1 || st.LatestRevision != 2 {
		t.Fatalf("expected current=1 latest=2 after rollback, got current=%d latest=%d", st.CurrentRevision, st.LatestRevision)
	}

	// Cold Zero-Downtime Rollforward v1 -> v2 must restore CurrentRevision=2, keep LatestRevision=2, and kill v1 container
	rf, err := NavigateRevision(context.Background(), stack.ID, "rollforward", 0, "", false, "admin")
	if err != nil {
		t.Fatalf("cold rollforward failed: %v", err)
	}
	if rf.RevisionNumber != 2 {
		t.Fatalf("expected rollforward revision 2, got %d", rf.RevisionNumber)
	}
	db.DB.First(&st, "id = ?", stack.ID)
	if st.CurrentRevision != 2 || st.LatestRevision != 2 {
		t.Fatalf("expected current=2 latest=2 after rollforward, got current=%d latest=%d", st.CurrentRevision, st.LatestRevision)
	}
}

func TestParseComposeHealthcheck(t *testing.T) {
	compose := `
services:
  web:
    image: nginx:alpine
    healthcheck:
      test: ["CMD-SHELL", "wget -qO- http://127.0.0.1/health || exit 1"]
      interval: 5s
      timeout: 3s
      retries: 4
      start_period: 10s
  worker:
    image: busybox
    healthcheck:
      test: "test -f /tmp/ready"
      interval: 10s
`
	defs, err := parseComposeServicesForRollout(compose)
	if err != nil {
		t.Fatalf("parseComposeServicesForRollout: %v", err)
	}
	webHC := defs["web"].Healthcheck
	if webHC == nil || len(webHC.Test) != 2 || webHC.Test[0] != "CMD-SHELL" || webHC.Retries != 4 || webHC.StartPeriod != "10s" {
		t.Fatalf("unexpected web healthcheck: %+v", webHC)
	}
	args := docker.HealthcheckArgs(webHC)
	if len(args) < 2 || args[0] != "--health-cmd" {
		t.Fatalf("unexpected docker healthcheck args: %v", args)
	}
	workerHC := defs["worker"].Healthcheck
	if workerHC == nil || len(workerHC.Test) != 2 || workerHC.Test[0] != "CMD-SHELL" || workerHC.Test[1] != "test -f /tmp/ready" {
		t.Fatalf("unexpected worker healthcheck: %+v", workerHC)
	}
}

// A rollout keeps a stack on its current node, except for a required service
// whose data is elsewhere. A target the user asks for is left alone.
func TestRolloutTargetsFollowRequiredData(t *testing.T) {
	compose := `
services:
  db:
    image: postgres:16
    volumes:
      - pgdata:/var/lib/postgresql/data
    labels:
      - "gbnt.storage.affinity=required"
      - "gbnt.deploy.drain_grace=0s"
`
	for _, tt := range []struct{ name, strategy, requested, want string }{
		{"blue-green", StrategyBlueGreen, "", "auto"},
		{"rolling", StrategyRolling, "", "auto"},
		{"requested node", StrategyBlueGreen, "node-local-manager", "node-local-manager"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			setupRolloutTestDB(t)
			db.DB.Create(&db.Node{ID: "node-test-data", IP: "10.4.0.1", Role: "worker", Status: "down"})
			stack := db.Stack{ID: "stk-aff", Name: "aff", NodeID: "node-local-manager", RawComposeFile: compose}
			db.DB.Create(&stack)
			db.DB.Create(&db.Service{ID: "svc-aff", StackID: stack.ID, Name: "db", Image: "postgres:16", DesiredReplicas: 1})
			db.DB.Create(&db.DataPlacement{StackName: "aff", ServiceName: "db", NodeID: "node-test-data", LastSeenAt: time.Now()})

			var got string
			ScheduleTaskFn = func(_ *db.Service, targetNode, _ string, _ int, _ string, _ map[string]string) *db.Task {
				got = targetNode
				return nil
			}
			_, _ = ExecuteRollout(context.Background(), RolloutRequest{StackIDOrName: stack.ID, Strategy: tt.strategy, TargetNode: tt.requested})
			if got != tt.want {
				t.Errorf("scheduled with target %q, want %q", got, tt.want)
			}
		})
	}
}
