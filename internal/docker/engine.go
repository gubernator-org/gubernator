package docker

import (
	"bytes"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode"

	"github.com/gubernator-org/gubernator/internal/coredns"
	"github.com/gubernator-org/gubernator/internal/db"
)

func init() {
	// Verify docker is installed
	if err := exec.Command("docker", "--version").Run(); err != nil {
		fmt.Printf("Warning: Docker CLI not found or not accessible: %v\n", err)
	}
}

// ContainerConfig holds all the runtime options for a container,
// mirroring what a docker-compose service definition can provide.
type ContainerConfig struct {
	TaskID            string
	Image             string
	Ports             []string              // ["8080:80", "443:443"]
	Env               []string              // ["FOO=bar", "BAR=baz"]
	Volumes           []string              // ["/host:/container", "namedvol:/data"]
	DNS               []string              // ["192.168.252.39", "8.8.8.8"]
	DnsSearch         []string              // ["gbnt.local", "gbnt"]
	Command           string                // optional override command
	Restart           string                // restart policy e.g. "unless-stopped", "always", "on-failure"
	CpuLimit          string                // e.g. "1.5"
	MemoryLimit       string                // e.g. "512M", "2G"
	MemoryReservation string                // e.g. "128M"
	ServiceName       string                // sanitized service name for gbnt-net DNS aliases (e.g. "db")
	StackName         string                // sanitized stack name for gbnt-net DNS aliases (e.g. "wordpress-demo")
	Slot              string                // optional deployment slot ("blue" / "green")
	Revision          int                   // optional stack revision number
	IsolateDNS        bool                  // when true, register only slot-scoped DNS aliases (prevents traffic leak during verifying/preview)
	VolumeOverrides   map[string]string     // optional hostPath -> immutable releaseDir overrides for Git release-dir mounts
	Healthcheck       *db.HealthcheckConfig // optional standard Docker Compose healthcheck
	Options           *db.ContainerOptions  // optional Compose run options
}

// HealthcheckArgs translates a Compose HealthcheckConfig into docker run CLI flags.
func HealthcheckArgs(hc *db.HealthcheckConfig) []string {
	if hc == nil {
		return nil
	}
	if hc.Disable || (len(hc.Test) > 0 && strings.EqualFold(strings.TrimSpace(hc.Test[0]), "NONE")) {
		return []string{"--no-healthcheck"}
	}
	if len(hc.Test) == 0 {
		return nil
	}

	var healthCmd string
	head := strings.ToUpper(strings.TrimSpace(hc.Test[0]))
	switch head {
	case "CMD-SHELL":
		if len(hc.Test) > 1 {
			healthCmd = strings.Join(hc.Test[1:], " ")
		}
	case "CMD":
		if len(hc.Test) > 1 {
			// --health-cmd is run by a shell, so the exec form has to be quoted.
			healthCmd = JoinCommand(hc.Test[1:])
		}
	default:
		healthCmd = strings.Join(hc.Test, " ")
	}
	if strings.TrimSpace(healthCmd) == "" {
		return nil
	}

	args := []string{"--health-cmd", healthCmd}
	if strings.TrimSpace(hc.Interval) != "" {
		args = append(args, "--health-interval", strings.TrimSpace(hc.Interval))
	}
	if strings.TrimSpace(hc.Timeout) != "" {
		args = append(args, "--health-timeout", strings.TrimSpace(hc.Timeout))
	}
	if strings.TrimSpace(hc.StartPeriod) != "" {
		args = append(args, "--health-start-period", strings.TrimSpace(hc.StartPeriod))
	}
	if hc.Retries > 0 {
		args = append(args, "--health-retries", fmt.Sprintf("%d", hc.Retries))
	}
	return args
}

// PullImage pulls a Docker image from a registry.
func PullImage(imageName string) error {
	if err := exec.Command("docker", "image", "inspect", imageName).Run(); err == nil {
		return nil
	}
	cmd := exec.Command("docker", "pull", imageName)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("failed to pull image: %w", err)
	}
	return nil
}

var DefaultDNS string

// SetDefaultDNS sets the fallback DNS server IP for container execution.
func SetDefaultDNS(dns string) {
	DefaultDNS = strings.TrimSpace(dns)
}

