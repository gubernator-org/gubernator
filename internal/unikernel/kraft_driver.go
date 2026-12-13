package unikernel

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/gubernator-org/gubernator/internal/db"
)

// KraftDriver executes Unikraft unikernels via the `kraft` CLI (KraftKit)
// over QEMU/KVM (with automatic TCG fallback) or Firecracker.
type KraftDriver struct{}

// NewKraftDriver constructs a KraftDriver instance.
func NewKraftDriver() *KraftDriver {
	return &KraftDriver{}
}

func (k *KraftDriver) Name() string {
	return "kraft"
}

func (k *KraftDriver) SupportsPause() bool {
	return false
}

func (k *KraftDriver) PullImage(image string) error {
	if strings.TrimSpace(image) == "" {
		return fmt.Errorf("empty unikernel image")
	}
	kraftBin, err := exec.LookPath("kraft")
	if err != nil {
		return fmt.Errorf("kraft CLI not found on host; install Unikraft KraftKit or run Ansible unikernel role: %w", err)
	}
	cmd := exec.Command(kraftBin, "pkg", "pull", image)
	var out bytes.Buffer
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("kraft pkg pull %s failed: %s (%w)", image, strings.TrimSpace(out.String()), err)
	}
	return nil
}

// BuildRunArgs builds the `kraft run` CLI argument slice from InstanceConfig.
func (k *KraftDriver) BuildRunArgs(cfg InstanceConfig, instanceName string, caps NodeCapabilities) []string {
	plat := "qemu"
	arch := db.DetectArch()
	mem := "256M"
	vcpus := 1
	kvmMode := "auto"
	netMode := "bridge"
	rootfsType := "initrd"

	if cfg.Unikernel != nil {
		if cfg.Unikernel.Platform != "" {
			plat = cfg.Unikernel.Platform
		}
		if cfg.Unikernel.Arch != "" {
			arch = cfg.Unikernel.Arch
		}
		if cfg.Unikernel.Memory != "" {
			mem = cfg.Unikernel.Memory
		}
		if cfg.Unikernel.VCPUs > 0 {
			vcpus = cfg.Unikernel.VCPUs
		}
		if cfg.Unikernel.KVM != "" {
			kvmMode = cfg.Unikernel.KVM
		}
		if cfg.Unikernel.NetworkMode != "" {
			netMode = cfg.Unikernel.NetworkMode
		}
		if cfg.Unikernel.RootfsType != "" {
			rootfsType = cfg.Unikernel.RootfsType
		}
	}
	if cfg.MemoryLimit != "" && (cfg.Unikernel == nil || cfg.Unikernel.Memory == "") {
		mem = cfg.MemoryLimit
	}
	if cfg.CpuLimit != "" && (cfg.Unikernel == nil || cfg.Unikernel.VCPUs == 0) {
		if f, err := strconv.ParseFloat(strings.TrimSpace(cfg.CpuLimit), 64); err == nil && f >= 1.0 {
			vcpus = int(f + 0.5)
		}
	}

	// Normalize kraft arch naming
	kraftArch := arch
	switch strings.ToLower(arch) {
	case "amd64":
		kraftArch = "x86_64"
	case "aarch64":
		kraftArch = "arm64"
	}

	// Normalize kraft platform + KVM/TCG fallback
	kraftPlat := plat
	if strings.EqualFold(plat, "fc") {
		kraftPlat = "fc"
	} else if strings.EqualFold(plat, "qemu") {
		kraftPlat = "qemu"
	}

	args := []string{
		"run",
		"--detach",
		"--name", instanceName,
		"--plat", kraftPlat,
		"--arch", kraftArch,
		"--memory", mem,
		"--vcpus", strconv.Itoa(vcpus),
	}

	// Disable KVM explicitly if requested or if /dev/kvm is absent on QEMU
	if kraftPlat == "qemu" && (kvmMode == "false" || (kvmMode == "auto" && !caps.KVMAvailable)) {
		args = append(args, "--no-kvm")
	}

	if rootfsType != "" && rootfsType != "initrd" {
		args = append(args, "--rootfs-type", rootfsType)
	}

	if cfg.Unikernel != nil && cfg.Unikernel.Kernel != "" {
		args = append(args, "--kernel", cfg.Unikernel.Kernel)
	}
	if cfg.Unikernel != nil && cfg.Unikernel.Initrd != "" {
		args = append(args, "--initrd", cfg.Unikernel.Initrd)
	}

	if netMode != "" && netMode != "none" && caps.BridgeName != "" {
		if netMode == "bridge" {
			args = append(args, "--network", fmt.Sprintf("bridge:%s", caps.BridgeName))
		} else {
			args = append(args, "--network", netMode)
		}
	}

	for _, p := range cfg.Ports {
		if strings.TrimSpace(p) != "" {
			args = append(args, "-p", strings.TrimSpace(p))
		}
	}
	for _, e := range cfg.Env {
		if strings.TrimSpace(e) != "" {
			args = append(args, "-e", e)
		}
	}

	if cfg.Unikernel != nil && cfg.Unikernel.Kernel != "" {
		// Explicit kernel path provided
	} else {
		args = append(args, cfg.Image)
	}

	if cfg.Unikernel != nil && len(cfg.Unikernel.Args) > 0 {
		args = append(args, "--")
		args = append(args, cfg.Unikernel.Args...)
	} else if strings.TrimSpace(cfg.Command) != "" {
		args = append(args, "--")
		args = append(args, strings.Fields(cfg.Command)...)
	}

	return args
}

