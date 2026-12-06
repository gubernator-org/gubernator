package web

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/gubernator-org/gubernator/internal/db"
)

// A redeploy whose scheduling fails must be rejected before anything about the
// running stack is touched.
func TestDeployStackSchedulingFailureKeepsOldStack(t *testing.T) {
	gin.SetMode(gin.TestMode)
	if err := db.Init(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())); err != nil {
		t.Fatalf("db.Init: %v", err)
	}

	node := db.Node{ID: "node-test-web-redeploy", IP: "192.168.253.110", Role: "worker", Status: "active", Labels: map[string]string{"gbnt.node.role": "worker"}}
	stack := db.Stack{ID: "stk-old", Name: "web-redeploy", NodeID: node.ID, RawComposeFile: "services: {}"}
	svc := db.Service{ID: "svc-old", StackID: stack.ID, Name: "web", Image: "nginx:alpine", DesiredReplicas: 1}
	task := db.Task{ID: "tsk-old", ServiceID: svc.ID, NodeID: node.ID, Status: "running", ContainerName: "gbnt-tsk-old"}
	for _, rec := range []any{&node, &stack, &svc, &task} {
		if err := db.DB.Create(rec).Error; err != nil {
			t.Fatalf("seed: %v", err)
		}
	}

	r := gin.New()
	r.POST("/api/stack", deployStackHandler)

	compose := `
version: "3.8"
services:
  web:
    image: nginx:alpine
    deploy:
      placement:
        constraints:
          - node.hostname == does-not-exist
`
	body, _ := json.Marshal(map[string]any{"name": "web-redeploy", "compose": compose})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/stack", bytes.NewReader(body)))
	if w.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400; body: %s", w.Code, w.Body.String())
	}

	var stacks, services, tasks int64
	db.DB.Model(&db.Stack{}).Where("name = ?", "web-redeploy").Count(&stacks)
	db.DB.Model(&db.Service{}).Where("stack_id = ?", stack.ID).Count(&services)
	db.DB.Model(&db.Task{}).Where("service_id = ?", svc.ID).Count(&tasks)
	if stacks != 1 || services != 1 || tasks != 1 {
		t.Errorf("old rows changed: stacks=%d services=%d tasks=%d, want 1/1/1", stacks, services, tasks)
	}
	var kept db.Stack
	if err := db.DB.First(&kept, "id = ?", stack.ID).Error; err != nil {
		t.Fatalf("old stack missing: %v", err)
	}
}