// StartContainer creates and starts a container with full compose-like config.
// Returns the container name and its internal IP address.
// All managed containers are created directly on gbnt-net so Docker's embedded DNS (127.0.0.11)
// and CoreDNS resolve service and stack aliases reliably.
func StartContainer(cfg ContainerConfig) (containerName, ip string, err error) {
	containerName = "gbnt-" + cfg.TaskID

	// Ensure gbnt-net exists before starting container directly on it
	_ = coredns.EnsureNetwork()

	// Remove any existing container with the same name before starting to prevent conflict errors
	_ = exec.Command("docker", "rm", "-f", containerName).Run()

	restartPolicy := cfg.Restart
	if restartPolicy == "" {
		restartPolicy = "unless-stopped"
	}

	args := []string{
		"run", "-d",
		"--name", containerName,
		"--restart", restartPolicy,
		"--network", coredns.NetworkName,
		"-l", "gbnt.task.id=" + cfg.TaskID,
	}
	if cfg.Revision > 0 {
		args = append(args, "-l", fmt.Sprintf("gbnt.stack.revision=%d", cfg.Revision))
	}
	if cfg.Slot != "" {
		args = append(args, "-l", "gbnt.stack.slot="+cfg.Slot)
	}

	// Register Docker embedded DNS aliases on gbnt-net for instant inter-container resolution.
	// When IsolateDNS is true (verifying/preview), attach ONLY slot-scoped aliases so production traffic never hits unverified containers.
	if cfg.ServiceName != "" {
		if cfg.IsolateDNS && cfg.Slot != "" {
			scoped := fmt.Sprintf("%s-%s", cfg.ServiceName, cfg.Slot)
			args = append(args,
				"--network-alias", scoped,
				"--network-alias", scoped+".gbnt",
				"--network-alias", scoped+".gbnt.local",
			)
			if cfg.StackName != "" {
				args = append(args,
					"--network-alias", fmt.Sprintf("%s.%s", scoped, cfg.StackName),
					"--network-alias", fmt.Sprintf("%s.%s.gbnt.local", scoped, cfg.StackName),
				)
			}
		} else {
			args = append(args,
				"--network-alias", cfg.ServiceName,
				"--network-alias", cfg.ServiceName+".gbnt",
				"--network-alias", cfg.ServiceName+".gbnt.local",
			)
			if cfg.StackName != "" {
				args = append(args,
					"--network-alias", fmt.Sprintf("%s.%s", cfg.ServiceName, cfg.StackName),
					"--network-alias", fmt.Sprintf("%s.%s.gbnt", cfg.ServiceName, cfg.StackName),
					"--network-alias", fmt.Sprintf("%s.%s.gbnt.local", cfg.ServiceName, cfg.StackName),
				)
			}
		}
	}

	// Resource limits & reservations
	if cfg.CpuLimit != "" {
		args = append(args, "--cpus", cfg.CpuLimit)
	}
	if cfg.MemoryLimit != "" {
		args = append(args, "--memory", cfg.MemoryLimit)
	}
	if cfg.MemoryReservation != "" {
		args = append(args, "--memory-reservation", cfg.MemoryReservation)
	}

	// Port mappings: -p host:container
	for _, p := range cfg.Ports {
		args = append(args, "-p", p)
	}

	// Environment variables: -e KEY=VAL
	for _, e := range cfg.Env {
		args = append(args, "-e", e)
	}

	// Volume mounts: -v host:container (applying any immutable Git release-dir overrides)
	for _, v := range cfg.Volumes {
		parts := strings.Split(v, ":")
		if len(parts) > 0 && strings.HasPrefix(parts[0], "/") {
			if cfg.VolumeOverrides != nil {
				if override, ok := cfg.VolumeOverrides[filepath.Clean(parts[0])]; ok && override != "" {
					parts[0] = override
					v = strings.Join(parts, ":")
				}
			}
			// Ensure host directory exists with 0777 permissions before container start
			// so non-root containers (like Gitea, Woodpecker, Postgres, Redis) can write to it
			_ = os.MkdirAll(parts[0], 0777)
			_ = os.Chmod(parts[0], 0777)
		}
		args = append(args, "-v", v)
	}

	// DNS Resolver configuration: use explicit DNS from Compose if provided,
	// otherwise use CoreDNS container IP on gbnt-net (where port 53 is always open) + 8.8.8.8 fallback.
	if len(cfg.DNS) > 0 {
		for _, d := range cfg.DNS {
			if strings.TrimSpace(d) != "" {
				args = append(args, "--dns", strings.TrimSpace(d))
			}
		}
		if len(cfg.DnsSearch) > 0 {
			for _, s := range cfg.DnsSearch {
				if strings.TrimSpace(s) != "" {
					args = append(args, "--dns-search", strings.TrimSpace(s))
				}
			}
		} else {
			args = append(args, "--dns-search", "gbnt.local")
		}
	} else {
		dnsIP := coredns.GetContainerIP()
		if dnsIP == "" {
			dnsIP = DefaultDNS
		}
		if dnsIP == "" {
			dnsIP = os.Getenv("GBNT_DNS_SERVER")
		}
		if dnsIP != "" {
			args = append(args, "--dns", dnsIP)
		}
		args = append(args, "--dns", "8.8.8.8", "--dns-search", "gbnt.local")
	}

	if hcArgs := HealthcheckArgs(cfg.Healthcheck); len(hcArgs) > 0 {
		args = append(args, hcArgs...)
	}

	optionFlags, commandArgs := OptionArgs(cfg.Options, cfg.Command)
	args = append(args, optionFlags...)
	args = append(args, cfg.Image)
	args = append(args, commandArgs...)

	cmd := exec.Command("docker", args...)
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	if err = cmd.Run(); err != nil {
		return "", "", fmt.Errorf("failed to run container: %w", err)
	}

	// Fetch container IP in gbnt-net (with fallback to default bridge network)
	ipCmd := exec.Command("docker", "inspect", "-f", fmt.Sprintf("{{if index .NetworkSettings.Networks \"%s\"}}{{(index .NetworkSettings.Networks \"%s\").IPAddress}}{{else}}{{.NetworkSettings.IPAddress}}{{end}}", coredns.NetworkName, coredns.NetworkName), containerName)
	var out bytes.Buffer
	ipCmd.Stdout = &out
	if err = ipCmd.Run(); err != nil {
		// Fallback: try root IPAddress
		fallbackCmd := exec.Command("docker", "inspect", "-f", "{{.NetworkSettings.IPAddress}}", containerName)
		var fbOut bytes.Buffer
		fallbackCmd.Stdout = &fbOut
		if fbErr := fallbackCmd.Run(); fbErr == nil {
			ip = strings.TrimSpace(fbOut.String())
		}
	} else {
		ip = strings.TrimSpace(out.String())
	}

	return containerName, ip, nil
}

