package unikernel

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"github.com/gubernator-org/gubernator/internal/docker"
)

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

func remoteKraftPrefix() string {
	return "sudo env KRAFTKIT_NO_WARN_SUDO=1 KRAFTKIT_NO_CHECK_UPDATES=1 KRAFTKIT_NO_PROMPT=1 KRAFTKIT_COLLECT_ANONYMOUS_TELEMETRY=false " +
		"kraft --no-warn-sudo --no-check-updates --no-prompt --log-type basic " +
		"--runtime-dir /var/lib/gubernator/unikernels/runtime " +
		"--config-dir /var/lib/gubernator/unikernels/config " +
		"--manifests-dir /var/lib/gubernator/unikernels/manifests " +
		"--sources-dir /var/lib/gubernator/unikernels/sources"
}

// RemoteStartCommand builds a shell command to pull, boot, and verify a unikernel instance
// on a remote Centurion worker via SSH using KraftKit 0.13+ flags and shared root paths.
func RemoteStartCommand(cfg InstanceConfig, instanceName string) string {
	kraft := remoteKraftPrefix()
	stateDir := "/var/lib/gubernator/unikernels"
	instDir := fmt.Sprintf("%s/%s", stateDir, instanceName)
	logPath := fmt.Sprintf("%s/console.log", instDir)
	metaPath := fmt.Sprintf("%s/meta.json", instDir)

	plat := "qemu"
	explicitArch := ""
	mem := "256M"
	vcpus := 1
	kvmMode := "auto"
	netMode := "bridge"
	rootfsType := ""
	initrd := ""
	kernel := ""
	var cmdArgs []string

	if cfg.Unikernel != nil {
		if cfg.Unikernel.Platform != "" {
			plat = cfg.Unikernel.Platform
		}
		if cfg.Unikernel.Arch != "" {
			explicitArch = normalizeKraftArch(cfg.Unikernel.Arch)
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
			rootfsType = strings.ToLower(strings.TrimSpace(cfg.Unikernel.RootfsType))
		}
		initrd = cfg.Unikernel.Initrd
		kernel = cfg.Unikernel.Kernel
		cmdArgs = append(cmdArgs, cfg.Unikernel.Args...)
	}
	if cfg.MemoryLimit != "" && (cfg.Unikernel == nil || cfg.Unikernel.Memory == "") {
		mem = cfg.MemoryLimit
	}
	if len(cmdArgs) == 0 && strings.TrimSpace(cfg.Command) != "" {
		cmdArgs = docker.SplitCommand(cfg.Command)
	}

	kraftPlat := plat
	if strings.EqualFold(plat, "fc") {
		kraftPlat = "fc"
	} else if strings.EqualFold(plat, "qemu") {
		kraftPlat = "qemu"
	}

	var extraFlags []string
	if rootfsType == "cpio" || rootfsType == "erofs" {
		extraFlags = append(extraFlags, "--rootfs-type", shellQuote(rootfsType))
	}
	if initrd != "" {
		extraFlags = append(extraFlags, "--rootfs", shellQuote(initrd))
	}
	if netMode != "" && netMode != "none" && netMode != "bridge" {
		extraFlags = append(extraFlags, "--network", shellQuote(netMode))
	}
	for _, p := range cfg.Ports {
		if trimmed := strings.TrimSpace(p); trimmed != "" {
			extraFlags = append(extraFlags, "-p", shellQuote(trimmed))
		}
	}
	for _, e := range cfg.Env {
		if trimmed := strings.TrimSpace(e); trimmed != "" {
			extraFlags = append(extraFlags, "-e", shellQuote(trimmed))
		}
	}

	target := cfg.Image
	if kernel != "" {
		target = kernel
	}

	var quotedAppArgs []string
	for _, a := range cmdArgs {
		quotedAppArgs = append(quotedAppArgs, shellQuote(a))
	}
	appArgsSuffix := ""
	if len(quotedAppArgs) > 0 {
		appArgsSuffix = " -- " + strings.Join(quotedAppArgs, " ")
	}

	portsJSON, _ := json.Marshal(cfg.Ports)
	qInst := shellQuote(instanceName)
	qImage := shellQuote(cfg.Image)
	qTarget := shellQuote(target)
	qInstDir := shellQuote(instDir)
	qLogPath := shellQuote(logPath)
	qMetaPath := shellQuote(metaPath)

	var sb strings.Builder
	sb.WriteString("set -e; ")
	sb.WriteString(fmt.Sprintf("sudo mkdir -p %s %s %s %s %s; ",
		shellQuote(stateDir+"/runtime"),
		shellQuote(stateDir+"/config"),
		shellQuote(stateDir+"/manifests"),
		shellQuote(stateDir+"/sources"),
		qInstDir))
	sb.WriteString("HOST_ARCH=$(uname -m); if [ \"$HOST_ARCH\" = \"aarch64\" ] || [ \"$HOST_ARCH\" = \"arm64\" ]; then HOST_ARCH=arm64; else HOST_ARCH=x86_64; fi; ")

	if explicitArch != "" {
		sb.WriteString(fmt.Sprintf("TARGET_ARCH=%s; ", shellQuote(explicitArch)))
		if kernel == "" && cfg.Image != "" {
			sb.WriteString(fmt.Sprintf("%s pkg pull --plat %s --arch \"$TARGET_ARCH\" %s >/dev/null 2>&1 || %s pkg pull %s >/dev/null 2>&1 || true; ",
				kraft, shellQuote(kraftPlat), qImage, kraft, qImage))
		}
	} else {
		sb.WriteString("TARGET_ARCH=\"$HOST_ARCH\"; ")
		if kernel == "" && cfg.Image != "" {
			sb.WriteString(fmt.Sprintf(
				"if ! %s pkg pull --plat %s --arch \"$TARGET_ARCH\" %s >/dev/null 2>&1; then "+
					"if [ \"$TARGET_ARCH\" != \"x86_64\" ] && %s pkg pull --plat %s --arch x86_64 %s >/dev/null 2>&1; then "+
					"TARGET_ARCH=x86_64; "+
					"else %s pkg pull %s >/dev/null 2>&1 || true; fi; "+
					"fi; ",
				kraft, shellQuote(kraftPlat), qImage,
				kraft, shellQuote(kraftPlat), qImage,
				kraft, qImage))
		}
	}

	// Clean any previous stale instance
	sb.WriteString(fmt.Sprintf("%s stop %s >/dev/null 2>&1 || true; %s rm %s >/dev/null 2>&1 || true; ", kraft, qInst, kraft, qInst))

	// Acceleration / KVM detection
	if kraftPlat == "qemu" {
		if kvmMode == "false" {
			sb.WriteString("EXTRA_ACCEL='--disable-acceleration'; KVM_BOOL=false; ")
		} else {
			sb.WriteString("EXTRA_ACCEL=''; KVM_BOOL=true; if [ ! -w /dev/kvm ] || [ \"$TARGET_ARCH\" != \"$HOST_ARCH\" ]; then EXTRA_ACCEL='--disable-acceleration'; KVM_BOOL=false; fi; ")
		}
	} else {
		sb.WriteString("EXTRA_ACCEL=''; KVM_BOOL=false; ")
	}

	extraJoined := ""
	if len(extraFlags) > 0 {
		extraJoined = " " + strings.Join(extraFlags, " ")
	}

	sb.WriteString(fmt.Sprintf("%s run --detach --name %s --plat %s --arch \"$TARGET_ARCH\" --memory %s $EXTRA_ACCEL%s %s%s; ",
		kraft, qInst, shellQuote(kraftPlat), shellQuote(mem), extraJoined, qTarget, appArgsSuffix))

	// Wait briefly, capture console logs, verify microVM didn't exit immediately, and write meta.json
	sb.WriteString(fmt.Sprintf("sleep 2; %s logs %s > %s 2>&1 || true; ", kraft, qInst, qLogPath))
	sb.WriteString(fmt.Sprintf(
		"ST=$(%s ps -a -o json 2>/dev/null | tr -d '\\n' | sed -n 's/.*\"name\":\"'%s'\"[^}]*\"status\":\"\\([^\"]*\\)\".*/\\1/p'); ",
		kraft, instanceName))
	sb.WriteString(fmt.Sprintf(
		"if [ \"$ST\" = \"exited\" ] || [ \"$ST\" = \"dead\" ] || [ \"$ST\" = \"stopped\" ]; then echo \"unikernel exited immediately (status=$ST): $(tail -n 10 %s 2>/dev/null)\" >&2; exit 1; fi; ",
		qLogPath))

	safeArchVal := `'$TARGET_ARCH'`
	safeKVMVal := `'$KVM_BOOL'`
	metaTemplate := fmt.Sprintf(
		`{"name":%s,"task_id":%s,"runtime":"unikernel","driver":"kraft","platform":%s,"arch":"`+safeArchVal+`","status":"running","ip_address":"127.0.0.1","vcpus":%s,"memory":%s,"kvm":`+safeKVMVal+`,"image":%s,"ports":%s,"capabilities":{"shell":false,"pause":false,"logs":true,"inspect":true}}`,
		strings.ReplaceAll(shellQuoteJson(instanceName), "'", ""),
		strings.ReplaceAll(shellQuoteJson(cfg.TaskID), "'", ""),
		strings.ReplaceAll(shellQuoteJson(kraftPlat), "'", ""),
		strconv.Itoa(vcpus),
		strings.ReplaceAll(shellQuoteJson(mem), "'", ""),
		strings.ReplaceAll(shellQuoteJson(cfg.Image), "'", ""),
		strings.ReplaceAll(string(portsJSON), "'", ""),
	)
	sb.WriteString(fmt.Sprintf("printf '%%s\\n' '%s' | sudo tee %s >/dev/null", metaTemplate, qMetaPath))
	return sb.String()
}

