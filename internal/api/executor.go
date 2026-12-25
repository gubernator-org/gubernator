package api

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/gubernator-org/gubernator/internal/aqueducts"
	"github.com/gubernator-org/gubernator/internal/db"
	"github.com/gubernator-org/gubernator/internal/docker"
	"github.com/gubernator-org/gubernator/internal/examples"
	"github.com/gubernator-org/gubernator/internal/rollout"
	"github.com/gubernator-org/gubernator/internal/secrets"
	"github.com/gubernator-org/gubernator/internal/unikernel"
)

const localManagerNodeID = "node-local-manager"

// startLocalExecutor polls for pending tasks on the local node and remote workers, executing them reliably.
// Exits cleanly when ctx is cancelled.
func startLocalExecutor(ctx context.Context) {
	fmt.Println("[Executor] Cluster task executor started. Watching for pending tasks across nodes...")

	for {
		select {
		case <-ctx.Done():
			fmt.Println("[Executor] Shutting down.")
			return
		case <-time.After(3 * time.Second):
		}

		var pendingTasks []db.Task
		if err := db.DB.Where("status = ?", "pending").Find(&pendingTasks).Error; err != nil {
			continue
		}

		for _, task := range pendingTasks {
			if task.NodeID == "none" || task.NodeID == "" {
				continue
			}

			var svc db.Service
			if err := db.DB.First(&svc, "id = ?", task.ServiceID).Error; err != nil {
				fmt.Printf("[Executor] Task %s: service not found, skipping.\n", task.ID[:8])
				db.DB.Model(&db.Task{}).Where("id = ?", task.ID).Updates(map[string]interface{}{"status": "dead", "error": "service not found"})
				continue
			}

			if isSystemStack(svc.StackID) || strings.HasPrefix(task.ID, "sre-") || strings.HasPrefix(task.ID, "core-") {
				continue
			}

			// Honor incoming rollout service spec override before the DB switch commits.
			if ov, ok := rollout.GetTaskServiceOverride(task.ID); ok && ov != nil {
				svc = *ov
			}

			var targetNode db.Node
			isLocal := task.NodeID == localManagerNodeID || task.NodeID == "" || strings.Contains(strings.ToLower(task.NodeID), "manager")
			if !isLocal {
				if err := db.DB.Where("id = ? OR ip = ?", task.NodeID, task.NodeID).First(&targetNode).Error; err == nil {
					if strings.ToLower(targetNode.Role) == "manager" || targetNode.IP == "127.0.0.1" {
						isLocal = true
					}
				}
			}

			if isLocal {
				// Local Manager Execution
				db.DB.Model(&db.Task{}).Where("id = ?", task.ID).Updates(map[string]interface{}{
					"status": "pulling",
					"error":  fmt.Sprintf("Downloading image %s...", svc.Image),
				})
				go executeTask(task, svc)
			} else {
				// Remote Worker Node Execution
				if targetNode.IP == "" {
					_ = db.DB.Where("id = ? OR ip = ?", task.NodeID, task.NodeID).First(&targetNode)
				}
				if targetNode.IP != "" && targetNode.IP != "127.0.0.1" {
					db.DB.Model(&db.Task{}).Where("id = ?", task.ID).Updates(map[string]interface{}{
						"status": "pulling",
						"error":  fmt.Sprintf("Worker node %s (%s): pulling image %s...", targetNode.ID, targetNode.IP, svc.Image),
					})
					go executeRemoteWorkerTask(task, svc, targetNode)
				}
			}
		}
	}
}

// runSSHCommand is a seam so tests can capture worker commands without SSH.
var runSSHCommand = (*exec.Cmd).Run

