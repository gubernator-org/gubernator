package gitsync

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/gubernator-org/gubernator/internal/db"
)

// newRefsRepo creates an origin repository and returns its URL and a commit helper.
func newRefsRepo(t *testing.T) (dir, repoURL string, commit func(content string) string) {
	t.Helper()
	tmp := t.TempDir()
	t.Setenv("GBNT_GIT_CACHE_DIR", filepath.Join(tmp, "cache"))
	dir = filepath.Join(tmp, "origin")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	runGitCmd(t, dir, "init", "-b", "main")
	commit = func(content string) string {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, "index.html"), []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
		runGitCmd(t, dir, "add", ".")
		runGitCmd(t, dir, "commit", "-m", content)
		return runGitCmd(t, dir, "rev-parse", "HEAD")
	}
	return dir, "file://" + dir, commit
}

// assertRefResolvesTo checks the poller's view (ls-remote) and the synced commit together.
func assertRefResolvesTo(t *testing.T, repoURL, ref, want string) {
	t.Helper()
	if got, err := ResolveRemoteHead(repoURL, ref, ""); err != nil || got != want {
		t.Errorf("ResolveRemoteHead(%q) = %q (%v), want %q", ref, got, err, want)
	}
	if _, got, _, _, err := EnsureMirror("refs-stack", repoURL, ref, "", ""); err != nil || got != want {
		t.Errorf("EnsureMirror(%q) = %q (%v), want %q", ref, got, err, want)
	}
}

func TestMatchRemoteRef(t *testing.T) {
	const (
		a = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
		b = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
		c = "cccccccccccccccccccccccccccccccccccccccc"
	)
	tests := []struct {
		name, output, ref, want string
	}{
		{"exact branch wins over a longer name", a + "\trefs/heads/feature/main\n" + b + "\trefs/heads/main\n", "main", b},
		{"only a longer name matches", a + "\trefs/heads/feature/main\n", "main", ""},
		{"annotated tag is peeled", a + "\trefs/tags/v1\n" + b + "\trefs/tags/v1^{}\n", "v1", b},
		{"lightweight tag", a + "\trefs/tags/v1\n", "v1", a},
		{"branch wins over a tag of the same name", a + "\trefs/heads/v1\n" + b + "\trefs/tags/v1\n" + c + "\trefs/tags/v1^{}\n", "v1", a},
		{"full ref name", a + "\trefs/tags/v1\n" + b + "\trefs/tags/v1^{}\n", "refs/tags/v1", b},
		{"HEAD", a + "\tHEAD\n", "HEAD", a},
		{"empty output", "", "main", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := matchRemoteRef(tt.output, tt.ref); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

func TestRefResolutionIgnoresBranchesWithTheSameSuffix(t *testing.T) {
	dir, repoURL, commit := newRefsRepo(t)
	mainSHA := commit("main")
	runGitCmd(t, dir, "checkout", "-b", "feature/main")
	commit("feature")

	assertRefResolvesTo(t, repoURL, "main", mainSHA)
}

func TestRefResolutionTags(t *testing.T) {
	dir, repoURL, commit := newRefsRepo(t)
	first := commit("one")
	runGitCmd(t, dir, "tag", "-a", "v1", "-m", "release v1")
	runGitCmd(t, dir, "tag", "stable")
	assertRefResolvesTo(t, repoURL, "v1", first)
	assertRefResolvesTo(t, repoURL, "stable", first)

	// A tag that is moved upstream has to move in the existing mirror as well.
	second := commit("two")
	runGitCmd(t, dir, "tag", "--force", "stable")
	assertRefResolvesTo(t, repoURL, "stable", second)
	assertRefResolvesTo(t, repoURL, "v1", first)
}

func TestRefResolutionPrefersBranchOverTag(t *testing.T) {
	dir, repoURL, commit := newRefsRepo(t)
	commit("one")
	runGitCmd(t, dir, "tag", "release")
	runGitCmd(t, dir, "checkout", "-b", "release")
	branchSHA := commit("two")

	assertRefResolvesTo(t, repoURL, "release", branchSHA)
}

func TestPollerOnlyTriggersOnNewCommits(t *testing.T) {
	initTestDB(t)
	dir, repoURL, commit := newRefsRepo(t)
	if err := os.WriteFile(filepath.Join(dir, "docker-compose.yml"), []byte("services: {}\n"), 0644); err != nil {
		t.Fatal(err)
	}
	first := commit("one")
	runGitCmd(t, dir, "tag", "-a", "v1", "-m", "release v1")
	runGitCmd(t, dir, "checkout", "-b", "feature/main")
	commit("unrelated")
	runGitCmd(t, dir, "checkout", "main")

	stack := db.Stack{
		ID: "poll-stack", Name: "poll", CurrentRevision: 1, RolloutStatus: "idle",
		GitComposeRepo: repoURL, GitComposeBranch: "v1", GitComposeCommit: first,
		RawComposeFile: `services:
  web:
    image: nginx
    volumes: ["/srv/www:/usr/share/nginx/html"]
    labels:
      gbnt.git.repo: '` + repoURL + `'
      gbnt.git.branch: main
      gbnt.git.path: /srv/www
      gbnt.git.sync: poll
`,
	}
	if err := db.DB.Create(&stack).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.DB.Create(&db.StackRevision{
		ID: "poll-rev-1", StackID: stack.ID, StackName: stack.Name, RevisionNumber: 1,
		GitSnapshots: []db.GitVolumeSnapshot{{Service: "web", Path: filepath.Clean("/srv/www"), CommitSHA: first}},
	}).Error; err != nil {
		t.Fatal(err)
	}

	var reasons []string
	previousFn := OnGitUpdateFn
	OnGitUpdateFn = func(_, reason, _, _ string) { reasons = append(reasons, reason) }
	resetPoller := func() {
		pollerMu.Lock()
		lastPollTime = make(map[string]time.Time)
		pollerMu.Unlock()
	}
	resetPoller()
	t.Cleanup(func() {
		OnGitUpdateFn = previousFn
		resetPoller()
	})

	pollOnce()
	if len(reasons) != 0 {
		t.Fatalf("up-to-date stack was redeployed: %v", reasons)
	}

	commit("two")
	resetPoller()
	pollOnce()
	if len(reasons) != 1 || reasons[0] != "git-sync" {
		t.Fatalf("new commit on main: got triggers %v, want [git-sync]", reasons)
	}
}