func shellQuoteJson(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// RemoteStopCommand builds a shell command to stop and remove a unikernel instance on a worker.
func RemoteStopCommand(instanceName string) string {
	kraft := remoteKraftPrefix()
	qName := shellQuote(instanceName)
	qDir := shellQuote("/var/lib/gubernator/unikernels/" + instanceName)
	return fmt.Sprintf("%s stop %s >/dev/null 2>&1 || true; %s rm %s >/dev/null 2>&1 || true; sudo rm -rf %s", kraft, qName, kraft, qName, qDir)
}

// RemoteActionCommand builds a shell command to run stop/start/restart on a worker unikernel.
func RemoteActionCommand(instanceName, action string) string {
	kraft := remoteKraftPrefix()
	qName := shellQuote(instanceName)
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "stop":
		return fmt.Sprintf("%s stop %s", kraft, qName)
	case "start":
		return fmt.Sprintf("%s start %s", kraft, qName)
	case "restart":
		return fmt.Sprintf("(%s stop %s >/dev/null 2>&1 || true) && %s start %s", kraft, qName, kraft, qName)
	default:
		return fmt.Sprintf("echo %s >&2; exit 1", shellQuote("unsupported unikernel action: "+action))
	}
}

// RemoteLogsCommand builds a shell command to fetch serial console logs from a worker unikernel.
func RemoteLogsCommand(instanceName string, tail int) string {
	if tail <= 0 {
		tail = 200
	}
	kraft := remoteKraftPrefix()
	qName := shellQuote(instanceName)
	qLog := shellQuote(fmt.Sprintf("/var/lib/gubernator/unikernels/%s/console.log", instanceName))
	return fmt.Sprintf("(%s logs %s 2>/dev/null || sudo cat %s 2>/dev/null) | tail -n %d", kraft, qName, qLog, tail)
}

