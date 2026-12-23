package secrets

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/gubernator-org/gubernator/internal/db"
)

const (
	// VaultContainerName is the managed OpenBao Docker container name.
	VaultContainerName = "gbnt-praetorian-vault"
	// DefaultVaultImage is the default OpenBao container image.
	DefaultVaultImage = "openbao/openbao:latest"
	// VaultPort is the OpenBao HTTP API / UI port.
	VaultPort = "8200"
	// VaultVolumeName is the persistent Docker volume for OpenBao data.
	VaultVolumeName = "gbnt-praetorian-vault-data"
	// VaultNetworkName is the shared cluster Docker network.
	VaultNetworkName = "gbnt-net"
	// VaultKVPrefix is the KV v2 mount path prefix inside OpenBao.
	VaultKVPrefix = "secret/data/gubernator"
)

// VaultImage returns the configured OpenBao image (overridable via GBNT_OPENBAO_IMAGE).
func VaultImage() string {
	if img := strings.TrimSpace(os.Getenv("GBNT_OPENBAO_IMAGE")); img != "" {
		return img
	}
	return DefaultVaultImage
}

// VaultDNSName returns the cluster DNS hostname for OpenBao (e.g., vault.gbnt.local).
func VaultDNSName() string {
	return fmt.Sprintf("vault.%s", db.GetClusterDomain())
}

// VaultHTTPURL returns the internal HTTP endpoint for apps inside the cluster.
func VaultHTTPURL() string {
	return fmt.Sprintf("http://%s:%s", VaultDNSName(), VaultPort)
}

// VaultIngressURL returns the Caddy HTTPS reverse-proxy URL for OpenBao UI.
func VaultIngressURL() string {
	return fmt.Sprintf("https://%s", VaultDNSName())
}

// GetOrCreateVaultToken retrieves and decrypts the persisted OpenBao root token from ClusterConfig,
// generating and encrypting a new 256-bit token if one does not exist yet.
func GetOrCreateVaultToken() (string, error) {
	if db.DB == nil {
		return "", fmt.Errorf("database is not initialized")
	}
	var cfg db.ClusterConfig
	if err := db.DB.First(&cfg, "id = ?", "global").Error; err != nil {
		return "", fmt.Errorf("load cluster config: %w", err)
	}
	if cfg.VaultRootTokenEnc != "" {
		tok, err := DecryptValue(cfg.VaultRootTokenEnc)
		if err == nil && strings.TrimSpace(tok) != "" {
			return tok, nil
		}
		slog.Warn("praetorian guard: failed to decrypt existing vault root token, regenerating", "err", err)
	}

	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generate vault root token: %w", err)
	}
	token := "bao-" + hex.EncodeToString(raw)
	enc, err := EncryptValue(token)
	if err != nil {
		return "", fmt.Errorf("encrypt vault root token: %w", err)
	}
	if err := db.DB.Model(&db.ClusterConfig{}).Where("id = ?", "global").Update("vault_root_token_enc", enc).Error; err != nil {
		return "", fmt.Errorf("persist vault root token: %w", err)
	}
	return token, nil
}

// IsVaultRunning reports whether the managed OpenBao container is currently running.
func IsVaultRunning() bool {
	out, err := exec.Command("docker", "inspect", "-f", "{{.State.Running}}", VaultContainerName).Output()
	if err != nil {
		return false
	}
	return strings.TrimSpace(string(out)) == "true"
}

// VaultContainerIP returns the IP address of the OpenBao container on gbnt-net (if available).
func VaultContainerIP() string {
	out, err := exec.Command(
		"docker", "inspect", "-f",
		fmt.Sprintf("{{with index .NetworkSettings.Networks %q}}{{.IPAddress}}{{end}}", VaultNetworkName),
		VaultContainerName,
	).Output()
	if err != nil {
		return ""
	}
	ip := strings.TrimSpace(string(out))
	if ip != "" {
		return ip
	}
	out2, err2 := exec.Command("docker", "inspect", "-f", "{{range .NetworkSettings.Networks}}{{.IPAddress}}{{end}}", VaultContainerName).Output()
	if err2 != nil {
		return ""
	}
	return strings.TrimSpace(string(out2))
}

func vaultAPIBase() string {
	if ip := VaultContainerIP(); ip != "" {
		return fmt.Sprintf("http://%s:%s", ip, VaultPort)
	}
	return fmt.Sprintf("http://127.0.0.1:%s", VaultPort)
}

