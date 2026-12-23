package web

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/gubernator-org/gubernator/internal/docker"
	"github.com/gubernator-org/gubernator/internal/examples"
)

func imageUploadWebHandler(c *gin.Context) {
	fileHeader, err := c.FormFile("file")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "missing multipart file field 'file'"})
		return
	}
	src, err := fileHeader.Open()
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "failed to open uploaded file: " + err.Error()})
		return
	}
	defer func() { _ = src.Close() }()

	ext := filepath.Ext(fileHeader.Filename)
	if strings.HasSuffix(strings.ToLower(fileHeader.Filename), ".tar.gz") {
		ext = ".tar.gz"
	}
	tmp, err := os.CreateTemp("", "gbnt-img-upload-*"+ext)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to create temp archive: " + err.Error()})
		return
	}
	tmpPath := tmp.Name()
	defer func() { _ = os.Remove(tmpPath) }()

	if _, err := io.Copy(tmp, src); err != nil {
		_ = tmp.Close()
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to stream upload: " + err.Error()})
		return
	}
	_ = tmp.Close()

	res, err := docker.LoadImageFromTarball(
		tmpPath,
		c.DefaultPostForm("node", "manager"),
		strings.TrimSpace(c.PostForm("target_tag")),
		strings.TrimSpace(c.PostForm("push_registry_id")),
		strings.TrimSpace(c.PostForm("push_target_tag")),
	)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error(), "result": res})
		return
	}
	c.JSON(http.StatusOK, res)
}

func imageExportWebHandler(c *gin.Context) {
	image := strings.TrimSpace(c.Query("image"))
	if image == "" {
		c.JSON(http.StatusBadRequest, gin.H{"error": "image query parameter is required"})
		return
	}
	nodeID := c.DefaultQuery("node", "manager")
	safeName := strings.NewReplacer("/", "_", ":", "_", "@", "_").Replace(image) + ".tar.gz"
	c.Header("Content-Disposition", fmt.Sprintf(`attachment; filename="%s"`, safeName))
	c.Header("Content-Type", "application/gzip")
	c.Status(http.StatusOK)
	_ = docker.ExportImageToWriter(nodeID, image, c.Writer)
}

func imagePullWebHandler(c *gin.Context) {
	var req docker.ImagePullRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	res, err := docker.PullImageFromRegistry(req)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error(), "result": res})
		return
	}
	c.JSON(http.StatusOK, res)
}

func imagePushWebHandler(c *gin.Context) {
	var req docker.ImagePushRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	res, err := docker.PushImageToRegistry(req)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error(), "result": res})
		return
	}
	c.JSON(http.StatusOK, res)
}

func registryListWebHandler(c *gin.Context) {
	creds, err := docker.ListRegistryCredentials()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, creds)
}

func registryCreateWebHandler(c *gin.Context) {
	var req struct {
		Name         string `json:"name" binding:"required"`
		RegistryURL  string `json:"registry_url" binding:"required"`
		Provider     string `json:"provider"`
		Username     string `json:"username"`
		Secret       string `json:"secret"`
		InsecureHTTP bool   `json:"insecure_http"`
		IsDefault    bool   `json:"is_default"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	cred, err := docker.CreateRegistryCredential(req.Name, req.RegistryURL, req.Provider, req.Username, req.Secret, req.InsecureHTTP, req.IsDefault)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusCreated, cred)
}

func registryDeleteWebHandler(c *gin.Context) {
	if err := docker.DeleteRegistryCredential(c.Param("id")); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "deleted"})
}

func registryTestByIDWebHandler(c *gin.Context) {
	res, err := docker.TestRegistryByID(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, res)
}

func registryTestRawWebHandler(c *gin.Context) {
	var req struct {
		RegistryURL  string `json:"registry_url" binding:"required"`
		Username     string `json:"username"`
		Secret       string `json:"secret"`
		InsecureHTTP bool   `json:"insecure_http"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	res, err := docker.TestRegistryLogin(req.RegistryURL, req.Username, req.Secret, req.InsecureHTTP)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, res)
}

func registrySyncWebHandler(c *gin.Context) {
	var req struct {
		Node string `json:"node"`
	}
	_ = c.ShouldBindJSON(&req)
	if req.Node == "" {
		req.Node = "all"
	}
	results, err := docker.SyncRegistryToCluster(c.Param("id"), req.Node)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "synced", "nodes": results})
}

func registryCatalogWebHandler(c *gin.Context) {
	entries, err := docker.BrowseRegistryCatalog(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"repositories": entries})
}

func registryDeployLocalWebHandler(c *gin.Context) {
	var req struct {
		Domain string `json:"domain"`
	}
	_ = c.ShouldBindJSON(&req)
	domain := strings.TrimSpace(req.Domain)
	if domain == "" {
		domain = "registry.gbnt.local"
	}
	compose := docker.BuildLocalRegistryCompose(domain)
	if examples.DeployStackFn == nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": "stack deployer not initialized"})
		return
	}
	stack, err := examples.DeployStackFn("gbnt-local-registry", compose, "node-local-manager")
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	if existing, _ := docker.ResolveRegistryCredential("registry-local", ""); existing == nil {
		_, _ = docker.CreateRegistryCredential("registry-local", domain, "local", "", "", true, false)
	}
	c.JSON(http.StatusOK, gin.H{
		"status":   "deployed",
		"stack_id": stack.ID,
		"domain":   domain,
		"message":  fmt.Sprintf("Local registry deployed at https://%s and registered as 'registry-local'", domain),
	})
}