// executeRemoteWorkerTask connects via SSH to the Centurion worker and starts the container or unikernel.
func executeRemoteWorkerTask(task db.Task, svc db.Service, node db.Node) {
	isUnikernel := svc.Runtime == db.RuntimeUnikernel || task.Runtime == db.RuntimeUnikernel
	if isUnikernel {
		executeRemoteWorkerUnikernelTask(task, svc, node)
		return
	}
	containerName := "gbnt-" + task.ID
	slog.Info("proactively dispatching container to worker via SSH", "task_id", task.ID[:8], "node", node.ID, "ip", node.IP, "image", svc.Image)

	sshArgs := []string{"-o", "UserKnownHostsFile=/dev/null", "-o", "StrictHostKeyChecking=no", "-o", "ConnectTimeout=10"}
	keyCandidates := []string{
		"/root/.ssh/id_ed25519", "/root/.ssh/id_rsa",
		"/data/id_ed25519", "/data/id_rsa",
		"/data/ssh/id_ed25519", "/data/ssh/id_rsa",
	}
	for _, k := range keyCandidates {
		if _, err := os.Stat(k); err == nil {
			sshArgs = append(sshArgs, "-i", k)
			break
		}
	}

	// 1. Pull image on remote worker and discover worker gbnt-coredns IP on gbnt-net
	pullCmd := fmt.Sprintf("sudo docker network create gbnt-net 2>/dev/null || true; sudo docker pull '%s'", strings.ReplaceAll(svc.Image, "'", "'\\''"))
	pullSSHArgs := append(append([]string{}, sshArgs...), fmt.Sprintf("ubuntu@%s", node.IP), pullCmd)
	_ = runSSHCommand(exec.Command("ssh", pullSSHArgs...))

	dnsDiscoverCmd := "sudo docker inspect -f '{{with index .NetworkSettings.Networks \"gbnt-net\"}}{{.IPAddress}}{{end}}' gbnt-coredns 2>/dev/null || true"
	dnsSSHArgs := append(append([]string{}, sshArgs...), fmt.Sprintf("ubuntu@%s", node.IP), dnsDiscoverCmd)
	var dnsOut bytes.Buffer
	dnsCmd := exec.Command("ssh", dnsSSHArgs...)
	dnsCmd.Stdout = &dnsOut
	_ = runSSHCommand(dnsCmd)
	workerCoreDNSIP := strings.TrimSpace(dnsOut.String())

	db.DB.Model(&db.Task{}).Where("id = ?", task.ID).Updates(map[string]interface{}{
		"status": "starting",
		"error":  fmt.Sprintf("Worker node %s: starting container...", node.ID),
	})

	// 2. Build docker run arguments with safe single quoting directly on gbnt-net with network aliases
	var dockerArgs []string
	dockerArgs = append(dockerArgs, "sudo", "docker", "run", "-d", "--restart", "unless-stopped", "--network", "'gbnt-net'", "--name", fmt.Sprintf("'%s'", containerName), "-l", fmt.Sprintf("'gbnt.task.id=%s'", task.ID))
	if task.Revision > 0 {
		dockerArgs = append(dockerArgs, "-l", fmt.Sprintf("'gbnt.stack.revision=%d'", task.Revision))
	}
	if task.Slot != "" {
		dockerArgs = append(dockerArgs, "-l", fmt.Sprintf("'gbnt.stack.slot=%s'", task.Slot))
	}

	isolateDNS := task.TrafficState == db.TrafficVerifying || task.TrafficState == db.TrafficPreview
	cleanSvcAlias := aqueducts.SanitizeDNSLabel(svc.Name)
	var cleanStackAlias string
	var stack db.Stack
	if err := db.DB.First(&stack, "id = ?", svc.StackID).Error; err == nil {
		cleanStackAlias = aqueducts.SanitizeDNSLabel(stack.Name)
	}
	if cleanSvcAlias != "" {
		if isolateDNS && task.Slot != "" {
			scoped := fmt.Sprintf("%s-%s", cleanSvcAlias, task.Slot)
			dockerArgs = append(dockerArgs,
				"--network-alias", fmt.Sprintf("'%s'", scoped),
				"--network-alias", fmt.Sprintf("'%s.gbnt'", scoped),
				"--network-alias", fmt.Sprintf("'%s.gbnt.local'", scoped),
			)
			if cleanStackAlias != "" {
				dockerArgs = append(dockerArgs,
					"--network-alias", fmt.Sprintf("'%s.%s'", scoped, cleanStackAlias),
					"--network-alias", fmt.Sprintf("'%s.%s.gbnt.local'", scoped, cleanStackAlias),
				)
			}
		} else {
			dockerArgs = append(dockerArgs,
				"--network-alias", fmt.Sprintf("'%s'", cleanSvcAlias),
				"--network-alias", fmt.Sprintf("'%s.gbnt'", cleanSvcAlias),
				"--network-alias", fmt.Sprintf("'%s.gbnt.local'", cleanSvcAlias),
			)
			if cleanStackAlias != "" {
				dockerArgs = append(dockerArgs,
					"--network-alias", fmt.Sprintf("'%s.%s'", cleanSvcAlias, cleanStackAlias),
					"--network-alias", fmt.Sprintf("'%s.%s.gbnt'", cleanSvcAlias, cleanStackAlias),
					"--network-alias", fmt.Sprintf("'%s.%s.gbnt.local'", cleanSvcAlias, cleanStackAlias),
				)
			}
		}
	}

	if svc.CpuLimit != "" {
		dockerArgs = append(dockerArgs, "--cpus", fmt.Sprintf("'%s'", strings.ReplaceAll(svc.CpuLimit, "'", "'\\''")))
	}
	if svc.MemoryLimit != "" {
		dockerArgs = append(dockerArgs, "--memory", fmt.Sprintf("'%s'", strings.ReplaceAll(svc.MemoryLimit, "'", "'\\''")))
	}
	if svc.MemoryReservation != "" {
		dockerArgs = append(dockerArgs, "--memory-reservation", fmt.Sprintf("'%s'", strings.ReplaceAll(svc.MemoryReservation, "'", "'\\''")))
	}

	for _, p := range svc.Ports {
		dockerArgs = append(dockerArgs, "-p", fmt.Sprintf("'%s'", strings.ReplaceAll(p, "'", "'\\''")))
	}
	resolvedRemoteEnv, injectedRemoteSecrets, secErr := secrets.ResolveContainerEnv(svc.Env, svc.Constraints, stack.Name)
	if secErr != nil {
		slog.Error("praetorian guard: secret resolution failed for remote task", "task_id", task.ID[:8], "service", svc.Name, "err", secErr)
		db.DB.Model(&db.Task{}).Where("id = ?", task.ID).Updates(map[string]interface{}{
			"status": "failed",
			"error":  secErr.Error(),
		})
		return
	}
	if len(injectedRemoteSecrets) > 0 {
		slog.Info("praetorian guard: injected secrets into remote task", "task_id", task.ID[:8], "service", svc.Name, "secrets", injectedRemoteSecrets)
	}
	for _, e := range resolvedRemoteEnv {
		dockerArgs = append(dockerArgs, "-e", fmt.Sprintf("'%s'", strings.ReplaceAll(e, "'", "'\\''")))
	}

	hasEnv := func(prefix string) bool {
		for _, e := range resolvedRemoteEnv {
			if strings.HasPrefix(e, prefix+"=") {
				return true
			}
		}
		return false
	}
	if !hasEnv("GBNT_NODE_ID") && node.ID != "" {
		dockerArgs = append(dockerArgs, "-e", fmt.Sprintf("'GBNT_NODE_ID=%s'", node.ID))
	}
	if !hasEnv("GBNT_NODE_IP") && node.IP != "" {
		dockerArgs = append(dockerArgs, "-e", fmt.Sprintf("'GBNT_NODE_IP=%s'", node.IP))
	}
	if !hasEnv("GBNT_NODE_ROLE") && node.Role != "" {
		dockerArgs = append(dockerArgs, "-e", fmt.Sprintf("'GBNT_NODE_ROLE=%s'", node.Role))
	}
	if !hasEnv("GBNT_TASK_ID") && task.ID != "" {
		dockerArgs = append(dockerArgs, "-e", fmt.Sprintf("'GBNT_TASK_ID=%s'", task.ID))
	}
	if !hasEnv("GBNT_SERVICE_NAME") && svc.Name != "" {
		dockerArgs = append(dockerArgs, "-e", fmt.Sprintf("'GBNT_SERVICE_NAME=%s'", svc.Name))
	}
	// DNS Resolver configuration: use worker's gbnt-coredns container IP on gbnt-net (where port 53 is open)
	// + 8.8.8.8 fallback, avoiding closed host port 53 when systemd-resolved is active.
	if len(svc.DNS) > 0 {
		for _, d := range svc.DNS {
			dClean := strings.TrimSpace(d)
			if dClean != "" {
				dockerArgs = append(dockerArgs, "--dns", fmt.Sprintf("'%s'", strings.ReplaceAll(dClean, "'", "'\\''")))
			}
		}
	} else {
		if workerCoreDNSIP != "" {
			dockerArgs = append(dockerArgs, "--dns", fmt.Sprintf("'%s'", workerCoreDNSIP))
		}
		dockerArgs = append(dockerArgs, "--dns", "'8.8.8.8'")
	}

	if len(svc.DnsSearch) > 0 {
		for _, s := range svc.DnsSearch {
			sClean := strings.TrimSpace(s)
			if sClean != "" {
				dockerArgs = append(dockerArgs, "--dns-search", fmt.Sprintf("'%s'", strings.ReplaceAll(sClean, "'", "'\\''")))
			}
		}
	} else {
		dockerArgs = append(dockerArgs, "--dns-search", "'gbnt.local'")
	}

	volOverrides := rollout.GetTaskVolumeOverrides(task.ID)
	resolvedVolumes := make([]string, 0, len(svc.Volumes))
	for _, v := range svc.Volumes {
		if len(volOverrides) > 0 {
			parts := strings.Split(v, ":")
			if len(parts) > 0 && strings.HasPrefix(parts[0], "/") {
				if ov, ok := volOverrides[filepath.Clean(parts[0])]; ok && ov != "" {
					parts[0] = ov
					v = strings.Join(parts, ":")
				}
			}
		}
		resolvedVolumes = append(resolvedVolumes, v)
		dockerArgs = append(dockerArgs, "-v", fmt.Sprintf("'%s'", strings.ReplaceAll(v, "'", "'\\''")))
	}
	for _, hcArg := range docker.HealthcheckArgs(svc.Healthcheck) {
		dockerArgs = append(dockerArgs, fmt.Sprintf("'%s'", strings.ReplaceAll(hcArg, "'", "'\\''")))
	}
	optionFlags, commandArgs := docker.OptionArgs(svc.Options, svc.Command)
	for _, flag := range optionFlags {
		dockerArgs = append(dockerArgs, fmt.Sprintf("'%s'", strings.ReplaceAll(flag, "'", "'\\''")))
	}
	dockerArgs = append(dockerArgs, fmt.Sprintf("'%s'", strings.ReplaceAll(svc.Image, "'", "'\\''")))
	for _, tok := range commandArgs {
		dockerArgs = append(dockerArgs, fmt.Sprintf("'%s'", strings.ReplaceAll(tok, "'", "'\\''")))
	}

	var prepCmds []string
	syncDirs := map[string]bool{}
	for _, v := range resolvedVolumes {
		parts := strings.Split(v, ":")
		if len(parts) > 0 && strings.HasPrefix(parts[0], "/") {
			if strings.HasPrefix(parts[0], "/var/contenedores/fiware-smart-city") {
				_ = examples.EnsureFIWAREStorageFiles()
				syncDirs["fiware-smart-city"] = true
			} else if strings.HasPrefix(parts[0], "/var/contenedores/scada-dnp3") {
				_ = examples.EnsureSCADAStorageFiles()
				syncDirs["scada-dnp3"] = true
			}
			prepCmds = append(prepCmds, fmt.Sprintf("if [ ! -f '%s' ]; then sudo mkdir -p '%s' && sudo chmod 777 '%s' 2>/dev/null || true; fi", parts[0], parts[0], parts[0]))
		}
	}

	// Sync embedded POC scripts/assets to remote worker node if scheduled on a worker without shared GlusterFS
	for dirName := range syncDirs {
		localDir := "/var/contenedores/" + dirName
		if _, err := os.Stat(localDir); err == nil {
			var tarBuf bytes.Buffer
			tarCmd := exec.Command("tar", "-C", "/var/contenedores", "-cf", "-", dirName)
			tarCmd.Stdout = &tarBuf
			if tarCmd.Run() == nil && tarBuf.Len() > 0 {
				untarSSHArgs := append(append([]string{}, sshArgs...), fmt.Sprintf("ubuntu@%s", node.IP), "sudo mkdir -p /var/contenedores && sudo tar -C /var/contenedores -xf - && sudo chmod -R 777 /var/contenedores/"+dirName+" 2>/dev/null || true")
				untarCmd := exec.Command("ssh", untarSSHArgs...)
				untarCmd.Stdin = &tarBuf
				_ = untarCmd.Run()
			}
		}
	}
	prepCmds = append(prepCmds, fmt.Sprintf("sudo docker rm -f '%s' 2>/dev/null || true", containerName))
	prepCmds = append(prepCmds, strings.Join(dockerArgs, " "))
	runCmd := strings.Join(prepCmds, " && ")
	runSSHArgs := append(append([]string{}, sshArgs...), fmt.Sprintf("ubuntu@%s", node.IP), runCmd)

	var runStdout, runStderr bytes.Buffer
	startCmd := exec.Command("ssh", runSSHArgs...)
	startCmd.Stdout = &runStdout
	startCmd.Stderr = &runStderr
	if err := runSSHCommand(startCmd); err != nil {
		errMsg := strings.TrimSpace(runStderr.String())
		if errMsg == "" {
			errMsg = err.Error()
		}
		slog.Error("failed to start container on worker via SSH", "task_id", task.ID[:8], "err", errMsg)
		db.DB.Model(&db.Task{}).Where("id = ?", task.ID).Updates(map[string]interface{}{
			"status": "dead",
			"error":  fmt.Sprintf("Worker node %s start failed: %s", node.ID, errMsg),
		})
		return
	}

	// 3. Obtain container IP on remote worker (prefer gbnt-net, fallback to any network or node.IP)
	ipCmd := fmt.Sprintf("sudo docker inspect -f '{{with index .NetworkSettings.Networks \"gbnt-net\"}}{{.IPAddress}}{{else}}{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}{{end}}' '%s'", containerName)
	ipSSHArgs := append(append([]string{}, sshArgs...), fmt.Sprintf("ubuntu@%s", node.IP), ipCmd)
	var ipOut bytes.Buffer
	inspectCmd := exec.Command("ssh", ipSSHArgs...)
	inspectCmd.Stdout = &ipOut
	_ = inspectCmd.Run()
	containerIP := strings.TrimSpace(ipOut.String())
	if containerIP == "" {
		containerIP = node.IP
	}

	slog.Info("container successfully started on worker", "task_id", task.ID[:8], "container", containerName, "ip", containerIP)
	db.DB.Model(&db.Task{}).Where("id = ?", task.ID).Updates(map[string]interface{}{
		"status":         "running",
		"container_ip":   containerIP,
		"container_name": containerName,
		"cpu_limit":      svc.CpuLimit,
		"memory_limit":   svc.MemoryLimit,
		"error":          "",
	})

	// Update CoreDNS and Caddy ingress routes
	go func() {
		aqueducts.GenerateHostsFile()
		aqueducts.GenerateCaddyfile()
	}()
}

