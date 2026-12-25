package rollout

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/gubernator-org/gubernator/internal/db"
)

func TestFullExampleFromRollout(t *testing.T) {
	defs, err := parseComposeServicesForRollout(fullExample(t))
	if err != nil {
		t.Fatal(err)
	}
	d := defs["app"]
	checkFullExample(t, db.Service{
		Command: d.Command, CpuLimit: d.CpuLimit, MemoryLimit: d.MemoryLimit,
		CpuReservation: d.CpuReservation, MemoryReservation: d.MemoryReservation,
		DNS: d.DNS, DnsSearch: d.DnsSearch, Healthcheck: d.Healthcheck, Options: d.Options,
	})
}

func TestBundledComposeFilesParseInRollout(t *testing.T) {
	for path, raw := range bundledComposeFiles(t) {
		defs, err := parseComposeServicesForRollout(raw)
		if err != nil || len(defs) == 0 {
			t.Errorf("%s: %d services, %v", path, len(defs), err)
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
