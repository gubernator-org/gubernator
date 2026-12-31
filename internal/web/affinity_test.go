package web

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/gubernator-org/gubernator/internal/db"
)

// initWebAffinityTest seeds two workers with the data of shop/db on the first,
// which is also the busier one.
func initWebAffinityTest(t *testing.T) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	if err := db.Init(fmt.Sprintf("file:%s?mode=memory&cache=shared", strings.ReplaceAll(t.Name(), "/", "-"))); err != nil {
		t.Fatalf("db.Init: %v", err)
	}
	db.DB.Where("1 = 1").Delete(&db.Node{})
	t.Setenv("GBNT_DATA_DIR", t.TempDir())
	for _, rec := range []any{
		&db.Node{ID: "node-test-data", IP: "10.3.0.1", Role: "worker", Status: "active", Labels: map[string]string{}},
		&db.Node{ID: "node-test-empty", IP: "10.3.0.2", Role: "worker", Status: "active", Labels: map[string]string{}},
		&db.Task{ID: "tsk-load", ServiceID: "svc-other", NodeID: "node-test-data", Status: "running"},
		&db.DataPlacement{StackName: "shop", ServiceName: "db", NodeID: "node-test-data", LastSeenAt: time.Now()},
	} {
		if err := db.DB.Create(rec).Error; err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
}

func TestWebScheduleStorageAffinity(t *testing.T) {
	for _, tt := range []struct {
		name, label, status, want string
	}{
		{name: "preferred", label: "gbnt.storage.affinity=preferred", want: "node-test-data"},
		{name: "none", label: "gbnt.storage.affinity==none", want: "node-test-empty"},
		{name: "required", label: "gbnt.storage.affinity==required", want: "node-test-data"},
		{name: "required down", label: "gbnt.storage.affinity=required", status: "drain", want: "none"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			initWebAffinityTest(t)
			if tt.status != "" {
				db.DB.Model(&db.Node{}).Where("id = ?", "node-test-data").Update("status", tt.status)
			}
			db.DB.Create(&db.Stack{ID: "stk", Name: "shop"})
			svc := db.Service{ID: "svc", StackID: "stk", Name: "db", Image: "postgres", DesiredReplicas: 1, Volumes: []string{"pgdata:/data"}, Constraints: []string{tt.label}}
			db.DB.Create(&svc)

			webScheduleService(&svc, "")

			var task db.Task
			if err := db.DB.First(&task, "service_id = ?", svc.ID).Error; err != nil {
				t.Fatalf("task: %v", err)
			}
			if task.NodeID != tt.want {
				t.Errorf("placed on %s, want %s (%s)", task.NodeID, tt.want, task.Error)
			}
			if tt.want == "none" && !strings.HasPrefix(task.Error, "waiting for node node-test-data") {
				t.Errorf("error = %q", task.Error)
			}
		})
	}
}

func webDeploy(t *testing.T) *httptest.ResponseRecorder {
	t.Helper()
	r := gin.New()
	r.POST("/api/stack", deployStackHandler)
	compose := `
services:
  db:
    image: postgres
    volumes:
      - pgdata:/var/lib/postgresql/data
    labels:
      gbnt.storage.affinity: required
`
	body, _ := json.Marshal(map[string]any{"name": "shop", "compose": compose})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/stack", bytes.NewReader(body)))
	return w
}

func TestWebDeployGoesToData(t *testing.T) {
	initWebAffinityTest(t)
	if w := webDeploy(t); w.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	var stack db.Stack
	db.DB.First(&stack, "name = ?", "shop")
	if stack.NodeID != "node-test-data" {
		t.Errorf("stack on %s", stack.NodeID)
	}
}

func TestWebDeployRequiredDataNodeDownKeepsOldStack(t *testing.T) {
	initWebAffinityTest(t)
	db.DB.Model(&db.Node{}).Where("id = ?", "node-test-data").Update("status", "down")
	db.DB.Create(&db.Stack{ID: "stk-old", Name: "shop", NodeID: "node-test-data"})

	w := webDeploy(t)
	if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "explicitly") {
		t.Fatalf("status = %d: %s", w.Code, w.Body.String())
	}
	var kept db.Stack
	if err := db.DB.First(&kept, "id = ?", "stk-old").Error; err != nil {
		t.Errorf("old stack removed: %v", err)
	}
}
