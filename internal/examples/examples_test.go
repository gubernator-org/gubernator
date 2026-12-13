package examples

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gubernator-org/gubernator/internal/unikernel"
	"gopkg.in/yaml.v3"
)

func TestGetAllPOCExamples(t *testing.T) {
	exs := GetAllPOCExamples()
	if len(exs) == 0 {
		t.Fatalf("expected at least 1 POC example, got 0")
	}

	foundMap := make(map[string]bool)
	for _, ex := range exs {
		foundMap[ex.ID] = true
		if ex.Name == "" {
			t.Errorf("example '%s' has empty Name", ex.ID)
		}
		if ex.Description == "" {
			t.Errorf("example '%s' has empty Description", ex.ID)
		}
		if ex.ComposeRaw == "" {
			t.Errorf("example '%s' has empty ComposeRaw", ex.ID)
		}

		// Ensure ComposeRaw is valid YAML
		var parsed map[string]interface{}
		if err := yaml.Unmarshal([]byte(ex.ComposeRaw), &parsed); err != nil {
			t.Errorf("example '%s' has invalid YAML: %v", ex.ID, err)
		}
	}

	expectedIDs := []string{
		"hello-loadbalancer",
		"wordpress-mysql",
		"public-https",
		"sloth-slo",
		"n8n-workflow",
		"jaeger-tracing",
		"jupyter-datascience",
		"sre-observability",
		"scada-dnp3-fuxa",
		"unikernel-nginx-edge",
		"unikernel-redis-cache",
		"hybrid-gateway-postgres",
	}

	for _, id := range expectedIDs {
		if !foundMap[id] {
			t.Errorf("expected POC example with id '%s' not found", id)
		}
	}
}

func TestExportExamplesToDisk(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "gbnt-examples-test-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer func() { _ = os.RemoveAll(tempDir) }()

	if err := ExportExamplesToDisk(tempDir); err != nil {
		t.Fatalf("ExportExamplesToDisk failed: %v", err)
	}

	// Verify README.md exists
	readmePath := filepath.Join(tempDir, "README.md")
	if _, err := os.Stat(readmePath); os.IsNotExist(err) {
		t.Errorf("expected README.md in exported directory")
	}

	// Verify at least one yaml exists
	files, err := ListServerStackFiles(tempDir)
	if err != nil {
		t.Fatalf("ListServerStackFiles failed: %v", err)
	}
	if len(files) == 0 {
		t.Errorf("expected exported yaml files in temp dir, got 0")
	}
}

func TestReadServerStackFile(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "gbnt-server-test-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer func() { _ = os.RemoveAll(tempDir) }()

	yamlContent := `services:
  testapp:
    image: alpine:latest
    command: echo hello
    deploy:
      replicas: 1
      placement:
        constraints:
          - stack.name == test-stack
`
	filePath := filepath.Join(tempDir, "test.yml")
	if err := os.WriteFile(filePath, []byte(yamlContent), 0644); err != nil {
		t.Fatalf("failed to write test file: %v", err)
	}

	res, err := ReadServerStackFile(filePath)
	if err != nil {
		t.Fatalf("ReadServerStackFile failed: %v", err)
	}

	if res.InferredName != "test-stack" {
		t.Errorf("expected inferred name 'test-stack', got '%s'", res.InferredName)
	}
	if len(res.Services) != 1 || res.Services[0] != "testapp" {
		t.Errorf("expected service 'testapp', got %v", res.Services)
	}
}

func TestSaveServerStackFile(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "gbnt-server-save-test-*")
	if err != nil {
		t.Fatalf("failed to create temp dir: %v", err)
	}
	defer func() { _ = os.RemoveAll(tempDir) }()

	yamlContent := `services:
  web:
    image: nginx:alpine
    ports:
      - "127.0.0.1::80"
    deploy:
      placement:
        constraints:
          - stack.name == demo-saved
`
	saved, err := SaveServerStackFile("demo-saved", "my-compose.yml", tempDir, yamlContent)
	if err != nil {
		t.Fatalf("SaveServerStackFile failed: %v", err)
	}

	if saved.Filename != "my-compose.yml" {
		t.Errorf("expected filename 'my-compose.yml', got '%s'", saved.Filename)
	}
	if saved.InferredName != "demo-saved" {
		t.Errorf("expected inferred name 'demo-saved', got '%s'", saved.InferredName)
	}
	if saved.Services != 1 {
		t.Errorf("expected 1 service, got %d", saved.Services)
	}

	// Verify file exists on disk
	if _, err := os.Stat(saved.Path); err != nil {
		t.Errorf("saved file not found on disk: %v", err)
	}

	// Test invalid YAML rejection
	_, err = SaveServerStackFile("bad", "bad.yml", tempDir, "this is not: valid: yaml: [")
	if err == nil {
		t.Errorf("expected error on invalid YAML, got nil")
	}

	// Test empty content rejection
	_, err = SaveServerStackFile("empty", "empty.yml", tempDir, "   ")
	if err == nil {
		t.Errorf("expected error on empty content, got nil")
	}
}

func TestUnikernelAndHybridExamplesYAML(t *testing.T) {
	expected := map[string]string{
		"01-unikernel-nginx-edge.yml":       "unikernel",
		"02-unikernel-redis-cache.yml":      "unikernel",
		"03-unikernel-labels-helloworld.yml": "unikernel",
		"04-hybrid-gateway-postgres.yml":    "hybrid",
		"05-hybrid-edge-redis-api.yml":      "hybrid",
	}

	type testCompose struct {
		XGbntRuntime string `yaml:"x-gbnt-runtime"`
		Services     map[string]struct {
			Image   string            `yaml:"image"`
			Runtime string            `yaml:"runtime"`
			Labels  interface{}       `yaml:"labels"`
			Deploy  struct {
				Placement struct {
					Constraints []string `yaml:"constraints"`
				} `yaml:"placement"`
			} `yaml:"deploy"`
		} `yaml:"services"`
	}

	parseLabels := func(raw interface{}) map[string]string {
		out := map[string]string{}
		switch v := raw.(type) {
		case map[string]interface{}:
			for k, val := range v {
				out[k] = toString(val)
			}
		case []interface{}:
			for _, item := range v {
				s := toString(item)
				if idx := strings.Index(s, "="); idx > 0 {
					out[strings.TrimSpace(s[:idx])] = strings.TrimSpace(s[idx+1:])
				}
			}
		}
		return out
	}

	for filename, wantRuntime := range expected {
		path := filepath.Join("..", "..", "examples", "example-unikernels", filename)
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("failed to read %s: %v", path, err)
		}
		var doc testCompose
		if err := yaml.Unmarshal(data, &doc); err != nil {
			t.Fatalf("invalid YAML in %s: %v", filename, err)
		}
		if len(doc.Services) == 0 {
			t.Fatalf("%s has 0 services", filename)
		}
		var svcRuntimes []string
		for _, svc := range doc.Services {
			rt, _ := unikernel.ResolveServiceRuntime(
				doc.XGbntRuntime,
				svc.Runtime,
				"",
				svc.Image,
				parseLabels(svc.Labels),
				nil,
				svc.Deploy.Placement.Constraints,
				"",
				"",
				"",
			)
			svcRuntimes = append(svcRuntimes, rt)
		}
		got := unikernel.ComputeStackRuntime(svcRuntimes, doc.XGbntRuntime)
		if got != wantRuntime {
			t.Errorf("%s: ComputeStackRuntime=%q, want %q (services=%v)", filename, got, wantRuntime, svcRuntimes)
		}
	}
}

func toString(v interface{}) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}
