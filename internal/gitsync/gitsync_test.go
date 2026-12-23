package gitsync

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/gubernator-org/gubernator/internal/db"
)

func initTestDB(t *testing.T) {
	t.Helper()
	if err := db.Init(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())); err != nil {
		t.Fatalf("db.Init: %v", err)
	}
}

func runGitCmd(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@gbnt.local",
		"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@gbnt.local",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v failed: %v\n%s", args, err, string(out))
	}
	return strings.TrimSpace(string(out))
}

func TestParseServiceGitLabelsSimpleAndIndexed(t *testing.T) {
	labels := map[string]string{
		"gbnt.git.repo":        "https://github.com/org/site.git",
		"gbnt.git.branch":      "prod",
		"gbnt.git.path":        "/var/contenedores/site/www",
		"gbnt.git.subpath":     "dist",
		"gbnt.git.auth":        "github-prod",
		"gbnt.git.strategy":    "release-dir",
		"gbnt.git.sync":        "poll",
		"gbnt.git.interval":    "2m",
		"gbnt.git.post_reload": "nginx -s reload",
	}
	vols := []string{"/var/contenedores/site/www:/usr/share/nginx/html:ro"}
	specs, err := ParseServiceGitLabels("web", labels, vols)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(specs) != 1 || specs[0].Branch != "prod" || specs[0].Subpath != "dist" || specs[0].Sync != "poll" {
		t.Fatalf("unexpected specs: %+v", specs)
	}

	// Indexed multi-repo
	idxLabels := map[string]string{
		"gbnt.git.0.repo": "https://github.com/org/app.git",
		"gbnt.git.0.path": "/var/contenedores/multi/app",
		"gbnt.git.1.repo": "https://github.com/org/cfg.git",
		"gbnt.git.1.path": "/var/contenedores/multi/cfg",
	}
	idxVols := []string{"/var/contenedores/multi/app:/app", "/var/contenedores/multi/cfg:/etc/app"}
	idxSpecs, err := ParseServiceGitLabels("api", idxLabels, idxVols)
	if err != nil {
		t.Fatalf("unexpected indexed error: %v", err)
	}
	if len(idxSpecs) != 2 || idxSpecs[0].Index != 0 || idxSpecs[1].Index != 1 {
		t.Fatalf("unexpected indexed specs: %+v", idxSpecs)
	}

	// Reject subpath traversal
	badLabels := map[string]string{
		"gbnt.git.repo":    "https://github.com/org/site.git",
		"gbnt.git.path":    "/var/contenedores/site/www",
		"gbnt.git.subpath": "../secret",
	}
	if _, err := ParseServiceGitLabels("web", badLabels, vols); err == nil {
		t.Fatal("expected error for subpath traversal")
	}

	// Reject unmatched volume path
	mismatchLabels := map[string]string{
		"gbnt.git.repo": "https://github.com/org/site.git",
		"gbnt.git.path": "/var/contenedores/other/dir",
	}
	if _, err := ParseServiceGitLabels("web", mismatchLabels, vols); err == nil {
		t.Fatal("expected error when path does not match any volume mount")
	}
}

func TestGitCredentialVaultEncryptDecrypt(t *testing.T) {
	initTestDB(t)
	t.Setenv("GBNT_VAULT_KEY", "test-vault-secret-12345")

	cred, err := CreateCredential("github-prod", "https_token", "octocat", "ghp_superSecretToken9876")
	if err != nil {
		t.Fatalf("CreateCredential: %v", err)
	}
	if strings.Contains(cred.EncryptedSecret, "superSecret") {
		t.Fatal("secret must not be stored in plaintext")
	}
	if cred.SecretHint != "ghp_...9876" {
		t.Errorf("unexpected hint: %s", cred.SecretHint)
	}

	plain, err := DecryptSecret(cred.EncryptedSecret)
	if err != nil {
		t.Fatalf("DecryptSecret: %v", err)
	}
	if plain != "ghp_superSecretToken9876" {
		t.Fatalf("decrypted mismatch: %q", plain)
	}

	list, err := ListCredentials()
	if err != nil || len(list) != 1 {
		t.Fatalf("ListCredentials: %v, len=%d", err, len(list))
	}
	if err := DeleteCredential("github-prod"); err != nil {
		t.Fatalf("DeleteCredential: %v", err)
	}
}