// executeRemoteWorkerUnikernelTask boots a unikernel instance on a remote Centurion worker via SSH.
func executeRemoteWorkerUnikernelTask(task db.Task, svc db.Service, node db.Node) {
	instanceName := unikernel.InstanceName(task.ID)
	slog.Info("proactively dispatching unikernel to worker via SSH", "task_id", task.ID[:8], "node", node.ID, "ip", node.IP, "image", svc.Image)

	sshArgs := []string{"-o", "UserKnownHostsFile=/dev/null", "-o", "StrictHostKeyChecking=no", "-o", "ConnectTimeout=10"}
	keyCandidates := []string{
		"/root/.ssh/id_ed25519", "/root/.ssh/id_rsa",
		"/data/id_ed25519", "/data/id_rsa",
		"/data/ssh/id_ed25519", "/data/ssh/id_rsa",
	}
	for _, k := range keyCandidates {
		if _, err := os.Stat(k); err == nil {
			sshArgs = append(sshArgs, "-i", k)
			break
		}
	}

	db.DB.Model(&db.Task{}).Where("id = ?", task.ID).Updates(map[string]interface{}{
		"status": "starting",
		"error":  fmt.Sprintf("Worker node %s: booting unikernel...", node.ID),
	})

	var stack db.Stack
	var cleanStackName string
	if err := db.DB.First(&stack, "id = ?", svc.StackID).Error; err == nil {
		cleanStackName = aqueducts.SanitizeDNSLabel(stack.Name)
	}

	ukCfg := unikernel.InstanceConfig{
		TaskID:      task.ID,
		Image:       svc.Image,
		Ports:       svc.Ports,
		Env:         svc.Env,
		Volumes:     svc.Volumes,
		DNS:         svc.DNS,
		DnsSearch:   svc.DnsSearch,
		Command:     svc.Command,
		CpuLimit:    svc.CpuLimit,
		MemoryLimit: svc.MemoryLimit,
		ServiceName: aqueducts.SanitizeDNSLabel(svc.Name),
		StackName:   cleanStackName,
		Unikernel:   svc.UnikernelConfig,
	}

	startCmdStr := unikernel.RemoteStartCommand(ukCfg, instanceName)
	runSSHArgs := append(append([]string{}, sshArgs...), fmt.Sprintf("ubuntu@%s", node.IP), startCmdStr)
	var runStdout, runStderr bytes.Buffer
	startCmd := exec.Command("ssh", runSSHArgs...)
	startCmd.Stdout = &runStdout
	startCmd.Stderr = &runStderr
	if err := startCmd.Run(); err != nil {
		errMsg := strings.TrimSpace(runStderr.String())
		if errMsg == "" {
			errMsg = strings.TrimSpace(runStdout.String())
		}
		if errMsg == "" {
			errMsg = err.Error()
		}
		slog.Error("failed to start unikernel on worker via SSH", "task_id", task.ID[:8], "err", errMsg)
		db.DB.Model(&db.Task{}).Where("id = ?", task.ID).Updates(map[string]interface{}{
			"status": "dead",
			"error":  fmt.Sprintf("Worker node %s unikernel boot failed: %s", node.ID, errMsg),
		})
		return
	}

	db.DB.Model(&db.Task{}).Where("id = ?", task.ID).Updates(map[string]interface{}{
		"status":         "running",
		"runtime":        db.RuntimeUnikernel,
		"container_ip":   node.IP,
		"container_name": instanceName,
		"cpu_limit":      svc.CpuLimit,
		"memory_limit":   svc.MemoryLimit,
		"error":          "",
	})

	go func() {
		aqueducts.GenerateHostsFile()
		aqueducts.GenerateCaddyfile()
	}()
}