// StopContainer stops and removes a container by name.
// It also disconnects the container from gbnt-net before removal.
func StopContainer(containerName string) error {
	// Disconnect from gbnt-net first (best effort)
	coredns.DisconnectContainer(containerName)

	// Stop gracefully
	_ = exec.Command("docker", "stop", containerName).Run()
	// Remove
	if err := exec.Command("docker", "rm", "-f", containerName).Run(); err != nil {
		return fmt.Errorf("failed to remove container %s: %w", containerName, err)
	}
	return nil
}

// JoinCommand renders an argv as a single string that SplitCommand, or a POSIX
// shell, turns back into the same arguments. Only tokens that need it are quoted.
func JoinCommand(argv []string) string {
	quoted := make([]string, len(argv))
	for i, arg := range argv {
		if arg == "" || strings.IndexFunc(arg, needsQuoting) >= 0 {
			arg = shellSingleQuote(arg)
		}
		quoted[i] = arg
	}
	return strings.Join(quoted, " ")
}

func needsQuoting(r rune) bool {
	return !unicode.IsLetter(r) && !unicode.IsDigit(r) && !strings.ContainsRune("_-./:=,@%+", r)
}

// SplitCommand splits a command string into arguments following POSIX shell
// quoting rules. No expansion of any kind is performed.
func SplitCommand(cmd string) []string {
	return splitCommand(cmd)
}

func splitCommand(cmd string) []string {
	var args []string
	var current strings.Builder
	var quote byte // the open quote character, or 0
	inArg := false // tracks '' and "", which are arguments although empty

	// Iterate bytes: all syntax is ASCII, so multi-byte runes pass through intact.
	for i := 0; i < len(cmd); i++ {
		c := cmd[i]
		switch {
		case quote == '\'':
			if c == '\'' {
				quote = 0
			} else {
				current.WriteByte(c)
			}
		case c == '\\':
			if i+1 >= len(cmd) {
				continue
			}
			next := cmd[i+1]
			if quote == '"' && !strings.ContainsRune("$`\"\\\n", rune(next)) {
				current.WriteByte(c)
				continue
			}
			i++
			if next != '\n' { // backslash-newline is a line continuation
				current.WriteByte(next)
				inArg = true
			}
		case quote == '"':
			if c == '"' {
				quote = 0
			} else {
				current.WriteByte(c)
			}
		case c == '\'' || c == '"':
			quote = c
			inArg = true
		case c == ' ' || c == '\t' || c == '\n':
			if inArg {
				args = append(args, current.String())
				current.Reset()
				inArg = false
			}
		default:
			current.WriteByte(c)
			inArg = true
		}
	}

	if inArg {
		args = append(args, current.String())
	}

	return args
}

