package gitsync

import (
	"bytes"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"
)

func writeTree(t *testing.T, root string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
}

func readTree(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		files[filepath.ToSlash(rel)] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func assertTree(t *testing.T, root string, want map[string]string) {
	t.Helper()
	if got := readTree(t, root); !reflect.DeepEqual(got, want) {
		t.Errorf("content of %s = %v, want %v", root, got, want)
	}
}

// mountDir stands in for a container's bind mount: it keeps the directory open, so it
// follows that directory and not whatever is later created at the same path.
func mountDir(t *testing.T, path string) (assertVisible func(names ...string)) {
	t.Helper()
	dir, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = dir.Close() })
	return func(want ...string) {
		t.Helper()
		if _, err := dir.Seek(0, io.SeekStart); err != nil {
			t.Fatal(err)
		}
		got, err := dir.Readdirnames(-1)
		sort.Strings(got)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("a container mounting %s sees %v (%v), want %v", path, got, err, want)
		}
	}
}

// commitTree replaces the content of a repository and returns the new commit.
func commitTree(t *testing.T, repo string, files map[string]string) string {
	t.Helper()
	if _, err := os.Stat(filepath.Join(repo, ".git")); err != nil {
		if err := os.MkdirAll(repo, 0755); err != nil {
			t.Fatal(err)
		}
		runGitCmd(t, repo, "init", "-b", "main")
		runGitCmd(t, repo, "config", "core.autocrlf", "false")
	} else {
		runGitCmd(t, repo, "rm", "-r", "-q", ".")
	}
	writeTree(t, repo, files)
	runGitCmd(t, repo, "add", "-A")
	runGitCmd(t, repo, "commit", "-m", "update")
	return runGitCmd(t, repo, "rev-parse", "HEAD")
}

var (
	treeV1 = map[string]string{
		"index.html":     "v1",
		"old.html":       "gone in v2",
		"css/site.css":   "v1",
		"css/old.css":    "gone in v2",
		"olddir/a.txt":   "gone in v2",
		"swap-to-file/a": "directory in v1",
		"swap-to-dir":    "file in v1",
	}
	treeV2 = map[string]string{
		"index.html":    "v2",
		"css/site.css":  "v2",
		"new/deep/file": "v2",
		"swap-to-file":  "file in v2",
		"swap-to-dir/a": "directory in v2",
	}
)

func TestExportCommitArchiveKeepsMountedDirectories(t *testing.T) {
	repo := filepath.Join(t.TempDir(), "repo")
	dest := filepath.Join(t.TempDir(), "www")

	if err := ExportCommitArchive(repo, commitTree(t, repo, treeV1), "", dest); err != nil {
		t.Fatal(err)
	}
	assertTree(t, dest, treeV1)
	root, css := mountDir(t, dest), mountDir(t, filepath.Join(dest, "css"))

	if err := ExportCommitArchive(repo, commitTree(t, repo, treeV2), "", dest); err != nil {
		t.Fatal(err)
	}
	assertTree(t, dest, treeV2)
	root("css", "index.html", "new", "swap-to-dir", "swap-to-file")
	css("site.css")
}

func TestExportCommitArchiveFailureKeepsContent(t *testing.T) {
	repo := filepath.Join(t.TempDir(), "repo")
	dest := filepath.Join(t.TempDir(), "www")
	sha := commitTree(t, repo, treeV1)
	if err := ExportCommitArchive(repo, sha, "", dest); err != nil {
		t.Fatal(err)
	}

	if err := ExportCommitArchive(repo, sha, "no/such/dir", dest); err == nil {
		t.Fatal("expected an error for a missing subpath")
	}
	assertTree(t, dest, treeV1)
	if entries, _ := os.ReadDir(dest); len(entries) != 6 {
		t.Errorf("staging directory left behind: %v", entries)
	}
}

func TestExtractArchiveDoesNotHangWhenTarFails(t *testing.T) {
	repo := filepath.Join(t.TempDir(), "repo")
	// Larger than any pipe buffer, so git blocks unless it notices that tar is gone.
	sha := commitTree(t, repo, map[string]string{"big.bin": strings.Repeat("0123456789abcdef", 1<<17)})

	done := make(chan error, 1)
	go func() { done <- extractArchive(repo, sha, filepath.Join(repo, "missing")) }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected tar to fail on a missing directory")
		}
	case <-time.After(30 * time.Second):
		t.Fatal("extractArchive is still blocked after tar exited")
	}
}

func TestRemoteMirrorScript(t *testing.T) {
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh is not available")
	}
	if strings.Contains(remoteMirrorScript, "'") {
		t.Fatal("the script is sent inside single quotes and must not contain any")
	}

	src, dest := t.TempDir(), filepath.Join(t.TempDir(), "volumes", "www")
	mirror := func(files map[string]string) {
		t.Helper()
		if err := os.RemoveAll(src); err != nil {
			t.Fatal(err)
		}
		writeTree(t, src, files)
		tarCmd := exec.Command("tar", "-czf", "-", ".")
		tarCmd.Dir = src
		archive, err := tarCmd.Output()
		if err != nil {
			t.Fatalf("tar: %v", err)
		}
		cmd := exec.Command(sh, "-c", remoteMirrorScript, "gbnt-sync", filepath.ToSlash(dest))
		cmd.Stdin = bytes.NewReader(archive)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("remote script: %v\n%s", err, out)
		}
	}

	mirror(treeV1)
	assertTree(t, dest, treeV1)
	root, css := mountDir(t, dest), mountDir(t, filepath.Join(dest, "css"))

	mirror(treeV2)
	assertTree(t, dest, treeV2)
	root("css", "index.html", "new", "swap-to-dir", "swap-to-file")
	css("site.css")
}
