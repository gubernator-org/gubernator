package web

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/gubernator-org/gubernator/internal/audit"
	"github.com/gubernator-org/gubernator/internal/auth"
	"github.com/gubernator-org/gubernator/internal/secrets"
)

func getModulesHandler(c *gin.Context) {
	c.JSON(http.StatusOK, secrets.BuildClusterModulesState())
}

func toggleModuleHandler(c *gin.Context) {
	moduleID := strings.TrimSpace(c.Param("id"))
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body: " + err.Error()})
		return
	}
	state, status, err := secrets.ToggleClusterModule(moduleID, req.Enabled)
	if err != nil {
		c.JSON(status, gin.H{"error": err.Error(), "modules": state})
		return
	}
	c.JSON(http.StatusOK, state)
}

func listSecretsHandler(c *gin.Context) {
	list, err := secrets.ListSecrets(c.Query("scope"))
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"secrets": list})
}

func upsertSecretHandler(c *gin.Context) {
	var req struct {
		Name        string `json:"name" binding:"required"`
		Value       string `json:"value" binding:"required"`
		Description string `json:"description"`
		Scope       string `json:"scope"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	user := "admin"
	if sess := auth.ExtractUserSession(c); sess != nil && sess.Username != "" {
		user = sess.Username
	}
	sec, err := secrets.UpsertSecret(req.Name, req.Value, req.Description, req.Scope, user)
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, secrets.ErrSecretScopeConflict) {
			status = http.StatusConflict
		}
		c.JSON(status, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, sec)
}

func deleteSecretHandler(c *gin.Context) {
	idOrName := c.Param("id")
	if err := secrets.DeleteSecret(idOrName); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"deleted": idOrName})
}

func vaultStatusHandler(c *gin.Context) {
	ok, latencyMs, version, err := secrets.TestVaultConnection()
	errMsg := ""
	if err != nil {
		errMsg = err.Error()
	}
	c.JSON(http.StatusOK, gin.H{
		"enabled":      secrets.BuildClusterModulesState().SecretsEnabled,
		"running":      secrets.IsVaultRunning(),
		"healthy":      ok,
		"latency_ms":   latencyMs,
		"version":      version,
		"dns":          secrets.VaultDNSName(),
		"internal_url": secrets.VaultHTTPURL(),
		"ingress_url":  secrets.VaultIngressURL(),
		"container_ip": secrets.VaultContainerIP(),
		"secret_count": secrets.CountSecrets(),
		"error":        errMsg,
	})
}

func vaultSyncHandler(c *gin.Context) {
	count, err := secrets.SyncAllToOpenBao()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error(), "synced": count})
		return
	}
	c.JSON(http.StatusOK, gin.H{"synced": count})
}

func vaultTokenHandler(c *gin.Context) {
	tok, err := secrets.GetOrCreateVaultToken()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"token": tok})
}

func secretRevealHandler(c *gin.Context) {
	sec, val, err := secrets.RevealSecret(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	user := "admin"
	if sess := auth.ExtractUserSession(c); sess != nil && sess.Username != "" {
		user = sess.Username
	}
	_, _ = audit.Record(c, user, "vault-secrets", "VAULT_SECRET_REVEAL", "SUCCESS", "Revealed secret "+sec.Name)
	c.JSON(http.StatusOK, gin.H{"id": sec.ID, "name": sec.Name, "value": val, "version": sec.Version})
}

func vaultRotateTokenHandler(c *gin.Context) {
	tok, err := secrets.RotateVaultRootToken()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	user := "admin"
	if sess := auth.ExtractUserSession(c); sess != nil && sess.Username != "" {
		user = sess.Username
	}
	_, _ = audit.Record(c, user, "vault-secrets", "VAULT_ROOT_TOKEN_ROTATED", "SUCCESS", "Rotated OpenBao root token")
	c.JSON(http.StatusOK, gin.H{"token": tok})
}

func vaultImportHandler(c *gin.Context) {
	count, err := secrets.ImportAllFromOpenBao()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"imported": count})
}

func vaultTokenListHandler(c *gin.Context) {
	list, err := secrets.ListVaultAccessTokens()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"tokens": list})
}

func vaultTokenCreateHandler(c *gin.Context) {
	var req struct {
		Name   string `json:"name" binding:"required"`
		Scope  string `json:"scope"`
		Policy string `json:"policy"`
		TTL    string `json:"ttl"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	user := "admin"
	if sess := auth.ExtractUserSession(c); sess != nil && sess.Username != "" {
		user = sess.Username
	}
	row, plain, err := secrets.CreateVaultAccessToken(req.Name, req.Scope, req.Policy, req.TTL, user)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	_, _ = audit.Record(c, user, "vault-secrets", "VAULT_TOKEN_CREATED", "SUCCESS", "Created access token "+row.Name+" ("+row.Policy+")")
	c.JSON(http.StatusOK, gin.H{"token_meta": row, "token": plain})
}

func vaultTokenRevokeHandler(c *gin.Context) {
	id := c.Param("id")
	if err := secrets.RevokeVaultAccessToken(id); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	user := "admin"
	if sess := auth.ExtractUserSession(c); sess != nil && sess.Username != "" {
		user = sess.Username
	}
	_, _ = audit.Record(c, user, "vault-secrets", "VAULT_TOKEN_REVOKED", "SUCCESS", "Revoked access token "+id)
	c.JSON(http.StatusOK, gin.H{"revoked": id})
}
