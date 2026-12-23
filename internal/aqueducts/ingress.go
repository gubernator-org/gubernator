package aqueducts

import (
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"

	"github.com/gubernator-org/gubernator/internal/caddy"
	"github.com/gubernator-org/gubernator/internal/db"
	"github.com/gubernator-org/gubernator/internal/secrets"
)

func init() {
	caddy.OnWAFConfigUpdatedHook = func() {
		GenerateCaddyfile()
	}
}

// GenerateCaddyfile creates a Caddyfile based on Service constraints/labels asynchronously for workers.
func GenerateCaddyfile() {
	_ = generateCaddyfileInternal(false)
}

// GenerateCaddyfileSync regenerates Caddyfiles and reloads Workers FIRST (synchronously),
// THEN updates and reloads the Manager Caddyfile to guarantee zero 502s during Blue-Green/Rolling switches.
func GenerateCaddyfileSync() error {
	return generateCaddyfileInternal(true)
}

func generateCaddyfileInternal(syncWorkersFirst bool) error {
	aqueductMutex.Lock()
	defer aqueductMutex.Unlock()

	var services []db.Service
	if err := db.DB.Find(&services).Error; err != nil {
		slog.Error("failed to fetch services for ingress", "err", err)
		return err
	}

	// hostUpstreams groups container IPs per ingress hostname to avoid duplicate blocks.
	hostUpstreams := make(map[string][]string)
	// workerHostUpstreams maps workerNodeIP -> ingressHost -> []containerUpstream ("172.18.0.5:80")
	workerHostUpstreams := make(map[string]map[string][]string)
	// hostTLS stores optional custom TLS configuration per hostname (e.g. email, "internal", "off").
	hostTLS := make(map[string]string)
	// hostLBPolicy stores the load balancing algorithm per hostname (round_robin, least_conn, ip_hash)
	hostLBPolicy := make(map[string]string)
	// hostHealthURI stores the active healthcheck URI per hostname (e.g. /health)
	hostHealthURI := make(map[string]string)
	hostHealthInterval := make(map[string]string)
	hostHealthTimeout := make(map[string]string)
	// hostWAFCompose tracks Compose-declared WAF policies per hostname
	hostWAFComposeEnabled := make(map[string]bool)
	hostWAFComposeMode := make(map[string]string)
	// Preserve insertion order for deterministic output.
	var hostOrder []string

	for _, svc := range services {
		var ingressHost string
		var ingressEmail string
		var ingressTLS string
		var caddyPort string
		var caddyLB string
		var healthURI string
		var healthInterval string
		var healthTimeout string

		for _, constraint := range svc.Constraints {
			var key, val string
			if strings.Contains(constraint, "==") {
				parts := strings.Split(constraint, "==")
				if len(parts) == 2 {
					key = strings.TrimSpace(parts[0])
					val = strings.TrimSpace(parts[1])
				}
			} else if strings.Contains(constraint, "=") {
				parts := strings.SplitN(constraint, "=", 2)
				if len(parts) == 2 {
					key = strings.TrimSpace(parts[0])
					val = strings.TrimSpace(parts[1])
				}
			}
			val = strings.Trim(val, "\"'")

			switch key {
			case "ingress.host", "node.labels.gbnt.ingress.host", "gbnt.ingress.host", "gbnt.caddy.host":
				ingressHost = val
			case "ingress.email", "node.labels.gbnt.ingress.email", "gbnt.ingress.email":
				ingressEmail = val
			case "ingress.tls", "node.labels.gbnt.ingress.tls", "gbnt.ingress.tls":
				ingressTLS = strings.ToLower(val)
			case "gbnt.caddy.port", "ingress.port":
				caddyPort = strings.TrimSpace(val)
			case "gbnt.caddy.lb", "ingress.lb", "gbnt.lb_policy":
				caddyLB = strings.TrimSpace(val)
			case "gbnt.caddy.health_uri", "ingress.health_uri":
				healthURI = strings.TrimSpace(val)
			case "gbnt.caddy.health_interval", "ingress.health_interval":
				healthInterval = strings.TrimSpace(val)
			case "gbnt.caddy.health_timeout", "ingress.health_timeout":
				healthTimeout = strings.TrimSpace(val)
			case "gbnt.waf.enabled", "ingress.waf.enabled", "node.labels.gbnt.waf.enabled":
				hostWAFComposeEnabled[ingressHost] = strings.ToLower(val) == "true"
			case "gbnt.waf.mode", "ingress.waf.mode", "node.labels.gbnt.waf.mode":
				hostWAFComposeMode[ingressHost] = strings.ToLower(val)
			}
		}

		if ingressHost == "" {
			continue
		}

		if caddyLB != "" {
			hostLBPolicy[ingressHost] = caddyLB
		}
		if healthURI != "" {
			hostHealthURI[ingressHost] = healthURI
		}
		if healthInterval != "" {
			hostHealthInterval[ingressHost] = healthInterval
		}
		if healthTimeout != "" {
			hostHealthTimeout[ingressHost] = healthTimeout
		}

		// Production routes ONLY include running tasks that are actively serving (or legacy empty traffic_state).
		// Preview tasks (traffic_state = 'preview') are routed to <slot>.<ingressHost>.
		var tasks []db.Task
		if err := db.DB.Where(
			"service_id = ? AND status = ? AND (traffic_state = '' OR traffic_state = ? OR traffic_state = ?)",
			svc.ID, "running", db.TrafficServing, db.TrafficPreview,
		).Find(&tasks).Error; err != nil || len(tasks) == 0 {
			// Skip if no running instances
			continue
		}

		defaultPort := "80"
		if len(svc.Ports) > 0 {
			p := svc.Ports[0]
			parts := strings.Split(p, ":")
			lastPart := parts[len(parts)-1]
			cleaned := strings.TrimSpace(strings.Split(lastPart, "/")[0])
			if cleaned != "" {
				defaultPort = cleaned
			}
		}

		for _, t := range tasks {
			routeHost := ingressHost
			if t.TrafficState == db.TrafficPreview && t.Slot != "" {
				routeHost = fmt.Sprintf("%s.%s", t.Slot, ingressHost)
			}

			var targetIP string
			targetPort := defaultPort
			if caddyPort != "" {
				targetPort = caddyPort
			}

			if t.NodeID == "node-local-manager" || t.NodeID == "" || strings.Contains(strings.ToLower(t.NodeID), "manager") {
				targetIP = t.ContainerIP
				if targetIP == "" || targetIP == "invalid" {
					targetIP = "127.0.0.1"
				}
			} else {
				// Remote worker task: lookup worker node IP
				var node db.Node
				if err := db.DB.Where("id = ?", t.NodeID).First(&node).Error; err == nil && node.IP != "" {
					targetIP = node.IP
				} else if t.ContainerIP != "" {
					targetIP = t.ContainerIP
				}

				// Record the local container upstream on this worker node so the worker's gbnt-caddy
				// can directly serve both HTTPS (https://<ingressHost>/) and HTTP (http://<ingressHost>/)
				if node.IP != "" && node.IP != "127.0.0.1" && t.ContainerIP != "" && t.ContainerIP != "invalid" {
					workerContainerPort := defaultPort
					if caddyPort != "" {
						workerContainerPort = caddyPort
					}
					if workerHostUpstreams[node.IP] == nil {
						workerHostUpstreams[node.IP] = make(map[string][]string)
					}
					workerUpstream := fmt.Sprintf("%s:%s", t.ContainerIP, workerContainerPort)
					alreadyInWorker := false
					for _, u := range workerHostUpstreams[node.IP][routeHost] {
						if u == workerUpstream {
							alreadyInWorker = true
							break
						}
					}
					if !alreadyInWorker {
						workerHostUpstreams[node.IP][routeHost] = append(workerHostUpstreams[node.IP][routeHost], workerUpstream)
					}
				}

				// Determine reachable upstream port on the worker host:
				// If the container published a public host port on the worker, route to it.
				// Otherwise, route to the worker node's Caddy Ingress on port 80.
				hasPublicHostPort := false
				if len(svc.Ports) > 0 {
					for _, portSpec := range svc.Ports {
						spec := strings.TrimSpace(portSpec)
						if idx := strings.Index(spec, "/"); idx != -1 {
							spec = spec[:idx]
						}
						parts := strings.Split(spec, ":")
						var bindHost, hostPort string
						if len(parts) == 2 {
							hostPort = strings.TrimSpace(parts[0])
						} else if len(parts) == 3 {
							bindHost = strings.TrimSpace(parts[0])
							hostPort = strings.TrimSpace(parts[1])
						}
						if hostPort != "" && bindHost != "127.0.0.1" && bindHost != "localhost" {
							if caddyPort == "" || caddyPort == defaultPort {
								targetPort = hostPort
								hasPublicHostPort = true
								break
							}
						}
					}
				}
				if !hasPublicHostPort {
					// No public host port published on the worker node.
					// Route traffic to the worker node's Caddy Ingress on port 80,
					// which locally routes the virtual host to the container IP.
					targetPort = "80"
				}
			}

			// Safety check: Prevent Caddy from reverse proxying to its own listening port 80/443 on the Manager host
			var mgrNode db.Node
			isLocalManagerHost := targetIP == "127.0.0.1" || targetIP == "localhost"
			if err := db.DB.Where("role = ? OR id = ?", "manager", "node-local-manager").First(&mgrNode).Error; err == nil && mgrNode.IP != "" {
				if mgrNode.IP == targetIP {
					isLocalManagerHost = true
				}
			}
			if isLocalManagerHost && (targetPort == "80" || targetPort == "443") {
				if t.ContainerIP != "" && t.ContainerIP != targetIP {
					targetIP = t.ContainerIP
					targetPort = defaultPort
				}
			}

			if targetIP == "" || targetIP == "invalid" {
				continue
			}

			if _, seen := hostUpstreams[routeHost]; !seen {
				hostOrder = append(hostOrder, routeHost)
			}

			upstreamAddr := fmt.Sprintf("%s:%s", targetIP, targetPort)
			// Deduplicate upstreams
			alreadyIn := false
			for _, u := range hostUpstreams[routeHost] {
				if u == upstreamAddr {
					alreadyIn = true
					break
				}
			}
			if !alreadyIn {
				hostUpstreams[routeHost] = append(hostUpstreams[routeHost], upstreamAddr)
			}

			// Record TLS preference
			if ingressTLS != "" {
				hostTLS[routeHost] = ingressTLS
			} else if ingressEmail != "" {
				hostTLS[routeHost] = ingressEmail
			}
			if caddyLB != "" {
				hostLBPolicy[routeHost] = caddyLB
			}
			if healthURI != "" {
				hostHealthURI[routeHost] = healthURI
			}
			if healthInterval != "" {
				hostHealthInterval[routeHost] = healthInterval
			}
			if healthTimeout != "" {
				hostHealthTimeout[routeHost] = healthTimeout
			}
		}
	}

	content := "# Gubernator Auto-Generated Caddyfile\n\n"
	wafConfig, _ := caddy.GetWAFConfig()

	for _, host := range hostOrder {
		upstreams := hostUpstreams[host]
		if len(upstreams) == 0 {
			continue
		}
		tlsDirective := ""

		tlsOpt := hostTLS[host]
		if tlsOpt == "internal" || (tlsOpt == "" && caddy.IsLocalDomain(host)) {
			tlsDirective = "\ttls internal\n"
		} else if tlsOpt == "off" || tlsOpt == "none" {
			// No TLS directive, user requested plain HTTP or explicit handling
			tlsDirective = ""
		} else if strings.Contains(tlsOpt, "@") {
			// ACME registration email specified (e.g. admin@fiware.app)
			tlsDirective = fmt.Sprintf("\ttls %s\n", tlsOpt)
		} else if tlsOpt != "" && tlsOpt != "letsencrypt" && tlsOpt != "auto" {
			tlsDirective = fmt.Sprintf("\ttls %s\n", tlsOpt)
		}

		// Determine WAF snippet for this route
		var routeOverride *db.ManagedRouteWAF
		if existingOverride, err := caddy.GetRouteWAF(host); err == nil && existingOverride != nil {
			routeOverride = existingOverride
		} else if composeEnabled, ok := hostWAFComposeEnabled[host]; ok {
			routeOverride = &db.ManagedRouteWAF{
				Host:         host,
				Enabled:      composeEnabled,
				Mode:         hostWAFComposeMode[host],
				OverriddenBy: "compose",
			}
		}

		wafSnippet := ""
		if wafConfig != nil {
			wafSnippet = caddy.BuildWAFSnippet(host, *wafConfig, routeOverride)
		}

		lbPolicy := hostLBPolicy[host]
		if lbPolicy == "" {
			lbPolicy = "round_robin"
		}
		healthURI := hostHealthURI[host]

		var proxyDirectives []string
		if len(upstreams) > 1 || lbPolicy != "round_robin" || healthURI != "" {
			proxyDirectives = append(proxyDirectives, fmt.Sprintf("\t\tlb_policy %s", lbPolicy))
			if healthURI != "" {
				if !strings.HasPrefix(healthURI, "/") {
					healthURI = "/" + healthURI
				}
				proxyDirectives = append(proxyDirectives, fmt.Sprintf("\t\thealth_uri %s", healthURI))
				interval := hostHealthInterval[host]
				if interval == "" {
					interval = "5s"
				}
				proxyDirectives = append(proxyDirectives, fmt.Sprintf("\t\thealth_interval %s", interval))
				timeout := hostHealthTimeout[host]
				if timeout == "" {
					timeout = "2s"
				}
				proxyDirectives = append(proxyDirectives, fmt.Sprintf("\t\thealth_timeout %s", timeout))
			}
		}

		proxyBlock := ""
		if len(proxyDirectives) > 0 {
			proxyBlock = fmt.Sprintf("\treverse_proxy %s {\n%s\n\t}\n", strings.Join(upstreams, " "), strings.Join(proxyDirectives, "\n"))
		} else {
			proxyBlock = fmt.Sprintf("\treverse_proxy %s\n", strings.Join(upstreams, " "))
		}

		content += fmt.Sprintf(
			"%s {\n%s%s%s}\n\n",
			host, tlsDirective, wafSnippet, proxyBlock,
		)
	}

	hasAnyRoute := len(hostOrder) > 0

	// Expose Praetorian Guard (OpenBao UI/API) over Caddy when Secrets module is enabled and running
	if db.IsModuleSecretsEnabled() && secrets.IsVaultRunning() {
		vaultHost := secrets.VaultDNSName()
		vaultIP := secrets.VaultContainerIP()
		if vaultIP == "" {
			vaultIP = "127.0.0.1"
		}
		vaultTLS := ""
		if caddy.IsLocalDomain(vaultHost) {
			vaultTLS = "\ttls internal\n"
		}
		content += fmt.Sprintf(
			"# The Praetorian Guard (OpenBao Secrets Vault)\n%s {\n%s\treverse_proxy %s:%s\n}\n\n",
			vaultHost, vaultTLS, vaultIP, secrets.VaultPort,
		)
		hasAnyRoute = true
	}

	// If no reverse proxy rules were generated, write a default block so Caddy starts cleanly.
	if !hasAnyRoute {
		content += ":80 {\n\trespond \"Gubernator Caddy Ingress is running!\" 200\n}\n"
	}

	caddyfilePath := caddy.CaddyfilePath()
	if err := os.MkdirAll(filepath.Dir(caddyfilePath), 0755); err != nil {
		slog.Error("failed to create Caddy directory", "err", err)
		return err
	}

	// Build worker Caddyfiles first so during sync rollouts Workers are reloaded BEFORE Manager!
	syncWorkers := func(wait bool) {
		var wg sync.WaitGroup
		for workerIP, hostMap := range workerHostUpstreams {
			workerBody := "# Gubernator Auto-Generated Worker Caddyfile\n\n"
			for _, host := range hostOrder {
				wUpstreams := hostMap[host]
				if len(wUpstreams) == 0 {
					continue
				}
				tlsDirective := ""
				tlsOpt := hostTLS[host]
				if tlsOpt == "internal" || (tlsOpt == "" && caddy.IsLocalDomain(host)) {
					tlsDirective = "\ttls internal\n"
				} else if tlsOpt == "off" || tlsOpt == "none" {
					tlsDirective = ""
				} else if strings.Contains(tlsOpt, "@") {
					tlsDirective = fmt.Sprintf("\ttls %s\n", tlsOpt)
				} else if tlsOpt != "" && tlsOpt != "letsencrypt" && tlsOpt != "auto" {
					tlsDirective = fmt.Sprintf("\ttls %s\n", tlsOpt)
				}
				upstreamJoined := strings.Join(wUpstreams, " ")
				workerBody += fmt.Sprintf("http://%s {\n\treverse_proxy %s\n}\n\n", host, upstreamJoined)
				workerBody += fmt.Sprintf("%s {\n%s\treverse_proxy %s\n}\n\n", host, tlsDirective, upstreamJoined)
			}
			if wait {
				wg.Add(1)
				go func(ip, body string) {
					defer wg.Done()
					syncWorkerCaddyfile(ip, body)
				}(workerIP, workerBody)
			} else {
				go syncWorkerCaddyfile(workerIP, workerBody)
			}
		}
		if wait {
			wg.Wait()
		}
	}

	if syncWorkersFirst {
		syncWorkers(true)
	}

	if err := os.WriteFile(caddyfilePath, []byte(content), 0644); err != nil {
		slog.Error("failed to write Caddyfile", "err", err)
		return err
	}

	slog.Info("aqueducts: generated new Caddyfile")
	var reloadErr error
	if err := caddy.ReloadConfig(); err != nil {
		slog.Warn("aqueducts: Caddy reload failed", "err", err)
		reloadErr = err
	}

	if !syncWorkersFirst {
		syncWorkers(false)
	}
	return reloadErr
}