func ensureVaultNetwork() error {
	if err := exec.Command("docker", "network", "inspect", VaultNetworkName).Run(); err == nil {
		return nil
	}
	out, err := exec.Command("docker", "network", "create", VaultNetworkName).CombinedOutput()
	if err != nil {
		return fmt.Errorf("create network %s: %s (%w)", VaultNetworkName, strings.TrimSpace(string(out)), err)
	}
	return nil
}

// EnableVault starts the OpenBao container on gbnt-net, waits for health, and syncs all SQLite secrets.
func EnableVault() error {
	if err := ensureVaultNetwork(); err != nil {
		return err
	}
	token, err := GetOrCreateVaultToken()
	if err != nil {
		return err
	}

	// Replace any stale container cleanly (persistent volume preserves OpenBao state if needed)
	_ = exec.Command("docker", "rm", "-f", VaultContainerName).Run()

	image := VaultImage()
	args := []string{
		"run", "-d",
		"--name", VaultContainerName,
		"--restart", "unless-stopped",
		"--network", VaultNetworkName,
		"--network-alias", "vault",
		"--network-alias", "secrets",
		"--cap-add=IPC_LOCK",
		"-p", VaultPort + ":" + VaultPort,
		"-v", VaultVolumeName + ":/openbao/file",
		"-e", "BAO_DEV_ROOT_TOKEN_ID=" + token,
		"-e", "BAO_DEV_LISTEN_ADDRESS=0.0.0.0:" + VaultPort,
		"-e", "BAO_ADDR=http://127.0.0.1:" + VaultPort,
		image,
		"server", "-dev",
		"-dev-root-token-id=" + token,
		"-dev-listen-address=0.0.0.0:" + VaultPort,
	}

	out, err := exec.Command("docker", args...).CombinedOutput()
	if err != nil {
		return fmt.Errorf("failed to start OpenBao (%s): %s (%w)", image, strings.TrimSpace(string(out)), err)
	}

	// Poll health endpoint up to 15 seconds
	client := &http.Client{Timeout: 2 * time.Second}
	deadline := time.Now().Add(15 * time.Second)
	ready := false
	for time.Now().Before(deadline) {
		for _, candidate := range []string{"http://127.0.0.1:" + VaultPort, vaultAPIBase()} {
			resp, hErr := client.Get(candidate + "/v1/sys/health")
			if hErr == nil {
				_ = resp.Body.Close()
				if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode == 473 {
					ready = true
					break
				}
			}
		}
		if ready {
			break
		}
		time.Sleep(500 * time.Millisecond)
	}
	if !ready {
		slog.Warn("praetorian guard: OpenBao started but health endpoint not yet ready within 15s")
		return nil
	}

	if count, syncErr := SyncAllToOpenBao(); syncErr != nil {
		slog.Warn("praetorian guard: initial sync to OpenBao had errors", "err", syncErr)
	} else {
		slog.Info("praetorian guard: OpenBao ready and synced", "secrets_synced", count, "dns", VaultDNSName())
	}
	return nil
}

// DisableVault stops and removes the OpenBao container while preserving encrypted secrets in SQLite.
func DisableVault() error {
	_ = exec.Command("docker", "rm", "-f", VaultContainerName).Run()
	if db.DB != nil {
		_ = db.DB.Model(&db.PraetorianSecret{}).Where("1 = 1").Update("synced_to_bao", false).Error
	}
	slog.Info("praetorian guard: OpenBao container stopped (encrypted SQLite secrets preserved)")
	return nil
}

func vaultRequest(method, path string, body interface{}) (*http.Response, error) {
	token, err := GetOrCreateVaultToken()
	if err != nil {
		return nil, err
	}
	var reader io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		reader = bytes.NewReader(raw)
	}

	client := &http.Client{Timeout: 4 * time.Second}
	var lastErr error
	for _, base := range []string{"http://127.0.0.1:" + VaultPort, vaultAPIBase()} {
		req, err := http.NewRequest(method, base+path, reader)
		if err != nil {
			lastErr = err
			continue
		}
		req.Header.Set("X-Vault-Token", token)
		if body != nil {
			req.Header.Set("Content-Type", "application/json")
			// Rewind reader in case of retry
			if br, ok := reader.(*bytes.Reader); ok {
				_, _ = br.Seek(0, io.SeekStart)
			}
		}
		resp, err := client.Do(req)
		if err == nil {
			return resp, nil
		}
		lastErr = err
	}
	return nil, lastErr
}