func (k *KraftDriver) StartInstance(cfg InstanceConfig) (string, string, error) {
	instanceName := InstanceName(cfg.TaskID)
	caps := DetectLocalCapabilities()

	kraftBin, err := exec.LookPath("kraft")
	if err != nil {
		return "", "", fmt.Errorf("kraft CLI not found on host; install Unikraft KraftKit to run unikernels: %w", err)
	}

	// Best-effort remove any stale instance with the same name
	_ = exec.Command(kraftBin, "rm", instanceName).Run()

	dir := instanceDir(instanceName)
	_ = os.MkdirAll(dir, 0755)
	logPath := filepath.Join(dir, "console.log")

	args := k.BuildRunArgs(cfg, instanceName, caps)
	cmd := exec.Command(kraftBin, args...)
	var outBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &outBuf

	if err := cmd.Run(); err != nil {
		errOut := strings.TrimSpace(outBuf.String())
		_ = os.WriteFile(logPath, []byte(errOut+"\n"), 0644)
		return "", "", fmt.Errorf("kraft run failed: %s (%w)", errOut, err)
	}

	// Capture initial logs if available
	if logsOut, lErr := exec.Command(kraftBin, "logs", instanceName).CombinedOutput(); lErr == nil && len(logsOut) > 0 {
		_ = os.WriteFile(logPath, logsOut, 0644)
	} else if outBuf.Len() > 0 {
		_ = os.WriteFile(logPath, outBuf.Bytes(), 0644)
	}

	ip := k.detectInstanceIP(kraftBin, instanceName)
	if ip == "" {
		ip = "127.0.0.1"
	}

	plat := "qemu"
	arch := db.DetectArch()
	mem := "256M"
	vcpus := 1
	rootfsType := "initrd"
	netMode := "bridge"
	if cfg.Unikernel != nil {
		if cfg.Unikernel.Platform != "" {
			plat = cfg.Unikernel.Platform
		}
		if cfg.Unikernel.Arch != "" {
			arch = cfg.Unikernel.Arch
		}
		if cfg.Unikernel.Memory != "" {
			mem = cfg.Unikernel.Memory
		}
		if cfg.Unikernel.VCPUs > 0 {
			vcpus = cfg.Unikernel.VCPUs
		}
		if cfg.Unikernel.RootfsType != "" {
			rootfsType = cfg.Unikernel.RootfsType
		}
		if cfg.Unikernel.NetworkMode != "" {
			netMode = cfg.Unikernel.NetworkMode
		}
	}

	details := InstanceDetails{
		Name:        instanceName,
		TaskID:      cfg.TaskID,
		Runtime:     db.RuntimeUnikernel,
		Driver:      k.Name(),
		Platform:    plat,
		Arch:        arch,
		Status:      "running",
		IPAddress:   ip,
		VCPUs:       vcpus,
		Memory:      mem,
		KVM:         caps.KVMAvailable && (cfg.Unikernel == nil || cfg.Unikernel.KVM != "false"),
		Image:       cfg.Image,
		Ports:       cfg.Ports,
		RootfsType:  rootfsType,
		NetworkMode: netMode,
		StartedAt:   time.Now().UTC(),
		Capabilities: InstanceCapabilities{
			Shell:   false,
			Pause:   false,
			Logs:    true,
			Inspect: true,
		},
	}
	_ = SaveInstanceMeta(details)

	slog.Info("unikernel instance started", "name", instanceName, "ip", ip, "plat", plat, "kvm", details.KVM)
	return instanceName, ip, nil
}

