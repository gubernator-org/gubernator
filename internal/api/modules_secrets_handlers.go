package api

import (
	"errors"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"

	"github.com/gubernator-org/gubernator/internal/secrets"
)

// ModulesListHandler returns the live state of all optional cluster modules.
func ModulesListHandler(c *gin.Context) {
	c.JSON(http.StatusOK, secrets.BuildClusterModulesState())
}

// ModuleToggleHandler enables or disables an optional cluster module.
func ModuleToggleHandler(c *gin.Context) {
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

// SecretsListHandler lists metadata for stored Praetorian secrets (never plaintext values).
func SecretsListHandler(c *gin.Context) {
	scope := c.Query("scope")
	list, err := secrets.ListSecrets(scope)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"secrets": list})
}

// SecretUpsertHandler creates or rotates an encrypted Praetorian secret and syncs it to OpenBao when running.
func SecretUpsertHandler(c *gin.Context) {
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
	sec, err := secrets.UpsertSecret(req.Name, req.Value, req.Description, req.Scope, "api")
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

// SecretDeleteHandler deletes a Praetorian secret from SQLite and OpenBao.
func SecretDeleteHandler(c *gin.Context) {
	idOrName := c.Param("id")
	if err := secrets.DeleteSecret(idOrName); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"deleted": idOrName})
}

// SecretsVaultStatusHandler returns OpenBao container health, DNS endpoint, and secret count.
func SecretsVaultStatusHandler(c *gin.Context) {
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

// SecretsVaultSyncHandler forces re-synchronization of all encrypted SQLite secrets into OpenBao.
func SecretsVaultSyncHandler(c *gin.Context) {
	count, err := secrets.SyncAllToOpenBao()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error(), "synced": count})
		return
	}
	c.JSON(http.StatusOK, gin.H{"synced": count})
}

// SecretsVaultTokenHandler returns the root token for authenticating to the OpenBao UI.
func SecretsVaultTokenHandler(c *gin.Context) {
	tok, err := secrets.GetOrCreateVaultToken()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"token": tok})
}

// SecretRevealHandler returns the decrypted value of a secret by ID or name.
func SecretRevealHandler(c *gin.Context) {
	sec, val, err := secrets.RevealSecret(c.Param("id"))
	if err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"id": sec.ID, "name": sec.Name, "value": val, "version": sec.Version})
}

// SecretsVaultRotateTokenHandler rotates the OpenBao root token and restarts the container if active.
func SecretsVaultRotateTokenHandler(c *gin.Context) {
	tok, err := secrets.RotateVaultRootToken()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"token": tok})
}

// SecretsVaultImportHandler imports secrets directly from OpenBao KV v2 into SQLite.
func SecretsVaultImportHandler(c *gin.Context) {
	count, err := secrets.ImportAllFromOpenBao()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"imported": count})
}

// SecretsTokenListHandler lists stored OpenBao access token metadata.
func SecretsTokenListHandler(c *gin.Context) {
	list, err := secrets.ListVaultAccessTokens()
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"tokens": list})
}

// SecretsTokenCreateHandler creates a new scoped OpenBao access token.
func SecretsTokenCreateHandler(c *gin.Context) {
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
	row, plain, err := secrets.CreateVaultAccessToken(req.Name, req.Scope, req.Policy, req.TTL, "api")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"token_meta": row, "token": plain})
}

// SecretsTokenRevokeHandler revokes and deletes a scoped OpenBao access token.
func SecretsTokenRevokeHandler(c *gin.Context) {
	id := c.Param("id")
	if err := secrets.RevokeVaultAccessToken(id); err != nil {
		c.JSON(http.StatusNotFound, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, gin.H{"revoked": id})
}
