package docker

import (
	"bytes"
	"crypto/tls"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/gubernator-org/gubernator/internal/db"
	"github.com/gubernator-org/gubernator/internal/storage"
)

// ImagePullRequest specifies parameters for pulling an image from Docker Hub or a private/local registry.
type ImagePullRequest struct {
	Image      string `json:"image" binding:"required"`
	RegistryID string `json:"registry_id"`
	NodeID     string `json:"node_id"` // "manager", worker ID, or "all"
}

// ImagePushRequest specifies parameters for tagging and pushing a host image to a registry.
type ImagePushRequest struct {
	SourceImage string `json:"source_image" binding:"required"`
	TargetImage string `json:"target_image"`
	RegistryID  string `json:"registry_id"`
	NodeID      string `json:"node_id"` // default "manager"
}

// ImageTransferResult summarizes a pull, push, or tarball upload operation.
type ImageTransferResult struct {
	Success  bool              `json:"success"`
	Image    string            `json:"image"`
	Images   []string          `json:"images,omitempty"`
	Digest   string            `json:"digest,omitempty"`
	NodeID   string            `json:"node_id"`
	Nodes    map[string]string `json:"nodes,omitempty"`
	Duration string            `json:"duration"`
	Logs     []string          `json:"logs"`
	Error    string            `json:"error,omitempty"`
}

// RegistryTestResult summarizes a registry connectivity and authentication test.
type RegistryTestResult struct {
	OK        bool   `json:"ok"`
	Registry  string `json:"registry"`
	LatencyMs int64  `json:"latency_ms"`
	Message   string `json:"message"`
}

// RegistryCatalogEntry represents a repository and its tags from a Registry HTTP API v2 endpoint.
type RegistryCatalogEntry struct {
	Repository string   `json:"repository"`
	Tags       []string `json:"tags"`
}

func registryVaultKey() string {
	if env := strings.TrimSpace(os.Getenv("GBNT_VAULT_KEY")); env != "" {
		return env
	}
	if db.DB != nil {
		if tok := strings.TrimSpace(db.GetAPIToken()); tok != "" {
			return tok
		}
	}
	return "gubernator-default-registry-vault-key"
}

func encryptRegistrySecret(plaintext string) (string, error) {
	if plaintext == "" {
		return "", nil
	}
	var buf bytes.Buffer
	if err := storage.EncryptStream(strings.NewReader(plaintext), &buf, registryVaultKey()); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes()), nil
}

func decryptRegistrySecret(encoded string) (string, error) {
	if encoded == "" {
		return "", nil
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", fmt.Errorf("decode registry secret: %w", err)
	}
	var buf bytes.Buffer
	if err := storage.DecryptStream(bytes.NewReader(raw), &buf, registryVaultKey()); err != nil {
		return "", err
	}
	return buf.String(), nil
}

func registrySecretHint(secret string) string {
	s := strings.TrimSpace(secret)
	if s == "" {
		return "(anonymous)"
	}
	if len(s) <= 8 {
		return "****"
	}
	return s[:4] + "..." + s[len(s)-4:]
}

// NormalizeRegistryURL strips scheme and trailing slashes so Docker CLI & auths map match cleanly.
func NormalizeRegistryURL(raw string) string {
	u := strings.TrimSpace(raw)
	u = strings.TrimPrefix(u, "https://")
	u = strings.TrimPrefix(u, "http://")
	u = strings.TrimRight(u, "/")
	if u == "" || strings.EqualFold(u, "hub.docker.com") || strings.EqualFold(u, "index.docker.io") {
		return "docker.io"
	}
	return u
}

func dockerAuthServerKey(registryURL string) string {
	norm := NormalizeRegistryURL(registryURL)
	if norm == "docker.io" {
		return "https://index.docker.io/v1/"
	}
	return norm
}

