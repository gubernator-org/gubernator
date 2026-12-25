package rollout

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/gubernator-org/gubernator/internal/db"
)

type svcSpec struct {
	name     string
	image    string
	replicas int
}

// specCompose builds a compose file; labels apply to the first service.
func specCompose(labels []string, specs ...svcSpec) string {
	var b strings.Builder
	b.WriteString("services:\n")
	for i, s := range specs {
		fmt.Fprintf(&b, "  %s:\n    image: %s\n    deploy:\n      replicas: %d\n", s.name, s.image, s.replicas)
		if i == 0 {
			b.WriteString("    labels:\n      - \"ingress.host=app.gbnt.local\"\n      - \"gbnt.caddy.port=80\"\n      - \"gbnt.deploy.drain_grace=0s\"\n")
			for _, l := range labels {
				fmt.Fprintf(&b, "      - %q\n", l)
			}
		}
	}
	return b.String()
}

var (
	keepStandby = []string{"gbnt.deploy.keep_standby=true"}
	manual      = []string{"gbnt.deploy.auto_promote=false"}
	rolling     = []string{"gbnt.deploy.strategy=rolling", "gbnt.deploy.delay=0s", "gbnt.deploy.failure_action=rollback"}

	webV1   = svcSpec{"web", "nginx:1.25", 1}
	webV2   = svcSpec{"web", "nginx:1.26", 3}
	cacheV1 = svcSpec{"cache", "redis:7", 1}
)

type containerLog struct {
	scheduled []string
	stopped   map[string]bool
}

func trackContainers() *containerLog {
	log := &containerLog{stopped: map[string]bool{}}
	schedule := ScheduleTaskFn
	ScheduleTaskFn = func(svc *db.Service, targetNode, slot string, revision int, trafficState string, volOverrides map[string]string) *db.Task {
		task := schedule(svc, targetNode, slot, revision, trafficState, volOverrides)
		log.scheduled = append(log.scheduled, task.ID)
		return task
	}
	StopTaskFn = func(task db.Task) error {
		log.stopped[task.ID] = true
		return nil
	}
	return log
}

// assertNoLeak checks every started container was stopped or is still reachable through its service.
func (l *containerLog) assertNoLeak(t *testing.T) {
	t.Helper()
	for _, id := range l.scheduled {
		var n int64
		db.DB.Model(&db.Task{}).Joins("JOIN services ON services.id = tasks.service_id").Where("tasks.id = ?", id).Count(&n)
		if !l.stopped[id] && n == 0 {
			t.Errorf("container of task %s leaked: not stopped and no longer reachable", id)
		}
	}
}

func deploy(t *testing.T, stackID, compose string) *RolloutResult {
	t.Helper()
	res, err := ExecuteRollout(context.Background(), RolloutRequest{StackIDOrName: stackID, ComposeRaw: compose})
	if err != nil {
		t.Fatalf("deploy: %v", err)
	}
	return res
}

func newDeployedStack(t *testing.T, compose string) (db.Stack, *containerLog) {
	t.Helper()
	setupRolloutTestDB(t)
	log := trackContainers()
	stack := db.Stack{ID: "stk-defs", Name: "defs-app", NodeID: "node-local-manager"}
	db.DB.Create(&stack)
	deploy(t, stack.ID, compose)
	return stack, log
}

// rows summarizes the service rows as "name=image x replicas".
func rows(t *testing.T, stackID string) string {
	t.Helper()
	var services []db.Service
	if err := db.DB.Where("stack_id = ?", stackID).Order("name").Find(&services).Error; err != nil {
		t.Fatalf("list services: %v", err)
	}
	out := make([]string, 0, len(services))
	for _, s := range services {
		out = append(out, fmt.Sprintf("%s=%s x%d", s.Name, s.Image, s.DesiredReplicas))
	}
	return strings.Join(out, ", ")
}

func assertRows(t *testing.T, stackID, want string) {
	t.Helper()
	if got := rows(t, stackID); got != want {
		t.Fatalf("service rows = %q, want %q", got, want)
	}
}

func navigate(t *testing.T, stackID, direction string, toRev int) *RolloutResult {
	t.Helper()
	res, err := NavigateRevision(context.Background(), stackID, direction, toRev, "", false, "admin")
	if err != nil {
		t.Fatalf("%s: %v", direction, err)
	}
	return res
}

