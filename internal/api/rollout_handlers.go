package api

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"net/http"
	"os/exec"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gopkg.in/yaml.v3"

	"github.com/gubernator-org/gubernator/internal/aqueducts"
	"github.com/gubernator-org/gubernator/internal/db"
	"github.com/gubernator-org/gubernator/internal/gitsync"
	"github.com/gubernator-org/gubernator/internal/rollout"
	"github.com/gubernator-org/gubernator/internal/storage"
)

func init() {
	wireRolloutSeams()
}

// wireRolloutSeams connects internal/rollout and internal/gitsync to the cluster executor, scheduler, and aqueducts.
func wireRolloutSeams() {
	rollout.ScheduleTaskFn = ScheduleRolloutTask
	rollout.StopTaskFn = StopTaskOnNode
	rollout.GenerateIngressSyncFn = aqueducts.GenerateCaddyfileSync
	rollout.GenerateHostsFn = aqueducts.GenerateHostsFile
	rollout.ResolveNodeFn = SelectOptimalNodeForStack
	rollout.RecreateStackFn = redeployStack
	rollout.ExecInContainerFn = func(task db.Task, command string) error {
		cName := task.ContainerName
		if cName == "" {
			cName = "gbnt-" + task.ID
		}
		if task.NodeID == localManagerNodeID || task.NodeID == "" || strings.Contains(strings.ToLower(task.NodeID), "manager") {
			return exec.Command("docker", "exec", cName, "sh", "-c", command).Run()
		}
		var n db.Node
		if err := db.DB.First(&n, "id = ? OR ip = ?", task.NodeID, task.NodeID).Error; err != nil || n.IP == "" {
			return fmt.Errorf("worker node %s not found", task.NodeID)
		}
		script := fmt.Sprintf("docker exec '%s' sh -c '%s'", cName, strings.ReplaceAll(command, "'", "'\\''"))
		_, err := storage.ExecuteRemoteScript(n.IP, script)
		return err
	}
	gitsync.OnGitUpdateFn = func(stackID, reason, newCompose, newSHA string) {
		_, err := rollout.ExecuteRollout(context.Background(), rollout.RolloutRequest{
			StackIDOrName: stackID,
			ComposeRaw:    newCompose,
			TriggerSource: reason,
			Actor:         "git-poller",
			ChangeNote:    fmt.Sprintf("Auto-sync triggered by %s (commit %s)", reason, shortSHA(newSHA)),
		})
		if err == nil && newCompose != "" && newSHA != "" {
			_ = db.DB.Model(&db.Stack{}).Where("id = ?", stackID).Update("git_compose_commit", newSHA).Error
		}
	}
}

func shortSHA(s string) string {
	if len(s) > 7 {
		return s[:7]
	}
	return s
}

func actorFromGin(c *gin.Context) string {
	if u := c.GetString("username"); u != "" {
		return u
	}
	return "api"
}

// StackRevisionsHandler lists revision history and rollout status pointers for a stack.
func StackRevisionsHandler(c *gin.Context) {
	revs, stack, err := rollout.ListRevisions(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	var standbyCount int64
	db.DB.Model(&db.Task{}).
		Joins("JOIN services ON services.id = tasks.service_id").
		Where("services.stack_id = ? AND tasks.traffic_state = ?", stack.ID, db.TrafficStandby).
		Count(&standbyCount)

	c.JSON(http.StatusOK, gin.H{
		"stack_id":         stack.ID,
		"stack_name":       stack.Name,
		"current_revision": stack.CurrentRevision,
		"latest_revision":  stack.LatestRevision,
		"active_slot":      stack.ActiveSlot,
		"rollout_status":   stack.RolloutStatus,
		"rollout_message":  stack.RolloutMessage,
		"preview_host":     stack.PreviewHost,
		"has_standby":      standbyCount > 0,
		"revisions":        revs,
	})
}

// StackRevisionDetailHandler returns a single revision and its diff against the active (or ?compare=) revision.
func StackRevisionDetailHandler(c *gin.Context) {
	revNum, err := strconv.Atoi(c.Param("rev"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid revision number"})
		return
	}
	rev, err := rollout.GetRevision(c.Param("id"), revNum)
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	stack, _ := rollout.ResolveStack(c.Param("id"))
	compareNum := stack.CurrentRevision
	if q := c.Query("compare"); q != "" {
		if n, err := strconv.Atoi(q); err == nil && n > 0 {
			compareNum = n
		}
	}
	var compareRev *db.StackRevision
	if compareNum > 0 {
		compareRev, _ = rollout.GetRevision(c.Param("id"), compareNum)
	}
	diff := rollout.ComputeRevisionDiff(compareRev, rev)
	c.JSON(http.StatusOK, gin.H{
		"revision": rev,
		"diff":     diff,
	})
}

type RevisionNavigateRequest struct {
	ToRevision int    `json:"to_revision"`
	Strategy   string `json:"strategy"`
	PinDigests bool   `json:"pin_digests"`
}

// StackRollbackHandler rolls a stack backward (warm standby <1s switch when available).
func StackRollbackHandler(c *gin.Context) {
	var req RevisionNavigateRequest
	_ = c.ShouldBindJSON(&req)
	res, err := rollout.NavigateRevision(c.Request.Context(), c.Param("id"), "rollback", req.ToRevision, req.Strategy, req.PinDigests, actorFromGin(c))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, res)
}

// StackRollforwardHandler rolls a stack forward to a newer revision.
func StackRollforwardHandler(c *gin.Context) {
	var req RevisionNavigateRequest
	_ = c.ShouldBindJSON(&req)
	res, err := rollout.NavigateRevision(c.Request.Context(), c.Param("id"), "rollforward", req.ToRevision, req.Strategy, req.PinDigests, actorFromGin(c))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, res)
}

