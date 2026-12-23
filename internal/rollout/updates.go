package rollout

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/gubernator-org/gubernator/internal/db"
	"github.com/gubernator-org/gubernator/internal/gitsync"
)

// ComposeUpdateStatus reports Layer 1 updates (local Compose draft or optional GitOps repo).
type ComposeUpdateStatus struct {
	HasUpdate     bool   `json:"has_update"`
	Source        string `json:"source"` // "local" or "gitops"
	CurrentHash   string `json:"current_hash,omitempty"`
	AvailableHash string `json:"available_hash,omitempty"`
	RemoteRepo    string `json:"remote_repo,omitempty"`
	RemoteBranch  string `json:"remote_branch,omitempty"`
	Message       string `json:"message,omitempty"`
}

// ImageUpdateStatus reports Layer 2 updates (Registry digest changes).
type ImageUpdateStatus struct {
	Service       string `json:"service"`
	Image         string `json:"image"`
	CurrentDigest string `json:"current_digest"`
	RemoteDigest  string `json:"remote_digest,omitempty"`
	HasUpdate     bool   `json:"has_update"`
	Error         string `json:"error,omitempty"`
}

// GitVolumeUpdateStatus reports Layer 3 updates (Git-backed volume commit changes).
type GitVolumeUpdateStatus struct {
	Service    string `json:"service"`
	Path       string `json:"path"`
	Repo       string `json:"repo"`
	Branch     string `json:"branch"`
	CurrentSHA string `json:"current_sha"`
	RemoteSHA  string `json:"remote_sha,omitempty"`
	HasUpdate  bool   `json:"has_update"`
	Error      string `json:"error,omitempty"`
}

// StackUpdateReport aggregates 3-layer update checks for a Stack.
type StackUpdateReport struct {
	StackID          string                  `json:"stack_id"`
	StackName        string                  `json:"stack_name"`
	CurrentRevision  int                     `json:"current_revision"`
	CheckedAt        time.Time               `json:"checked_at"`
	HasAnyUpdate     bool                    `json:"has_any_update"`
	ComposeUpdate    ComposeUpdateStatus     `json:"compose_update"`
	ImageUpdates     []ImageUpdateStatus     `json:"image_updates"`
	GitVolumeUpdates []GitVolumeUpdateStatus `json:"git_volume_updates"`
}

// RegistryDigestFn is a seam for testing remote manifest digest checks without network access.
var RegistryDigestFn = fetchRemoteRegistryDigest

