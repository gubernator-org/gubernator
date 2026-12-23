package web

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/gubernator-org/gubernator/internal/ha"
)

func haStatusWebHandler(c *gin.Context) {
	c.JSON(http.StatusOK, ha.Status())
}

func haJoinWebHandler(c *gin.Context) {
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

func haPromoteWebHandler(c *gin.Context) {
	if err := ha.PromoteNodeToVoter(c.Param("id")); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, ha.Status())
}

func haDemoteWebHandler(c *gin.Context) {
	if err := ha.DemoteNodeFromVoter(c.Param("id")); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, ha.Status())
}

func haFailoverWebHandler(c *gin.Context) {
	if err := ha.TriggerFailover(); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, ha.Status())
}

func haSnapshotWebHandler(c *gin.Context) {
	if err := ha.TriggerSnapshot(); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, ha.Status())
}

func haRecoverSingleWebHandler(c *gin.Context) {
	if err := ha.RecoverSingle(); err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, ha.Status())
}