func TestSyncServiceGitVolumesReleaseDirAndRollback(t *testing.T) {
	initTestDB(t)
	tmp := t.TempDir()
	cacheRoot := filepath.Join(tmp, "cache")
	t.Setenv("GBNT_GIT_CACHE_DIR", cacheRoot)

	// Create a real local git repository with v1 and v2 commits
	repoDir := filepath.Join(tmp, "origin-repo")
	if err := os.MkdirAll(repoDir, 0755); err != nil {
		t.Fatal(err)
	}
	runGitCmd(t, repoDir, "init", "-b", "main")
	if err := os.WriteFile(filepath.Join(repoDir, "index.html"), []byte("<h1>v1</h1>"), 0644); err != nil {
		t.Fatal(err)
	}
	runGitCmd(t, repoDir, "add", ".")
	runGitCmd(t, repoDir, "commit", "-m", "initial v1")
	shaV1 := runGitCmd(t, repoDir, "rev-parse", "HEAD")

	repoURL := "file://" + repoDir
	volPath := filepath.Join(tmp, "volumes", "www")
	specs := []GitVolumeSpec{
		{
			Service:  "web",
			Index:    -1,
			Repo:     repoURL,
			Branch:   "main",
			Path:     volPath,
			Strategy: "release-dir",
			Sync:     "on-deploy",
		},
	}

	// Sync revision 1
	snaps1, ov1, err := SyncServiceGitVolumes("demo-site", 1, specs, nil, nil)
	if err != nil {
		t.Fatalf("sync rev 1: %v", err)
	}
	if len(snaps1) != 1 || snaps1[0].CommitSHA != shaV1 {
		t.Fatalf("expected sha %s, got %+v", shaV1, snaps1)
	}
	rel1 := ov1[volPath]
	data1, err := os.ReadFile(filepath.Join(rel1, "index.html"))
	if err != nil || string(data1) != "<h1>v1</h1>" {
		t.Fatalf("rev 1 content mismatch: %q (%v)", string(data1), err)
	}

	// Advance origin to v2
	if err := os.WriteFile(filepath.Join(repoDir, "index.html"), []byte("<h1>v2</h1>"), 0644); err != nil {
		t.Fatal(err)
	}
	runGitCmd(t, repoDir, "add", ".")
	runGitCmd(t, repoDir, "commit", "-m", "upgrade v2")
	shaV2 := runGitCmd(t, repoDir, "rev-parse", "HEAD")

	// Check ls-remote detects v2
	remoteHead, err := ResolveRemoteHead(repoURL, "main", "")
	if err != nil || remoteHead != shaV2 {
		t.Fatalf("ResolveRemoteHead mismatch: got %q want %q (%v)", remoteHead, shaV2, err)
	}

	// Sync revision 2
	snaps2, ov2, err := SyncServiceGitVolumes("demo-site", 2, specs, nil, nil)
	if err != nil {
		t.Fatalf("sync rev 2: %v", err)
	}
	rel2 := ov2[volPath]
	if rel2 == rel1 {
		t.Fatalf("expected distinct immutable release dirs, both were %s", rel1)
	}
	// Verify v1 release dir is still untouched (Blue & Green coexist!)
	stillV1, _ := os.ReadFile(filepath.Join(rel1, "index.html"))
	gotV2, _ := os.ReadFile(filepath.Join(rel2, "index.html"))
	if string(stillV1) != "<h1>v1</h1>" || string(gotV2) != "<h1>v2</h1>" {
		t.Fatalf("release isolation broken: rel1=%q rel2=%q", string(stillV1), string(gotV2))
	}
	if snaps2[0].CommitSHA != shaV2 {
		t.Fatalf("expected shaV2 %s, got %s", shaV2, snaps2[0].CommitSHA)
	}

	// Rollback to pinned shaV1
	snapsRB, ovRB, err := SyncServiceGitVolumes("demo-site", 3, specs, map[string]string{volPath: shaV1}, nil)
	if err != nil {
		t.Fatalf("rollback sync: %v", err)
	}
	gotRB, _ := os.ReadFile(filepath.Join(ovRB[volPath], "index.html"))
	if string(gotRB) != "<h1>v1</h1>" || snapsRB[0].CommitSHA != shaV1 {
		t.Fatalf("rollback content mismatch: %q sha=%s", string(gotRB), snapsRB[0].CommitSHA)
	}

	// Inplace mode test
	inplacePath := filepath.Join(tmp, "inplace-www")
	specs[0].Path = inplacePath
	specs[0].Strategy = "inplace"
	_, _, err = SyncServiceGitVolumes("demo-site", 4, specs, map[string]string{inplacePath: shaV2}, nil)
	if err != nil {
		t.Fatalf("inplace sync: %v", err)
	}
	gotInplace, _ := os.ReadFile(filepath.Join(inplacePath, "index.html"))
	if string(gotInplace) != "<h1>v2</h1>" {
		t.Fatalf("inplace content mismatch: %q", string(gotInplace))
	}
}
