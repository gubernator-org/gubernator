package unikernel

import (
	"strconv"
	"strings"

	"github.com/gubernator-org/gubernator/internal/db"
	"github.com/gubernator-org/gubernator/internal/docker"
)

// NormalizeRuntime normalizes user/compose runtime aliases to one of the
// canonical Gubernator runtime constants: "docker", "unikernel", or "hybrid".
func NormalizeRuntime(raw string) string {
	val := strings.ToLower(strings.Trim(strings.TrimSpace(raw), "\"'"))
	switch val {
	case "unikernel", "unikernels", "unikraft", "kraft", "qemu", "firecracker", "fc", "urunc", "io.containerd.urunc.v2":
		return db.RuntimeUnikernel
	case "hybrid", "mixed":
		return db.RuntimeHybrid
	case "docker", "runc", "container", "containers", "":
		return db.RuntimeDocker
	default:
		return db.RuntimeDocker
	}
}

// ResolveServiceRuntime determines the effective runtime ("docker" or "unikernel")
// for a Compose service and extracts UnikernelConfig when applicable.
//
// Resolution priority:
//  1. Explicit service-level `runtime:` field (standard Compose Spec), `x-gbnt-runtime`, or `x-runtime`
//  2. Explicit service label / deploy label / constraint: `gbnt.runtime` or `gbnt.service.runtime`
//  3. Presence of any `gbnt.unikernel.*` label (automatic detection)
//  4. Unikraft OCI image registry prefix heuristic (`unikraft.org/`, `kraftkit.sh/`)
//  5. Stack-level runtime hint (`x-gbnt-runtime`, `x-runtime`, or API request runtime)
//  6. Default: `db.RuntimeDocker`
func ResolveServiceRuntime(
	stackRuntimeHint string,
	serviceRuntimeField string,
	serviceXRuntime string,
	image string,
	labels map[string]string,
	deployLabels map[string]string,
	constraints []string,
	cpuLimit string,
	memoryLimit string,
	command string,
) (string, *db.UnikernelConfig) {
	allKV := collectServiceKV(labels, deployLabels, constraints)

	var explicitRuntime string
	if strings.TrimSpace(serviceRuntimeField) != "" {
		explicitRuntime = NormalizeRuntime(serviceRuntimeField)
	} else if strings.TrimSpace(serviceXRuntime) != "" {
		explicitRuntime = NormalizeRuntime(serviceXRuntime)
	} else if v, ok := allKV["gbnt.runtime"]; ok && strings.TrimSpace(v) != "" {
		explicitRuntime = NormalizeRuntime(v)
	} else if v, ok := allKV["gbnt.service.runtime"]; ok && strings.TrimSpace(v) != "" {
		explicitRuntime = NormalizeRuntime(v)
	}

	resolved := ""
	if explicitRuntime != "" {
		resolved = explicitRuntime
	} else {
		hasUnikernelLabels := false
		for k := range allKV {
			if strings.HasPrefix(k, "gbnt.unikernel.") {
				hasUnikernelLabels = true
				break
			}
		}
		if hasUnikernelLabels {
			resolved = db.RuntimeUnikernel
		} else {
			imgLower := strings.ToLower(strings.TrimSpace(image))
			if strings.HasPrefix(imgLower, "unikraft.org/") || strings.HasPrefix(imgLower, "kraftkit.sh/") {
				resolved = db.RuntimeUnikernel
			} else if NormalizeRuntime(stackRuntimeHint) == db.RuntimeUnikernel {
				resolved = db.RuntimeUnikernel
			} else {
				resolved = db.RuntimeDocker
			}
		}
	}

	// Guard against "hybrid" being assigned to a single service
	if resolved != db.RuntimeUnikernel {
		return db.RuntimeDocker, nil
	}

	cfg := parseUnikernelConfig(allKV, cpuLimit, memoryLimit, command)
	return db.RuntimeUnikernel, cfg
}

// ComputeStackRuntime derives the stack-level runtime from its services' runtimes:
//   - "hybrid" if the stack mixes Docker and Unikernel services
//   - "unikernel" if all services are Unikernel (or 0 services with unikernel hint)
//   - "docker" otherwise
func ComputeStackRuntime(serviceRuntimes []string, stackHint string) string {
	hasDocker := false
	hasUnikernel := false
	for _, rt := range serviceRuntimes {
		switch NormalizeRuntime(rt) {
		case db.RuntimeUnikernel:
			hasUnikernel = true
		default:
			hasDocker = true
		}
	}

	if hasDocker && hasUnikernel {
		return db.RuntimeHybrid
	}
	if hasUnikernel {
		return db.RuntimeUnikernel
	}
	if !hasDocker && NormalizeRuntime(stackHint) == db.RuntimeUnikernel {
		return db.RuntimeUnikernel
	}
	return db.RuntimeDocker
}

