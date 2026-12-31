package autoscaler

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/gubernator-org/gubernator/internal/db"
)

func setupTestDB(t *testing.T) {
	t.Helper()
	testDB, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "autoscaler.db")), &gorm.Config{})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	if err := testDB.AutoMigrate(&db.Stack{}, &db.Service{}, &db.Task{}, &db.Node{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	orig := db.DB
	db.DB = testDB
	t.Cleanup(func() {
		db.DB = orig
		if sqlDB, err := testDB.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
}

// stubPrometheus replaces the Prometheus query and records what was asked.
func stubPrometheus(t *testing.T, val float64, ok bool) *[]string {
	t.Helper()
	var queries []string
	orig := queryPrometheusScalar
	queryPrometheusScalar = func(q string) (float64, bool) {
		queries = append(queries, q)
		return val, ok
	}
	t.Cleanup(func() { queryPrometheusScalar = orig })
	return &queries
}

// createService stores an autoscaled service (min 1, max 5, target 80) with running tasks.
// Tasks have no container name, so scaling down never reaches docker.
func createService(t *testing.T, desired int, extra ...string) db.Service {
	t.Helper()
	svc := db.Service{
		ID:              uuid.New().String(),
		Name:            "web",
		DesiredReplicas: desired,
		Constraints:     append([]string{LabelEnable + "=true"}, extra...),
	}
	if err := db.DB.Create(&svc).Error; err != nil {
		t.Fatalf("create service: %v", err)
	}
	for i := 0; i < desired; i++ {
		task := db.Task{ID: uuid.New().String(), ServiceID: svc.ID, NodeID: "node-1", Status: "running"}
		if err := db.DB.Create(&task).Error; err != nil {
			t.Fatalf("create task: %v", err)
		}
	}
	return svc
}

func desiredReplicas(t *testing.T, id string) int {
	t.Helper()
	var svc db.Service
	if err := db.DB.Where("id = ?", id).First(&svc).Error; err != nil {
		t.Fatalf("load service: %v", err)
	}
	return svc.DesiredReplicas
}

func TestEvaluateAndAutoscale_MetricSamples(t *testing.T) {
	cases := []struct {
		name   string
		metric string
		val    float64
		ok     bool
		want   int
	}{
		{"no cpu sample keeps replicas", "cpu", 0, false, 3},
		{"no gpu sample keeps replicas", "gpu", 0, false, 3},
		{"low sample scales down", "cpu", 5, true, 2},
		{"genuine zero sample scales down", "cpu", 0, true, 2},
		{"high sample scales up", "cpu", 95, true, 4},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setupTestDB(t)
			stubPrometheus(t, tc.val, tc.ok)
			svc := createService(t, 3, LabelMetric+"="+tc.metric)

			EvaluateAndAutoscale()

			if got := desiredReplicas(t, svc.ID); got != tc.want {
				t.Errorf("desired replicas = %d, want %d", got, tc.want)
			}
		})
	}
}

func TestEvaluateAndAutoscale_RaisesToMinWithoutSample(t *testing.T) {
	setupTestDB(t)
	stubPrometheus(t, 0, false)
	svc := createService(t, 1, LabelMin+"=3")

	EvaluateAndAutoscale()

	if got := desiredReplicas(t, svc.ID); got != 3 {
		t.Errorf("desired replicas = %d, want 3", got)
	}
}

func TestResolveCurrentMetric_CPUQueryScopedToServiceContainers(t *testing.T) {
	queries := stubPrometheus(t, 42, true)
	tasks := []db.Task{
		{ID: "aaaa", ContainerName: "shop.web_1"},
		{ID: "bbbb"},
	}

	val, ok := ResolveCurrentMetric(&db.Service{Name: "web"}, tasks, "cpu")
	if !ok || val != 42 {
		t.Fatalf("got (%v, %v), want (42, true)", val, ok)
	}
	if len(*queries) != 1 {
		t.Fatalf("expected one query, got %v", *queries)
	}
	want := `name=~"shop\\.web_1|gbnt-bbbb"`
	if !strings.Contains((*queries)[0], want) {
		t.Errorf("query %q does not contain %q", (*queries)[0], want)
	}
}
