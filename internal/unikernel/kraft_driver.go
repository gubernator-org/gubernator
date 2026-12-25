package unikernel

import (
	"bytes"
	"context"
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
	"github.com/gubernator-org/gubernator/internal/docker"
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

func kraftEnv() []string {
	return append(
		os.Environ(),
		"KRAFTKIT_NO_WARN_SUDO=1",
		"KRAFTKIT_NO_CHECK_UPDATES=1",
		"KRAFTKIT_NO_PROMPT=1",
		"KRAFTKIT_COLLECT_ANONYMOUS_TELEMETRY=false",
	)
}

func kraftDirs() (runtimeDir, configDir, manifestsDir, sourcesDir string) {
	base := StateDir()
	runtimeDir = filepath.Join(base, "runtime")
	configDir = filepath.Join(base, "config")
	manifestsDir = filepath.Join(base, "manifests")
	sourcesDir = filepath.Join(base, "sources")
	for _, d := range []string{runtimeDir, configDir, manifestsDir, sourcesDir} {
		_ = os.MkdirAll(d, 0755)
	}
	return runtimeDir, configDir, manifestsDir, sourcesDir
}

func kraftBaseArgs() []string {
	runtimeDir, configDir, manifestsDir, sourcesDir := kraftDirs()
	return []string{
		"--no-warn-sudo",
		"--no-check-updates",
		"--no-prompt",
		"--log-type", "basic",
		"--runtime-dir", runtimeDir,
		"--config-dir", configDir,
		"--manifests-dir", manifestsDir,
		"--sources-dir", sourcesDir,
	}
}

func kraftCmd(kraftBin string, args ...string) *exec.Cmd {
	fullArgs := append(kraftBaseArgs(), args...)
	cmd := exec.Command(kraftBin, fullArgs...)
	cmd.Env = kraftEnv()
	return cmd
}

func normalizeKraftArch(arch string) string {
	switch strings.ToLower(strings.TrimSpace(arch)) {
	case "amd64", "x86_64", "x64":
		return "x86_64"
	case "arm64", "aarch64":
		return "arm64"
	case "":
		return normalizeKraftArch(db.DetectArch())
	default:
		return strings.ToLower(strings.TrimSpace(arch))
	}
}

func extractJSONArray(raw []byte) []byte {
	idx := bytes.IndexByte(raw, '[')
	if idx < 0 {
		return nil
	}
	end := bytes.LastIndexByte(raw, ']')
	if end < idx {
		return nil
	}
	return raw[idx : end+1]
}

func (k *KraftDriver) PullImage(image string) error {
	if strings.TrimSpace(image) == "" {
		return fmt.Errorf("empty unikernel image")
	}
	kraftBin, err := exec.LookPath("kraft")
	if err != nil {
		return fmt.Errorf("kraft CLI not found on host; install Unikraft KraftKit or run Ansible unikernel role: %w", err)
	}

	hostArch := normalizeKraftArch(db.DetectArch())
	attempts := [][]string{
		{"pkg", "pull", "--plat", "qemu", "--arch", hostArch, image},
	}
	if hostArch != "x86_64" {
		attempts = append(attempts, []string{"pkg", "pull", "--plat", "qemu", "--arch", "x86_64", image})
	}
	attempts = append(attempts, []string{"pkg", "pull", image})

	var lastOut string
	var lastErr error
	for _, args := range attempts {
		cmd := kraftCmd(kraftBin, args...)
		var out bytes.Buffer
		cmd.Stdout = &out
		cmd.Stderr = &out
		if runErr := cmd.Run(); runErr == nil {
			return nil
		} else {
			lastErr = runErr
			lastOut = strings.TrimSpace(out.String())
		}
	}

	return fmt.Errorf("kraft pkg pull %s failed: %s (%w)", image, lastOut, lastErr)
}

func splitImageNameTag(image string) (string, string) {
	img := strings.TrimSpace(image)
	img = strings.TrimPrefix(img, "oci://")
	lastSlash := strings.LastIndex(img, "/")
	lastColon := strings.LastIndex(img, ":")
	if lastColon > lastSlash && lastColon > 0 {
		return img[:lastColon], img[lastColon+1:]
	}
	return img, "latest"
}

func resolveLocalPackageArch(kraftBin, image, preferredArch string) string {
	pref := normalizeKraftArch(preferredArch)
	out, err := kraftCmd(kraftBin, "pkg", "ls", "-o", "json").Output()
	if err != nil || len(out) == 0 {
		return pref
	}
	jsonBytes := extractJSONArray(out)
	if len(jsonBytes) == 0 {
		return pref
	}
	var entries []map[string]interface{}
	if err := json.Unmarshal(jsonBytes, &entries); err != nil {
		return pref
	}

	wantName, wantVer := splitImageNameTag(image)
	var arches []string
	for _, entry := range entries {
		name, _ := entry["name"].(string)
		ver, _ := entry["version"].(string)
		plat, _ := entry["plat"].(string)
		if !strings.EqualFold(name, wantName) {
			continue
		}
		if ver != "" && wantVer != "" && ver != wantVer {
			continue
		}
		parts := strings.Split(plat, "/")
		if len(parts) == 2 {
			arches = append(arches, normalizeKraftArch(parts[1]))
		}
	}

	if len(arches) == 0 {
		return pref
	}
	for _, a := range arches {
		if a == pref {
			return pref
		}
	}
	for _, a := range arches {
		if a == "x86_64" {
			return "x86_64"
		}
	}
	return arches[0]
}

// BuildRunArgs builds the `kraft run` CLI argument slice from InstanceConfig.
func (k *KraftDriver) BuildRunArgs(cfg InstanceConfig, instanceName string, caps NodeCapabilities) []string {
	plat := "qemu"
	hostKraftArch := normalizeKraftArch(db.DetectArch())
	arch := hostKraftArch
	mem := "256M"
	kvmMode := "auto"
	netMode := "bridge"
	rootfsType := ""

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
		if cfg.Unikernel.KVM != "" {
			kvmMode = cfg.Unikernel.KVM
		}
		if cfg.Unikernel.NetworkMode != "" {
			netMode = cfg.Unikernel.NetworkMode
		}
		if cfg.Unikernel.RootfsType != "" {
			rootfsType = strings.ToLower(strings.TrimSpace(cfg.Unikernel.RootfsType))
		}
	}
	if cfg.MemoryLimit != "" && (cfg.Unikernel == nil || cfg.Unikernel.Memory == "") {
		mem = cfg.MemoryLimit
	}

	kraftArch := normalizeKraftArch(arch)

	// Normalize kraft platform + acceleration fallback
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
	}

	// Disable KVM acceleration when unavailable, requested false, or emulating cross-arch
	if kraftPlat == "qemu" && (kvmMode == "false" || (kvmMode == "auto" && !caps.KVMAvailable) || kraftArch != hostKraftArch) {
		args = append(args, "--disable-acceleration")
	}

	// Only pass --rootfs-type for formats explicitly supported by KraftKit (cpio, erofs)
	if rootfsType == "cpio" || rootfsType == "erofs" {
		args = append(args, "--rootfs-type", rootfsType)
	}

	if cfg.Unikernel != nil && cfg.Unikernel.Initrd != "" {
		args = append(args, "--rootfs", cfg.Unikernel.Initrd)
	}

	// Attach custom KraftKit network only when explicitly non-bridge/non-none;
	// QEMU user-mode networking publishes -p host:guest automatically on 0.0.0.0.
	if netMode != "" && netMode != "none" && netMode != "bridge" {
		args = append(args, "--network", netMode)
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
		args = append(args, cfg.Unikernel.Kernel)
	} else {
		args = append(args, cfg.Image)
	}

	if cfg.Unikernel != nil && len(cfg.Unikernel.Args) > 0 {
		args = append(args, "--")
		args = append(args, cfg.Unikernel.Args...)
	} else if strings.TrimSpace(cfg.Command) != "" {
		args = append(args, "--")
		args = append(args, docker.SplitCommand(cfg.Command)...)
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

	// Ensure image is pulled locally before inspecting available architectures
	if cfg.Unikernel == nil || cfg.Unikernel.Kernel == "" {
		if cfg.Image != "" {
			_ = k.PullImage(cfg.Image)
		}
	}

	resolvedCfg := cfg
	if resolvedCfg.Unikernel == nil {
		resolvedCfg.Unikernel = &db.UnikernelConfig{}
	} else {
		ukCopy := *resolvedCfg.Unikernel
		resolvedCfg.Unikernel = &ukCopy
	}
	hostKraftArch := normalizeKraftArch(db.DetectArch())
	if resolvedCfg.Unikernel.Arch == "" && resolvedCfg.Image != "" {
		resolvedCfg.Unikernel.Arch = resolveLocalPackageArch(kraftBin, resolvedCfg.Image, hostKraftArch)
	} else if resolvedCfg.Unikernel.Arch != "" {
		resolvedCfg.Unikernel.Arch = normalizeKraftArch(resolvedCfg.Unikernel.Arch)
	}

	// Best-effort stop/remove any stale instance with the same name
	_ = kraftCmd(kraftBin, "stop", instanceName).Run()
	_ = kraftCmd(kraftBin, "rm", instanceName).Run()

	dir := instanceDir(instanceName)
	_ = os.MkdirAll(dir, 0755)
	logPath := filepath.Join(dir, "console.log")

	args := k.BuildRunArgs(resolvedCfg, instanceName, caps)
	cmd := kraftCmd(kraftBin, args...)
	var outBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &outBuf

	if err := cmd.Run(); err != nil {
		errOut := strings.TrimSpace(outBuf.String())
		_ = os.WriteFile(logPath, []byte(errOut+"\n"), 0644)
		return "", "", fmt.Errorf("kraft run failed: %s (%w)", errOut, err)
	}

	// Allow microVM serial console and QEMU process brief settle time before checking status & logs
	time.Sleep(1500 * time.Millisecond)

	var logsText string
	if logsOut, lErr := kraftCmd(kraftBin, "logs", instanceName).CombinedOutput(); lErr == nil && len(logsOut) > 0 {
		logsText = strings.TrimSpace(string(logsOut))
		_ = os.WriteFile(logPath, logsOut, 0644)
	} else if outBuf.Len() > 0 {
		logsText = strings.TrimSpace(outBuf.String())
		_ = os.WriteFile(logPath, outBuf.Bytes(), 0644)
	}

	liveStatus, _ := k.InspectStatus(instanceName)
	if liveStatus == "exited" || liveStatus == "dead" || liveStatus == "stopped" {
		errDetail := logsText
		if len(errDetail) > 400 {
			errDetail = errDetail[len(errDetail)-400:]
		}
		if errDetail == "" {
			errDetail = "check console logs"
		}
		return "", "", fmt.Errorf("unikernel exited immediately (status=%s): %s", liveStatus, errDetail)
	}

	ip := k.detectInstanceIP(kraftBin, instanceName)
	if ip == "" {
		ip = "127.0.0.1"
	}

	plat := "qemu"
	arch := hostKraftArch
	mem := "256M"
	vcpus := 1
	rootfsType := "initrd"
	netMode := "bridge"
	if resolvedCfg.Unikernel != nil {
		if resolvedCfg.Unikernel.Platform != "" {
			plat = resolvedCfg.Unikernel.Platform
		}
		if resolvedCfg.Unikernel.Arch != "" {
			arch = resolvedCfg.Unikernel.Arch
		}
		if resolvedCfg.Unikernel.Memory != "" {
			mem = resolvedCfg.Unikernel.Memory
		}
		if resolvedCfg.Unikernel.VCPUs > 0 {
			vcpus = resolvedCfg.Unikernel.VCPUs
		}
		if resolvedCfg.Unikernel.RootfsType != "" {
			rootfsType = resolvedCfg.Unikernel.RootfsType
		}
		if resolvedCfg.Unikernel.NetworkMode != "" {
			netMode = resolvedCfg.Unikernel.NetworkMode
		}
	}

	details := InstanceDetails{
		Name:        instanceName,
		TaskID:      resolvedCfg.TaskID,
		Runtime:     db.RuntimeUnikernel,
		Driver:      k.Name(),
		Platform:    plat,
		Arch:        arch,
		Status:      "running",
		IPAddress:   ip,
		VCPUs:       vcpus,
		Memory:      mem,
		KVM:         caps.KVMAvailable && arch == hostKraftArch && (resolvedCfg.Unikernel == nil || resolvedCfg.Unikernel.KVM != "false"),
		Image:       resolvedCfg.Image,
		Ports:       resolvedCfg.Ports,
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

	slog.Info("unikernel instance started", "name", instanceName, "ip", ip, "plat", plat, "arch", arch, "kvm", details.KVM)
	return instanceName, ip, nil
}

func (k *KraftDriver) detectInstanceIP(kraftBin, instanceName string) string {
	out, err := kraftCmd(kraftBin, "ps", "-a", "-o", "json").Output()
	if err != nil || len(out) == 0 {
		return ""
	}
	jsonBytes := extractJSONArray(out)
	if len(jsonBytes) == 0 {
		return ""
	}
	var entries []map[string]interface{}
	if err := json.Unmarshal(jsonBytes, &entries); err != nil {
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
	out, err := kraftCmd(kraftBin, "stop", name).CombinedOutput()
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
	if out, err := kraftCmd(kraftBin, "start", name).CombinedOutput(); err == nil {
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
		_ = kraftCmd(kraftBin, "stop", name).Run()
		_ = kraftCmd(kraftBin, "rm", name).Run()
	}
	_ = RemoveInstanceMeta(name)
	return nil
}

func (k *KraftDriver) InspectStatus(name string) (string, error) {
	if kraftBin, err := exec.LookPath("kraft"); err == nil {
		if out, err := kraftCmd(kraftBin, "ps", "-a", "-o", "json").Output(); err == nil && len(out) > 0 {
			if jsonBytes := extractJSONArray(out); len(jsonBytes) > 0 {
				var entries []map[string]interface{}
				if json.Unmarshal(jsonBytes, &entries) == nil {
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

// LogsFollowCommand returns an exec.Cmd configured to stream live serial console logs
// for a local unikernel instance (`kraft logs -f`, falling back to `tail -F` on console.log).
func (k *KraftDriver) LogsFollowCommand(ctx context.Context, name string, tail int) *exec.Cmd {
	if tail <= 0 {
		tail = 200
	}
	if kraftBin, err := exec.LookPath("kraft"); err == nil {
		fullArgs := append(kraftBaseArgs(), "logs", "-f", name)
		cmd := exec.CommandContext(ctx, kraftBin, fullArgs...)
		cmd.Env = kraftEnv()
		return cmd
	}
	logPath := filepath.Join(instanceDir(name), "console.log")
	return exec.CommandContext(ctx, "tail", "-n", strconv.Itoa(tail), "-F", logPath)
}

func (k *KraftDriver) GetLogs(name string, tail int) (string, error) {
	if tail <= 0 {
		tail = 200
	}
	if kraftBin, err := exec.LookPath("kraft"); err == nil {
		if out, err := kraftCmd(kraftBin, "logs", name).CombinedOutput(); err == nil && len(out) > 0 {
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
		if out, err := kraftCmd(kraftBin, "ps", "-a", "-o", "json").Output(); err == nil && len(out) > 0 {
			if jsonBytes := extractJSONArray(out); len(jsonBytes) > 0 {
				var psList []map[string]interface{}
				if json.Unmarshal(jsonBytes, &psList) == nil {
					for _, item := range psList {
						if name, _ := item["name"].(string); IsUnikernelInstanceName(name) && !seen[name] {
							seen[name] = true
							result = append(result, name)
						}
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
