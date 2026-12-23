package secrets

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/gubernator-org/gubernator/internal/db"
)

// RevealSecret retrieves a secret's metadata and decrypted plaintext value by ID or name.
// Intended strictly for audited admin-only UI/API reveal requests.
func RevealSecret(idOrName string) (*db.PraetorianSecret, string, error) {
	if db.DB == nil {
		return nil, "", errors.New("database is not initialized")
	}
	var row db.PraetorianSecret
	if err := db.DB.Where("id = ? OR name = ?", idOrName, idOrName).First(&row).Error; err != nil {
		return nil, "", fmt.Errorf("secret %q not found", idOrName)
	}
	if IsVaultRunning() && row.SyncedToBao {
		if val, err := GetSecretFromOpenBao(row.Name); err == nil && val != "" {
			return &row, val, nil
		}
	}
	val, err := DecryptValue(row.EncryptedValue)
	if err != nil {
		return nil, "", err
	}
	return &row, val, nil
}

// RotateVaultRootToken generates a new 256-bit root token, persists it encrypted in ClusterConfig,
// restarts OpenBao if currently running, and re-syncs all encrypted SQLite secrets.
func RotateVaultRootToken() (string, error) {
	if db.DB == nil {
		return "", errors.New("database is not initialized")
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", fmt.Errorf("generate vault root token: %w", err)
	}
	token := "bao-" + hex.EncodeToString(raw)
	enc, err := EncryptValue(token)
	if err != nil {
		return "", fmt.Errorf("encrypt vault root token: %w", err)
	}
	if err := db.DB.Model(&db.ClusterConfig{}).Where("id = ?", "global").Update("vault_root_token_enc", enc).Error; err != nil {
		return "", fmt.Errorf("persist vault root token: %w", err)
	}
	if IsVaultRunning() {
		if err := EnableVault(); err != nil {
			return token, fmt.Errorf("root token updated, but OpenBao restart failed: %w", err)
		}
	}
	return token, nil
}