// CreateRegistryCredential encrypts and stores a new RegistryCredential.
func CreateRegistryCredential(name, registryURL, provider, username, secret string, insecureHTTP, isDefault bool) (*db.RegistryCredential, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return nil, errors.New("registry alias name is required")
	}
	normURL := NormalizeRegistryURL(registryURL)
	provider = strings.ToLower(strings.TrimSpace(provider))
	if provider == "" {
		switch {
		case normURL == "docker.io":
			provider = "dockerhub"
		case strings.Contains(normURL, "ghcr.io"):
			provider = "ghcr"
		case strings.Contains(normURL, "gitlab"):
			provider = "gitlab"
		case strings.Contains(normURL, "localhost") || strings.Contains(normURL, ".local") || insecureHTTP:
			provider = "local"
		default:
			provider = "custom"
		}
	}

	enc, err := encryptRegistrySecret(secret)
	if err != nil {
		return nil, fmt.Errorf("encrypt registry secret: %w", err)
	}

	if isDefault {
		_ = db.DB.Model(&db.RegistryCredential{}).Where("is_default = ?", true).Update("is_default", false).Error
	}

	cred := &db.RegistryCredential{
		ID:              "reg-" + uuid.New().String()[:8],
		Name:            name,
		RegistryURL:     normURL,
		Provider:        provider,
		Username:        strings.TrimSpace(username),
		EncryptedSecret: enc,
		SecretHint:      registrySecretHint(secret),
		InsecureHTTP:    insecureHTTP,
		IsDefault:       isDefault,
	}
	if err := db.DB.Create(cred).Error; err != nil {
		return nil, fmt.Errorf("save registry credential: %w", err)
	}
	return cred, nil
}

// ListRegistryCredentials returns all stored registry credentials (without secrets).
func ListRegistryCredentials() ([]db.RegistryCredential, error) {
	creds := make([]db.RegistryCredential, 0)
	if err := db.DB.Order("is_default desc, name asc").Find(&creds).Error; err != nil {
		return nil, err
	}
	return creds, nil
}