// executeTask pulls the image and starts the container or unikernel for a given task+service.
func executeTask(task db.Task, svc db.Service) {
	if svc.Runtime == db.RuntimeUnikernel || task.Runtime == db.RuntimeUnikernel {
		executeUnikernelTask(task, svc)
		return
	}
	fmt.Printf("[Executor] Task %s: pulling image %s...\n", task.ID[:8], svc.Image)
	db.DB.Model(&db.Task{}).Where("id = ?", task.ID).Updates(map[string]interface{}{
		"status": "pulling",
		"error":  fmt.Sprintf("Downloading image %s...", svc.Image),
	})

	if err := docker.PullImage(svc.Image); err != nil {
		fmt.Printf("[Executor] Task %s: pull failed: %v\n", task.ID[:8], err)
		db.DB.Model(&db.Task{}).Where("id = ?", task.ID).Updates(map[string]interface{}{"status": "dead", "error": fmt.Sprintf("pull failed: %v", err)})
		return
	}

	db.DB.Model(&db.Task{}).Where("id = ?", task.ID).Updates(map[string]interface{}{
		"status": "starting",
		"error":  "Starting container...",
	})

	var stack db.Stack
	var cleanStackName string
	if err := db.DB.First(&stack, "id = ?", svc.StackID).Error; err == nil {
		cleanStackName = aqueducts.SanitizeDNSLabel(stack.Name)
	}

	localEnv, injectedLocalSecrets, secErr := secrets.ResolveContainerEnv(svc.Env, svc.Constraints, stack.Name)
	if secErr != nil {
		slog.Error("praetorian guard: secret resolution failed for local task", "task_id", task.ID[:8], "service", svc.Name, "err", secErr)
		db.DB.Model(&db.Task{}).Where("id = ?", task.ID).Updates(map[string]interface{}{
			"status": "failed",
			"error":  secErr.Error(),
		})
		return
	}
	if len(injectedLocalSecrets) > 0 {
		slog.Info("praetorian guard: injected secrets into local task", "task_id", task.ID[:8], "service", svc.Name, "secrets", injectedLocalSecrets)
	}
	hasLocalEnv := func(prefix string) bool {
		for _, e := range localEnv {
			if strings.HasPrefix(e, prefix+"=") {
				return true
			}
		}
		return false
	}
	if !hasLocalEnv("GBNT_NODE_ID") {
		localEnv = append(localEnv, fmt.Sprintf("GBNT_NODE_ID=%s", task.NodeID))
	}
	if !hasLocalEnv("GBNT_NODE_IP") {
		localEnv = append(localEnv, "GBNT_NODE_IP=127.0.0.1")
	}
	if !hasLocalEnv("GBNT_NODE_ROLE") {
		localEnv = append(localEnv, "GBNT_NODE_ROLE=manager")
	}
	if !hasLocalEnv("GBNT_TASK_ID") {
		localEnv = append(localEnv, fmt.Sprintf("GBNT_TASK_ID=%s", task.ID))
	}
	if !hasLocalEnv("GBNT_SERVICE_NAME") {
		localEnv = append(localEnv, fmt.Sprintf("GBNT_SERVICE_NAME=%s", svc.Name))
	}

	for _, v := range svc.Volumes {
		if strings.HasPrefix(v, "/var/contenedores/fiware-smart-city") {
			_ = examples.EnsureFIWAREStorageFiles()
		} else if strings.HasPrefix(v, "/var/contenedores/scada-dnp3") {
			_ = examples.EnsureSCADAStorageFiles()
		}
	}

	cfg := docker.ContainerConfig{
		TaskID:            task.ID,
		Image:             svc.Image,
		Ports:             svc.Ports,
		Env:               localEnv,
		Volumes:           svc.Volumes,
		DNS:               svc.DNS,
		DnsSearch:         svc.DnsSearch,
		Command:           svc.Command,
		CpuLimit:          svc.CpuLimit,
		MemoryLimit:       svc.MemoryLimit,
		MemoryReservation: svc.MemoryReservation,
		ServiceName:       aqueducts.SanitizeDNSLabel(svc.Name),
		StackName:         cleanStackName,
		Slot:              task.Slot,
		Revision:          task.Revision,
		IsolateDNS:        task.TrafficState == db.TrafficVerifying || task.TrafficState == db.TrafficPreview,
		VolumeOverrides:   rollout.GetTaskVolumeOverrides(task.ID),
		Healthcheck:       svc.Healthcheck,
		Options:           svc.Options,
	}

	containerName, ip, err := docker.StartContainer(cfg)
	if err != nil {
		fmt.Printf("[Executor] Task %s: start failed: %v\n", task.ID[:8], err)
		db.DB.Model(&db.Task{}).Where("id = ?", task.ID).Updates(map[string]interface{}{"status": "dead", "error": fmt.Sprintf("start failed: %v", err)})
		return
	}

	fmt.Printf("[Executor] Task %s: container %s started (IP: %s)\n", task.ID[:8], containerName, ip)

	db.DB.Model(&db.Task{}).Where("id = ?", task.ID).Updates(map[string]interface{}{
		"status":         "running",
		"container_ip":   ip,
		"container_name": containerName,
		"error":          "",
	})

	// Update DNS and Ingress
	go func() {
		aqueducts.GenerateHostsFile()
		aqueducts.GenerateCaddyfile()
	}()
}