func collectServiceKV(labels, deployLabels map[string]string, constraints []string) map[string]string {
	out := make(map[string]string)
	for _, c := range constraints {
		var k, v string
		if parts := strings.SplitN(c, "==", 2); len(parts) == 2 {
			k, v = parts[0], parts[1]
		} else if parts := strings.SplitN(c, "=", 2); len(parts) == 2 {
			k, v = parts[0], parts[1]
		} else {
			continue
		}
		k = strings.ToLower(strings.Trim(strings.TrimSpace(k), "\"'"))
		v = strings.Trim(strings.TrimSpace(v), "\"'")
		if k != "" {
			out[k] = v
		}
	}
	for k, v := range deployLabels {
		kl := strings.ToLower(strings.Trim(strings.TrimSpace(k), "\"'"))
		vt := strings.Trim(strings.TrimSpace(v), "\"'")
		if kl != "" {
			out[kl] = vt
		}
	}
	for k, v := range labels {
		kl := strings.ToLower(strings.Trim(strings.TrimSpace(k), "\"'"))
		vt := strings.Trim(strings.TrimSpace(v), "\"'")
		if kl != "" {
			out[kl] = vt
		}
	}
	return out
}

func parseUnikernelConfig(kv map[string]string, cpuLimit, memoryLimit, command string) *db.UnikernelConfig {
	cfg := &db.UnikernelConfig{
		Driver:      "kraft",
		Platform:    "qemu",
		KVM:         "auto",
		RootfsType:  "initrd",
		NetworkMode: "bridge",
		VCPUs:       1,
	}

	if v := kv["gbnt.unikernel.driver"]; v != "" {
		cfg.Driver = strings.ToLower(v)
	}
	if v := kv["gbnt.unikernel.plat"]; v != "" {
		cfg.Platform = strings.ToLower(v)
	} else if v := kv["gbnt.unikernel.platform"]; v != "" {
		cfg.Platform = strings.ToLower(v)
	}
	if v := kv["gbnt.unikernel.arch"]; v != "" {
		cfg.Arch = strings.ToLower(v)
	}
	if v := kv["gbnt.unikernel.vcpus"]; v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			cfg.VCPUs = n
		}
	} else if strings.TrimSpace(cpuLimit) != "" {
		if f, err := strconv.ParseFloat(strings.TrimSpace(cpuLimit), 64); err == nil && f >= 1.0 {
			cfg.VCPUs = int(f + 0.5)
		}
	}
	if v := kv["gbnt.unikernel.memory"]; v != "" {
		cfg.Memory = v
	} else if v := kv["gbnt.unikernel.mem"]; v != "" {
		cfg.Memory = v
	} else if strings.TrimSpace(memoryLimit) != "" {
		cfg.Memory = strings.TrimSpace(memoryLimit)
	} else {
		cfg.Memory = "256M"
	}
	if v := kv["gbnt.unikernel.kvm"]; v != "" {
		cfg.KVM = strings.ToLower(v)
	}
	if v := kv["gbnt.unikernel.kernel"]; v != "" {
		cfg.Kernel = v
	}
	if v := kv["gbnt.unikernel.initrd"]; v != "" {
		cfg.Initrd = v
	}
	if v := kv["gbnt.unikernel.rootfs"]; v != "" {
		cfg.RootfsType = strings.ToLower(v)
	} else if v := kv["gbnt.unikernel.rootfs_type"]; v != "" {
		cfg.RootfsType = strings.ToLower(v)
	}
	if v := kv["gbnt.unikernel.net"]; v != "" {
		cfg.NetworkMode = strings.ToLower(v)
	} else if v := kv["gbnt.unikernel.network"]; v != "" {
		cfg.NetworkMode = strings.ToLower(v)
	} else if v := kv["gbnt.unikernel.network_mode"]; v != "" {
		cfg.NetworkMode = strings.ToLower(v)
	}
	if v := kv["gbnt.unikernel.args"]; v != "" {
		cfg.Args = strings.Fields(v)
	} else if strings.TrimSpace(command) != "" {
		cfg.Args = docker.SplitCommand(command)
	}

	return cfg
}