func (k *KraftDriver) detectInstanceIP(kraftBin, instanceName string) string {
	out, err := exec.Command(kraftBin, "ps", "-o", "json").Output()
	if err != nil || len(out) == 0 {
		return ""
	}
	var entries []map[string]interface{}
	if err := json.Unmarshal(out, &entries); err != nil {
		return ""
	}
	for _, entry := range entries {
		nameVal, _ := entry["name"].(string)
		if nameVal == instanceName {
			for _, key := range []string{"ip", "ip_address", "address"} {
				if ipVal, ok := entry[key].(string); ok && ipVal != "" {
					return strings.Split(ipVal, "/")[0]
				}
			}
		}
	}
	return ""
}

func (k *KraftDriver) StopInstance(name string) error {
	if meta, err := LoadInstanceMeta(name); err == nil {
		meta.Status = "stopped"
		_ = SaveInstanceMeta(*meta)
	}
	kraftBin, err := exec.LookPath("kraft")
	if err != nil {
		return fmt.Errorf("kraft CLI not found: %w", err)
	}
	out, err := exec.Command(kraftBin, "stop", name).CombinedOutput()
	if err != nil {
		return fmt.Errorf("kraft stop %s failed: %s (%w)", name, strings.TrimSpace(string(out)), err)
	}
	return nil
}

func (k *KraftDriver) RestartInstance(name string) error {
	meta, metaErr := LoadInstanceMeta(name)
	_ = k.StopInstance(name)
	kraftBin, err := exec.LookPath("kraft")
	if err != nil {
		return fmt.Errorf("kraft CLI not found: %w", err)
	}
	if out, err := exec.Command(kraftBin, "start", name).CombinedOutput(); err == nil {
		if metaErr == nil && meta != nil {
			meta.Status = "running"
			meta.StartedAt = time.Now().UTC()
			_ = SaveInstanceMeta(*meta)
		}
		return nil
	} else if metaErr == nil && meta != nil {
		cfg := InstanceConfig{
			TaskID:      meta.TaskID,
			Image:       meta.Image,
			Ports:       meta.Ports,
			MemoryLimit: meta.Memory,
			Unikernel: &db.UnikernelConfig{
				Driver:      meta.Driver,
				Platform:    meta.Platform,
				Arch:        meta.Arch,
				VCPUs:       meta.VCPUs,
				Memory:      meta.Memory,
				RootfsType:  meta.RootfsType,
				NetworkMode: meta.NetworkMode,
			},
		}
		_, _, startErr := k.StartInstance(cfg)
		return startErr
	} else {
		return fmt.Errorf("kraft start %s failed: %s (%w)", name, strings.TrimSpace(string(out)), err)
	}
}

