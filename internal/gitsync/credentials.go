package gitsync

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/google/uuid"

	"github.com/gubernator-org/gubernator/internal/db"
	"github.com/gubernator-org/gubernator/internal/storage"
)

// vaultPassphrase derives the cluster-wide encryption passphrase for GitCredential rows.
func vaultPassphrase() string {
	if env := strings.TrimSpace(os.Getenv("GBNT_VAULT_KEY")); env != "" {
		return env
	}
	if db.DB != nil {
		if tok := strings.TrimSpace(db.GetAPIToken()); tok != "" {
			return tok
		}
	}
	return "gubernator-default-git-vault-key-change-me"
}

// EncryptSecret encrypts a plaintext token or SSH private key using AES-256-GCM.
func EncryptSecret(plaintext string) (string, error) {
	if plaintext == "" {
		return "", errors.New("secret cannot be empty")
	}
	var buf bytes.Buffer
	if err := storage.EncryptStream(strings.NewReader(plaintext), &buf, vaultPassphrase()); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes()), nil
}

// DecryptSecret decrypts an AES-256-GCM encrypted GitCredential secret.
func DecryptSecret(encoded string) (string, error) {
	raw, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", fmt.Errorf("decode secret: %w", err)
	}
	var buf bytes.Buffer
	if err := storage.DecryptStream(bytes.NewReader(raw), &buf, vaultPassphrase()); err != nil {
		return "", err
	}
	return buf.String(), nil
}

func makeSecretHint(authType, secret string) string {
	s := strings.TrimSpace(secret)
	if authType == "ssh_key" {
		sum := sha256.Sum256([]byte(s))
		return "SHA256:" + hex.EncodeToString(sum[:8])
	}
	if len(s) <= 8 {
		return "****"
	}
	return s[:4] + "..." + s[len(s)-4:]
}

// CreateCredential persists a new encrypted GitCredential.
func CreateCredential(name, authType, username, secret string) (*db.GitCredential, error) {
	name = strings.TrimSpace(name)
	authType = strings.ToLower(strings.TrimSpace(authType))
	if name == "" {
		return nil, errors.New("credential name is required")
	}
	if authType != "https_token" && authType != "ssh_key" {
		return nil, fmt.Errorf("invalid auth_type %q (must be 'https_token' or 'ssh_key')", authType)
	}
	if strings.TrimSpace(secret) == "" {
		return nil, errors.New("secret is required")
	}

	enc, err := EncryptSecret(secret)
	if err != nil {
		return nil, fmt.Errorf("encrypt secret: %w", err)
	}

	cred := &db.GitCredential{
		ID:              "gitcred-" + uuid.New().String()[:8],
		Name:            name,
		AuthType:        authType,
		Username:        strings.TrimSpace(username),
		EncryptedSecret: enc,
		SecretHint:      makeSecretHint(authType, secret),
	}
	if cred.AuthType == "https_token" && cred.Username == "" {
		cred.Username = "git"
	}
	if err := db.DB.Create(cred).Error; err != nil {
		return nil, fmt.Errorf("save credential: %w", err)
	}
	return cred, nil
}

// ListCredentials returns all stored GitCredentials (without decrypted secrets).
func ListCredentials() ([]db.GitCredential, error) {
	creds := make([]db.GitCredential, 0)
	if err := db.DB.Order("name asc").Find(&creds).Error; err != nil {
		return nil, err
	}
	return creds, nil
}

// DeleteCredential removes a GitCredential by ID or Name.
func DeleteCredential(idOrName string) error {
	res := db.DB.Where("id = ? OR name = ?", idOrName, idOrName).Delete(&db.GitCredential{})
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected == 0 {
		return fmt.Errorf("git credential %q not found", idOrName)
	}
	return nil
}