// executeUnikernelTask pulls the unikernel package and boots the local unikernel instance.
func executeUnikernelTask(task db.Task, svc db.Service) {
	fmt.Printf("[Executor] Unikernel Task %s: pulling package %s...\n", task.ID[:8], svc.Image)
	db.DB.Model(&db.Task{}).Where("id = ?", task.ID).Updates(map[string]interface{}{
		"status":  "pulling",
		"runtime": db.RuntimeUnikernel,
		"error":   fmt.Sprintf("Pulling unikernel image %s...", svc.Image),
	})

	if err := unikernel.PullImage(svc.Image); err != nil {
		fmt.Printf("[Executor] Unikernel Task %s: pull failed: %v\n", task.ID[:8], err)
		db.DB.Model(&db.Task{}).Where("id = ?", task.ID).Updates(map[string]interface{}{"status": "dead", "error": fmt.Sprintf("unikernel pull failed: %v", err)})
		return
	}

	db.DB.Model(&db.Task{}).Where("id = ?", task.ID).Updates(map[string]interface{}{
		"status": "starting",
		"error":  "Booting unikernel microVM...",
	})

	var stack db.Stack
	var cleanStackName string
	if err := db.DB.First(&stack, "id = ?", svc.StackID).Error; err == nil {
		cleanStackName = aqueducts.SanitizeDNSLabel(stack.Name)
	}

	cfg := unikernel.InstanceConfig{
		TaskID:      task.ID,
		Image:       svc.Image,
		Ports:       svc.Ports,
		Env:         svc.Env,
		Volumes:     svc.Volumes,
		DNS:         svc.DNS,
		DnsSearch:   svc.DnsSearch,
		Command:     svc.Command,
		CpuLimit:    svc.CpuLimit,
		MemoryLimit: svc.MemoryLimit,
		ServiceName: aqueducts.SanitizeDNSLabel(svc.Name),
		StackName:   cleanStackName,
		Unikernel:   svc.UnikernelConfig,
	}

	instanceName, ip, err := unikernel.StartInstance(cfg)
	if err != nil {
		fmt.Printf("[Executor] Unikernel Task %s: start failed: %v\n", task.ID[:8], err)
		db.DB.Model(&db.Task{}).Where("id = ?", task.ID).Updates(map[string]interface{}{"status": "dead", "error": fmt.Sprintf("unikernel boot failed: %v", err)})
		return
	}

	fmt.Printf("[Executor] Unikernel Task %s: instance %s running (IP: %s)\n", task.ID[:8], instanceName, ip)
	db.DB.Model(&db.Task{}).Where("id = ?", task.ID).Updates(map[string]interface{}{
		"status":         "running",
		"runtime":        db.RuntimeUnikernel,
		"container_ip":   ip,
		"container_name": instanceName,
		"error":          "",
	})

	go func() {
		aqueducts.GenerateHostsFile()
		aqueducts.GenerateCaddyfile()
	}()
}