// RemoteLogsFollowCommand builds a shell command to stream live serial console logs
// from a remote worker unikernel (`kraft logs -f` with fallback to `tail -F`).
func RemoteLogsFollowCommand(instanceName string, tail int) string {
	if tail <= 0 {
		tail = 200
	}
	kraft := remoteKraftPrefix()
	qName := shellQuote(instanceName)
	qLog := shellQuote(fmt.Sprintf("/var/lib/gubernator/unikernels/%s/console.log", instanceName))
	return fmt.Sprintf("%s logs -f %s 2>/dev/null || sudo tail -n %d -F %s", kraft, qName, tail, qLog)
}

// RemoteInspectCommand builds a shell command to inspect a worker unikernel in JSON.
func RemoteInspectCommand(instanceName string) string {
	kraft := remoteKraftPrefix()
	qName := shellQuote(instanceName)
	qMeta := shellQuote(fmt.Sprintf("/var/lib/gubernator/unikernels/%s/meta.json", instanceName))
	return fmt.Sprintf("if [ -f %s ]; then sudo cat %s; else %s ps -a -o json | grep -F %s || echo '{\"name\":%s,\"runtime\":\"unikernel\"}'; fi",
		qMeta, qMeta, kraft, qName, shellQuoteJson(instanceName))
}
