package secrets

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/gubernator-org/gubernator/internal/db"
)

func setupTestDB(t *testing.T) {
	t.Helper()
	t.Setenv("GBNT_VAULT_KEY", "test-master-praetorian-key-123456")
	database, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open in-memory sqlite: %v", err)
	}
	if err := database.AutoMigrate(&db.ClusterConfig{}, &db.PraetorianSecret{}, &db.VaultAccessToken{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	database.Create(&db.ClusterConfig{
		ID:            "global",
		JoinToken:     "join-test",
		APIToken:      "api-test",
		ClusterDomain: "gbnt.local",
	})
	db.DB = database
}

func TestEncryptDecryptAndMaskHint(t *testing.T) {
	t.Setenv("GBNT_VAULT_KEY", "unit-test-key-xyz")
	plain := "super-secret-db-password-2026"
	enc, err := EncryptValue(plain)
	if err != nil {
		t.Fatalf("EncryptValue failed: %v", err)
	}
	if enc == plain || strings.Contains(enc, plain) {
		t.Fatalf("encrypted value leaked plaintext")
	}
	dec, err := DecryptValue(enc)
	if err != nil {
		t.Fatalf("DecryptValue failed: %v", err)
	}
	if dec != plain {
		t.Fatalf("expected %q, got %q", plain, dec)
	}
	if h := MaskHint("short"); h != "****" {
		t.Errorf("expected **** for short secret, got %q", h)
	}
	if h := MaskHint("abcdefghij"); h != "abc...hij" {
		t.Errorf("expected abc...hij, got %q", h)
	}
}

func TestValidateSecretName(t *testing.T) {
	for _, valid := range []string{"DB_PASSWORD", "api-key", "app/jwt.secret", "STRIPE_KEY_2026"} {
		if err := ValidateSecretName(valid); err != nil {
			t.Errorf("expected %q to be valid, got err: %v", valid, err)
		}
	}
	for _, invalid := range []string{"", "   ", "bad secret", "../escape", "$BAD"} {
		if err := ValidateSecretName(invalid); err == nil {
			t.Errorf("expected %q to be invalid", invalid)
		}
	}
}

func TestSecretStoreLifecycleAndJSONOmission(t *testing.T) {
	setupTestDB(t)

	s1, err := UpsertSecret("DB_PASSWORD", "initial-pass-999", "Postgres root", "global", "admin")
	if err != nil {
		t.Fatalf("UpsertSecret create failed: %v", err)
	}
	if s1.Version != 1 {
		t.Fatalf("expected version 1, got %d", s1.Version)
	}

	// Verify JSON serialization omits encrypted_value
	rawJSON, err := json.Marshal(s1)
	if err != nil {
		t.Fatalf("json marshal failed: %v", err)
	}
	if strings.Contains(string(rawJSON), "encrypted_value") || strings.Contains(string(rawJSON), "initial-pass-999") {
		t.Fatalf("secret JSON leaked sensitive field: %s", string(rawJSON))
	}

	// Rotate value -> version increments
	s2, err := UpsertSecret("DB_PASSWORD", "rotated-pass-888", "", "global", "admin")
	if err != nil {
		t.Fatalf("UpsertSecret update failed: %v", err)
	}
	if s2.Version != 2 {
		t.Fatalf("expected version 2, got %d", s2.Version)
	}

	val, err := GetSecretValue("DB_PASSWORD", "payments")
	if err != nil || val != "rotated-pass-888" {
		t.Fatalf("expected rotated-pass-888, got %q (err=%v)", val, err)
	}

	// Stack-scoped secret should not be accessible from another stack
	if _, err := UpsertSecret("PAYMENTS_KEY", "sk_live_1234567890", "Stripe", "payments", "admin"); err != nil {
		t.Fatalf("upsert scoped secret failed: %v", err)
	}
	if _, err := GetSecretValue("PAYMENTS_KEY", "payments"); err != nil {
		t.Fatalf("expected payments stack to read PAYMENTS_KEY: %v", err)
	}
	if _, err := GetSecretValue("PAYMENTS_KEY", "other-stack"); err == nil {
		t.Fatalf("expected other-stack to be denied access to PAYMENTS_KEY")
	}

	list, err := ListSecrets("all")
	if err != nil || len(list) != 2 {
		t.Fatalf("expected 2 secrets, got %d (err=%v)", len(list), err)
	}

	if err := DeleteSecret("DB_PASSWORD"); err != nil {
		t.Fatalf("DeleteSecret failed: %v", err)
	}
	if CountSecrets() != 1 {
		t.Fatalf("expected 1 secret remaining, got %d", CountSecrets())
	}
}

func TestResolveContainerEnv(t *testing.T) {
	setupTestDB(t)
	_, _ = UpsertSecret("PROD_DB_PASS", "s3cr3tDB!", "DB", "global", "admin")
	_, _ = UpsertSecret("API_KEY", "ak_987654321", "API", "global", "admin")
	_, _ = UpsertSecret("JWT_SECRET", "jwt_ultra_secret", "JWT", "global", "admin")

	rawEnv := []string{
		"APP_MODE=production",
		"DATABASE_URL=postgres://app:${secret:PROD_DB_PASS}@db.gbnt.local/app",
	}
	constraints := []string{
		"gbnt.secret.CUSTOM_JWT=JWT_SECRET",
		"gbnt.secrets=API_KEY",
		"gbnt.secret.vault_addr=true",
	}

	resolved, injected, err := ResolveContainerEnv(rawEnv, constraints, "myapp")
	if err != nil {
		t.Fatalf("ResolveContainerEnv failed: %v", err)
	}

	// Ensure caller slice was NOT mutated
	if !strings.Contains(rawEnv[1], "${secret:PROD_DB_PASS}") {
		t.Fatalf("rawEnv was mutated in place: %v", rawEnv)
	}

	envMap := make(map[string]string)
	for _, e := range resolved {
		parts := strings.SplitN(e, "=", 2)
		if len(parts) == 2 {
			envMap[parts[0]] = parts[1]
		}
	}

	if envMap["DATABASE_URL"] != "postgres://app:s3cr3tDB!@db.gbnt.local/app" {
		t.Errorf("unexpected DATABASE_URL: %q", envMap["DATABASE_URL"])
	}
	if envMap["CUSTOM_JWT"] != "jwt_ultra_secret" {
		t.Errorf("unexpected CUSTOM_JWT: %q", envMap["CUSTOM_JWT"])
	}
	if envMap["API_KEY"] != "ak_987654321" {
		t.Errorf("unexpected API_KEY: %q", envMap["API_KEY"])
	}
	if envMap["VAULT_ADDR"] != "http://vault.gbnt.local:8200" {
		t.Errorf("unexpected VAULT_ADDR: %q", envMap["VAULT_ADDR"])
	}
	if envMap["BAO_ADDR"] != "http://vault.gbnt.local:8200" {
		t.Errorf("unexpected BAO_ADDR: %q", envMap["BAO_ADDR"])
	}
	if len(injected) < 4 {
		t.Errorf("expected at least 4 injected secret names, got %v", injected)
	}

	// Missing secret must error cleanly
	if _, _, err := ResolveContainerEnv([]string{"X=${secret:DOES_NOT_EXIST}"}, nil, "myapp"); err == nil {
		t.Errorf("expected error for missing secret placeholder")
	}
}

func TestRevealSecretAndVaultAccessTokens(t *testing.T) {
	setupTestDB(t)
	sec, err := UpsertSecret("API_MASTER_KEY", "secret-value-123456", "Main API key", "global", "admin")
	if err != nil {
		t.Fatalf("UpsertSecret failed: %v", err)
	}
	gotMeta, gotPlain, err := RevealSecret(sec.ID)
	if err != nil {
		t.Fatalf("RevealSecret failed: %v", err)
	}
	if gotMeta.Name != "API_MASTER_KEY" || gotPlain != "secret-value-123456" {
		t.Fatalf("unexpected RevealSecret output: %s / %q", gotMeta.Name, gotPlain)
	}

	tok, plainTok, err := CreateVaultAccessToken("payments-ro", "payments", "read-only", "24h", "admin")
	if err != nil {
		t.Fatalf("CreateVaultAccessToken failed: %v", err)
	}
	if plainTok == "" || !strings.HasPrefix(plainTok, "bao-") {
		t.Fatalf("unexpected plaintext token: %q", plainTok)
	}
	if tok.ExpiresAt == nil {
		t.Errorf("expected ExpiresAt to be populated for TTL 24h")
	}
	rawJSON, _ := json.Marshal(tok)
	if strings.Contains(string(rawJSON), "encrypted_token") || strings.Contains(string(rawJSON), plainTok) {
		t.Fatalf("access token JSON leaked sensitive value: %s", string(rawJSON))
	}

	list, err := ListVaultAccessTokens()
	if err != nil || len(list) != 1 {
		t.Fatalf("expected 1 access token, got %d (err=%v)", len(list), err)
	}

	if err := RevokeVaultAccessToken(tok.ID); err != nil {
		t.Fatalf("RevokeVaultAccessToken failed: %v", err)
	}
	listAfter, _ := ListVaultAccessTokens()
	if len(listAfter) != 0 {
		t.Fatalf("expected 0 tokens after revoke, got %d", len(listAfter))
	}
}

func TestUpsertSecretWithoutScope(t *testing.T) {
	setupTestDB(t)

	created, err := UpsertSecret("SHARED_KEY", "value-1", "", "", "admin")
	if err != nil || created.Scope != "global" {
		t.Fatalf("new secret without a scope: got %+v (%v), want global", created, err)
	}

	if _, err := UpsertSecret("PAYMENTS_KEY", "value-1", "", "payments", "admin"); err != nil {
		t.Fatal(err)
	}
	rotated, err := UpsertSecret("PAYMENTS_KEY", "value-2", "", "", "admin")
	if err != nil || rotated.Scope != "payments" || rotated.Version != 2 {
		t.Fatalf("rotation without a scope: got %+v (%v), want version 2 still scoped to payments", rotated, err)
	}
	if _, err := GetSecretValue("PAYMENTS_KEY", "other-stack"); err == nil {
		t.Error("another stack can read the secret after rotating it")
	}

	for _, otherScope := range []string{"global", "billing"} {
		_, err := UpsertSecret("PAYMENTS_KEY", "value-conflict", "", otherScope, "admin")
		if !errors.Is(err, ErrSecretScopeConflict) {
			t.Fatalf("scope %q: expected ErrSecretScopeConflict, got %v", otherScope, err)
		}
		msg := err.Error()
		if !strings.Contains(msg, "different name") || !strings.Contains(msg, "OpenBao") || !strings.Contains(msg, "gbnt secret enable") {
			t.Errorf("scope %q: expected rename guidance and OpenBao Vault hint, got %q", otherScope, msg)
		}
	}
	if val, err := GetSecretValue("PAYMENTS_KEY", "payments"); err != nil || val != "value-2" {
		t.Fatalf("existing secret was modified on conflict: val=%q err=%v", val, err)
	}
	if _, err := GetSecretValue("PAYMENTS_KEY", "billing"); err == nil {
		t.Error("billing stack must not read payments secret after rejected conflict")
	}

	sameScope, err := UpsertSecret("PAYMENTS_KEY", "value-3", "", "payments", "admin")
	if err != nil || sameScope.Scope != "payments" || sameScope.Version != 3 {
		t.Fatalf("same explicit scope: got %+v (%v), want version 3 in payments", sameScope, err)
	}
}