// DeleteRegistryCredential removes a RegistryCredential by ID or Name.
func DeleteRegistryCredential(idOrName string) error {
	res := db.DB.Where("id = ? OR name = ?", idOrName, idOrName).Delete(&db.RegistryCredential{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return fmt.Errorf("registry credential %q not found", idOrName)
	}
	return nil
}

// ResolveRegistryCredential looks up a credential by ID, Name, or matching RegistryURL prefix of an image reference.
func ResolveRegistryCredential(idOrName, imageRef string) (*db.RegistryCredential, error) {
	if db.DB == nil {
		return nil, nil
	}
	idOrName = strings.TrimSpace(idOrName)
	if idOrName != "" {
		var cred db.RegistryCredential
		if err := db.DB.Where("id = ? OR name = ?", idOrName, idOrName).First(&cred).Error; err != nil {
			return nil, fmt.Errorf("registry credential %q not found", idOrName)
		}
		return &cred, nil
	}

	// Auto-match by image registry prefix (e.g. "registry.gbnt.local/app:v1" -> registry.gbnt.local)
	if imageRef != "" {
		var all []db.RegistryCredential
		_ = db.DB.Find(&all).Error
		firstSeg := ""
		if parts := strings.SplitN(imageRef, "/", 2); len(parts) == 2 && (strings.Contains(parts[0], ".") || strings.Contains(parts[0], ":") || parts[0] == "localhost") {
			firstSeg = parts[0]
		} else {
			firstSeg = "docker.io"
		}
		for i := range all {
			if strings.EqualFold(all[i].RegistryURL, firstSeg) {
				return &all[i], nil
			}
		}
	}
	return nil, nil
}

// prepareDockerConfigDir writes an ephemeral 0700 Docker config directory with base64 auth for the credential.
func prepareDockerConfigDir(cred *db.RegistryCredential) (configDir string, cleanup func(), err error) {
	cleanup = func() {}
	if cred == nil || cred.Username == "" || cred.EncryptedSecret == "" {
		return "", cleanup, nil
	}
	secret, err := decryptRegistrySecret(cred.EncryptedSecret)
	if err != nil {
		return "", cleanup, err
	}
	dir, err := os.MkdirTemp("", "gbnt-docker-cfg-*")
	if err != nil {
		return "", cleanup, err
	}
	cleanup = func() { _ = os.RemoveAll(dir) }

	authToken := base64.StdEncoding.EncodeToString([]byte(cred.Username + ":" + secret))
	cfg := map[string]interface{}{
		"auths": map[string]interface{}{
			dockerAuthServerKey(cred.RegistryURL): map[string]string{
				"auth": authToken,
			},
		},
	}
	data, _ := json.MarshalIndent(cfg, "", "  ")
	if err := os.WriteFile(filepath.Join(dir, "config.json"), data, 0600); err != nil {
		cleanup()
		return "", func() {}, err
	}
	return dir, cleanup, nil
}

// registryHTTPClient returns an HTTP client honoring InsecureHTTP.
func registryHTTPClient(insecure bool) *http.Client {
	tr := &http.Transport{
		TLSClientConfig: &tls.Config{InsecureSkipVerify: insecure}, // #nosec G402 -- explicit user toggle for local/self-signed registries
	}
	return &http.Client{Transport: tr, Timeout: 10 * time.Second}
}

func registryBaseURL(cred *db.RegistryCredential) string {
	scheme := "https"
	if cred.InsecureHTTP {
		scheme = "http"
	}
	return fmt.Sprintf("%s://%s", scheme, NormalizeRegistryURL(cred.RegistryURL))
}

// TestRegistryLogin validates connectivity and optional authentication against a registry.
func TestRegistryLogin(registryURL, username, secret string, insecureHTTP bool) (*RegistryTestResult, error) {
	normURL := NormalizeRegistryURL(registryURL)
	start := time.Now()

	// If credentials are provided and docker CLI is available, verify with ephemeral docker login
	if strings.TrimSpace(username) != "" && strings.TrimSpace(secret) != "" {
		tmpDir, err := os.MkdirTemp("", "gbnt-reg-test-*")
		if err == nil {
			defer func() { _ = os.RemoveAll(tmpDir) }()
			serverArg := normURL
			if normURL == "docker.io" {
				serverArg = "https://index.docker.io/v1/"
			}
			cmd := exec.Command("docker", "--config", tmpDir, "login", "--username", username, "--password-stdin", serverArg)
			cmd.Stdin = strings.NewReader(secret)
			var stdout, stderr bytes.Buffer
			cmd.Stdout = &stdout
			cmd.Stderr = &stderr
			runErr := cmd.Run()
			lat := time.Since(start).Milliseconds()
			if runErr == nil {
				return &RegistryTestResult{OK: true, Registry: normURL, LatencyMs: lat, Message: "Login Succeeded"}, nil
			}
			msg := strings.TrimSpace(stderr.String())
			if msg == "" {
				msg = runErr.Error()
			}
			return &RegistryTestResult{OK: false, Registry: normURL, LatencyMs: lat, Message: msg}, nil
		}
	}

	// Anonymous / HTTP v2 ping check
	cred := &db.RegistryCredential{RegistryURL: normURL, InsecureHTTP: insecureHTTP}
	v2URL := registryBaseURL(cred) + "/v2/"
	if normURL == "docker.io" {
		v2URL = "https://registry-1.docker.io/v2/"
	}
	req, _ := http.NewRequest(http.MethodGet, v2URL, nil)
	if username != "" && secret != "" {
		req.SetBasicAuth(username, secret)
	}
	resp, err := registryHTTPClient(insecureHTTP).Do(req)
	lat := time.Since(start).Milliseconds()
	if err != nil {
		return &RegistryTestResult{OK: false, Registry: normURL, LatencyMs: lat, Message: err.Error()}, nil
	}
	_ = resp.Body.Close()
	if resp.StatusCode == http.StatusOK || resp.StatusCode == http.StatusUnauthorized {
		return &RegistryTestResult{OK: true, Registry: normURL, LatencyMs: lat, Message: fmt.Sprintf("Registry reachable (HTTP %d)", resp.StatusCode)}, nil
	}
	return &RegistryTestResult{OK: false, Registry: normURL, LatencyMs: lat, Message: fmt.Sprintf("Unexpected HTTP %d", resp.StatusCode)}, nil
}

// TestRegistryByID tests a saved credential by ID or Name.
func TestRegistryByID(idOrName string) (*RegistryTestResult, error) {
	cred, err := ResolveRegistryCredential(idOrName, "")
	if err != nil {
		return nil, err
	}
	secret, err := decryptRegistrySecret(cred.EncryptedSecret)
	if err != nil {
		return nil, err
	}
	return TestRegistryLogin(cred.RegistryURL, cred.Username, secret, cred.InsecureHTTP)
}

// SyncRegistryToCluster configures docker login across Manager and/or Worker nodes using stdin piping.
func SyncRegistryToCluster(idOrName, targetNode string) (map[string]string, error) {
	cred, err := ResolveRegistryCredential(idOrName, "")
	if err != nil {
		return nil, err
	}
	secret, err := decryptRegistrySecret(cred.EncryptedSecret)
	if err != nil {
		return nil, err
	}
	if cred.Username == "" || secret == "" {
		return nil, errors.New("registry credential has no username/password to sync")
	}

	serverArg := cred.RegistryURL
	if serverArg == "docker.io" {
		serverArg = "https://index.docker.io/v1/"
	}
	b64Pass := base64.StdEncoding.EncodeToString([]byte(secret))
	script := fmt.Sprintf("printf '%%s' '%s' | base64 -d | docker login --username '%s' --password-stdin '%s'",
		b64Pass, strings.ReplaceAll(cred.Username, "'", "'\\''"), strings.ReplaceAll(serverArg, "'", "'\\''"))

	nodes := resolveNodes(targetNode)
	results := make(map[string]string, len(nodes))
	for _, n := range nodes {
		out, rerr := storage.ExecuteRemoteScript(n.IP, script)
		if rerr != nil {
			results[nodeDisplayName(n)] = "error: " + rerr.Error()
		} else {
			if strings.TrimSpace(out) == "" {
				out = "Login Succeeded"
			}
			results[nodeDisplayName(n)] = out
		}
	}
	return results, nil
}

// BrowseRegistryCatalog lists repositories and tags from a Registry HTTP API v2 server.
func BrowseRegistryCatalog(idOrName string) ([]RegistryCatalogEntry, error) {
	cred, err := ResolveRegistryCredential(idOrName, "")
	if err != nil {
		return nil, err
	}
	if cred.RegistryURL == "docker.io" {
		return nil, errors.New("catalog listing is only supported for private/local Registry v2 servers (not docker.io root)")
	}
	secret, err := decryptRegistrySecret(cred.EncryptedSecret)
	if err != nil {
		return nil, err
	}
	return BrowseRegistryCatalogDirect(registryBaseURL(cred), cred.Username, secret, cred.InsecureHTTP)
}

// BrowseRegistryCatalogDirect queries /v2/_catalog and /v2/<repo>/tags/list against any v2 base URL.
func BrowseRegistryCatalogDirect(baseURL, username, secret string, insecure bool) ([]RegistryCatalogEntry, error) {
	baseURL = strings.TrimRight(baseURL, "/")
	client := registryHTTPClient(insecure)

	doGet := func(path string) (*http.Response, error) {
		req, err := http.NewRequest(http.MethodGet, baseURL+path, nil)
		if err != nil {
			return nil, err
		}
		if username != "" && secret != "" {
			req.SetBasicAuth(username, secret)
		}
		return client.Do(req)
	}

	resp, err := doGet("/v2/_catalog?n=100")
	if err != nil {
		return nil, fmt.Errorf("registry catalog request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("registry returned HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}

	var catalog struct {
		Repositories []string `json:"repositories"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&catalog); err != nil {
		return nil, fmt.Errorf("decode catalog JSON: %w", err)
	}

	entries := make([]RegistryCatalogEntry, 0, len(catalog.Repositories))
	for _, repo := range catalog.Repositories {
		entry := RegistryCatalogEntry{Repository: repo, Tags: make([]string, 0)}
		tResp, terr := doGet(fmt.Sprintf("/v2/%s/tags/list", repo))
		if terr == nil {
			if tResp.StatusCode == http.StatusOK {
				var tagList struct {
					Tags []string `json:"tags"`
				}
				if json.NewDecoder(tResp.Body).Decode(&tagList) == nil && tagList.Tags != nil {
					entry.Tags = tagList.Tags
				}
			}
			_ = tResp.Body.Close()
		}
		entries = append(entries, entry)
	}
	return entries, nil
}

// PullImageFromRegistry pulls an image from Docker Hub or a configured registry onto one or all nodes.
func PullImageFromRegistry(req ImagePullRequest) (*ImageTransferResult, error) {
	start := time.Now()
	image := strings.TrimSpace(req.Image)
	if image == "" {
		return nil, errors.New("image is required")
	}
	if req.NodeID == "" {
		req.NodeID = "manager"
	}

	cred, err := ResolveRegistryCredential(req.RegistryID, image)
	if err != nil {
		return nil, err
	}
	// If user selected a non-docker.io credential and passed a bare repo name, prepend registry URL
	if cred != nil && cred.RegistryURL != "docker.io" && !strings.HasPrefix(image, cred.RegistryURL+"/") {
		first := strings.SplitN(image, "/", 2)[0]
		if !strings.Contains(first, ".") && !strings.Contains(first, ":") && first != "localhost" {
			image = cred.RegistryURL + "/" + image
		}
	}

	res := &ImageTransferResult{
		Image:  image,
		NodeID: req.NodeID,
		Nodes:  make(map[string]string),
		Logs:   make([]string, 0),
	}

	nodes := resolveNodes(req.NodeID)
	if len(nodes) == 0 {
		return nil, fmt.Errorf("no target nodes found for %q", req.NodeID)
	}

	var b64Pass string
	if cred != nil && cred.Username != "" && cred.EncryptedSecret != "" {
		if sec, derr := decryptRegistrySecret(cred.EncryptedSecret); derr == nil {
			b64Pass = base64.StdEncoding.EncodeToString([]byte(sec))
		}
	}

	for _, n := range nodes {
		name := nodeDisplayName(n)
		var script string
		if b64Pass != "" && cred != nil {
			serverArg := cred.RegistryURL
			if serverArg == "docker.io" {
				serverArg = "https://index.docker.io/v1/"
			}
			script = fmt.Sprintf(
				"CFG=$(mktemp -d) && trap 'rm -rf \"$CFG\"' EXIT && printf '%%s' '%s' | base64 -d | docker --config \"$CFG\" login --username '%s' --password-stdin '%s' >/dev/null && docker --config \"$CFG\" pull '%s'",
				b64Pass,
				strings.ReplaceAll(cred.Username, "'", "'\\''"),
				strings.ReplaceAll(serverArg, "'", "'\\''"),
				strings.ReplaceAll(image, "'", "'\\''"),
			)
		} else {
			script = fmt.Sprintf("docker pull '%s'", strings.ReplaceAll(image, "'", "'\\''"))
		}

		out, rerr := storage.ExecuteRemoteScript(n.IP, script)
		if out != "" {
			res.Logs = append(res.Logs, fmt.Sprintf("[%s] %s", name, strings.TrimSpace(out)))
		}
		if rerr != nil {
			res.Nodes[name] = "failed: " + rerr.Error()
			res.Error = rerr.Error()
		} else {
			res.Nodes[name] = "pulled"
		}
	}

	res.Duration = time.Since(start).Round(time.Millisecond).String()
	res.Success = res.Error == ""
	if res.Success {
		if dig, derr := exec.Command("docker", "image", "inspect", "--format", "{{if .RepoDigests}}{{index .RepoDigests 0}}{{end}}", image).Output(); derr == nil {
			res.Digest = strings.TrimSpace(string(dig))
		}
	}
	return res, nil
}

// ComputePushTarget computes the destination registry image reference for a push operation.
func ComputePushTarget(sourceImage, targetImage string, cred *db.RegistryCredential) string {
	target := strings.TrimSpace(targetImage)
	if target != "" {
		if cred != nil && cred.RegistryURL != "docker.io" && !strings.HasPrefix(target, cred.RegistryURL+"/") {
			return cred.RegistryURL + "/" + strings.TrimPrefix(target, "/")
		}
		return target
	}
	base := strings.TrimSpace(sourceImage)
	if cred == nil {
		return base
	}
	if cred.RegistryURL == "docker.io" {
		if !strings.Contains(base, "/") && cred.Username != "" {
			return cred.Username + "/" + base
		}
		return base
	}
	// Strip existing registry prefix if present
	parts := strings.SplitN(base, "/", 2)
	if len(parts) == 2 && (strings.Contains(parts[0], ".") || strings.Contains(parts[0], ":") || parts[0] == "localhost") {
		base = parts[1]
	}
	return cred.RegistryURL + "/" + base
}

// PushImageToRegistry tags (if needed) and pushes a local/host image to Docker Hub or a private/local registry.
func PushImageToRegistry(req ImagePushRequest) (*ImageTransferResult, error) {
	start := time.Now()
	src := strings.TrimSpace(req.SourceImage)
	if src == "" {
		return nil, errors.New("source_image is required")
	}
	if req.NodeID == "" {
		req.NodeID = "manager"
	}

	cred, err := ResolveRegistryCredential(req.RegistryID, req.TargetImage)
	if err != nil {
		return nil, err
	}
	target := ComputePushTarget(src, req.TargetImage, cred)
	if target == "" {
		return nil, errors.New("could not determine target image name for push")
	}

	res := &ImageTransferResult{
		Image:  target,
		NodeID: req.NodeID,
		Logs:   make([]string, 0),
	}

	nodes := resolveNodes(req.NodeID)
	if len(nodes) == 0 {
		return nil, fmt.Errorf("node %q not found", req.NodeID)
	}
	n := nodes[0]

	var b64Pass string
	if cred != nil && cred.Username != "" && cred.EncryptedSecret != "" {
		if sec, derr := decryptRegistrySecret(cred.EncryptedSecret); derr == nil {
			b64Pass = base64.StdEncoding.EncodeToString([]byte(sec))
		}
	}

	tagPrefix := ""
	if target != src {
		tagPrefix = fmt.Sprintf("docker tag '%s' '%s' && ",
			strings.ReplaceAll(src, "'", "'\\''"),
			strings.ReplaceAll(target, "'", "'\\''"))
	}

	var script string
	if b64Pass != "" && cred != nil {
		serverArg := cred.RegistryURL
		if serverArg == "docker.io" {
			serverArg = "https://index.docker.io/v1/"
		}
		script = fmt.Sprintf(
			"%sCFG=$(mktemp -d) && trap 'rm -rf \"$CFG\"' EXIT && printf '%%s' '%s' | base64 -d | docker --config \"$CFG\" login --username '%s' --password-stdin '%s' >/dev/null && docker --config \"$CFG\" push '%s'",
			tagPrefix,
			b64Pass,
			strings.ReplaceAll(cred.Username, "'", "'\\''"),
			strings.ReplaceAll(serverArg, "'", "'\\''"),
			strings.ReplaceAll(target, "'", "'\\''"),
		)
	} else {
		script = fmt.Sprintf("%sdocker push '%s'", tagPrefix, strings.ReplaceAll(target, "'", "'\\''"))
	}

	out, rerr := storage.ExecuteRemoteScript(n.IP, script)
	if out != "" {
		res.Logs = append(res.Logs, strings.TrimSpace(out))
	}
	res.Duration = time.Since(start).Round(time.Millisecond).String()
	if rerr != nil {
		res.Success = false
		res.Error = rerr.Error()
		return res, rerr
	}
	res.Success = true
	if dig, derr := exec.Command("docker", "image", "inspect", "--format", "{{if .RepoDigests}}{{index .RepoDigests 0}}{{end}}", target).Output(); derr == nil {
		res.Digest = strings.TrimSpace(string(dig))
	}
	return res, nil
}

var loadedImageRe = regexp.MustCompile(`Loaded image:\s+(\S+)`)

// LoadImageFromTarball loads a .tar or .tar.gz Docker archive into Docker on the Manager,
// optionally re-tags it, distributes to target worker(s)/all nodes, and optionally pushes to a registry.
func LoadImageFromTarball(tarPath, targetNode, targetTag, pushRegistryID, pushTargetTag string) (*ImageTransferResult, error) {
	start := time.Now()
	if tarPath == "" {
		return nil, errors.New("tarball path is required")
	}
	if targetNode == "" {
		targetNode = "manager"
	}

	cmd := exec.Command("docker", "load", "-i", tarPath)
	var outBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &outBuf
	if err := cmd.Run(); err != nil {
		return &ImageTransferResult{
			Success:  false,
			NodeID:   targetNode,
			Duration: time.Since(start).Round(time.Millisecond).String(),
			Logs:     []string{strings.TrimSpace(outBuf.String())},
			Error:    err.Error(),
		}, fmt.Errorf("docker load failed: %w (%s)", err, strings.TrimSpace(outBuf.String()))
	}

	output := strings.TrimSpace(outBuf.String())
	var loaded []string
	for _, m := range loadedImageRe.FindAllStringSubmatch(output, -1) {
		if len(m) >= 2 {
			loaded = append(loaded, m[1])
		}
	}

	res := &ImageTransferResult{
		Success: true,
		Images:  loaded,
		NodeID:  targetNode,
		Logs:    []string{output},
	}
	if len(loaded) > 0 {
		res.Image = loaded[0]
	}

	// Optional re-tag
	if targetTag != "" && len(loaded) > 0 {
		if terr := exec.Command("docker", "tag", loaded[0], targetTag).Run(); terr == nil {
			res.Image = targetTag
			res.Images = append(res.Images, targetTag)
			res.Logs = append(res.Logs, fmt.Sprintf("Tagged %s -> %s", loaded[0], targetTag))
		}
	}

	// Distribute to remote worker(s) when requested
	if targetNode != "manager" && targetNode != "node-local-manager" && res.Image != "" {
		distRes, derr := DistributeHostImage(ImageDistributeRequest{
			Image:      res.Image,
			TargetNode: targetNode,
		})
		if derr == nil && distRes != nil {
			res.Nodes = distRes.NodeResults
			for nodeName, status := range distRes.NodeResults {
				res.Logs = append(res.Logs, fmt.Sprintf("[%s] %s", nodeName, status))
			}
		} else if derr != nil {
			res.Logs = append(res.Logs, "Warning: distribution failed: "+derr.Error())
		}
	}

	// Optional post-load push to registry
	if pushRegistryID != "" && res.Image != "" {
		pushRes, perr := PushImageToRegistry(ImagePushRequest{
			SourceImage: res.Image,
			TargetImage: pushTargetTag,
			RegistryID:  pushRegistryID,
			NodeID:      "manager",
		})
		if perr != nil {
			res.Logs = append(res.Logs, "Warning: push failed: "+perr.Error())
		} else if pushRes != nil {
			res.Logs = append(res.Logs, fmt.Sprintf("Pushed to %s (%s)", pushRes.Image, pushRes.Digest))
			res.Digest = pushRes.Digest
		}
	}

	res.Duration = time.Since(start).Round(time.Millisecond).String()
	return res, nil
}

// ExportImageToWriter streams `docker save <image> | gzip` directly to w.
func ExportImageToWriter(targetNode, imageName string, w io.Writer) error {
	imageName = strings.TrimSpace(imageName)
	if imageName == "" {
		return errors.New("image name is required")
	}
	saveCmd := exec.Command("docker", "save", imageName)
	gzipCmd := exec.Command("gzip", "-1")

	pr, pw, err := os.Pipe()
	if err != nil {
		return err
	}
	saveCmd.Stdout = pw
	var saveErr bytes.Buffer
	saveCmd.Stderr = &saveErr
	gzipCmd.Stdin = pr
	gzipCmd.Stdout = w

	if err := saveCmd.Start(); err != nil {
		_ = pr.Close()
		_ = pw.Close()
		return err
	}
	if err := gzipCmd.Start(); err != nil {
		_ = pr.Close()
		_ = pw.Close()
		_ = saveCmd.Wait()
		return err
	}
	sErr := saveCmd.Wait()
	_ = pw.Close()
	gErr := gzipCmd.Wait()
	_ = pr.Close()

	if sErr != nil {
		return fmt.Errorf("docker save failed: %s", strings.TrimSpace(saveErr.String()))
	}
	return gErr
}

// BuildLocalRegistryCompose returns a ready-to-deploy Compose YAML for a private registry:2 behind Caddy.
func BuildLocalRegistryCompose(domain string) string {
	d := strings.TrimSpace(domain)
	if d == "" {
		d = "registry.gbnt.local"
	}
	return fmt.Sprintf(`name: gbnt-local-registry

services:
  registry:
    image: registry:2
    volumes:
      - /var/contenedores/gbnt-registry:/var/lib/registry
    environment:
      REGISTRY_STORAGE_DELETE_ENABLED: "true"
      REGISTRY_HTTP_ADDR: 0.0.0.0:5000
    labels:
      - "ingress.host=%s"
      - "gbnt.caddy.port=5000"
      - "gbnt.caddy.tls=internal"
      - "gbnt.deploy.strategy=recreate"
`, d)
}