// CheckStackUpdates inspects Layer 1 (Compose), Layer 2 (Registry Digests), and Layer 3 (Git Volumes) concurrently.
func CheckStackUpdates(stackIDOrName string) (*StackUpdateReport, error) {
	stack, err := ResolveStack(stackIDOrName)
	if err != nil {
		return nil, err
	}

	report := &StackUpdateReport{
		StackID:          stack.ID,
		StackName:        stack.Name,
		CurrentRevision:  stack.CurrentRevision,
		CheckedAt:        time.Now(),
		ImageUpdates:     make([]ImageUpdateStatus, 0),
		GitVolumeUpdates: make([]GitVolumeUpdateStatus, 0),
	}

	var activeRev db.StackRevision
	hasRev := false
	if stack.CurrentRevision > 0 {
		hasRev = db.DB.Where("stack_name = ? AND revision_number = ?", stack.Name, stack.CurrentRevision).First(&activeRev).Error == nil
	}

	var services []db.Service
	db.DB.Where("stack_id = ?", stack.ID).Find(&services)
	validServices := make([]db.Service, 0, len(services))
	for _, svc := range services {
		if svc.Image != "" {
			validServices = append(validServices, svc)
		}
	}

	specs, _ := gitsync.ParseComposeGitVolumes(stack.RawComposeFile)
	snapMap := make(map[string]db.GitVolumeSnapshot)
	if hasRev {
		for _, g := range activeRev.GitSnapshots {
			snapMap[g.Service+":"+g.Path] = g
			snapMap[g.Path] = g
		}
	}

	report.ImageUpdates = make([]ImageUpdateStatus, len(validServices))
	report.GitVolumeUpdates = make([]GitVolumeUpdateStatus, len(specs))

	var wg sync.WaitGroup

	// Layer 1: Compose definition (local draft vs active revision, OR optional GitOps repo)
	localHash := SHA256Text(stack.RawComposeFile)
	if stack.GitComposeRepo != "" {
		branch := stack.GitComposeBranch
		if branch == "" {
			branch = "main"
		}
		report.ComposeUpdate = ComposeUpdateStatus{
			Source:       "gitops",
			CurrentHash:  stack.GitComposeCommit,
			RemoteRepo:   stack.GitComposeRepo,
			RemoteBranch: branch,
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			if remoteSHA, rerr := gitsync.ResolveRemoteHead(stack.GitComposeRepo, branch, stack.GitComposeAuth); rerr == nil {
				report.ComposeUpdate.AvailableHash = remoteSHA
				if remoteSHA != "" && remoteSHA != stack.GitComposeCommit {
					report.ComposeUpdate.HasUpdate = true
					report.ComposeUpdate.Message = "New commit available in GitOps Compose repository"
				}
			} else {
				report.ComposeUpdate.Message = rerr.Error()
			}
		}()
	} else {
		report.ComposeUpdate = ComposeUpdateStatus{
			Source:      "local",
			CurrentHash: localHash,
		}
		if hasRev && activeRev.ComposeSHA256 != "" && activeRev.ComposeSHA256 != localHash {
			report.ComposeUpdate.HasUpdate = true
			report.ComposeUpdate.AvailableHash = localHash
			report.ComposeUpdate.Message = "Local Compose draft differs from active revision"
		}
	}

	// Layer 2: Container image registry digest check (concurrent)
	for i, svc := range validServices {
		curr := svc.Image
		if hasRev && activeRev.ImageDigests[svc.Name] != "" {
			curr = activeRev.ImageDigests[svc.Name]
		}
		wg.Add(1)
		go func(idx int, s db.Service, currentRef string) {
			defer wg.Done()
			entry := ImageUpdateStatus{
				Service:       s.Name,
				Image:         s.Image,
				CurrentDigest: currentRef,
			}
			remote, rerr := RegistryDigestFn(s.Image)
			if rerr != nil {
				entry.Error = rerr.Error()
			} else if remote != "" {
				entry.RemoteDigest = remote
				if currDigest := extractSHA256(currentRef); currDigest != "" && currDigest != remote {
					entry.HasUpdate = true
				}
			}
			report.ImageUpdates[idx] = entry
		}(i, svc, curr)
	}

	// Layer 3: Git-backed volume commit SHA check (concurrent)
	for i, spec := range specs {
		snap := snapMap[spec.Service+":"+spec.Path]
		if snap.CommitSHA == "" {
			snap = snapMap[spec.Path]
		}
		wg.Add(1)
		go func(idx int, sp gitsync.GitVolumeSpec, currentSHA string) {
			defer wg.Done()
			entry := GitVolumeUpdateStatus{
				Service:    sp.Service,
				Path:       sp.Path,
				Repo:       sp.Repo,
				Branch:     sp.Branch,
				CurrentSHA: currentSHA,
			}
			remoteSHA, rerr := gitsync.ResolveRemoteHead(sp.Repo, sp.Branch, sp.Auth)
			if rerr != nil {
				entry.Error = rerr.Error()
			} else if remoteSHA != "" {
				entry.RemoteSHA = remoteSHA
				if currentSHA != remoteSHA {
					entry.HasUpdate = true
				}
			}
			report.GitVolumeUpdates[idx] = entry
		}(i, spec, snap.CommitSHA)
	}

	wg.Wait()

	if report.ComposeUpdate.HasUpdate {
		report.HasAnyUpdate = true
	}
	for _, im := range report.ImageUpdates {
		if im.HasUpdate {
			report.HasAnyUpdate = true
		}
	}
	for _, g := range report.GitVolumeUpdates {
		if g.HasUpdate {
			report.HasAnyUpdate = true
		}
	}

	return report, nil
}

func extractSHA256(ref string) string {
	if idx := strings.Index(ref, "sha256:"); idx != -1 {
		return ref[idx:]
	}
	return ""
}

const manifestAcceptHeader = "application/vnd.docker.distribution.manifest.list.v2+json, application/vnd.oci.image.index.v1+json, application/vnd.docker.distribution.manifest.v2+json, application/vnd.oci.image.manifest.v1+json"

var (
	wwwAuthParamRe = regexp.MustCompile(`(\w+)="([^"]*)"`)
	ipv4HTTPClient = &http.Client{
		Timeout: 4 * time.Second,
		Transport: &http.Transport{
			DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
				d := &net.Dialer{Timeout: 3 * time.Second, KeepAlive: 15 * time.Second}
				return d.DialContext(ctx, "tcp4", addr)
			},
			TLSHandshakeTimeout:   3 * time.Second,
			ResponseHeaderTimeout: 4 * time.Second,
			MaxIdleConnsPerHost:   4,
		},
	}
)

func parseImageRef(image string) (registry, repo, tag string) {
	ref := strings.TrimSpace(image)
	if idx := strings.Index(ref, "@"); idx != -1 {
		ref = ref[:idx]
	}
	// Separate tag without breaking registry:port
	lastSlash := strings.LastIndex(ref, "/")
	lastColon := strings.LastIndex(ref, ":")
	if lastColon > lastSlash {
		tag = ref[lastColon+1:]
		ref = ref[:lastColon]
	} else {
		tag = "latest"
	}

	parts := strings.SplitN(ref, "/", 2)
	if len(parts) == 1 {
		return "registry-1.docker.io", "library/" + parts[0], tag
	}
	first := parts[0]
	if first == "localhost" || strings.Contains(first, ".") || strings.Contains(first, ":") {
		if first == "docker.io" || first == "index.docker.io" {
			repo = parts[1]
			if !strings.Contains(repo, "/") {
				repo = "library/" + repo
			}
			return "registry-1.docker.io", repo, tag
		}
		return first, parts[1], tag
	}
	return "registry-1.docker.io", ref, tag
}

