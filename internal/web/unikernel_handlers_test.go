package web

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"gopkg.in/yaml.v3"

	"github.com/gubernator-org/gubernator/internal/db"
)

func initWebTestDB(t *testing.T) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())
	if err := db.Init(dsn); err != nil {
		t.Fatalf("db.Init: %v", err)
	}
}

func TestUnikernelCapabilityGuards(t *testing.T) {
	initWebTestDB(t)

	task := db.Task{
		ID:            "uk-task-guard-1",
		ServiceID:     "svc-uk-1",
		NodeID:        "node-local-manager",
		Runtime:       db.RuntimeUnikernel,
		Status:        "running",
		ContainerName: "gbnt-uk-uk-task-guard-1",
		ContainerIP:   "10.42.0.10",
	}
	if err := db.DB.Create(&task).Error; err != nil {
		t.Fatalf("create task: %v", err)
	}

	r := gin.New()
	r.GET("/api/task/:id/shell", taskShellHandler)
	r.POST("/api/task/:id/action", taskActionHandler)
	r.GET("/api/runtime/capabilities", runtimeCapabilitiesHandler)

	// 1. Shell must be rejected with HTTP 400
	wShell := httptest.NewRecorder()
	reqShell, _ := http.NewRequest("GET", "/api/task/uk-task-guard-1/shell", nil)
	r.ServeHTTP(wShell, reqShell)
	if wShell.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unikernel shell, got %d (%s)", wShell.Code, wShell.Body.String())
	}

	// 2. Pause must be rejected with HTTP 400
	wPause := httptest.NewRecorder()
	reqPause, _ := http.NewRequest("POST", "/api/task/uk-task-guard-1/action", bytes.NewBufferString(`{"action":"pause"}`))
	reqPause.Header.Set("Content-Type", "application/json")
	r.ServeHTTP(wPause, reqPause)
	if wPause.Code != http.StatusBadRequest {
		t.Fatalf("expected 400 for unikernel pause, got %d (%s)", wPause.Code, wPause.Body.String())
	}

	// 3. Capabilities endpoint returns 200 and includes node list
	wCap := httptest.NewRecorder()
	reqCap, _ := http.NewRequest("GET", "/api/runtime/capabilities", nil)
	r.ServeHTTP(wCap, reqCap)
	if wCap.Code != http.StatusOK {
		t.Fatalf("expected 200 for capabilities, got %d", wCap.Code)
	}
	var capBody map[string]interface{}
	if err := json.Unmarshal(wCap.Body.Bytes(), &capBody); err != nil {
		t.Fatalf("invalid json from capabilities: %v", err)
	}
	if _, ok := capBody["nodes"]; !ok {
		t.Fatal("expected nodes field in runtime capabilities response")
	}
}

func TestResolveWebComposeServices_Hybrid(t *testing.T) {
	hybridYAML := `
name: hybrid-app
services:
  gateway:
    image: unikraft.org/nginx:1.25
    runtime: unikernel
    labels:
      - "gbnt.unikernel.memory=256M"
  db:
    image: postgres:16-alpine
`
	var cf composeFile
	if err := yaml.Unmarshal([]byte(hybridYAML), &cf); err != nil {
		t.Fatalf("yaml.Unmarshal: %v", err)
	}
	stackRT, svcRTs, _ := resolveWebComposeServices(&cf, "")
	if stackRT != db.RuntimeHybrid {
		t.Fatalf("expected stack runtime hybrid, got %q", stackRT)
	}
	if svcRTs["gateway"] != db.RuntimeUnikernel || svcRTs["db"] != db.RuntimeDocker {
		t.Fatalf("unexpected service runtimes: %+v", svcRTs)
	}
}
