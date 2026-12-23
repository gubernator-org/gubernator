package api

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/gubernator-org/gubernator/internal/docker"
)

// ImageUploadHandler streams a .tar or .tar.gz Docker image archive to disk, loads it,
// optionally re-tags, distributes to cluster nodes, and optionally pushes to a registry.
func ImageUploadHandler(c *gin.Context) {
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
		c.JSON(http.StatusInternalServerError, gin.H{"error": "failed to allocate temp archive: " + err.Error()})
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

	nodeID := c.DefaultPostForm("node", "manager")
	targetTag := strings.TrimSpace(c.PostForm("target_tag"))
	pushRegID := strings.TrimSpace(c.PostForm("push_registry_id"))
	pushTargetTag := strings.TrimSpace(c.PostForm("push_target_tag"))

	res, err := docker.LoadImageFromTarball(tmpPath, nodeID, targetTag, pushRegID, pushTargetTag)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error(), "result": res})
		return
	}
	c.JSON(http.StatusOK, res)
}

// ImageExportHandler streams `docker save <image> | gzip` directly to the client.
func ImageExportHandler(c *gin.Context) {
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

// ImagePullHandler pulls an image from Docker Hub or a configured registry onto target node(s).
func ImagePullHandler(c *gin.Context) {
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

// ImagePushHandler tags and pushes a host image to Docker Hub or a configured registry.
func ImagePushHandler(c *gin.Context) {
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

// RegistryListHandler returns all saved registry credentials (secrets never exposed).
func RegistryListHandler(c *gin.Context) {
	creds, err := docker.ListRegistryCredentials()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, creds)
}

// RegistryCreateHandler encrypts and saves a new registry credential.
func RegistryCreateHandler(c *gin.Context) {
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

// RegistryDeleteHandler removes a saved registry credential.
func RegistryDeleteHandler(c *gin.Context) {
	if err := docker.DeleteRegistryCredential(c.Param("id")); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "deleted"})
}

// RegistryTestByIDHandler validates login/reachability for a saved registry.
func RegistryTestByIDHandler(c *gin.Context) {
	res, err := docker.TestRegistryByID(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, res)
}

// RegistryTestRawHandler tests an unsaved registry configuration.
func RegistryTestRawHandler(c *gin.Context) {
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

// RegistrySyncHandler distributes docker login credentials to cluster nodes.
func RegistrySyncHandler(c *gin.Context) {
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

// RegistryCatalogHandler lists repositories & tags from a Registry v2 endpoint.
func RegistryCatalogHandler(c *gin.Context) {
	entries, err := docker.BrowseRegistryCatalog(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"repositories": entries})
}

// RegistryDeployLocalHandler deploys a 1-click private registry:2 stack behind Caddy and registers it.
func RegistryDeployLocalHandler(c *gin.Context) {
	var req struct {
		Domain string `json:"domain"`
	}
	_ = c.ShouldBindJSON(&req)
	domain := strings.TrimSpace(req.Domain)
	if domain == "" {
		domain = "registry.gbnt.local"
	}
	compose := docker.BuildLocalRegistryCompose(domain)
	stack, err := DeployStackRaw("gbnt-local-registry", compose, "node-local-manager")
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	// Auto-register credential alias if not already present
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
