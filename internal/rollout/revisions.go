package rollout

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os/exec"
	"sort"
	"strings"

	"github.com/google/uuid"
	"gopkg.in/yaml.v3"

	"github.com/gubernator-org/gubernator/internal/db"
	"github.com/gubernator-org/gubernator/internal/storage"
)

// RevisionOptions supplies metadata for creating an immutable StackRevision row.
type RevisionOptions struct {
	Strategy       string
	Slot           string
	Status         string // default "active"
	TriggerSource  string // deploy, redeploy, rollback, rollforward, git-sync, image-update, compose-git
	Actor          string
	ChangeNote     string
	ParentRevision int
	KeepStandby    bool
}

// DiffLine represents a single line in a simple unified YAML diff.
type DiffLine struct {
	Type    string `json:"type"` // "context", "added", "removed"
	Content string `json:"content"`
}

// ImageDiffEntry describes an image/digest change for one service.
type ImageDiffEntry struct {
	Service   string `json:"service"`
	FromImage string `json:"from_image"`
	ToImage   string `json:"to_image"`
}

// GitDiffEntry describes a Git volume commit change between two revisions.
type GitDiffEntry struct {
	Service   string `json:"service"`
	Path      string `json:"path"`
	Repo      string `json:"repo"`
	FromSHA   string `json:"from_sha"`
	ToSHA     string `json:"to_sha"`
	FromMsg   string `json:"from_msg,omitempty"`
	ToMsg     string `json:"to_msg,omitempty"`
}

// RevisionDiff summarizes changes between two StackRevisions.
type RevisionDiff struct {
	FromRevision int              `json:"from_revision"`
	ToRevision   int              `json:"to_revision"`
	YAMLDiff     []DiffLine       `json:"yaml_diff"`
	ImageChanges []ImageDiffEntry `json:"image_changes"`
	GitChanges   []GitDiffEntry   `json:"git_changes"`
}

