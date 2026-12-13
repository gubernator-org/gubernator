package unikernel

import (
	"testing"

	"github.com/gubernator-org/gubernator/internal/db"
)

func TestNormalizeRuntime(t *testing.T) {
	tests := []struct {
		in   string
		want string
	}{
		{"", db.RuntimeDocker},
		{"docker", db.RuntimeDocker},
		{"runc", db.RuntimeDocker},
		{"unikernel", db.RuntimeUnikernel},
		{"unikraft", db.RuntimeUnikernel},
		{"kraft", db.RuntimeUnikernel},
		{"qemu", db.RuntimeUnikernel},
		{"firecracker", db.RuntimeUnikernel},
		{"io.containerd.urunc.v2", db.RuntimeUnikernel},
		{"hybrid", db.RuntimeHybrid},
	}

	for _, tt := range tests {
		if got := NormalizeRuntime(tt.in); got != tt.want {
			t.Errorf("NormalizeRuntime(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}

func TestResolveServiceRuntime_StandardAndLabelsAndHybrid(t *testing.T) {
	// 1. Standard Compose runtime field
	rt, cfg := ResolveServiceRuntime("", "unikernel", "", "unikraft.org/nginx:1.25", map[string]string{
		"gbnt.unikernel.plat":   "qemu",
		"gbnt.unikernel.memory": "512M",
		"gbnt.unikernel.vcpus":  "2",
		"gbnt.unikernel.kvm":    "true",
		"gbnt.unikernel.rootfs": "9pfs",
	}, nil, nil, "", "", "")
	if rt != db.RuntimeUnikernel {
		t.Fatalf("expected unikernel, got %q", rt)
	}
	if cfg == nil || cfg.Platform != "qemu" || cfg.Memory != "512M" || cfg.VCPUs != 2 || cfg.KVM != "true" || cfg.RootfsType != "9pfs" {
		t.Fatalf("unexpected UnikernelConfig: %+v", cfg)
	}

	// 2. Auto-detect via gbnt.unikernel.* labels even without runtime field
	rt2, cfg2 := ResolveServiceRuntime("", "", "", "my-registry/custom-uk:latest", map[string]string{
		"gbnt.unikernel.arch": "arm64",
	}, nil, nil, "2", "128M", "/app --port 8080")
	if rt2 != db.RuntimeUnikernel || cfg2 == nil || cfg2.Arch != "arm64" || cfg2.Memory != "128M" || cfg2.VCPUs != 2 {
		t.Fatalf("expected auto-detected unikernel with arm64/128M/2vcpus, got rt=%q cfg=%+v", rt2, cfg2)
	}

	// 3. Stack-level x-gbnt-runtime: unikernel with per-service override to docker (Hybrid!)
	rtDockerOverride, cfgDocker := ResolveServiceRuntime("unikernel", "docker", "", "postgres:16-alpine", nil, nil, nil, "", "", "")
	if rtDockerOverride != db.RuntimeDocker || cfgDocker != nil {
		t.Fatalf("expected docker override with nil cfg, got rt=%q cfg=%+v", rtDockerOverride, cfgDocker)
	}

	// 4. Label gbnt.runtime=unikernel
	rtLabel, _ := ResolveServiceRuntime("", "", "", "alpine:latest", map[string]string{"gbnt.runtime": "unikernel"}, nil, nil, "", "", "")
	if rtLabel != db.RuntimeUnikernel {
		t.Fatalf("expected unikernel via gbnt.runtime label, got %q", rtLabel)
	}

	// 5. Image heuristic with explicit docker override
	rtImgOverride, _ := ResolveServiceRuntime("", "", "", "unikraft.org/test:latest", map[string]string{"gbnt.runtime": "docker"}, nil, nil, "", "", "")
	if rtImgOverride != db.RuntimeDocker {
		t.Fatalf("expected explicit docker override to beat image prefix, got %q", rtImgOverride)
	}
}

func TestComputeStackRuntime(t *testing.T) {
	if got := ComputeStackRuntime([]string{db.RuntimeDocker, db.RuntimeDocker}, ""); got != db.RuntimeDocker {
		t.Errorf("expected docker, got %q", got)
	}
	if got := ComputeStackRuntime([]string{db.RuntimeUnikernel}, ""); got != db.RuntimeUnikernel {
		t.Errorf("expected unikernel, got %q", got)
	}
	if got := ComputeStackRuntime([]string{db.RuntimeDocker, db.RuntimeUnikernel}, ""); got != db.RuntimeHybrid {
		t.Errorf("expected hybrid, got %q", got)
	}
	if got := ComputeStackRuntime(nil, "unikernel"); got != db.RuntimeUnikernel {
		t.Errorf("expected unikernel from hint on empty list, got %q", got)
	}
}

func TestPopulateRuntimeLabels(t *testing.T) {
	labels := map[string]string{}
	PopulateRuntimeLabels(labels, NodeCapabilities{
		DockerAvailable:    true,
		UnikernelAvailable: true,
		UnikernelDriver:    "kraft",
		KVMAvailable:       false,
	})
	if labels["gbnt.node.runtime.docker"] != "true" ||
		labels["gbnt.node.runtime.unikernel"] != "true" ||
		labels["gbnt.node.unikernel.driver"] != "kraft" ||
		labels["gbnt.node.unikernel.kvm"] != "false" {
		t.Fatalf("unexpected labels: %+v", labels)
	}
}