func isLikelyLocalRegistry(registry string) bool {
	host := strings.ToLower(registry)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if host == "localhost" || host == "127.0.0.1" {
		return true
	}
	if ip := net.ParseIP(host); ip != nil && ip.IsPrivate() {
		return true
	}
	return strings.Contains(registry, ":") && host != "registry-1.docker.io"
}

func fetchRegistryV2Digest(ctx context.Context, image string) (string, error) {
	registry, repo, tag := parseImageRef(image)
	schemes := []string{"https"}
	if isLikelyLocalRegistry(registry) {
		schemes = []string{"https", "http"}
	}

	var lastErr error
	for _, scheme := range schemes {
		url := fmt.Sprintf("%s://%s/v2/%s/manifests/%s", scheme, registry, repo, tag)
		digest, err := doRegistryManifestHead(ctx, url, "")
		if err == nil && digest != "" {
			return digest, nil
		}
		lastErr = err
	}
	return "", lastErr
}

func doRegistryManifestHead(ctx context.Context, manifestURL, bearerToken string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, manifestURL, nil)
	if err != nil {
		return "", err
	}
	req.Header.Set("Accept", manifestAcceptHeader)
	if bearerToken != "" {
		req.Header.Set("Authorization", "Bearer "+bearerToken)
	}
	resp, err := ipv4HTTPClient.Do(req)
	if err != nil {
		return "", err
	}
	_ = resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized && bearerToken == "" {
		authHdr := resp.Header.Get("WWW-Authenticate")
		if strings.HasPrefix(strings.ToLower(authHdr), "bearer ") {
			token, terr := fetchAnonymousBearerToken(ctx, authHdr)
			if terr != nil {
				return "", terr
			}
			return doRegistryManifestHead(ctx, manifestURL, token)
		}
		return "", fmt.Errorf("registry returned HTTP 401")
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("registry returned HTTP %d", resp.StatusCode)
	}
	if digest := strings.TrimSpace(resp.Header.Get("Docker-Content-Digest")); digest != "" {
		return digest, nil
	}
	return "", fmt.Errorf("missing Docker-Content-Digest header")
}

func fetchAnonymousBearerToken(ctx context.Context, wwwAuth string) (string, error) {
	params := make(map[string]string)
	for _, m := range wwwAuthParamRe.FindAllStringSubmatch(wwwAuth, -1) {
		params[strings.ToLower(m[1])] = m[2]
	}
	realm := params["realm"]
	if realm == "" {
		return "", fmt.Errorf("bearer auth realm missing")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, realm, nil)
	if err != nil {
		return "", err
	}
	q := req.URL.Query()
	if params["service"] != "" {
		q.Set("service", params["service"])
	}
	if params["scope"] != "" {
		q.Set("scope", params["scope"])
	}
	req.URL.RawQuery = q.Encode()

	resp, err := ipv4HTTPClient.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("token endpoint HTTP %d", resp.StatusCode)
	}
	var payload struct {
		Token       string `json:"token"`
		AccessToken string `json:"access_token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&payload); err != nil {
		return "", err
	}
	if payload.Token != "" {
		return payload.Token, nil
	}
	if payload.AccessToken != "" {
		return payload.AccessToken, nil
	}
	return "", fmt.Errorf("empty bearer token")
}

func fetchRemoteRegistryDigest(image string) (string, error) {
	if strings.Contains(image, "@sha256:") {
		return extractSHA256(image), nil
	}

	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()
	if digest, err := fetchRegistryV2Digest(ctx, image); err == nil && digest != "" {
		return digest, nil
	}

	// Fallback to local docker CLI with a strict 4s timeout (no --verbose) for private authenticated registries.
	cliCtx, cliCancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cliCancel()
	cmd := exec.CommandContext(cliCtx, "docker", "manifest", "inspect", image)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", err
	}
	var single struct {
		Descriptor struct {
			Digest string `json:"digest"`
		} `json:"Descriptor"`
		Config struct {
			Digest string `json:"digest"`
		} `json:"config"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &single); err == nil {
		if single.Descriptor.Digest != "" {
			return single.Descriptor.Digest, nil
		}
		if single.Config.Digest != "" {
			return single.Config.Digest, nil
		}
	}
	var multi []struct {
		Descriptor struct {
			Digest string `json:"digest"`
		} `json:"Descriptor"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &multi); err == nil && len(multi) > 0 && multi[0].Descriptor.Digest != "" {
		return multi[0].Descriptor.Digest, nil
	}
	return "", nil
}