// StackPromoteHandler promotes a preview Blue-Green slot awaiting manual approval.
func StackPromoteHandler(c *gin.Context) {
	res, err := rollout.PromoteRollout(c.Param("id"), actorFromGin(c))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, res)
}

// StackAbortRolloutHandler aborts a preview/verifying rollout without touching production.
func StackAbortRolloutHandler(c *gin.Context) {
	if err := rollout.AbortRollout(c.Param("id")); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "aborted", "message": "Rollout aborted; active slot untouched"})
}

// StackPruneStandbyHandler removes warm standby containers for a stack.
func StackPruneStandbyHandler(c *gin.Context) {
	pruned, err := rollout.PruneStandby(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok", "pruned_containers": pruned})
}

// StackRolloutStatusHandler returns live rollout progress for a stack.
func StackRolloutStatusHandler(c *gin.Context) {
	stack, err := rollout.ResolveStack(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"stack_id":         stack.ID,
		"stack_name":       stack.Name,
		"current_revision": stack.CurrentRevision,
		"latest_revision":  stack.LatestRevision,
		"active_slot":      stack.ActiveSlot,
		"rollout_status":   stack.RolloutStatus,
		"rollout_message":  stack.RolloutMessage,
		"preview_host":     stack.PreviewHost,
	})
}

// StackUpdatesHandler performs a 3-layer update check (Compose, Image Digests, Git Volumes).
func StackUpdatesHandler(c *gin.Context) {
	report, err := rollout.CheckStackUpdates(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, report)
}

// StackUpdateApplyHandler applies available updates with zero downtime via Caddy + healthchecks.
func StackUpdateApplyHandler(c *gin.Context) {
	res, err := rollout.ApplyStackUpdate(c.Request.Context(), c.Param("id"), actorFromGin(c))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, res)
}

// StackGitConfigHandler binds a Git repository to a stack for automatic update detection and zero-downtime rollouts.
func StackGitConfigHandler(c *gin.Context) {
	var req rollout.GitRepoConfigRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request: " + err.Error()})
		return
	}
	stack, report, err := rollout.ConfigureStackGitRepo(c.Param("id"), req)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{
		"status":  "configured",
		"stack":   stack,
		"updates": report,
	})
}