// StopTaskOnNode stops and removes a container or unikernel on its assigned node (local manager or remote worker via SSH).
func StopTaskOnNode(task db.Task) error {
	isUnikernel := task.Runtime == db.RuntimeUnikernel || unikernel.IsUnikernelInstanceName(task.ContainerName)
	containerName := task.ContainerName
	if containerName == "" {
		if len(task.ID) >= 8 {
			if isUnikernel {
				containerName = unikernel.InstanceName(task.ID)
			} else {
				containerName = "gbnt-" + task.ID
			}
		} else {
			return nil
		}
	}

	if task.NodeID == localManagerNodeID || task.NodeID == "" || strings.Contains(strings.ToLower(task.NodeID), "manager") {
		if isUnikernel {
			return unikernel.RemoveInstance(containerName)
		}
		_ = docker.StopContainer(containerName)
		_ = exec.Command("docker", "rm", "-f", containerName).Run()
		return nil
	}

	if strings.HasPrefix(task.NodeID, "node-test-") || strings.HasPrefix(task.NodeID, "test-") {
		return nil
	}

	// Remote worker node via SSH
	var targetNode db.Node
	if err := db.DB.First(&targetNode, "id = ? OR ip = ?", task.NodeID, task.NodeID).Error; err == nil && targetNode.IP != "" {
		sshArgs := []string{"-o", "UserKnownHostsFile=/dev/null", "-o", "StrictHostKeyChecking=no", "-o", "ConnectTimeout=5"}
		keyCandidates := []string{
			"/root/.ssh/id_ed25519", "/root/.ssh/id_rsa",
			"/data/id_ed25519", "/data/id_rsa",
			"/data/ssh/id_ed25519", "/data/ssh/id_rsa",
			"/home/ubuntu/.ssh/id_ed25519", "/home/ubuntu/.ssh/id_rsa",
		}
		for _, k := range keyCandidates {
			if _, err := os.Stat(k); err == nil {
				sshArgs = append(sshArgs, "-i", k)
				break
			}
		}
		stopCmd := fmt.Sprintf("sudo docker rm -f %s 2>/dev/null || true", containerName)
		if isUnikernel {
			stopCmd = unikernel.RemoteStopCommand(containerName)
		}
		stopSSHArgs := append(append([]string{}, sshArgs...), fmt.Sprintf("ubuntu@%s", targetNode.IP), stopCmd)
		_ = exec.Command("ssh", stopSSHArgs...).Run()
	} else {
		if isUnikernel {
			return unikernel.RemoveInstance(containerName)
		}
		_ = docker.StopContainer(containerName)
		_ = exec.Command("docker", "rm", "-f", containerName).Run()
	}
	return nil
}

// StopStackContainers stops and removes all containers belonging to a stack's tasks across all nodes.
func StopStackContainers(stackID string) {
	var services []db.Service
	db.DB.Where("stack_id = ?", stackID).Find(&services)

	for _, svc := range services {
		var tasks []db.Task
		db.DB.Where("service_id = ?", svc.ID).Find(&tasks)

		for _, task := range tasks {
			fmt.Printf("[Executor] Stopping container %s on node %s for task %s...\n", task.ContainerName, task.NodeID, task.ID[:8])
			_ = StopTaskOnNode(task)
		}
	}
}
