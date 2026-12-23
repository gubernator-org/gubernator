package rollout

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"os/exec"
	"strings"
	"time"

	"github.com/gubernator-org/gubernator/internal/db"
	"github.com/gubernator-org/gubernator/internal/storage"
)

// ProbeHealthFn is a seam for testing healthchecks without real Docker containers.
var ProbeHealthFn = ProbeTaskHealth

// ProbeTaskHealth waits for task to reach "running" state and performs HTTP GET or TCP readiness checks.
func ProbeTaskHealth(ctx context.Context, task db.Task, svc db.Service, policy DeployPolicy) error {
	timeout := policy.HealthTimeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	interval := policy.HealthInterval
	if interval <= 0 {
		interval = 2 * time.Second
	}
	retries := policy.HealthRetries
	if retries <= 0 {
		retries = 5
	}

	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	// 1. Wait until task transitions from pending/pulling/starting -> running
	var current db.Task
	for {
		if err := db.DB.First(&current, "id = ?", task.ID).Error; err != nil {
			return fmt.Errorf("task %s disappeared during rollout: %w", task.ID[:min(8, len(task.ID))], err)
		}
		if current.Status == "running" {
			break
		}
		if current.Status == "dead" || current.Status == "stopped" {
			return fmt.Errorf("task %s failed to start (status=%s): %s", task.ID[:min(8, len(task.ID))], current.Status, current.Error)
		}
		select {
		case <-probeCtx.Done():
			return fmt.Errorf("timed out waiting for task %s to enter running state (last=%s)", task.ID[:min(8, len(task.ID))], current.Status)
		case <-time.After(500 * time.Millisecond):
		}
	}

	targetPort := resolveProbePort(svc)
	targetIP := current.ContainerIP
	if targetIP == "" || targetIP == "invalid" {
		targetIP = "127.0.0.1"
	}

	isRemoteWorker := current.NodeID != "" && current.NodeID != "node-local-manager" && !strings.Contains(strings.ToLower(current.NodeID), "manager")
	var workerIP string
	if isRemoteWorker {
		var node db.Node
		if err := db.DB.First(&node, "id = ? OR ip = ?", current.NodeID, current.NodeID).Error; err == nil && node.IP != "" && !storage.IsLocalHost(node.IP) {
			workerIP = node.IP
		} else {
			isRemoteWorker = false
		}
	}

	// 2. If the service declares a standard Docker Compose healthcheck:, honor Docker's native health state.
	if hasActiveComposeHealthcheck(svc.Healthcheck) {
		return waitForDockerHealthcheck(ctx, current, svc, policy, isRemoteWorker, workerIP)
	}

	healthURI := strings.TrimSpace(policy.HealthURI)
	if healthURI != "" && !strings.HasPrefix(healthURI, "/") {
		healthURI = "/" + healthURI
	}

	var lastErr error
	for attempt := 1; attempt <= retries; attempt++ {
		if isRemoteWorker {
			lastErr = probeRemote(workerIP, targetIP, targetPort, healthURI)
		} else {
			lastErr = probeLocal(targetIP, targetPort, healthURI)
		}
		if lastErr == nil {
			return nil
		}
		if attempt < retries {
			select {
			case <-probeCtx.Done():
				return fmt.Errorf("health probe timed out for %s (%s:%s%s): %w", svc.Name, targetIP, targetPort, healthURI, lastErr)
			case <-time.After(interval):
			}
		}
	}
	return fmt.Errorf("health probe failed after %d attempts for %s (%s:%s%s): %w", retries, svc.Name, targetIP, targetPort, healthURI, lastErr)
}

func resolveProbePort(svc db.Service) string {
	labels := ParseLabelsFromSlice(svc.Constraints)
	if p := strings.TrimSpace(labels["gbnt.caddy.port"]); p != "" {
		return p
	}
	if p := strings.TrimSpace(labels["ingress.port"]); p != "" {
		return p
	}
	if len(svc.Ports) > 0 {
		raw := strings.TrimSpace(svc.Ports[0])
		if idx := strings.Index(raw, "/"); idx != -1 {
			raw = raw[:idx]
		}
		parts := strings.Split(raw, ":")
		if last := strings.TrimSpace(parts[len(parts)-1]); last != "" {
			return last
		}
	}
	return "80"
}

func probeLocal(ip, port, uri string) error {
	addr := net.JoinHostPort(ip, port)
	if uri == "" {
		conn, err := net.DialTimeout("tcp", addr, 3*time.Second)
		if err != nil {
			return err
		}
		_ = conn.Close()
		return nil
	}
	client := &http.Client{Timeout: 4 * time.Second}
	resp, err := client.Get("http://" + addr + uri)
	if err != nil {
		return err
	}
	_ = resp.Body.Close()
	if resp.StatusCode >= 200 && resp.StatusCode < 400 {
		return nil
	}
	return fmt.Errorf("HTTP %d", resp.StatusCode)
}