func encodeSecretPath(name string) string {
	parts := strings.Split(strings.Trim(name, "/"), "/")
	for i, p := range parts {
		parts[i] = url.PathEscape(p)
	}
	return strings.Join(parts, "/")
}

// SyncSecretToOpenBao writes a secret value into OpenBao KV v2 at secret/data/gubernator/<name>.
func SyncSecretToOpenBao(name, plaintext string) error {
	if !IsVaultRunning() {
		return fmt.Errorf("OpenBao container is not running")
	}
	payload := map[string]interface{}{
		"data": map[string]string{
			"value": plaintext,
		},
	}
	resp, err := vaultRequest(http.MethodPost, "/v1/"+VaultKVPrefix+"/"+encodeSecretPath(name), payload)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fmt.Errorf("OpenBao write HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return nil
}

// GetSecretFromOpenBao fetches a secret value from OpenBao KV v2.
func GetSecretFromOpenBao(name string) (string, error) {
	if !IsVaultRunning() {
		return "", fmt.Errorf("OpenBao container is not running")
	}
	resp, err := vaultRequest(http.MethodGet, "/v1/"+VaultKVPrefix+"/"+encodeSecretPath(name), nil)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("OpenBao read HTTP %d", resp.StatusCode)
	}
	var parsed struct {
		Data struct {
			Data struct {
				Value string `json:"value"`
			} `json:"data"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return "", err
	}
	return parsed.Data.Data.Value, nil
}

// DeleteSecretFromOpenBao deletes a secret and its metadata from OpenBao KV v2.
func DeleteSecretFromOpenBao(name string) error {
	if !IsVaultRunning() {
		return nil
	}
	metaPath := strings.Replace(VaultKVPrefix, "/data/", "/metadata/", 1)
	resp, err := vaultRequest(http.MethodDelete, "/v1/"+metaPath+"/"+encodeSecretPath(name), nil)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode >= 400 && resp.StatusCode != http.StatusNotFound {
		return fmt.Errorf("OpenBao delete HTTP %d", resp.StatusCode)
	}
	return nil
}

// SyncAllToOpenBao decrypts every PraetorianSecret in SQLite and pushes it into OpenBao KV v2.
func SyncAllToOpenBao() (int, error) {
	if db.DB == nil {
		return 0, fmt.Errorf("database is not initialized")
	}
	if !IsVaultRunning() {
		return 0, fmt.Errorf("OpenBao container is not running")
	}
	var rows []db.PraetorianSecret
	if err := db.DB.Order("name asc").Find(&rows).Error; err != nil {
		return 0, err
	}
	synced := 0
	var firstErr error
	for _, s := range rows {
		val, err := DecryptValue(s.EncryptedValue)
		if err != nil {
			if firstErr == nil {
				firstErr = fmt.Errorf("decrypt %s: %w", s.Name, err)
			}
			continue
		}
		if err := SyncSecretToOpenBao(s.Name, val); err != nil {
			_ = db.DB.Model(&db.PraetorianSecret{}).Where("id = ?", s.ID).Update("synced_to_bao", false).Error
			if firstErr == nil {
				firstErr = fmt.Errorf("sync %s: %w", s.Name, err)
			}
			continue
		}
		_ = db.DB.Model(&db.PraetorianSecret{}).Where("id = ?", s.ID).Update("synced_to_bao", true).Error
		synced++
	}
	return synced, firstErr
}

// TestVaultConnection probes OpenBao's /v1/sys/health endpoint and returns status, latency, and version.
func TestVaultConnection() (ok bool, latencyMs int64, version string, err error) {
	if !IsVaultRunning() {
		return false, 0, "", fmt.Errorf("OpenBao container is not running")
	}
	start := time.Now()
	client := &http.Client{Timeout: 3 * time.Second}
	var lastErr error
	for _, base := range []string{"http://127.0.0.1:" + VaultPort, vaultAPIBase()} {
		resp, reqErr := client.Get(base + "/v1/sys/health")
		if reqErr != nil {
			lastErr = reqErr
			continue
		}
		var health struct {
			Initialized bool   `json:"initialized"`
			Sealed      bool   `json:"sealed"`
			Version     string `json:"version"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&health)
		_ = resp.Body.Close()
		latencyMs = time.Since(start).Milliseconds()
		return resp.StatusCode == http.StatusOK && !health.Sealed, latencyMs, health.Version, nil
	}
	return false, time.Since(start).Milliseconds(), "", lastErr
}
