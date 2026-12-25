package api

import (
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
