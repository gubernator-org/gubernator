package unikernel

import (
	"fmt"
	"strings"
)

func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

// RemoteStartCommand builds a shell command to pull and boot a unikernel instance
// on a remote Centurion worker via SSH.
func RemoteStartCommand(cfg InstanceConfig, instanceName string) string {
	driver := NewKraftDriver()
	// On remote worker, check /dev/kvm dynamically in shell; build args with KVM=true default and adjust if absent
	runArgs := driver.BuildRunArgs(cfg, instanceName, NodeCapabilities{
		KVMAvailable: true,
		BridgeName:   "gbnt-uk0",
	})

	var quotedArgs []string
	for _, a := range runArgs {
		quotedArgs = append(quotedArgs, shellQuote(a))
	}

	statePath := fmt.Sprintf("/var/lib/gubernator/unikernels/%s", instanceName)
	var sb strings.Builder
	sb.WriteString("sudo mkdir -p ")
	sb.WriteString(shellQuote(statePath))
	sb.WriteString(" && sudo kraft pkg pull ")
	sb.WriteString(shellQuote(cfg.Image))
	sb.WriteString(" >/dev/null 2>&1 || true; ")
	sb.WriteString("sudo kraft rm ")
	sb.WriteString(shellQuote(instanceName))
	sb.WriteString(" >/dev/null 2>&1 || true; ")
	sb.WriteString("EXTRA_KVM=''; if [ ! -w /dev/kvm ]; then EXTRA_KVM='--no-kvm'; fi; ")
	sb.WriteString("sudo kraft ")
	// Insert EXTRA_KVM right after "run"
	if len(quotedArgs) > 0 {
		sb.WriteString(quotedArgs[0])
		sb.WriteString(" $EXTRA_KVM ")
		sb.WriteString(strings.Join(quotedArgs[1:], " "))
	}
	return sb.String()
}

// RemoteStopCommand builds a shell command to stop and remove a unikernel instance on a worker.
func RemoteStopCommand(instanceName string) string {
	qName := shellQuote(instanceName)
	qDir := shellQuote("/var/lib/gubernator/unikernels/" + instanceName)
	return fmt.Sprintf("sudo kraft stop %s >/dev/null 2>&1 || true; sudo kraft rm %s >/dev/null 2>&1 || true; sudo rm -rf %s", qName, qName, qDir)
}

// RemoteActionCommand builds a shell command to run stop/start/restart on a worker unikernel.
func RemoteActionCommand(instanceName, action string) string {
	qName := shellQuote(instanceName)
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "stop":
		return fmt.Sprintf("sudo kraft stop %s", qName)
	case "start":
		return fmt.Sprintf("sudo kraft start %s", qName)
	case "restart":
		return fmt.Sprintf("(sudo kraft stop %s >/dev/null 2>&1 || true) && sudo kraft start %s", qName, qName)
	default:
		return fmt.Sprintf("echo %s >&2; exit 1", shellQuote("unsupported unikernel action: "+action))
	}
}

// RemoteLogsCommand builds a shell command to fetch serial console logs from a worker unikernel.
func RemoteLogsCommand(instanceName string, tail int) string {
	if tail <= 0 {
		tail = 200
	}
	qName := shellQuote(instanceName)
	qLog := shellQuote(fmt.Sprintf("/var/lib/gubernator/unikernels/%s/console.log", instanceName))
	return fmt.Sprintf("(sudo kraft logs %s 2>/dev/null || sudo cat %s 2>/dev/null) | tail -n %d", qName, qLog, tail)
}

// RemoteInspectCommand builds a shell command to inspect a worker unikernel in JSON.
func RemoteInspectCommand(instanceName string) string {
	qName := shellQuote(instanceName)
	qMeta := shellQuote(fmt.Sprintf("/var/lib/gubernator/unikernels/%s/meta.json", instanceName))
	return fmt.Sprintf("if [ -f %s ]; then sudo cat %s; else sudo kraft ps -o json | grep -F %s || echo '{\"name\":%s,\"runtime\":\"unikernel\"}'; fi",
		qMeta, qMeta, qName, shellQuote(instanceName))
}