func TestPromoteUpdatesServiceRows(t *testing.T) {
	for name, labels := range map[string][]string{
		"default":      manual,
		"keep_standby": append(append([]string{}, manual...), keepStandby...),
	} {
		t.Run(name, func(t *testing.T) {
			setupRolloutTestDB(t)
			log := trackContainers()
			stack := db.Stack{ID: "stk-promote", Name: "promote-app", NodeID: "node-local-manager"}
			db.DB.Create(&stack)
			deploy(t, stack.ID, specCompose(nil, webV1, cacheV1))

			deploy(t, stack.ID, specCompose(labels, webV2))
			assertRows(t, stack.ID, "cache=redis:7 x1, web=nginx:1.25 x1")
			if _, err := PromoteRollout(stack.ID, "admin"); err != nil {
				t.Fatalf("promote: %v", err)
			}
			assertRows(t, stack.ID, "web=nginx:1.26 x3")
			log.assertNoLeak(t)
		})
	}
}

func TestBlueGreenKeepStandbyStopsRemovedService(t *testing.T) {
	stack, log := newDeployedStack(t, specCompose(keepStandby, webV1, cacheV1))
	deploy(t, stack.ID, specCompose(keepStandby, webV2))
	assertRows(t, stack.ID, "web=nginx:1.26 x3")
	log.assertNoLeak(t)

	// The removed service has nothing warm left, so going back must redeploy it
	if res := navigate(t, stack.ID, "rollback", 1); res.InstantSwitch {
		t.Fatal("expected cold rollback when a service has no standby")
	}
	assertRows(t, stack.ID, "cache=redis:7 x1, web=nginx:1.25 x1")
	log.assertNoLeak(t)
}

func TestInstantRollbackRestoresServiceRows(t *testing.T) {
	stack, log := newDeployedStack(t, specCompose(keepStandby, webV1))
	deploy(t, stack.ID, specCompose(keepStandby, webV2, cacheV1))

	if res := navigate(t, stack.ID, "rollback", 0); !res.InstantSwitch {
		t.Fatalf("expected instant rollback, got %+v", res)
	}
	assertRows(t, stack.ID, "web=nginx:1.25 x1")
	log.assertNoLeak(t)
}

func TestPartialStandbyUsesColdRollback(t *testing.T) {
	stack, log := newDeployedStack(t, specCompose(keepStandby, webV2))
	deploy(t, stack.ID, specCompose(keepStandby, webV1))

	var warm db.Task
	if err := db.DB.Where("traffic_state = ?", db.TrafficStandby).First(&warm).Error; err != nil {
		t.Fatalf("no standby task: %v", err)
	}
	db.DB.Model(&warm).Update("status", "dead")

	if res := navigate(t, stack.ID, "rollback", 0); res.InstantSwitch {
		t.Fatal("expected cold rollback with 2 of 3 replicas in standby")
	}
	assertRows(t, stack.ID, "web=nginx:1.26 x3")
	log.assertNoLeak(t)
}

func TestInstantRollbackReportsSwitchFailure(t *testing.T) {
	stack, log := newDeployedStack(t, specCompose(keepStandby, webV1))
	deploy(t, stack.ID, specCompose(nil, webV1))
	deploy(t, stack.ID, specCompose(keepStandby, webV2))
	// keep_standby is off in the target, so a reported success would stop the current containers
	db.DB.Model(&db.StackRevision{}).Where("stack_name = ? AND revision_number = ?", stack.Name, 2).
		Update("compose_raw", specCompose(nil, webV1))
	if err := db.DB.Exec(`CREATE TRIGGER fail_switch BEFORE UPDATE OF raw_compose_file ON stacks
		BEGIN SELECT RAISE(ABORT, 'boom'); END`).Error; err != nil {
		t.Fatalf("create trigger: %v", err)
	}
	stoppedBefore := len(log.stopped)

	res, err := NavigateRevision(context.Background(), stack.ID, "rollback", 2, "", false, "admin")
	if err == nil {
		t.Fatalf("expected switch failure, got %+v", res)
	}
	if len(log.stopped) != stoppedBefore {
		t.Fatal("current containers must not be stopped after a failed switch")
	}
	assertRows(t, stack.ID, "web=nginx:1.26 x3")
}

func TestPromoteReportsSwitchFailure(t *testing.T) {
	stack, log := newDeployedStack(t, specCompose(nil, webV1))
	deploy(t, stack.ID, specCompose(manual, webV2))
	if err := db.DB.Exec(`CREATE TRIGGER fail_switch BEFORE UPDATE OF raw_compose_file ON stacks
		BEGIN SELECT RAISE(ABORT, 'boom'); END`).Error; err != nil {
		t.Fatalf("create trigger: %v", err)
	}
	stoppedBefore := len(log.stopped)

	if _, err := PromoteRollout(stack.ID, "admin"); err == nil {
		t.Fatal("expected promotion to report the failed switch")
	}
	if len(log.stopped) != stoppedBefore {
		t.Fatal("production containers must not be stopped after a failed switch")
	}
	assertRows(t, stack.ID, "web=nginx:1.25 x1")
}

