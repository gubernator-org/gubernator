package api

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gubernator-org/gubernator/internal/db"
)

func serveService(r http.Handler, token, method, path, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Header.Set("Authorization", authHeader(token))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	r.ServeHTTP(w, req)
	return w
}

func seedService(t *testing.T, id string) {
	t.Helper()
	if err := db.DB.Create(&db.Service{ID: id, StackID: "stack-" + id, Name: id, Image: "nginx", DesiredReplicas: 2}).Error; err != nil {
		t.Fatalf("seed service %s: %v", id, err)
	}
}

func TestServiceScaleValidation(t *testing.T) {
	r, tok := setupRouter(t)
	seedService(t, "svc-scale")

	tests := []struct {
		name, id, body string
		code           int
		message        string
		replicas       int
	}{
		{"zero", "svc-scale", `{"replicas":0}`, http.StatusBadRequest, "stop its stack", 2},
		{"negative", "svc-scale", `{"replicas":-1}`, http.StatusBadRequest, "at least 1", 2},
		{"missing", "svc-scale", `{}`, http.StatusBadRequest, "at least 1", 2},
		{"unknown service", "nope", `{"replicas":3}`, http.StatusNotFound, "Service not found", 2},
		{"valid", "svc-scale", `{"replicas":3}`, http.StatusOK, "scaled to 3", 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := serveService(r, tok, http.MethodPost, "/v1/service/"+tt.id+"/scale", tt.body)
			if w.Code != tt.code || !strings.Contains(w.Body.String(), tt.message) {
				t.Errorf("got %d %s, want %d containing %q", w.Code, w.Body.String(), tt.code, tt.message)
			}
			var svc db.Service
			if err := db.DB.First(&svc, "id = ?", "svc-scale").Error; err != nil {
				t.Fatalf("load service: %v", err)
			}
			if svc.DesiredReplicas != tt.replicas {
				t.Errorf("desired_replicas = %d, want %d", svc.DesiredReplicas, tt.replicas)
			}
		})
	}
}

func TestServiceScaleReportsUpdateFailure(t *testing.T) {
	r, tok := setupRouter(t)
	seedService(t, "svc-readonly")
	if err := db.DB.Exec("CREATE TRIGGER fail_update BEFORE UPDATE ON services BEGIN SELECT RAISE(ABORT, 'boom'); END").Error; err != nil {
		t.Fatalf("create trigger: %v", err)
	}

	w := serveService(r, tok, http.MethodPost, "/v1/service/svc-readonly/scale", `{"replicas":3}`)
	if w.Code != http.StatusInternalServerError {
		t.Errorf("got %d %s, want 500", w.Code, w.Body.String())
	}
}

// stubStopTask records teardown calls instead of reaching Docker or SSH.
func stubStopTask(t *testing.T, stop func(db.Task) error) map[string]int {
	t.Helper()
	calls := map[string]int{}
	orig := stopTaskOnNode
	stopTaskOnNode = func(task db.Task) error {
		calls[task.ID]++
		if stop == nil {
			return nil
		}
		return stop(task)
	}
	t.Cleanup(func() { stopTaskOnNode = orig })
	return calls
}

func seedTask(t *testing.T, id, serviceID, nodeID string) {
	t.Helper()
	if err := db.DB.Create(&db.Task{ID: id, ServiceID: serviceID, NodeID: nodeID, Status: "running"}).Error; err != nil {
		t.Fatalf("seed task %s: %v", id, err)
	}
}

func countServiceRows(t *testing.T, serviceID string) (services, tasks int64) {
	t.Helper()
	db.DB.Model(&db.Service{}).Where("id = ?", serviceID).Count(&services)
	db.DB.Model(&db.Task{}).Where("service_id = ?", serviceID).Count(&tasks)
	return services, tasks
}

