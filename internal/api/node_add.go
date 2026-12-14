package api

import (
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/crypto/ssh"

	"github.com/gubernator-org/gubernator/internal/db"
)

type AddNodeRequest struct {
	Host            string `json:"host" binding:"required"`
	User            string `json:"user" binding:"required"`
	Password        string `json:"password" binding:"required"`
	EnableUnikernel *bool  `json:"enableUnikernel"`
}

// detectLocalIP returns the preferred outbound IP of this machine
func detectLocalIP() string {
	conn, err := net.Dial("udp", "8.8.8.8:80")
	if err != nil {
		return "127.0.0.1"
	}
	defer func() { _ = conn.Close() }()
	localAddr := conn.LocalAddr().(*net.UDPAddr)
	return localAddr.IP.String()
}

// NodeAddHandler Add Node via SSH.
// @Summary Add Node via SSH
// @Description Provision a new worker node via SSH
// @Tags nodes
// @Accept json
// @Produce json
// @Param request body AddNodeRequest true "Node Credentials"
// @Success 200 {object} map[string]string
// @Router /v1/node/add [post]
func NodeAddHandler(c *gin.Context) {
	var req AddNodeRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	joinToken := db.GetJoinToken()
	apiToken := db.GetAPIToken()
	managerIP := detectLocalIP()

	config := &ssh.ClientConfig{
		User: req.User,
		Auth: []ssh.AuthMethod{
			ssh.Password(req.Password),
		},
		HostKeyCallback: ssh.InsecureIgnoreHostKey(),
		Timeout:         10 * time.Second,
	}

	addr := req.Host
	if !strings.Contains(addr, ":") {
		addr += ":22"
	}

	client, err := ssh.Dial("tcp", addr, config)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("SSH connection failed: %v", err)})
		return
	}
	defer func() { _ = client.Close() }()

	session, err := client.NewSession()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Failed to create SSH session: %v", err)})
		return
	}
	defer func() { _ = session.Close() }()

	enableUnikernel := req.EnableUnikernel == nil || *req.EnableUnikernel
	unikernelSetup := ""
	unikernelEnvFlags := `-e GBNT_UNIKERNEL_ENABLED=false`
	if enableUnikernel {
		unikernelSetup = `
		if ! command -v qemu-system-x86_64 >/dev/null 2>&1 || ! command -v qemu-system-aarch64 >/dev/null 2>&1; then
			if command -v apt-get >/dev/null 2>&1; then
				ARCH=$(uname -m)
				if [ "$ARCH" = "aarch64" ] || [ "$ARCH" = "arm64" ]; then
					sudo apt-get update -qq && sudo apt-get install -y -qq qemu-system-arm qemu-system-x86 qemu-utils iproute2 || true
				else
					sudo apt-get update -qq && sudo apt-get install -y -qq qemu-system-x86 qemu-utils iproute2 || true
				fi
			elif command -v dnf >/dev/null 2>&1; then
				sudo dnf install -y -q qemu-kvm qemu-img iproute || true
			fi
		fi
		if ! command -v kraft >/dev/null 2>&1; then
			curl -sSfL https://get.kraftkit.sh | HAS_TTY=n ASK_SUDO=n sudo sh -s -- -y || true
		fi
		sudo mkdir -p /var/lib/gubernator/unikernels/images /var/lib/gubernator/unikernels/instances /var/lib/gubernator/unikernels/runtime /var/lib/gubernator/unikernels/config /var/lib/gubernator/unikernels/manifests /var/lib/gubernator/unikernels/sources
		`
		unikernelEnvFlags = `-e GBNT_UNIKERNEL_ENABLED=true -e GBNT_UNIKERNEL_DRIVER=kraft -e GBNT_UNIKERNEL_DIR=/var/lib/gubernator/unikernels`
	}

	script := fmt.Sprintf(`
		set -e
		if ! command -v docker > /dev/null; then
			curl -fsSL https://get.docker.com | sudo sh
		fi
		%s
		UK_MOUNTS=""
		if [ -d /var/lib/gubernator/unikernels ]; then
			UK_MOUNTS="$UK_MOUNTS -v /var/lib/gubernator/unikernels:/var/lib/gubernator/unikernels"
		fi
		if [ -x /usr/local/bin/kraft ]; then
			UK_MOUNTS="$UK_MOUNTS -v /usr/local/bin/kraft:/usr/local/bin/kraft:ro"
		fi
		if [ -e /dev/kvm ]; then
			UK_MOUNTS="$UK_MOUNTS --device /dev/kvm:/dev/kvm"
		fi
		sudo docker rm -f gbnt-worker || true
		sudo docker run -d --name gbnt-worker \
			--network host \
			--restart unless-stopped \
			-v /var/run/docker.sock:/var/run/docker.sock \
			-v /data:/data \
			$UK_MOUNTS \
			%s \
			cloudresources/gubernator:latest \
			legion join --token %s --manager http://%s:4000 --api-token %s
	`, unikernelSetup, unikernelEnvFlags, joinToken, managerIP, apiToken)

	out, err := session.CombinedOutput(script)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": fmt.Sprintf("Provisioning script failed: %v\nOutput: %s", err, string(out))})
		return
	}

	c.JSON(http.StatusOK, gin.H{"message": "Node successfully provisioned and joining cluster."})
}
