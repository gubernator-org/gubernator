package secrets

import (
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/gubernator-org/gubernator/internal/db"
)

var secretNameRegex = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_./-]{0,127}$`)

// ErrSecretScopeConflict is returned when saving a secret with a name that already exists in a different scope.
var ErrSecretScopeConflict = errors.New("secret name already exists in another scope")

// ValidateSecretName enforces safe secret identifier characters.
func ValidateSecretName(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return errors.New("secret name is required")
	}
	if !secretNameRegex.MatchString(name) {
		return fmt.Errorf("invalid secret name %q (allowed: letters, digits, '_', '-', '.', '/')", name)
	}
	return nil
}

// ListSecrets returns metadata for stored Praetorian secrets (never returning plaintext values).
func ListSecrets(scope string) ([]db.PraetorianSecret, error) {
	if db.DB == nil {
		return []db.PraetorianSecret{}, nil
	}
	rows := make([]db.PraetorianSecret, 0)
	q := db.DB.Order("name asc")
	if s := strings.TrimSpace(scope); s != "" && s != "all" {
		q = q.Where("scope = ?", s)
	}
	if err := q.Find(&rows).Error; err != nil {
		return nil, err
	}
	return rows, nil
}

// UpsertSecret creates a new encrypted secret or rotates the value of an existing one (incrementing Version).
// An empty scope means "global" for a new secret and "unchanged" for an existing one, so that
// rotating a stack's secret does not make it readable by every other stack.
func UpsertSecret(name, value, description, scope, createdBy string) (*db.PraetorianSecret, error) {
	if db.DB == nil {
		return nil, errors.New("database is not initialized")
	}
	name = strings.TrimSpace(name)
	if err := ValidateSecretName(name); err != nil {
		return nil, err
	}
	if value == "" {
		return nil, errors.New("secret value is required")
	}
	scope = strings.TrimSpace(scope)
	description = strings.TrimSpace(description)
	createdBy = strings.TrimSpace(createdBy)
	if createdBy == "" {
		createdBy = "system"
	}

	var existing db.PraetorianSecret
	findErr := db.DB.Where("name = ?", name).First(&existing).Error
	if findErr != nil && !errors.Is(findErr, gorm.ErrRecordNotFound) {
		return nil, findErr
	}
	if findErr == nil && scope != "" && scope != existing.Scope {
		return nil, fmt.Errorf(
			"%w: secret %q already exists in scope %q — please choose a different name (for example %q) or rotate it in its current scope; if you need hierarchical per-path secret namespaces, you can enable the OpenBao Vault module (`gbnt secret enable` or Dashboard -> Vault / OpenBao)",
			ErrSecretScopeConflict, name, existing.Scope, scope+"_"+name,
		)
	}

	enc, err := EncryptValue(value)
	if err != nil {
		return nil, err
	}
	hint := MaskHint(value)

	synced := false
	if IsVaultRunning() {
		if syncErr := SyncSecretToOpenBao(name, value); syncErr != nil {
			slog.Warn("praetorian guard: failed to sync secret to OpenBao", "secret", name, "err", syncErr)
		} else {
			synced = true
		}
	}

	if findErr == nil {
		existing.EncryptedValue = enc
		existing.ValueHint = hint
		existing.Version++
		if description != "" {
			existing.Description = description
		}
		if scope != "" {
			existing.Scope = scope
		}
		existing.SyncedToBao = synced
		existing.CreatedBy = createdBy
		if err := db.DB.Save(&existing).Error; err != nil {
			return nil, fmt.Errorf("update secret: %w", err)
		}
		return &existing, nil
	}

	if scope == "" {
		scope = "global"
	}
	row := &db.PraetorianSecret{
		ID:             "sec-" + uuid.New().String()[:8],
		Name:           name,
		Description:    description,
		Scope:          scope,
		EncryptedValue: enc,
		ValueHint:      hint,
		Version:        1,
		SyncedToBao:    synced,
		CreatedBy:      createdBy,
	}
	if err := db.DB.Create(row).Error; err != nil {
		return nil, fmt.Errorf("create secret: %w", err)
	}
	return row, nil
}

// GetSecretValue resolves a secret's plaintext value for the given stack scope (matching stackScope or "global").
// Prefers OpenBao KV v2 when running and falls back to the AES-256-GCM SQLite store.
func GetSecretValue(name, stackScope string) (string, error) {
	if db.DB == nil {
		return "", errors.New("database is not initialized")
	}
	name = strings.TrimSpace(name)
	var row db.PraetorianSecret
	q := db.DB.Where("name = ?", name)
	if s := strings.TrimSpace(stackScope); s != "" && s != "global" {
		q = q.Where("scope = ? OR scope = ?", s, "global")
	}
	if err := q.First(&row).Error; err != nil {
		return "", fmt.Errorf("praetorian guard: secret %q not found", name)
	}

	if IsVaultRunning() && row.SyncedToBao {
		if val, err := GetSecretFromOpenBao(name); err == nil && val != "" {
			return val, nil
		}
	}
	return DecryptValue(row.EncryptedValue)
}

// DeleteSecret removes a secret by ID or name from SQLite and OpenBao.
func DeleteSecret(idOrName string) error {
	if db.DB == nil {
		return errors.New("database is not initialized")
	}
	var row db.PraetorianSecret
	if err := db.DB.Where("id = ? OR name = ?", idOrName, idOrName).First(&row).Error; err != nil {
		return fmt.Errorf("secret %q not found", idOrName)
	}
	if err := db.DB.Delete(&row).Error; err != nil {
		return err
	}
	if IsVaultRunning() {
		if err := DeleteSecretFromOpenBao(row.Name); err != nil {
			slog.Warn("praetorian guard: failed to delete secret from OpenBao", "secret", row.Name, "err", err)
		}
	}
	return nil
}

// CountSecrets returns the total number of stored Praetorian secrets.
func CountSecrets() int64 {
	if db.DB == nil {
		return 0
	}
	var count int64
	_ = db.DB.Model(&db.PraetorianSecret{}).Count(&count).Error
	return count
}