// ImportAllFromOpenBao discovers keys stored under secret/metadata/gubernator in OpenBao KV v2
// and imports them encrypted into SQLite (updating SyncedToBao on existing rows).
func ImportAllFromOpenBao() (int, error) {
	if db.DB == nil {
		return 0, errors.New("database is not initialized")
	}
	if !IsVaultRunning() {
		return 0, errors.New("OpenBao container is not running")
	}
	metaPath := strings.Replace(VaultKVPrefix, "/data/", "/metadata/", 1)
	resp, err := vaultRequest("LIST", "/v1/"+metaPath, nil)
	if err != nil {
		return 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusNotFound {
		return 0, nil
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return 0, fmt.Errorf("OpenBao list HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	var parsed struct {
		Data struct {
			Keys []string `json:"keys"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return 0, err
	}

	imported := 0
	for _, k := range parsed.Data.Keys {
		name := strings.TrimSuffix(strings.TrimSpace(k), "/")
		if name == "" || strings.HasSuffix(k, "/") {
			continue
		}
		val, err := GetSecretFromOpenBao(name)
		if err != nil || val == "" {
			continue
		}
		var existing db.PraetorianSecret
		if err := db.DB.Where("name = ?", name).First(&existing).Error; err == nil {
			if !existing.SyncedToBao {
				_ = db.DB.Model(&existing).Update("synced_to_bao", true).Error
			}
			continue
		}
		if _, err := UpsertSecret(name, val, "Imported from OpenBao", "global", "openbao-import"); err == nil {
			imported++
		}
	}
	return imported, nil
}

func ensureBaoPolicy(policy string) (string, error) {
	policyName := "gbnt-vault-" + policy
	var hcl string
	if policy == "read-write" {
		hcl = fmt.Sprintf(`path "%s/*" { capabilities = ["create", "read", "update", "delete", "list"] }
path "secret/metadata/gubernator/*" { capabilities = ["create", "read", "update", "delete", "list"] }
path "secret/metadata/gubernator" { capabilities = ["list"] }`, VaultKVPrefix)
	} else {
		hcl = fmt.Sprintf(`path "%s/*" { capabilities = ["read", "list"] }
path "secret/metadata/gubernator/*" { capabilities = ["read", "list"] }
path "secret/metadata/gubernator" { capabilities = ["list"] }`, VaultKVPrefix)
	}
	resp, err := vaultRequest(http.MethodPut, "/v1/sys/policies/acl/"+policyName, map[string]string{
		"policy": hcl,
	})
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return "", fmt.Errorf("OpenBao policy HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(b)))
	}
	return policyName, nil
}

// CreateVaultAccessToken mints a scoped OpenBao access token (or an encrypted local token if OpenBao is stopped).
func CreateVaultAccessToken(name, scope, policy, ttl, createdBy string) (*db.VaultAccessToken, string, error) {
	if db.DB == nil {
		return nil, "", errors.New("database is not initialized")
	}
	name = strings.TrimSpace(name)
	if err := ValidateSecretName(name); err != nil {
		return nil, "", err
	}
	scope = strings.TrimSpace(scope)
	if scope == "" {
		scope = "global"
	}
	policy = strings.ToLower(strings.TrimSpace(policy))
	if policy == "" {
		policy = "read-only"
	}
	if policy != "read-only" && policy != "read-write" {
		return nil, "", fmt.Errorf("invalid policy %q (must be 'read-only' or 'read-write')", policy)
	}
	ttl = strings.TrimSpace(ttl)
	createdBy = strings.TrimSpace(createdBy)
	if createdBy == "" {
		createdBy = "admin"
	}

	var expiresAt *time.Time
	if ttl != "" && !strings.EqualFold(ttl, "never") {
		if d, err := time.ParseDuration(ttl); err == nil && d > 0 {
			exp := time.Now().UTC().Add(d)
			expiresAt = &exp
		}
	}

	var plaintextToken, accessor string
	if IsVaultRunning() {
		policyName, err := ensureBaoPolicy(policy)
		if err != nil {
			slog.Warn("vault-secrets: failed to ensure OpenBao ACL policy, falling back to local token", "err", err)
		} else {
			payload := map[string]interface{}{
				"display_name": name,
				"policies":     []string{policyName},
				"renewable":    true,
			}
			if ttl != "" && !strings.EqualFold(ttl, "never") {
				payload["ttl"] = ttl
			}
			resp, err := vaultRequest(http.MethodPost, "/v1/auth/token/create", payload)
			if err == nil {
				defer func() { _ = resp.Body.Close() }()
				if resp.StatusCode >= 200 && resp.StatusCode < 300 {
					var parsed struct {
						Auth struct {
							ClientToken string `json:"client_token"`
							Accessor    string `json:"accessor"`
						} `json:"auth"`
					}
					if decErr := json.NewDecoder(resp.Body).Decode(&parsed); decErr == nil && parsed.Auth.ClientToken != "" {
						plaintextToken = parsed.Auth.ClientToken
						accessor = parsed.Auth.Accessor
					}
				} else {
					b, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
					slog.Warn("vault-secrets: OpenBao token create failed, falling back to local token", "status", resp.StatusCode, "body", strings.TrimSpace(string(b)))
				}
			}
		}
	}

	if plaintextToken == "" {
		raw := make([]byte, 24)
		if _, err := rand.Read(raw); err != nil {
			return nil, "", fmt.Errorf("generate token: %w", err)
		}
		plaintextToken = "bao-app-" + hex.EncodeToString(raw)
	}

	enc, err := EncryptValue(plaintextToken)
	if err != nil {
		return nil, "", err
	}

	row := &db.VaultAccessToken{
		ID:             "vtok-" + uuid.New().String()[:8],
		Name:           name,
		Scope:          scope,
		Policy:         policy,
		TokenHint:      MaskHint(plaintextToken),
		EncryptedToken: enc,
		BaoAccessor:    accessor,
		TTL:            ttl,
		ExpiresAt:      expiresAt,
		CreatedBy:      createdBy,
	}
	if err := db.DB.Create(row).Error; err != nil {
		return nil, "", fmt.Errorf("save access token: %w", err)
	}
	return row, plaintextToken, nil
}

// ListVaultAccessTokens returns metadata for all stored OpenBao access tokens (never encrypted/plaintext tokens).
func ListVaultAccessTokens() ([]db.VaultAccessToken, error) {
	if db.DB == nil {
		return []db.VaultAccessToken{}, nil
	}
	rows := make([]db.VaultAccessToken, 0)
	if err := db.DB.Order("created_at desc").Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// RevokeVaultAccessToken revokes an OpenBao token accessor (if running) and deletes the DB record.
func RevokeVaultAccessToken(idOrName string) error {
	if db.DB == nil {
		return errors.New("database is not initialized")
	}
	var row db.VaultAccessToken
	if err := db.DB.Where("id = ? OR name = ?", idOrName, idOrName).First(&row).Error; err != nil {
		return fmt.Errorf("access token %q not found", idOrName)
	}
	if IsVaultRunning() && row.BaoAccessor != "" {
		resp, err := vaultRequest(http.MethodPost, "/v1/auth/token/revoke-accessor", map[string]string{
			"accessor": row.BaoAccessor,
		})
		if err != nil {
			slog.Warn("vault-secrets: revoke-accessor failed", "token", row.Name, "err", err)
		} else {
			_ = resp.Body.Close()
		}
	}
	return db.DB.Delete(&row).Error
}
