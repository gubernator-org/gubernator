package docker

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gubernator-org/gubernator/internal/db"
)

func initRegistryTestDB(t *testing.T) {
	t.Helper()
	if err := db.Init(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())); err != nil {
		t.Fatalf("db.Init: %v", err)
	}
	t.Setenv("GBNT_VAULT_KEY", "test-registry-vault-secret")
}

func TestRegistryCredentialCRUDAndEncryption(t *testing.T) {
	initRegistryTestDB(t)

	cred, err := CreateRegistryCredential("dockerhub-corp", "https://hub.docker.com/", "dockerhub", "acme", "dckr_pat_superSecret1234", false, true)
	if err != nil {
		t.Fatalf("CreateRegistryCredential: %v", err)
	}
	if cred.RegistryURL != "docker.io" {
		t.Fatalf("expected normalized docker.io, got %s", cred.RegistryURL)
	}
	if strings.Contains(cred.EncryptedSecret, "superSecret") {
		t.Fatal("registry secret must be encrypted")
	}
	if cred.SecretHint != "dckr...1234" {
		t.Errorf("unexpected hint: %s", cred.SecretHint)
	}

	resolved, err := ResolveRegistryCredential("", "nginx:alpine")
	if err != nil || resolved == nil || resolved.Name != "dockerhub-corp" {
		t.Fatalf("expected auto-match to dockerhub-corp, got %+v (%v)", resolved, err)
	}

	// Ephemeral docker config.json
	cfgDir, cleanup, err := prepareDockerConfigDir(cred)
	if err != nil {
		t.Fatalf("prepareDockerConfigDir: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(cfgDir, "config.json"))
	if err != nil {
		t.Fatalf("read config.json: %v", err)
	}
	if !strings.Contains(string(data), "https://index.docker.io/v1/") {
		t.Fatalf("missing docker.io auth server key: %s", string(data))
	}
	cleanup()
	if _, err := os.Stat(cfgDir); !os.IsNotExist(err) {
		t.Fatal("expected ephemeral config dir cleaned up")
	}

	// List & Delete
	list, err := ListRegistryCredentials()
	if err != nil || len(list) != 1 {
		t.Fatalf("expected 1 credential, got %d (%v)", len(list), err)
	}
	if err := DeleteRegistryCredential(cred.ID); err != nil {
		t.Fatalf("DeleteRegistryCredential: %v", err)
	}
}

func TestComputePushTarget(t *testing.T) {
	local := &db.RegistryCredential{RegistryURL: "registry.gbnt.local", Username: "admin"}
	if got := ComputePushTarget("myapp:1.0", "", local); got != "registry.gbnt.local/myapp:1.0" {
		t.Errorf("got %s, want registry.gbnt.local/myapp:1.0", got)
	}
	if got := ComputePushTarget("ghcr.io/org/myapp:1.0", "", local); got != "registry.gbnt.local/org/myapp:1.0" {
		t.Errorf("got %s, want registry.gbnt.local/org/myapp:1.0", got)
	}
	hub := &db.RegistryCredential{RegistryURL: "docker.io", Username: "octo"}
	if got := ComputePushTarget("myapp:1.0", "", hub); got != "octo/myapp:1.0" {
		t.Errorf("got %s, want octo/myapp:1.0", got)
	}
}

func TestBrowseRegistryCatalogDirect(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		user, pass, ok := r.BasicAuth()
		if !ok || user != "ci" || pass != "secret" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.URL.Path {
		case "/v2/_catalog":
			_ = json.NewEncoder(w).Encode(map[string]any{"repositories": []string{"web", "api"}})
		case "/v2/web/tags/list":
			_ = json.NewEncoder(w).Encode(map[string]any{"name": "web", "tags": []string{"v1", "v2"}})
		case "/v2/api/tags/list":
			_ = json.NewEncoder(w).Encode(map[string]any{"name": "api", "tags": []string{"latest"}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	entries, err := BrowseRegistryCatalogDirect(srv.URL, "ci", "secret", true)
	if err != nil {
		t.Fatalf("BrowseRegistryCatalogDirect: %v", err)
	}
	if len(entries) != 2 || entries[0].Repository != "web" || len(entries[0].Tags) != 2 {
		t.Fatalf("unexpected catalog entries: %+v", entries)
	}
}

func TestBuildLocalRegistryCompose(t *testing.T) {
	yml := BuildLocalRegistryCompose("reg.internal.local")
	if !strings.Contains(yml, "registry:2") || !strings.Contains(yml, "reg.internal.local") {
		t.Fatalf("unexpected local registry compose:\n%s", yml)
	}
}