func (k *KraftDriver) RemoveInstance(name string) error {
	if kraftBin, err := exec.LookPath("kraft"); err == nil {
		_ = exec.Command(kraftBin, "stop", name).Run()
		_ = exec.Command(kraftBin, "rm", name).Run()
	}
	_ = RemoveInstanceMeta(name)
	return nil
}

func (k *KraftDriver) InspectStatus(name string) (string, error) {
	if kraftBin, err := exec.LookPath("kraft"); err == nil {
		if out, err := exec.Command(kraftBin, "ps", "-o", "json").Output(); err == nil && len(out) > 0 {
			var entries []map[string]interface{}
			if json.Unmarshal(out, &entries) == nil {
				for _, entry := range entries {
					if n, _ := entry["name"].(string); n == name {
						if st, _ := entry["state"].(string); st != "" {
							return strings.ToLower(st), nil
						}
						if st, _ := entry["status"].(string); st != "" {
							return strings.ToLower(st), nil
						}
					}
				}
			}
		}
	}
	if meta, err := LoadInstanceMeta(name); err == nil && meta.Status != "" {
		return meta.Status, nil
	}
	return "dead", fmt.Errorf("unikernel instance %s not found", name)
}

func (k *KraftDriver) InspectJSON(name string) ([]byte, error) {
	details, err := LoadInstanceMeta(name)
	if err != nil {
		details = &InstanceDetails{
			Name:    name,
			Runtime: db.RuntimeUnikernel,
			Driver:  k.Name(),
			Status:  "unknown",
			Capabilities: InstanceCapabilities{
				Shell:   false,
				Pause:   false,
				Logs:    true,
				Inspect: true,
			},
		}
	}
	if liveStatus, sErr := k.InspectStatus(name); sErr == nil && liveStatus != "" {
		details.Status = liveStatus
	}
	return json.MarshalIndent(details, "", "  ")
}

func (k *KraftDriver) GetLogs(name string, tail int) (string, error) {
	if tail <= 0 {
		tail = 200
	}
	if kraftBin, err := exec.LookPath("kraft"); err == nil {
		if out, err := exec.Command(kraftBin, "logs", name).CombinedOutput(); err == nil && len(out) > 0 {
			return tailLines(string(out), tail), nil
		}
	}
	logPath := filepath.Join(instanceDir(name), "console.log")
	if data, err := os.ReadFile(logPath); err == nil {
		return tailLines(string(data), tail), nil
	}
	if meta, err := LoadInstanceMeta(name); err == nil {
		return fmt.Sprintf("[Unikernel Serial Console: %s]\nDriver: %s | Platform: %s | Arch: %s | Status: %s\nNo serial console output recorded yet.",
			name, meta.Driver, meta.Platform, meta.Arch, meta.Status), nil
	}
	return "", fmt.Errorf("no logs available for unikernel %s", name)
}

func (k *KraftDriver) ListManagedInstances() ([]string, error) {
	seen := make(map[string]bool)
	var result []string

	if entries, err := os.ReadDir(StateDir()); err == nil {
		for _, e := range entries {
			if e.IsDir() && IsUnikernelInstanceName(e.Name()) && !seen[e.Name()] {
				seen[e.Name()] = true
				result = append(result, e.Name())
			}
		}
	}

	if kraftBin, err := exec.LookPath("kraft"); err == nil {
		if out, err := exec.Command(kraftBin, "ps", "-o", "json").Output(); err == nil && len(out) > 0 {
			var psList []map[string]interface{}
			if json.Unmarshal(out, &psList) == nil {
				for _, item := range psList {
					if name, _ := item["name"].(string); IsUnikernelInstanceName(name) && !seen[name] {
						seen[name] = true
						result = append(result, name)
					}
				}
			}
		}
	}

	return result, nil
}

func tailLines(s string, maxLines int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) <= maxLines {
		return strings.Join(lines, "\n")
	}
	return strings.Join(lines[len(lines)-maxLines:], "\n")
}