func TestServiceRmUnknownIDTouchesNothing(t *testing.T) {
	r, tok := setupRouter(t)
	seedService(t, "svc-other")
	seedTask(t, "task-other", "svc-other", "node-test-worker")
	// A task left behind under the unknown ID must survive a 404 too.
	seedTask(t, "task-stray", "nope", "node-test-worker")
	calls := stubStopTask(t, nil)

	w := serveService(r, tok, http.MethodDelete, "/v1/service/nope", "")
	if w.Code != http.StatusNotFound {
		t.Fatalf("got %d %s, want 404", w.Code, w.Body.String())
	}
	if len(calls) != 0 {
		t.Errorf("tasks stopped for unknown service: %v", calls)
	}
	if s, tk := countServiceRows(t, "svc-other"); s != 1 || tk != 1 {
		t.Errorf("other service rows: services=%d tasks=%d, want 1/1", s, tk)
	}
	if _, tk := countServiceRows(t, "nope"); tk != 1 {
		t.Errorf("stray task deleted on 404")
	}
}

func TestServiceRmStopsEveryTaskOnce(t *testing.T) {
	r, tok := setupRouter(t)
	seedService(t, "svc-rm")
	seedService(t, "svc-keep")
	seedTask(t, "task-local", "svc-rm", "node-local-manager")
	seedTask(t, "task-remote", "svc-rm", "node-test-worker")
	seedTask(t, "task-keep", "svc-keep", "node-test-worker")
	// A failing stop must not block the removal.
	calls := stubStopTask(t, func(task db.Task) error {
		if task.ID == "task-remote" {
			return errors.New("node unreachable")
		}
		return nil
	})

	w := serveService(r, tok, http.MethodDelete, "/v1/service/svc-rm", "")
	if w.Code != http.StatusOK {
		t.Fatalf("got %d %s, want 200", w.Code, w.Body.String())
	}
	if len(calls) != 2 || calls["task-local"] != 1 || calls["task-remote"] != 1 {
		t.Errorf("stop calls = %v, want task-local and task-remote once each", calls)
	}
	if s, tk := countServiceRows(t, "svc-rm"); s != 0 || tk != 0 {
		t.Errorf("rows left: services=%d tasks=%d", s, tk)
	}
	if s, tk := countServiceRows(t, "svc-keep"); s != 1 || tk != 1 {
		t.Errorf("other service rows: services=%d tasks=%d, want 1/1", s, tk)
	}
}

func TestServiceRmStopsReplicaAddedDuringTeardown(t *testing.T) {
	r, tok := setupRouter(t)
	seedService(t, "svc-race")
	seedTask(t, "task-first", "svc-race", "node-test-worker")
	calls := stubStopTask(t, func(task db.Task) error {
		if task.ID == "task-first" {
			// The watchdog replaces the stopped replica while the service still exists.
			seedTask(t, "task-late", "svc-race", "node-test-worker")
		}
		return nil
	})

	w := serveService(r, tok, http.MethodDelete, "/v1/service/svc-race", "")
	if w.Code != http.StatusOK {
		t.Fatalf("got %d %s, want 200", w.Code, w.Body.String())
	}
	if calls["task-first"] != 1 || calls["task-late"] != 1 {
		t.Errorf("stop calls = %v, want each task once", calls)
	}
	if s, tk := countServiceRows(t, "svc-race"); s != 0 || tk != 0 {
		t.Errorf("rows left: services=%d tasks=%d", s, tk)
	}
}

func TestServiceRmReportsDeleteFailure(t *testing.T) {
	r, tok := setupRouter(t)
	seedService(t, "svc-locked")
	seedTask(t, "task-locked", "svc-locked", "node-test-worker")
	stubStopTask(t, nil)
	if err := db.DB.Exec("CREATE TRIGGER fail_delete BEFORE DELETE ON tasks BEGIN SELECT RAISE(ABORT, 'boom'); END").Error; err != nil {
		t.Fatalf("create trigger: %v", err)
	}

	w := serveService(r, tok, http.MethodDelete, "/v1/service/svc-locked", "")
	if w.Code != http.StatusInternalServerError {
		t.Fatalf("got %d %s, want 500", w.Code, w.Body.String())
	}
	if s, tk := countServiceRows(t, "svc-locked"); s != 1 || tk != 1 {
		t.Errorf("delete was not rolled back: services=%d tasks=%d", s, tk)
	}
}
