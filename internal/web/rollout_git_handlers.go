package web

import (
	"fmt"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"

	"github.com/gubernator-org/gubernator/internal/db"
	"github.com/gubernator-org/gubernator/internal/gitsync"
	"github.com/gubernator-org/gubernator/internal/rollout"
)

func webActor(c *gin.Context) string {
	if u := c.GetString("username"); u != "" {
		return u
	}
	return "web-user"
}

func stackRevisionsWebHandler(c *gin.Context) {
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

func stackRevisionDetailWebHandler(c *gin.Context) {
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
	c.JSON(http.StatusOK, gin.H{
		"revision": rev,
		"diff":     rollout.ComputeRevisionDiff(compareRev, rev),
	})
}

type webRevisionNavRequest struct {
	ToRevision int    `json:"to_revision"`
	Strategy   string `json:"strategy"`
	PinDigests bool   `json:"pin_digests"`
}

func stackRollbackWebHandler(c *gin.Context) {
	var req webRevisionNavRequest
	_ = c.ShouldBindJSON(&req)
	res, err := rollout.NavigateRevision(c.Request.Context(), c.Param("id"), "rollback", req.ToRevision, req.Strategy, req.PinDigests, webActor(c))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, res)
}

func stackRollforwardWebHandler(c *gin.Context) {
	var req webRevisionNavRequest
	_ = c.ShouldBindJSON(&req)
	res, err := rollout.NavigateRevision(c.Request.Context(), c.Param("id"), "rollforward", req.ToRevision, req.Strategy, req.PinDigests, webActor(c))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, res)
}

func stackPromoteWebHandler(c *gin.Context) {
	res, err := rollout.PromoteRollout(c.Param("id"), webActor(c))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, res)
}

func stackAbortRolloutWebHandler(c *gin.Context) {
	if err := rollout.AbortRollout(c.Param("id")); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "aborted"})
}

func stackPruneStandbyWebHandler(c *gin.Context) {
	pruned, err := rollout.PruneStandby(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok", "pruned_containers": pruned})
}

func stackRolloutStatusWebHandler(c *gin.Context) {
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

func stackUpdatesWebHandler(c *gin.Context) {
	report, err := rollout.CheckStackUpdates(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, report)
}

func stackUpdateApplyWebHandler(c *gin.Context) {
	res, err := rollout.ApplyStackUpdate(c.Request.Context(), c.Param("id"), webActor(c))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, res)
}

func stackGitConfigWebHandler(c *gin.Context) {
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

func stackGitSyncWebHandler(c *gin.Context) {
	var req struct {
		Branch   string `json:"branch"`
		Strategy string `json:"strategy"`
		Redeploy *bool  `json:"redeploy"`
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
		c.JSON(http.StatusBadRequest, gin.H{"error": "stack has no gbnt.git.* labels configured"})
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
		c.JSON(http.StatusOK, gin.H{"status": "synced", "mode": "inplace", "snapshots": snaps})
		return
	}

	policy := rollout.ParseComposeDeployPolicy(stack.RawComposeFile, req.Strategy, stack.NodeID == "multi-host")
	if policy.Strategy == rollout.StrategyRecreate {
		var nodes []db.Node
		db.DB.Where("status IN ?", []string{"active", "ready"}).Find(&nodes)
		snaps, _, err := gitsync.SyncServiceGitVolumes(stack.Name, rollout.NextRevisionNumber(stack.Name), specs, nil, nodes)
		if err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		_, _ = rollout.RecordRevision(stack, stack.RawComposeFile, rollout.ResolveImageDigests(stack.RawComposeFile, stack.NodeID), snaps, rollout.RevisionOptions{
			Strategy:      rollout.StrategyRecreate,
			TriggerSource: "git-sync",
			Actor:         webActor(c),
			ChangeNote:    "Manual Git volume sync",
		})
		c.JSON(http.StatusOK, gin.H{"status": "synced", "strategy": "recreate", "snapshots": snaps, "message": fmt.Sprintf("Synced %d Git volume(s)", len(snaps))})
		return
	}

	res, err := rollout.ExecuteRollout(c.Request.Context(), rollout.RolloutRequest{
		StackIDOrName: stack.ID,
		ComposeRaw:    stack.RawComposeFile,
		Strategy:      req.Strategy,
		TriggerSource: "git-sync",
		Actor:         webActor(c),
		ChangeNote:    "Manual Git volume sync",
	})
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, res)
}

func gitCredentialsListWebHandler(c *gin.Context) {
	creds, err := gitsync.ListCredentials()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, creds)
}

func gitCredentialCreateWebHandler(c *gin.Context) {
	var req struct {
		Name     string `json:"name" binding:"required"`
		AuthType string `json:"auth_type" binding:"required"`
		Username string `json:"username"`
		Secret   string `json:"secret" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	cred, err := gitsync.CreateCredential(req.Name, req.AuthType, req.Username, req.Secret)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusCreated, cred)
}

func gitCredentialDeleteWebHandler(c *gin.Context) {
	if err := gitsync.DeleteCredential(c.Param("id")); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "deleted"})
}

func gitTestConnectionWebHandler(c *gin.Context) {
	var req struct {
		Repo   string `json:"repo" binding:"required"`
		Branch string `json:"branch"`
		Auth   string `json:"auth"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	res, err := gitsync.TestGitConnection(req.Repo, req.Branch, req.Auth)
	if err != nil && res == nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, res)
}