// ContainerStateInfo holds inspected runtime status, IP, and timestamps of a Docker container.
type ContainerStateInfo struct {
	Status    string
	StartedAt time.Time
	CreatedAt time.Time
	IPAddress string
}

// ExecuteNodeDockerAction executes a docker command (e.g. "stop", "start", "restart", "rm -f") on the specified node.
// If nodeID is a remote worker node, it executes over SSH. If local, it runs directly.
// Uses CombinedOutput to capture detailed Docker daemon error messages.
func ExecuteNodeDockerAction(nodeID, containerName, action string) error {
	if containerName == "" {
		return nil
	}

	// If assigned to a remote worker node, execute via SSH
	var node db.Node
	if err := db.DB.Where("id = ? OR ip = ?", nodeID, nodeID).First(&node).Error; err == nil &&
		node.Role != "manager" && node.ID != "node-local-manager" && node.IP != "" && node.IP != "127.0.0.1" {
		sshArgs := []string{"-o", "UserKnownHostsFile=/dev/null", "-o", "StrictHostKeyChecking=no", "-o", "ConnectTimeout=5"}
		keyCandidates := []string{
			"/root/.ssh/id_ed25519", "/root/.ssh/id_rsa",
			"/data/id_ed25519", "/data/id_rsa",
			"/data/ssh/id_ed25519", "/data/ssh/id_rsa",
			"/home/ubuntu/.ssh/id_ed25519", "/home/ubuntu/.ssh/id_rsa",
		}
		if home, err := os.UserHomeDir(); err == nil {
			keyCandidates = append(keyCandidates, filepath.Join(home, ".ssh", "id_ed25519"), filepath.Join(home, ".ssh", "id_rsa"))
		}
		for _, k := range keyCandidates {
			if _, err := os.Stat(k); err == nil {
				sshArgs = append(sshArgs, "-i", k)
				break
			}
		}
		remoteCmd := fmt.Sprintf("sudo docker %s %s", action, containerName)
		sshArgs = append(sshArgs, fmt.Sprintf("ubuntu@%s", node.IP), remoteCmd)
		out, err := exec.Command("ssh", sshArgs...).CombinedOutput()
		if err != nil {
			return fmt.Errorf("remote docker %s failed on %s: %s (%w)", action, node.IP, strings.TrimSpace(string(out)), err)
		}
		return nil
	}

	// Local docker command execution
	fields := strings.Fields(action)
	args := append(fields, containerName)
	out, err := exec.Command("docker", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("docker %s failed for %s: %s (%w)", action, containerName, strings.TrimSpace(string(out)), err)
	}
	return nil
}

