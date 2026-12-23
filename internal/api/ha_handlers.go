package api

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/gubernator-org/gubernator/internal/ha"
)

// HAStatusHandler returns live Raft quorum and replication metrics for The Senate.
func HAStatusHandler(c *gin.Context) {
	c.JSON(http.StatusOK, ha.Status())
}

// HAJoinHandler adds a peer Manager node as a Raft Voter.
func HAJoinHandler(c *gin.Context) {
	var req struct {
		NodeID   string `json:"node_id" binding:"required"`
		RaftAddr string `json:"raft_addr" binding:"required"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	if err := ha.AddVoter(req.NodeID, req.RaftAddr); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, ha.Status())
}

// HAPromoteHandler promotes a worker node to Manager role and adds it as a Raft voter.
func HAPromoteHandler(c *gin.Context) {
	id := c.Param("id")
	if err := ha.PromoteNodeToVoter(id); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, ha.Status())
}

// HADemoteHandler demotes a Manager node back to Worker and removes it from Raft quorum.
func HADemoteHandler(c *gin.Context) {
	id := c.Param("id")
	if err := ha.DemoteNodeFromVoter(id); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, ha.Status())
}

// HAFailoverHandler triggers controlled Raft leadership transfer.
func HAFailoverHandler(c *gin.Context) {
	if err := ha.TriggerFailover(); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, ha.Status())
}

// HASnapshotHandler forces an immediate Raft + SQLite snapshot.
func HASnapshotHandler(c *gin.Context) {
	if err := ha.TriggerSnapshot(); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, ha.Status())
}

// HARecoverSingleHandler performs emergency single-node quorum recovery.
func HARecoverSingleHandler(c *gin.Context) {
	if err := ha.RecoverSingle(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, ha.Status())
}