// StackGitSyncHandler syncs Git-backed volumes for a stack and optionally runs a Zero-Downtime rollout or post_reload.
func StackGitSyncHandler(c *gin.Context) {
	var req struct {
		Branch   string `json:"branch"`
		Redeploy *bool  `json:"redeploy"`
		Strategy string `json:"strategy"`
	}
	_ = c.ShouldBindJSON(&req)

	stack, err := rollout.ResolveStack(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}

	specs, err := gitsync.ParseComposeGitVolumes(stack.RawComposeFile)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if len(specs) == 0 {
		c.JSON(http.StatusBadRequest, gin.H{"error": "stack has no gbnt.git.* volume labels configured"})
		return
	}
	if req.Branch != "" {
		for i := range specs {
			specs[i].Branch = req.Branch
		}
	}

	doRedeploy := true
	if req.Redeploy != nil {
		doRedeploy = *req.Redeploy
	}

	// If inplace-only with post_reload and redeploy=false, sync in place and exec reload hooks without recreating containers
	allInplace := true
	for _, s := range specs {
		if s.Strategy != "inplace" {
			allInplace = false
			break
		}
	}
	if allInplace && !doRedeploy {
		var nodes []db.Node
		db.DB.Where("status IN ?", []string{"active", "ready"}).Find(&nodes)
		snaps, _, err := gitsync.SyncServiceGitVolumes(stack.Name, stack.CurrentRevision, specs, nil, nodes)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		for _, s := range specs {
			if s.PostReload != "" && rollout.ExecInContainerFn != nil {
				var tasks []db.Task
				db.DB.Joins("JOIN services ON services.id = tasks.service_id").
					Where("services.stack_id = ? AND services.name = ? AND tasks.status = ?", stack.ID, s.Service, "running").
					Find(&tasks)
				for _, t := range tasks {
					_ = rollout.ExecInContainerFn(t, s.PostReload)
				}
			}
		}
		c.JSON(http.StatusOK, gin.H{"status": "synced", "snapshots": snaps, "mode": "inplace"})
		return
	}

	policy := rollout.ParseComposeDeployPolicy(stack.RawComposeFile, req.Strategy, stack.NodeID == MultiHostNodeID)
	if policy.Strategy == rollout.StrategyRecreate {
		// Sync then redeploy via DeployStackRaw
		var nodes []db.Node
		db.DB.Where("status IN ?", []string{"active", "ready"}).Find(&nodes)
		snaps, _, err := gitsync.SyncServiceGitVolumes(stack.Name, rollout.NextRevisionNumber(stack.Name), specs, nil, nodes)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		redeployed, err := redeployStack(stack.Name, stack.RawComposeFile, stack.NodeID)
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"status": "synced", "stack_id": redeployed.ID, "snapshots": snaps, "strategy": "recreate"})
		return
	}

	res, err := rollout.ExecuteRollout(c.Request.Context(), rollout.RolloutRequest{
		StackIDOrName: stack.ID,
		ComposeRaw:    stack.RawComposeFile,
		Strategy:      req.Strategy,
		TriggerSource: "git-sync",
		Actor:         actorFromGin(c),
		ChangeNote:    "Manual Git volume sync",
	})
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, res)
}

// StackWebhookHandler receives HMAC-validated GitHub/GitLab/Gitea webhooks to trigger Git sync rollouts.
func StackWebhookHandler(c *gin.Context) {
	stack, err := rollout.ResolveStack(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": "stack not found"})
		return
	}
	if stack.WebhookSecret == "" {
		c.JSON(http.StatusForbidden, gin.H{"error": "webhook not configured for this stack"})
		return
	}
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "failed to read webhook body"})
		return
	}

	// Verify GitHub/Gitea X-Hub-Signature-256 or GitLab X-Gitlab-Token
	verified := false
	if sig := c.GetHeader("X-Hub-Signature-256"); strings.HasPrefix(sig, "sha256=") {
		mac := hmac.New(sha256.New, []byte(stack.WebhookSecret))
		mac.Write(body)
		expected := "sha256=" + hex.EncodeToString(mac.Sum(nil))
		verified = hmac.Equal([]byte(sig), []byte(expected))
	} else if tok := c.GetHeader("X-Gitlab-Token"); tok != "" {
		verified = hmac.Equal([]byte(tok), []byte(stack.WebhookSecret))
	}
	if !verified {
		c.JSON(http.StatusUnauthorized, gin.H{"error": "invalid webhook signature"})
		return
	}

	go func(sID string) {
		_, _ = rollout.ExecuteRollout(context.Background(), rollout.RolloutRequest{
			StackIDOrName: sID,
			TriggerSource: "webhook",
			Actor:         "git-webhook",
			ChangeNote:    "Triggered by Git webhook",
		})
	}(stack.ID)

	c.JSON(http.StatusAccepted, gin.H{"status": "accepted", "stack_id": stack.ID, "webhook_id": uuid.New().String()[:8]})
}

// redeployStack recreates a stack where it is, unless a required service has to
// follow its data: the current node is not a choice the user made just now.
func redeployStack(stackName, composeRaw, currentNode string) (*db.Stack, error) {
	var compose ComposeFile
	if err := yaml.Unmarshal([]byte(strings.ReplaceAll(composeRaw, "{{stack.name}}", stackName)), &compose); err == nil && currentNode != MultiHostNodeID {
		for _, svc := range affinityServices(&compose) {
			if storage.BoundToData(stackName, &svc) {
				currentNode = "auto"
				break
			}
		}
	}
	return DeployStackRaw(stackName, composeRaw, currentNode)
}