// InspectContainerDetails queries Docker for status, startedAt, createdAt, and IP of a container.
// It executes either locally on the manager or remotely over SSH on a worker Centurion.
func InspectContainerDetails(nodeID, containerName string) (*ContainerStateInfo, error) {
	if containerName == "" {
		return nil, fmt.Errorf("empty container name")
	}

	formatTmpl := "{{.State.Status}}|{{.State.StartedAt}}|{{.Created}}|{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}"

	var rawOutput string
	var node db.Node
	if err := db.DB.Where("id = ? OR ip = ?", nodeID, nodeID).First(&node).Error; err == nil &&
		node.Role != "manager" && node.ID != "node-local-manager" && node.IP != "" && node.IP != "127.0.0.1" {
		sshArgs := []string{"-o", "UserKnownHostsFile=/dev/null", "-o", "StrictHostKeyChecking=no", "-o", "ConnectTimeout=5"}
		keyCandidates := []string{
			"/root/.ssh/id_ed25519", "/root/.ssh/id_rsa",
			"/data/id_ed25519", "/data/id_rsa",
			"/data/ssh/id_ed25519", "/data/ssh/id_rsa",
			"/home/ubuntu/.ssh/id_ed25519", "/home/ubuntu/.ssh/id_rsa",
		}
		if home, err := os.UserHomeDir(); err == nil {
			keyCandidates = append(keyCandidates, filepath.Join(home, ".ssh", "id_ed25519"), filepath.Join(home, ".ssh", "id_rsa"))
		}
		for _, k := range keyCandidates {
			if _, err := os.Stat(k); err == nil {
				sshArgs = append(sshArgs, "-i", k)
				break
			}
		}
		remoteCmd := fmt.Sprintf("sudo docker inspect --format '%s' %s", formatTmpl, containerName)
		sshArgs = append(sshArgs, fmt.Sprintf("ubuntu@%s", node.IP), remoteCmd)
		out, err := exec.Command("ssh", sshArgs...).CombinedOutput()
		if err != nil {
			return nil, fmt.Errorf("remote inspect failed on %s: %s (%w)", node.IP, strings.TrimSpace(string(out)), err)
		}
		rawOutput = strings.TrimSpace(string(out))
	} else {
		out, err := exec.Command("docker", "inspect", "--format", formatTmpl, containerName).CombinedOutput()
		if err != nil {
			return nil, fmt.Errorf("docker inspect failed for %s: %s (%w)", containerName, strings.TrimSpace(string(out)), err)
		}
		rawOutput = strings.TrimSpace(string(out))
	}

	parts := strings.Split(rawOutput, "|")
	info := &ContainerStateInfo{
		Status: "unknown",
	}

	if len(parts) >= 1 && strings.TrimSpace(parts[0]) != "" {
		info.Status = strings.TrimSpace(parts[0])
	}
	if len(parts) >= 2 && strings.TrimSpace(parts[1]) != "" {
		tStr := strings.TrimSpace(parts[1])
		if t, err := time.Parse(time.RFC3339Nano, tStr); err == nil {
			info.StartedAt = t
		} else if t, err := time.Parse(time.RFC3339, tStr); err == nil {
			info.StartedAt = t
		}
	}
	if len(parts) >= 3 && strings.TrimSpace(parts[2]) != "" {
		tStr := strings.TrimSpace(parts[2])
		if t, err := time.Parse(time.RFC3339Nano, tStr); err == nil {
			info.CreatedAt = t
		} else if t, err := time.Parse(time.RFC3339, tStr); err == nil {
			info.CreatedAt = t
		}
	}
	if len(parts) >= 4 {
		info.IPAddress = strings.TrimSpace(parts[3])
	}

	return info, nil
}

// InspectContainerStatus queries Docker for the State.Status of a container ("running", "exited", "dead", etc.).
func InspectContainerStatus(nodeID, containerName string) (string, error) {
	info, err := InspectContainerDetails(nodeID, containerName)
	if err != nil {
		return "", err
	}
	return info.Status, nil
}

// RemoveContainerOnNode disconnects from gbnt-net (if local) and forcibly removes the container.
func RemoveContainerOnNode(nodeID, containerName string) error {
	if containerName == "" {
		return nil
	}
	// Best effort disconnect network
	coredns.DisconnectContainer(containerName)
	return ExecuteNodeDockerAction(nodeID, containerName, "rm -f")
}

// PruneOrphanContainers searches for all gbnt-* containers on the local Docker engine
// and removes any that do not belong to activeContainerNames.
// Skips system containers (gbnt-coredns, gbnt-caddy, gbnt-monitor-*).
func PruneOrphanContainers(activeContainerNames map[string]bool) int {
	out, err := exec.Command("docker", "ps", "-a", "--filter", "name=gbnt-", "--format", "{{.Names}}").Output()
	if err != nil {
		return 0
	}

	lines := strings.Split(string(out), "\n")
	pruned := 0
	for _, line := range lines {
		name := strings.TrimSpace(line)
		if name == "" {
			continue
		}
		// Skip system infrastructure containers
		if name == "gbnt-coredns" || name == "gbnt-caddy" || strings.HasPrefix(name, "gbnt-monitor-") {
			continue
		}

		// If this container is NOT recognized in active/desired tasks, prune it
		if !activeContainerNames[name] {
			if err := exec.Command("docker", "rm", "-f", name).Run(); err == nil {
				pruned++
				slog.Info("docker: pruned orphan container", "name", name)
			}
		}
	}
	return pruned
}
