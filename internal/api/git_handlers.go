package api

import (
	"net/http"

	"github.com/gin-gonic/gin"

	"github.com/gubernator-org/gubernator/internal/gitsync"
)

// GitCredentialsListHandler returns all stored Git credential aliases (without secrets).
func GitCredentialsListHandler(c *gin.Context) {
	creds, err := gitsync.ListCredentials()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, creds)
}

// GitCredentialCreateHandler encrypts and stores a new Git credential (PAT or SSH deploy key).
func GitCredentialCreateHandler(c *gin.Context) {
	var req struct {
		Name     string `json:"name" binding:"required"`
		AuthType string `json:"auth_type" binding:"required"` // "https_token" or "ssh_key"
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

// GitCredentialDeleteHandler removes a stored Git credential by ID or name.
func GitCredentialDeleteHandler(c *gin.Context) {
	if err := gitsync.DeleteCredential(c.Param("id")); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "deleted"})
}

// GitTestConnectionHandler tests connectivity and lists branches/tags for a repository.
func GitTestConnectionHandler(c *gin.Context) {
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