// syncWorkerCaddyfile updates the Caddyfile inside gbnt-caddy-conf volume on a remote worker node
// and reloads gbnt-caddy via SSH.
func syncWorkerCaddyfile(workerIP, caddyfileContent string) {
	if workerIP == "" || workerIP == "127.0.0.1" || workerIP == "localhost" {
		return
	}
	sshArgs := []string{"-o", "UserKnownHostsFile=/dev/null", "-o", "StrictHostKeyChecking=no", "-o", "ConnectTimeout=5"}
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

	remoteCmd := "sudo docker run --rm -i -v gbnt-caddy-conf:/data alpine:latest sh -c 'cat > /data/Caddyfile' && sudo docker exec gbnt-caddy caddy reload --config /etc/caddy/Caddyfile 2>/dev/null || true"
	args := append(append([]string{}, sshArgs...), fmt.Sprintf("ubuntu@%s", workerIP), remoteCmd)
	cmd := exec.Command("ssh", args...)
	cmd.Stdin = strings.NewReader(caddyfileContent)
	if err := cmd.Run(); err != nil {
		slog.Debug("aqueducts: worker Caddyfile sync skipped or failed", "worker_ip", workerIP, "err", err)
	} else {
		slog.Info("aqueducts: synchronized and reloaded Caddyfile on worker node", "worker_ip", workerIP)
	}
}