func probeRemote(workerIP, containerIP, port, uri string) error {
	var script string
	if uri == "" {
		script = fmt.Sprintf("nc -z -w 3 '%s' '%s' 2>/dev/null || timeout 3 bash -c 'cat < /dev/null > /dev/tcp/%s/%s' 2>/dev/null", containerIP, port, containerIP, port)
	} else {
		url := fmt.Sprintf("http://%s:%s%s", containerIP, port, uri)
		script = fmt.Sprintf("curl -fsS -m 4 -o /dev/null '%s' 2>/dev/null || wget -q -T 4 -O /dev/null '%s' 2>/dev/null", url, url)
	}
	_, err := storage.ExecuteRemoteScript(workerIP, script)
	return err
}

func hasActiveComposeHealthcheck(hc *db.HealthcheckConfig) bool {
	if hc == nil || hc.Disable || len(hc.Test) == 0 {
		return false
	}
	return !strings.EqualFold(strings.TrimSpace(hc.Test[0]), "NONE")
}

func computeHealthcheckTimeout(hc *db.HealthcheckConfig, policy DeployPolicy) time.Duration {
	timeout := policy.HealthTimeout
	if timeout < 30*time.Second {
		timeout = 30 * time.Second
	}
	var startPeriod, interval time.Duration
	if hc.StartPeriod != "" {
		if d, err := time.ParseDuration(hc.StartPeriod); err == nil && d > 0 {
			startPeriod = d
		}
	}
	if hc.Interval != "" {
		if d, err := time.ParseDuration(hc.Interval); err == nil && d > 0 {
			interval = d
		}
	}
	if interval == 0 {
		interval = 5 * time.Second
	}
	retries := hc.Retries
	if retries <= 0 {
		retries = 3
	}
	needed := startPeriod + time.Duration(retries)*interval + 10*time.Second
	if needed > timeout {
		timeout = needed
	}
	if timeout > 180*time.Second {
		timeout = 180 * time.Second
	}
	return timeout
}

func waitForDockerHealthcheck(ctx context.Context, task db.Task, svc db.Service, policy DeployPolicy, isRemote bool, workerIP string) error {
	cName := task.ContainerName
	if cName == "" {
		cName = "gbnt-" + task.ID
	}
	timeout := computeHealthcheckTimeout(svc.Healthcheck, policy)
	pollInterval := policy.HealthInterval
	if pollInterval <= 0 {
		pollInterval = 2 * time.Second
	}
	probeCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var lastStatus string
	for {
		status, detail := inspectDockerHealthStatus(cName, isRemote, workerIP)
		lastStatus = status
		switch status {
		case "healthy":
			return nil
		case "unhealthy":
			if detail != "" {
				return fmt.Errorf("docker healthcheck unhealthy for %s (%s): %s", svc.Name, cName, detail)
			}
			return fmt.Errorf("docker healthcheck unhealthy for %s (%s)", svc.Name, cName)
		}
		select {
		case <-probeCtx.Done():
			return fmt.Errorf("docker healthcheck timed out after %s for %s (%s, last=%q)", timeout, svc.Name, cName, lastStatus)
		case <-time.After(pollInterval):
		}
	}
}

func inspectDockerHealthStatus(containerName string, isRemote bool, workerIP string) (status string, detail string) {
	escaped := strings.ReplaceAll(containerName, "'", "'\\''")
	fmtStatus := "{{if .State.Health}}{{.State.Health.Status}}{{end}}"
	var out string
	if isRemote && workerIP != "" {
		script := fmt.Sprintf("sudo docker inspect --format '%s' '%s' 2>/dev/null || true", fmtStatus, escaped)
		if res, err := storage.ExecuteRemoteScript(workerIP, script); err == nil {
			out = lastCleanLine(res)
		}
	} else {
		if b, err := exec.Command("docker", "inspect", "--format", fmtStatus, containerName).Output(); err == nil {
			out = strings.TrimSpace(string(b))
		}
	}
	status = strings.ToLower(strings.TrimSpace(out))
	if status == "unhealthy" {
		logFmt := "{{if and .State.Health .State.Health.Log}}{{range .State.Health.Log}}{{.Output}}{{end}}{{end}}"
		if isRemote && workerIP != "" {
			script := fmt.Sprintf("sudo docker inspect --format '%s' '%s' 2>/dev/null | tail -c 300 || true", logFmt, escaped)
			if res, err := storage.ExecuteRemoteScript(workerIP, script); err == nil {
				detail = strings.TrimSpace(lastCleanLine(res))
			}
		} else {
			if b, err := exec.Command("docker", "inspect", "--format", logFmt, containerName).Output(); err == nil {
				s := strings.TrimSpace(string(b))
				if len(s) > 300 {
					s = s[len(s)-300:]
				}
				detail = s
			}
		}
	}
	return status, detail
}

func lastCleanLine(s string) string {
	lines := strings.Split(s, "\n")
	last := ""
	for _, l := range lines {
		t := strings.TrimSpace(l)
		if t == "" || strings.HasPrefix(t, "Warning: Permanently added ") {
			continue
		}
		last = t
	}
	return last
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}