// prepareGitAuthEnv returns extra env vars and a cleanup func for running git commands with the named credential.
func prepareGitAuthEnv(authAlias string) (env []string, cleanup func(), err error) {
	cleanup = func() {}
	authAlias = strings.TrimSpace(authAlias)
	if authAlias == "" {
		return []string{"GIT_TERMINAL_PROMPT=0"}, cleanup, nil
	}

	var cred db.GitCredential
	if err := db.DB.Where("name = ? OR id = ?", authAlias, authAlias).First(&cred).Error; err != nil {
		return nil, cleanup, fmt.Errorf("git credential %q not found", authAlias)
	}

	secret, err := DecryptSecret(cred.EncryptedSecret)
	if err != nil {
		return nil, cleanup, fmt.Errorf("decrypt git credential %q: %w", authAlias, err)
	}

	tmpDir, err := os.MkdirTemp("", "gbnt-git-auth-*")
	if err != nil {
		return nil, cleanup, err
	}
	cleanup = func() { _ = os.RemoveAll(tmpDir) }

	if cred.AuthType == "ssh_key" {
		keyPath := filepath.Join(tmpDir, "id_key")
		if !strings.HasSuffix(secret, "\n") {
			secret += "\n"
		}
		if err := os.WriteFile(keyPath, []byte(secret), 0600); err != nil {
			cleanup()
			return nil, func() {}, err
		}
		sshCmd := fmt.Sprintf("ssh -i %s -o StrictHostKeyChecking=no -o UserKnownHostsFile=/dev/null -o BatchMode=yes", keyPath)
		return []string{
			"GIT_TERMINAL_PROMPT=0",
			"GIT_SSH_COMMAND=" + sshCmd,
		}, cleanup, nil
	}

	// HTTPS token via ephemeral GIT_ASKPASS script
	askPassPath := filepath.Join(tmpDir, "askpass.sh")
	script := "#!/bin/sh\ncase \"$1\" in\n  *Username*) printf '%s\\n' \"$GBNT_GIT_USER\" ;;\n  *) printf '%s\\n' \"$GBNT_GIT_PASS\" ;;\nesac\n"
	if err := os.WriteFile(askPassPath, []byte(script), 0700); err != nil {
		cleanup()
		return nil, func() {}, err
	}
	user := cred.Username
	if user == "" {
		user = "git"
	}
	return []string{
		"GIT_TERMINAL_PROMPT=0",
		"GIT_ASKPASS=" + askPassPath,
		"GBNT_GIT_USER=" + user,
		"GBNT_GIT_PASS=" + secret,
	}, cleanup, nil
}

// GitConnectionResult summarizes a live connectivity test against a Git repository.
type GitConnectionResult struct {
	OK       bool     `json:"ok"`
	Repo     string   `json:"repo"`
	Branches []string `json:"branches"`
	Tags     []string `json:"tags"`
	HeadSHA  string   `json:"head_sha,omitempty"`
	Error    string   `json:"error,omitempty"`
}

// TestGitConnection verifies repository access using optional stored credentials and lists branches/tags.
func TestGitConnection(repoURL, branch, authAlias string) (*GitConnectionResult, error) {
	repoURL = strings.TrimSpace(repoURL)
	if repoURL == "" {
		return nil, errors.New("repo URL is required")
	}
	env, cleanup, err := prepareGitAuthEnv(authAlias)
	if err != nil {
		return &GitConnectionResult{OK: false, Repo: repoURL, Error: err.Error()}, err
	}
	defer cleanup()

	cmd := exec.Command("git", "ls-remote", "--heads", "--tags", repoURL)
	cmd.Env = append(os.Environ(), env...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return &GitConnectionResult{OK: false, Repo: repoURL, Error: msg}, nil
	}

	res := &GitConnectionResult{
		OK:       true,
		Repo:     repoURL,
		Branches: make([]string, 0),
		Tags:     make([]string, 0),
	}
	for _, line := range strings.Split(strings.TrimSpace(stdout.String()), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		sha, ref := fields[0], fields[1]
		if strings.HasPrefix(ref, "refs/heads/") {
			b := strings.TrimPrefix(ref, "refs/heads/")
			res.Branches = append(res.Branches, b)
			if branch != "" && b == branch {
				res.HeadSHA = sha
			}
		} else if strings.HasPrefix(ref, "refs/tags/") && !strings.HasSuffix(ref, "^{}") {
			t := strings.TrimPrefix(ref, "refs/tags/")
			res.Tags = append(res.Tags, t)
			if branch != "" && t == branch {
				res.HeadSHA = sha
			}
		}
	}
	return res, nil
}
