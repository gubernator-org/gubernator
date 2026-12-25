package web

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/gubernator-org/gubernator/internal/db"
)

// saveFromDashboard runs the dashboard save handler and returns the stored service.
func saveFromDashboard(t *testing.T, composeRaw string) db.Service {
	t.Helper()
	if err := db.Init("file:" + t.Name() + "?mode=memory&cache=shared"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("USERPROFILE", t.TempDir())
	gin.SetMode(gin.TestMode)
	body, _ := json.Marshal(map[string]string{"name": "full", "compose": composeRaw})
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/api/stack/save", strings.NewReader(string(body)))
	saveStackHandler(c)
	if rec.Code != http.StatusOK {
		t.Fatalf("save: %d %s", rec.Code, rec.Body.String())
	}
	var svc db.Service
	if err := db.DB.First(&svc, "name = ?", "app").Error; err != nil {
		t.Fatal(err)
	}
	return svc
}

func TestFullExampleFromDashboard(t *testing.T) {
	svc := saveFromDashboard(t, fullExample(t))
	checkFullExample(t, svc)

	// Redeploying rewrites an existing record from the compose file.
	var file composeFile
	if err := parseWebCompose(fullExample(t), &file); err != nil {
		t.Fatal(err)
	}
	stale := db.Service{ID: "stale", StackID: svc.StackID, Name: "app", Image: "alpine:3.20"}
	if !serviceDefinitionChanged(stale, file.Services["app"]) {
		t.Fatal("a service without the settings must count as changed")
	}
	updateServiceRecord(&stale, file.Services["app"], 1, db.RuntimeDocker, nil)
	var stored db.Service
	db.DB.First(&stored, "id = ?", "stale")
	checkFullExample(t, stored)
}

func TestDashboardKeepsAcceptingUnusableValues(t *testing.T) {
	svc := saveFromDashboard(t, `services:
  app:
    image: alpine
    healthcheck: {test: "true", retries: many}
    dns: {a: b}
    cpus: ${CPUS}
    deploy:
      resources: none
`)
	if svc.Healthcheck != nil || len(svc.DNS) != 0 || svc.CpuLimit != "" || svc.Options != nil {
		t.Fatalf("service = %+v", svc)
	}
}

func TestBundledComposeFilesParseInDashboard(t *testing.T) {
	for path, raw := range bundledComposeFiles(t) {
		var file composeFile
		if err := parseWebCompose(raw, &file); err != nil || len(file.Services) == 0 {
			t.Errorf("%s: %d services, %v", path, len(file.Services), err)
		}
	}
}

// runSettings renders the fields of a service that decide how it runs.
func runSettings(t *testing.T, s db.Service) map[string]any {
	t.Helper()
	b, err := json.Marshal(map[string]any{
		"command": s.Command, "cpu_limit": s.CpuLimit, "memory_limit": s.MemoryLimit,
		"cpu_reservation": s.CpuReservation, "memory_reservation": s.MemoryReservation,
		"dns": s.DNS, "dns_search": s.DnsSearch, "healthcheck": s.Healthcheck, "options": s.Options,
	})
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func checkFullExample(t *testing.T, got db.Service) {
	t.Helper()
	raw, err := os.ReadFile("../compose/testdata/full.json")
	if err != nil {
		t.Fatal(err)
	}
	var want map[string]any
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	if settings := runSettings(t, got); !reflect.DeepEqual(settings, want) {
		t.Fatalf("got  %v\nwant %v", settings, want)
	}
}

func fullExample(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile("../compose/testdata/full.yml")
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

// bundledComposeFiles returns every compose file shipped with the project.
func bundledComposeFiles(t *testing.T) map[string]string {
	t.Helper()
	files := map[string]string{}
	for _, root := range []string{"../../examples", "../examples/data"} {
		err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || (!strings.HasSuffix(path, ".yml") && !strings.HasSuffix(path, ".yaml")) {
				return err
			}
			b, err := os.ReadFile(path)
			files[path] = string(b)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if len(files) < 50 {
		t.Fatalf("found only %d bundled compose files", len(files))
	}
	return files
}