func TestFailedRolloutLeavesNoNewServiceRows(t *testing.T) {
	for name, labels := range map[string][]string{"blue-green": nil, "rolling": rolling} {
		t.Run(name, func(t *testing.T) {
			setupRolloutTestDB(t)
			log := trackContainers()
			stack := db.Stack{ID: "stk-failed", Name: "failed-app", NodeID: "node-local-manager"}
			db.DB.Create(&stack)
			deploy(t, stack.ID, specCompose(labels, webV1))

			ProbeHealthFn = func(ctx context.Context, task db.Task, svc db.Service, policy DeployPolicy) error {
				if svc.Name == "cache" {
					return errors.New("unhealthy")
				}
				return nil
			}
			_, err := ExecuteRollout(context.Background(), RolloutRequest{StackIDOrName: stack.ID, ComposeRaw: specCompose(labels, webV2, cacheV1)})
			if err == nil {
				t.Fatal("expected rollout failure")
			}
			assertRows(t, stack.ID, "web=nginx:1.25 x1")
			log.assertNoLeak(t)
		})
	}
}

func TestAbortRemovesNewServiceRows(t *testing.T) {
	stack, log := newDeployedStack(t, specCompose(nil, webV1))
	deploy(t, stack.ID, specCompose(manual, webV2, cacheV1))

	if err := AbortRollout(stack.ID); err != nil {
		t.Fatalf("abort: %v", err)
	}
	assertRows(t, stack.ID, "web=nginx:1.25 x1")
	log.assertNoLeak(t)
}

// Saving a draft changes RawComposeFile without deploying it, so an abort must not take
// it as a description of what is in production.
func TestAbortKeepsProductionServicesMissingFromDraft(t *testing.T) {
	stack, log := newDeployedStack(t, specCompose(nil, webV1, cacheV1))
	production := append([]string{}, log.scheduled...)
	deploy(t, stack.ID, specCompose(manual, webV2, cacheV1, svcSpec{"api", "api:1", 1}))
	if err := db.DB.Model(&db.Stack{}).Where("id = ?", stack.ID).Update("raw_compose_file", specCompose(nil, webV2)).Error; err != nil {
		t.Fatalf("save draft: %v", err)
	}

	if err := AbortRollout(stack.ID); err != nil {
		t.Fatalf("abort: %v", err)
	}
	assertRows(t, stack.ID, "cache=redis:7 x1, web=nginx:1.25 x1")
	for _, id := range production {
		if log.stopped[id] {
			t.Errorf("abort stopped production task %s", id)
		}
	}
	log.assertNoLeak(t)
}

func TestRollingRemovesDeletedService(t *testing.T) {
	stack, log := newDeployedStack(t, specCompose(rolling, webV1, cacheV1))
	deploy(t, stack.ID, specCompose(rolling, webV2))
	assertRows(t, stack.ID, "web=nginx:1.26 x3")
	log.assertNoLeak(t)
}

func TestDefaultNavigationSkipsFailedAndPreviewRevisions(t *testing.T) {
	stack, _ := newDeployedStack(t, specCompose(nil, webV1))
	for _, status := range []string{"failed", "preview"} {
		if _, err := RecordRevision(&stack, specCompose(nil, webV2), nil, nil, RevisionOptions{Status: status}); err != nil {
			t.Fatalf("record %s revision: %v", status, err)
		}
	}
	deploy(t, stack.ID, specCompose(nil, webV2)) // revision 4

	if res := navigate(t, stack.ID, "rollback", 0); res.RevisionNumber != 1 {
		t.Fatalf("default rollback went to revision %d, want 1", res.RevisionNumber)
	}
	if res := navigate(t, stack.ID, "rollforward", 0); res.RevisionNumber != 4 {
		t.Fatalf("default rollforward went to revision %d, want 4", res.RevisionNumber)
	}
	if res := navigate(t, stack.ID, "rollback", 2); res.RevisionNumber != 2 {
		t.Fatalf("explicit rollback went to revision %d, want 2", res.RevisionNumber)
	}
}

func TestDefaultNavigationWithoutCandidate(t *testing.T) {
	stack, _ := newDeployedStack(t, specCompose(nil, webV1))
	if _, err := RecordRevision(&stack, specCompose(nil, webV2), nil, nil, RevisionOptions{Status: "failed"}); err != nil {
		t.Fatalf("record failed revision: %v", err)
	}
	for direction, want := range map[string]string{
		"rollback":    "no previous revision available",
		"rollforward": "revision 2 for stack",
	} {
		_, err := NavigateRevision(context.Background(), stack.ID, direction, 0, "", false, "admin")
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: got %v, want error containing %q", direction, err, want)
		}
	}
}