// SHA256Text returns the hex-encoded SHA-256 hash of s.
func SHA256Text(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

// NextRevisionNumber returns max(revision_number)+1 for the given stack name.
func NextRevisionNumber(stackName string) int {
	var maxRev int
	row := db.DB.Model(&db.StackRevision{}).
		Where("stack_name = ?", stackName).
		Select("COALESCE(MAX(revision_number), 0)").Row()
	_ = row.Scan(&maxRev)
	return maxRev + 1
}

// RecordRevision creates a new immutable StackRevision linked to stack.Name and updates Stack pointers.
// Existing revisions for the same stack name are re-linked to stack.ID so history survives recreate ID rotations.
func RecordRevision(stack *db.Stack, composeRaw string, imageDigests map[string]string, gitSnapshots []db.GitVolumeSnapshot, opts RevisionOptions) (*db.StackRevision, error) {
	if opts.Status == "" {
		opts.Status = "active"
	}
	if opts.TriggerSource == "" {
		opts.TriggerSource = "deploy"
	}
	if opts.Actor == "" {
		opts.Actor = "system"
	}
	if imageDigests == nil {
		imageDigests = make(map[string]string)
	}
	if gitSnapshots == nil {
		gitSnapshots = make([]db.GitVolumeSnapshot, 0)
	}

	nextNum := NextRevisionNumber(stack.Name)
	parentRev := opts.ParentRevision
	if parentRev == 0 {
		parentRev = stack.CurrentRevision
	}

	// Re-link previous revisions for this stack name to the current stack.ID
	_ = db.DB.Model(&db.StackRevision{}).Where("stack_name = ?", stack.Name).Update("stack_id", stack.ID).Error

	// Mark prior active revision as standby or superseded only when the new revision becomes active
	if opts.Status == "active" {
		prevStatus := "superseded"
		if opts.KeepStandby {
			prevStatus = "standby"
			// Any older standby beyond the immediate previous becomes superseded (max 2 warm slots)
			_ = db.DB.Model(&db.StackRevision{}).
				Where("stack_name = ? AND status = ?", stack.Name, "standby").
				Update("status", "superseded").Error
		}
		_ = db.DB.Model(&db.StackRevision{}).
			Where("stack_name = ? AND status = ?", stack.Name, "active").
			Update("status", prevStatus).Error
	}

	rev := &db.StackRevision{
		ID:             "rev-" + uuid.New().String()[:12],
		StackID:        stack.ID,
		StackName:      stack.Name,
		RevisionNumber: nextNum,
		ParentRevision: parentRev,
		ComposeRaw:     composeRaw,
		ComposeSHA256:  SHA256Text(composeRaw),
		ImageDigests:   imageDigests,
		GitSnapshots:   gitSnapshots,
		Strategy:       opts.Strategy,
		Slot:           opts.Slot,
		Status:         opts.Status,
		TriggerSource:  opts.TriggerSource,
		Actor:          opts.Actor,
		ChangeNote:     opts.ChangeNote,
	}
	if err := db.DB.Create(rev).Error; err != nil {
		return nil, fmt.Errorf("create stack revision: %w", err)
	}

	updates := map[string]interface{}{
		"latest_revision": nextNum,
	}
	if opts.Status == "active" {
		updates["current_revision"] = nextNum
		if opts.Slot != "" {
			updates["active_slot"] = opts.Slot
		}
		stack.CurrentRevision = nextNum
		if opts.Slot != "" {
			stack.ActiveSlot = opts.Slot
		}
	}
	stack.LatestRevision = nextNum
	_ = db.DB.Model(&db.Stack{}).Where("id = ?", stack.ID).Updates(updates).Error

	return rev, nil
}

// ResolveStack finds a Stack by ID or Name.
func ResolveStack(idOrName string) (*db.Stack, error) {
	var stack db.Stack
	if err := db.DB.Where("id = ? OR name = ?", idOrName, idOrName).First(&stack).Error; err != nil {
		return nil, fmt.Errorf("stack %q not found", idOrName)
	}
	return &stack, nil
}

// ListRevisions returns all revisions for a stack ordered newest-first.
func ListRevisions(stackIDOrName string) ([]db.StackRevision, *db.Stack, error) {
	stack, err := ResolveStack(stackIDOrName)
	if err != nil {
		return nil, nil, err
	}
	revs := make([]db.StackRevision, 0)
	if err := db.DB.Where("stack_name = ?", stack.Name).Order("revision_number desc").Find(&revs).Error; err != nil {
		return nil, stack, err
	}
	return revs, stack, nil
}

// GetRevision returns a specific revision number for a stack.
func GetRevision(stackIDOrName string, revNum int) (*db.StackRevision, error) {
	stack, err := ResolveStack(stackIDOrName)
	if err != nil {
		return nil, err
	}
	var rev db.StackRevision
	if err := db.DB.Where("stack_name = ? AND revision_number = ?", stack.Name, revNum).First(&rev).Error; err != nil {
		return nil, fmt.Errorf("revision %d for stack %q not found", revNum, stack.Name)
	}
	return &rev, nil
}

// ComputeRevisionDiff computes YAML, image digest, and Git volume commit differences between two revisions.
func ComputeRevisionDiff(fromRev, toRev *db.StackRevision) RevisionDiff {
	diff := RevisionDiff{
		ImageChanges: make([]ImageDiffEntry, 0),
		GitChanges:   make([]GitDiffEntry, 0),
		YAMLDiff:     make([]DiffLine, 0),
	}
	if fromRev != nil {
		diff.FromRevision = fromRev.RevisionNumber
	}
	if toRev != nil {
		diff.ToRevision = toRev.RevisionNumber
	}

	fromYAML := ""
	toYAML := ""
	fromImgs := map[string]string{}
	toImgs := map[string]string{}
	fromGit := map[string]db.GitVolumeSnapshot{}
	toGit := map[string]db.GitVolumeSnapshot{}

	if fromRev != nil {
		fromYAML = fromRev.ComposeRaw
		if fromRev.ImageDigests != nil {
			fromImgs = fromRev.ImageDigests
		}
		for _, g := range fromRev.GitSnapshots {
			fromGit[g.Service+":"+g.Path] = g
		}
	}
	if toRev != nil {
		toYAML = toRev.ComposeRaw
		if toRev.ImageDigests != nil {
			toImgs = toRev.ImageDigests
		}
		for _, g := range toRev.GitSnapshots {
			toGit[g.Service+":"+g.Path] = g
		}
	}

	// Image changes
	svcSet := map[string]bool{}
	for k := range fromImgs {
		svcSet[k] = true
	}
	for k := range toImgs {
		svcSet[k] = true
	}
	svcNames := make([]string, 0, len(svcSet))
	for k := range svcSet {
		svcNames = append(svcNames, k)
	}
	sort.Strings(svcNames)
	for _, s := range svcNames {
		if fromImgs[s] != toImgs[s] {
			diff.ImageChanges = append(diff.ImageChanges, ImageDiffEntry{
				Service:   s,
				FromImage: fromImgs[s],
				ToImage:   toImgs[s],
			})
		}
	}

	// Git volume changes
	gitKeysSet := map[string]bool{}
	for k := range fromGit {
		gitKeysSet[k] = true
	}
	for k := range toGit {
		gitKeysSet[k] = true
	}
	gitKeys := make([]string, 0, len(gitKeysSet))
	for k := range gitKeysSet {
		gitKeys = append(gitKeys, k)
	}
	sort.Strings(gitKeys)
	for _, k := range gitKeys {
		fg, hasF := fromGit[k]
		tg, hasT := toGit[k]
		if !hasF || !hasT || fg.CommitSHA != tg.CommitSHA {
			entry := GitDiffEntry{
				Service: tg.Service,
				Path:    tg.Path,
				Repo:    tg.Repo,
				FromSHA: fg.CommitSHA,
				ToSHA:   tg.CommitSHA,
				FromMsg: fg.CommitMsg,
				ToMsg:   tg.CommitMsg,
			}
			if entry.Service == "" {
				entry.Service = fg.Service
				entry.Path = fg.Path
				entry.Repo = fg.Repo
			}
			diff.GitChanges = append(diff.GitChanges, entry)
		}
	}

	// Line-by-line LCS diff for YAML
	diff.YAMLDiff = computeLineDiff(fromYAML, toYAML)
	return diff
}

func computeLineDiff(a, b string) []DiffLine {
	linesA := strings.Split(strings.TrimRight(a, "\n"), "\n")
	linesB := strings.Split(strings.TrimRight(b, "\n"), "\n")
	if a == "" {
		linesA = nil
	}
	if b == "" {
		linesB = nil
	}

	n, m := len(linesA), len(linesB)
	dp := make([][]int, n+1)
	for i := range dp {
		dp[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if linesA[i] == linesB[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else if dp[i+1][j] >= dp[i][j+1] {
				dp[i][j] = dp[i+1][j]
			} else {
				dp[i][j] = dp[i][j+1]
			}
		}
	}

	var out []DiffLine
	i, j := 0, 0
	for i < n && j < m {
		if linesA[i] == linesB[j] {
			out = append(out, DiffLine{Type: "context", Content: linesA[i]})
			i++
			j++
		} else if dp[i+1][j] >= dp[i][j+1] {
			out = append(out, DiffLine{Type: "removed", Content: linesA[i]})
			i++
		} else {
			out = append(out, DiffLine{Type: "added", Content: linesB[j]})
			j++
		}
	}
	for ; i < n; i++ {
		out = append(out, DiffLine{Type: "removed", Content: linesA[i]})
	}
	for ; j < m; j++ {
		out = append(out, DiffLine{Type: "added", Content: linesB[j]})
	}
	return out
}

// ResolveImageDigests inspects local/target node Docker images to freeze repo digests into a StackRevision.
// Gracefully falls back to the declared image reference if Docker inspect fails (e.g. offline/tests).
func ResolveImageDigests(composeRaw string, nodeID string) map[string]string {
	out := make(map[string]string)
	var doc struct {
		Services map[string]struct {
			Image string `yaml:"image"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal([]byte(composeRaw), &doc); err != nil {
		return out
	}

	var nodeIP string
	if nodeID != "" && nodeID != "multi-host" && nodeID != "auto" && nodeID != "node-local-manager" && !strings.HasPrefix(nodeID, "node-test-") {
		var n db.Node
		if err := db.DB.First(&n, "id = ? OR ip = ?", nodeID, nodeID).Error; err == nil {
			nodeIP = n.IP
		}
	}

	for name, svc := range doc.Services {
		img := strings.TrimSpace(svc.Image)
		if img == "" {
			continue
		}
		if strings.Contains(img, "@sha256:") {
			out[name] = img
			continue
		}
		digest := inspectImageRepoDigest(img, nodeIP)
		if digest != "" {
			out[name] = digest
		} else {
			out[name] = img
		}
	}
	return out
}

func inspectImageRepoDigest(image, nodeIP string) string {
	script := fmt.Sprintf("docker image inspect --format '{{if .RepoDigests}}{{index .RepoDigests 0}}{{end}}' '%s' 2>/dev/null || true", strings.ReplaceAll(image, "'", "'\\''"))
	if nodeIP != "" && !storage.IsLocalHost(nodeIP) {
		if res, err := storage.ExecuteRemoteScript(nodeIP, script); err == nil {
			for _, line := range strings.Split(res, "\n") {
				t := strings.TrimSpace(line)
				if strings.HasPrefix(t, "Warning: Permanently added ") {
					continue
				}
				if strings.Contains(t, "@sha256:") {
					return t
				}
			}
		}
		return ""
	}
	if b, err := exec.Command("docker", "image", "inspect", "--format", "{{if .RepoDigests}}{{index .RepoDigests 0}}{{end}}", image).Output(); err == nil {
		for _, line := range strings.Split(string(b), "\n") {
			t := strings.TrimSpace(line)
			if strings.Contains(t, "@sha256:") {
				return t
			}
		}
	}
	return ""
}

// ApplyPinnedDigests rewrites service image: lines in composeRaw to exact recorded digests when available.
func ApplyPinnedDigests(composeRaw string, digests map[string]string) string {
	if len(digests) == 0 {
		return composeRaw
	}
	lines := strings.Split(composeRaw, "\n")
	currentSvc := ""
	inServices := false
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "services:" && !strings.HasPrefix(line, " ") {
			inServices = true
			continue
		}
		if inServices && line != "" && !strings.HasPrefix(line, " ") && !strings.HasPrefix(line, "\t") && !strings.HasPrefix(trimmed, "#") {
			inServices = false
			currentSvc = ""
			continue
		}
		if inServices && strings.HasPrefix(line, "  ") && !strings.HasPrefix(line, "   ") && strings.HasSuffix(trimmed, ":") {
			currentSvc = strings.TrimSuffix(trimmed, ":")
			continue
		}
		if inServices && currentSvc != "" && strings.HasPrefix(trimmed, "image:") {
			if pinned, ok := digests[currentSvc]; ok && strings.Contains(pinned, "@sha256:") {
				indent := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
				lines[i] = fmt.Sprintf("%simage: %s", indent, pinned)
			}
		}
	}
	return strings.Join(lines, "\n")
}
