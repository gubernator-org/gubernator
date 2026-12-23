package secrets

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/gubernator-org/gubernator/internal/db"
	"github.com/gubernator-org/gubernator/internal/storage"
)

// vaultPassphrase derives the cluster-wide AES-256-GCM encryption passphrase.
// Priority: GBNT_VAULT_KEY env var -> cluster API token -> fallback default.
func vaultPassphrase() string {
	if env := strings.TrimSpace(os.Getenv("GBNT_VAULT_KEY")); env != "" {
		return env
	}
	if db.DB != nil {
		if tok := strings.TrimSpace(db.GetAPIToken()); tok != "" {
			return tok
		}
	}
	return "gubernator-default-praetorian-vault-key-change-me"
}

// EncryptValue encrypts a plaintext secret using AES-256-GCM and encodes it as base64.
func EncryptValue(plaintext string) (string, error) {
	if plaintext == "" {
		return "", errors.New("secret value cannot be empty")
	}
	var buf bytes.Buffer
	if err := storage.EncryptStream(strings.NewReader(plaintext), &buf, vaultPassphrase()); err != nil {
		return "", fmt.Errorf("encrypt secret: %w", err)
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes()), nil
}

// DecryptValue decodes a base64 AES-256-GCM ciphertext and returns the plaintext secret.
func DecryptValue(encoded string) (string, error) {
	if encoded == "" {
		return "", errors.New("encrypted secret value is empty")
	}
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", fmt.Errorf("decode secret: %w", err)
	}
	var buf bytes.Buffer
	if err := storage.DecryptStream(bytes.NewReader(raw), &buf, vaultPassphrase()); err != nil {
		return "", fmt.Errorf("decrypt secret: %w", err)
	}
	return buf.String(), nil
}

// MaskHint produces a safe masked preview of a secret value without exposing it.
func MaskHint(plaintext string) string {
	s := strings.TrimSpace(plaintext)
	if len(s) <= 8 {
		return "****"
	}
	return s[:3] + "..." + s[len(s)-3:]
}
