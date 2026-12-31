package gitsync

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/gubernator-org/gubernator/internal/db"
	"github.com/gubernator-org/gubernator/internal/storage"
)

const defaultStorageRoot = "/var/contenedores"
const maxRetainedReleases = 10

// stagingPrefix names the temporary directory a commit is extracted into. A leftover
// from an interrupted sync is not part of the commit, so the next sync removes it.
const stagingPrefix = ".gbnt-sync-"

func storageRoot() string {
	if env := strings.TrimSpace(os.Getenv("GBNT_GIT_CACHE_DIR")); env != "" {
		return env
	}
	return defaultStorageRoot
}

func slugify(s string) string {
	re := regexp.MustCompile(`[^a-zA-Z0-9_-]+`)
	out := strings.Trim(re.ReplaceAllString(strings.ToLower(s), "-"), "-")
	if out == "" {
		return "vol"
	}
	return out
}

func repoHash(repoURL string) string {
	sum := sha256.Sum256([]byte(repoURL))
	return hex.EncodeToString(sum[:8])
}

// ResolveRemoteHead queries git ls-remote without downloading repo objects.
func ResolveRemoteHead(repoURL, ref, authAlias string) (string, error) {
	if ref == "" {
		ref = "main"
	}
	// If ref looks like a full 40-char commit SHA, return it directly
	if len(ref) == 40 && isHex(ref) {
		return ref, nil
	}
	env, cleanup, err := prepareGitAuthEnv(authAlias)
	if err != nil {
		return "", err
	}
	defer cleanup()

	cmd := exec.Command("git", "ls-remote", repoURL, "refs/heads/"+ref, "refs/tags/"+ref, "refs/tags/"+ref+"^{}", ref, ref+"^{}")
	cmd.Env = append(os.Environ(), env...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return "", fmt.Errorf("git ls-remote failed for %s (%s): %s", repoURL, ref, msg)
	}
	if sha := matchRemoteRef(stdout.String(), ref); sha != "" {
		return sha, nil
	}
	return "", fmt.Errorf("ref %q not found in %s", ref, repoURL)
}

// matchRemoteRef returns the commit that ref points to in `git ls-remote` output.
// ls-remote matches patterns against the tail of each ref name, so asking for
// "main" also lists "refs/heads/feature/main", and it sorts that one first. An
// annotated tag is listed as the tag object plus a peeled "^{}" entry holding the
// commit, which is what EnsureMirror records.
func matchRemoteRef(lsRemoteOutput, ref string) string {
	shaByName := make(map[string]string)
	for _, line := range strings.Split(lsRemoteOutput, "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && isHex(fields[0]) {
			shaByName[fields[1]] = fields[0]
		}
	}
	for _, name := range refCandidates(ref) {
		for _, candidate := range []string{name + "^{}", name} {
			if sha := shaByName[candidate]; sha != "" {
				return sha
			}
		}
	}
	return ""
}

// refCandidates lists the full names a configured branch or tag may stand for, in
// order of preference. ResolveRemoteHead and EnsureMirror must agree on it, or the
// poller would see an update that a sync never applies.
func refCandidates(ref string) []string {
	return []string{"refs/heads/" + ref, "refs/tags/" + ref, ref}
}

func isHex(s string) bool {
	if s == "" {
		return false
	}
	for _, r := range s {
		if !((r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F')) {
			return false
		}
	}
	return true
}

// EnsureMirror maintains a bare mirror repository on the Manager and fetches the target ref/SHA.
func EnsureMirror(stackName, repoURL, branch, authAlias, pinnedSHA string) (mirrorDir, commitSHA, commitMsg, author string, err error) {
	cacheDir := filepath.Join(storageRoot(), ".gbnt-git-cache", slugify(stackName))
	if err = os.MkdirAll(cacheDir, 0700); err != nil {
		return "", "", "", "", fmt.Errorf("create git cache dir: %w", err)
	}
	mirrorDir = filepath.Join(cacheDir, repoHash(repoURL)+".git")

	env, cleanup, err := prepareGitAuthEnv(authAlias)
	if err != nil {
		return "", "", "", "", err
	}
	defer cleanup()

	runGit := func(dir string, args ...string) (string, error) {
		cmd := exec.Command("git", args...)
		if dir != "" {
			cmd.Dir = dir
		}
		cmd.Env = append(os.Environ(), env...)
		var stdout, stderr bytes.Buffer
		cmd.Stdout = &stdout
		cmd.Stderr = &stderr
		if runErr := cmd.Run(); runErr != nil {
			msg := strings.TrimSpace(stderr.String())
			if msg == "" {
				msg = runErr.Error()
			}
			return "", fmt.Errorf("git %s: %s", strings.Join(args, " "), msg)
		}
		return strings.TrimSpace(stdout.String()), nil
	}

	if _, statErr := os.Stat(filepath.Join(mirrorDir, "HEAD")); os.IsNotExist(statErr) {
		if _, err = runGit("", "clone", "--bare", repoURL, mirrorDir); err != nil {
			return "", "", "", "", err
		}
	} else {
		_, _ = runGit(mirrorDir, "remote", "set-url", "origin", repoURL)
		if _, err = runGit(mirrorDir, "fetch", "--prune", "--force", "--tags", "origin", "+refs/heads/*:refs/heads/*"); err != nil {
			// Fallback fetch for file:// or shallow repos
			if _, err2 := runGit(mirrorDir, "fetch", "origin"); err2 != nil {
				return "", "", "", "", err
			}
		}
	}

	targetRef := branch
	candidates := refCandidates(branch)
	if pinnedSHA != "" {
		targetRef = pinnedSHA
		candidates = []string{pinnedSHA}
	} else if targetRef == "" {
		targetRef = "HEAD"
		candidates = []string{"HEAD"}
	}
	resolveCommit := func() (sha string, rerr error) {
		for _, name := range candidates {
			if sha, rerr = runGit(mirrorDir, "rev-parse", "--verify", name+"^{commit}"); rerr == nil {
				return sha, nil
			}
		}
		return "", rerr
	}

	commitSHA, err = resolveCommit()
	if err != nil {
		// Try fetching the specific ref/SHA explicitly
		_, _ = runGit(mirrorDir, "fetch", "origin", targetRef)
		commitSHA, err = resolveCommit()
		if err != nil {
			return "", "", "", "", fmt.Errorf("resolve commit %q in %s: %w", targetRef, repoURL, err)
		}
	}

	meta, err := runGit(mirrorDir, "show", "-s", "--format=%an%x1f%s", commitSHA)
	if err == nil {
		parts := strings.SplitN(meta, "\x1f", 2)
		if len(parts) == 2 {
			author = strings.TrimSpace(parts[0])
			commitMsg = strings.TrimSpace(parts[1])
		} else {
			commitMsg = strings.TrimSpace(meta)
		}
	}

	return mirrorDir, commitSHA, commitMsg, author, nil
}

// ExportCommitArchive makes destDir an exact copy of a commit (or of a subpath of it).
//
// The commit is extracted completely before destDir is touched, so a failed export
// leaves the previous content in place. Directories that already exist are updated
// rather than recreated: a running container's bind mount follows the inode, and
// would be left looking at a deleted, empty directory.
func ExportCommitArchive(mirrorDir, commitSHA, subpath, destDir string) error {
	treeRef := commitSHA
	if subpath != "" {
		treeRef = fmt.Sprintf("%s:%s", commitSHA, strings.Trim(subpath, "/"))
	}

	if err := os.MkdirAll(destDir, 0755); err != nil {
		return fmt.Errorf("create release dir: %w", err)
	}
	// Staging lives inside destDir because destDir may itself be a mount point, and
	// files can only be renamed within one filesystem.
	staging, err := os.MkdirTemp(destDir, stagingPrefix)
	if err != nil {
		return fmt.Errorf("create staging dir: %w", err)
	}
	defer func() { _ = os.RemoveAll(staging) }()

	if err := extractArchive(mirrorDir, treeRef, staging); err != nil {
		return err
	}
	if err := mirrorTree(staging, destDir, filepath.Base(staging)); err != nil {
		return fmt.Errorf("update %s: %w", destDir, err)
	}
	_ = os.Chmod(destDir, 0755)
	return nil
}

// extractArchive runs `git archive treeRef | tar -x` into destDir, which must exist.
func extractArchive(mirrorDir, treeRef, destDir string) error {
	gitCmd := exec.Command("git", "archive", "--format=tar", treeRef)
	gitCmd.Dir = mirrorDir
	tarCmd := exec.Command("tar", "-C", destDir, "-xf", "-")

	pr, pw, err := os.Pipe()
	if err != nil {
		return err
	}
	var gitErr, tarErr bytes.Buffer
	gitCmd.Stdout = pw
	gitCmd.Stderr = &gitErr
	tarCmd.Stdin = pr
	tarCmd.Stderr = &tarErr

	gitStartErr := gitCmd.Start()
	var tarStartErr error
	if gitStartErr == nil {
		tarStartErr = tarCmd.Start()
	}
	// The children hold their own copies. Keeping ours open would leave git blocked
	// on a full pipe forever if tar exits early, for example on a full disk.
	_ = pr.Close()
	_ = pw.Close()
	if gitStartErr != nil {
		return gitStartErr
	}
	gitWaitErr := gitCmd.Wait()
	if tarStartErr != nil {
		return tarStartErr
	}
	tarWaitErr := tarCmd.Wait()

	// When tar fails first, git only reports a broken pipe. Prefer the side that
	// explained itself.
	gitMsg := strings.TrimSpace(gitErr.String())
	if gitWaitErr != nil && (gitMsg != "" || tarWaitErr == nil) {
		if gitMsg == "" {
			gitMsg = gitWaitErr.Error()
		}
		return fmt.Errorf("git archive %s: %s", treeRef, gitMsg)
	}
	if tarWaitErr != nil {
		tarMsg := strings.TrimSpace(tarErr.String())
		if tarMsg == "" {
			tarMsg = tarWaitErr.Error()
		}
		return fmt.Errorf("tar extract: %s", tarMsg)
	}
	return nil
}

// mirrorTree moves the content of src into dst and removes whatever src does not
// have, except the entry named keep. Directories present on both sides keep their
// inode; files are replaced with an atomic rename.
func mirrorTree(src, dst, keep string) error {
	wanted, err := os.ReadDir(src)
	if err != nil {
		return err
	}
	names := make(map[string]bool, len(wanted))
	for _, entry := range wanted {
		names[entry.Name()] = true
		from, to := filepath.Join(src, entry.Name()), filepath.Join(dst, entry.Name())

		current, statErr := os.Lstat(to)
		if statErr != nil && !os.IsNotExist(statErr) {
			return statErr
		}
		if statErr == nil && current.IsDir() {
			if entry.IsDir() {
				if err := mirrorTree(from, to, ""); err != nil {
					return err
				}
				continue
			}
			if err := os.RemoveAll(to); err != nil {
				return err
			}
		} else if statErr == nil && entry.IsDir() {
			if err := os.Remove(to); err != nil {
				return err
			}
		}
		if err := os.Rename(from, to); err != nil {
			return err
		}
	}

	existing, err := os.ReadDir(dst)
	if err != nil {
		return err
	}
	for _, entry := range existing {
		if names[entry.Name()] || (keep != "" && entry.Name() == keep) {
			continue
		}
		if err := os.RemoveAll(filepath.Join(dst, entry.Name())); err != nil {
			return err
		}
	}
	return nil
}

// SyncServiceGitVolumes syncs all Git volume specs for a stack revision.
// Returns immutable snapshots (for StackRevision) and a map of originalHostPath -> mountedPath overrides (for release-dir).
func SyncServiceGitVolumes(stackName string, revNum int, specs []GitVolumeSpec, pinnedSHAs map[string]string, targetNodes []db.Node) ([]db.GitVolumeSnapshot, map[string]string, error) {
	if len(specs) == 0 {
		return nil, nil, nil
	}

	var snapshots []db.GitVolumeSnapshot
	overrides := make(map[string]string)

	for _, spec := range specs {
		pinned := ""
		if pinnedSHAs != nil {
			pinned = pinnedSHAs[spec.Service+":"+spec.Path]
			if pinned == "" {
				pinned = pinnedSHAs[spec.Path]
			}
		}

		mirrorDir, sha, msg, author, err := EnsureMirror(stackName, spec.Repo, spec.Branch, spec.Auth, pinned)
		if err != nil {
			return nil, nil, fmt.Errorf("sync git volume %s (%s): %w", spec.Path, spec.Repo, err)
		}

		shortSHA := sha
		if len(shortSHA) > 7 {
			shortSHA = shortSHA[:7]
		}

		var releasePath string
		if spec.Strategy == "release-dir" {
			releasesRoot := filepath.Join(filepath.Dir(spec.Path), ".gbnt-releases", slugify(filepath.Base(spec.Path)))
			if strings.HasPrefix(spec.Path, "/var/contenedores/") {
				releasesRoot = filepath.Join(storageRoot(), slugify(stackName), "releases", slugify(filepath.Base(spec.Path)))
			}
			releasePath = filepath.Join(releasesRoot, fmt.Sprintf("rev-%d-%s", revNum, shortSHA))
			if err := ExportCommitArchive(mirrorDir, sha, spec.Subpath, releasePath); err != nil {
				return nil, nil, err
			}
			overrides[spec.Path] = releasePath
			pruneOldReleases(releasesRoot, maxRetainedReleases)
		} else {
			// inplace mode: export directly into spec.Path
			releasePath = spec.Path
			if err := ExportCommitArchive(mirrorDir, sha, spec.Subpath, spec.Path); err != nil {
				return nil, nil, err
			}
		}

		// Distribute to remote workers that do NOT share /var/contenedores via Granaries
		if len(targetNodes) > 0 && !isSharedStorageRoot() {
			for _, node := range targetNodes {
				if storage.IsLocalHost(node.IP) || strings.ToLower(node.Role) == "manager" || strings.HasPrefix(node.ID, "node-test-") {
					continue
				}
				if err := distributeDirToWorker(node.IP, releasePath); err != nil {
					slog.Warn("gitsync: failed to distribute release to worker", "node", node.ID, "ip", node.IP, "path", releasePath, "err", err)
				}
			}
		}

		snapshots = append(snapshots, db.GitVolumeSnapshot{
			Service:     spec.Service,
			Repo:        spec.Repo,
			Branch:      spec.Branch,
			Path:        spec.Path,
			Subpath:     spec.Subpath,
			Strategy:    spec.Strategy,
			CommitSHA:   sha,
			CommitMsg:   msg,
			Author:      author,
			ReleasePath: releasePath,
			SyncedAt:    time.Now(),
		})
	}

	return snapshots, overrides, nil
}

// UpdateAtomicSymlink swaps a symlink at linkPath to point to targetDir (best-effort; skips if linkPath is a real directory).
func UpdateAtomicSymlink(linkPath, targetDir string) error {
	if linkPath == "" || targetDir == "" || linkPath == targetDir {
		return nil
	}
	if info, err := os.Lstat(linkPath); err == nil {
		if info.Mode()&os.ModeSymlink == 0 && info.IsDir() {
			// Don't clobber a non-symlink directory created by legacy mounts
			return nil
		}
	}
	tmpLink := linkPath + ".gbnt-tmp"
	_ = os.Remove(tmpLink)
	if err := os.MkdirAll(filepath.Dir(linkPath), 0755); err != nil {
		return err
	}
	if err := os.Symlink(targetDir, tmpLink); err != nil {
		return err
	}
	return os.Rename(tmpLink, linkPath)
}

func pruneOldReleases(releasesRoot string, keep int) {
	entries, err := os.ReadDir(releasesRoot)
	if err != nil || len(entries) <= keep {
		return
	}
	type item struct {
		name    string
		modTime time.Time
	}
	var items []item
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		items = append(items, item{name: e.Name(), modTime: info.ModTime()})
	}
	sort.Slice(items, func(i, j int) bool {
		return items[i].modTime.After(items[j].modTime)
	})
	for i := keep; i < len(items); i++ {
		_ = os.RemoveAll(filepath.Join(releasesRoot, items[i].name))
	}
}

func isSharedStorageRoot() bool {
	if db.DB == nil {
		return false
	}
	var mountCount int64
	db.DB.Model(&db.StorageMount{}).Where("mount_point = ? AND status = ?", defaultStorageRoot, "mounted").Count(&mountCount)
	if mountCount > 0 {
		return true
	}
	var glusterCount int64
	db.DB.Model(&db.ManagedGlusterVolume{}).Where("mount_point = ? AND status = ?", defaultStorageRoot, "started").Count(&glusterCount)
	return glusterCount > 0
}

// remoteMirrorScript does on a worker what ExportCommitArchive does locally: it makes
// the directory $1 an exact copy of the tar.gz on stdin without recreating existing
// directories. It must not contain single quotes. Old symlinks always go, because cp
// would otherwise write through them.
const remoteMirrorScript = `set -e
dst=$1
mkdir -p "$dst"
staging=$(mktemp -d "$dst/` + stagingPrefix + `XXXXXX")
trap "rm -rf \"$staging\"" EXIT
tar -C "$staging" -xzf -
cd "$dst"
find . -mindepth 1 -path "./${staging##*/}" -prune -o -print | while IFS= read -r path; do
  new=$staging/$path
  if [ -L "$path" ]; then rm -f "$path"
  elif [ -d "$path" ]; then if [ -L "$new" ] || [ ! -d "$new" ]; then rm -rf "$path"; fi
  elif [ -L "$new" ] || [ ! -f "$new" ]; then rm -f "$path"
  fi
done
cp -af "$staging/." "$dst/"`

func distributeDirToWorker(workerIP, dirPath string) error {
	var tarBuf bytes.Buffer
	tarCmd := exec.Command("tar", "-C", dirPath, "-czf", "-", ".")
	tarCmd.Stdout = &tarBuf
	if err := tarCmd.Run(); err != nil {
		return fmt.Errorf("archive release dir: %w", err)
	}

	sshArgs := []string{"-o", "UserKnownHostsFile=/dev/null", "-o", "StrictHostKeyChecking=no", "-o", "ConnectTimeout=10"}
	for _, k := range []string{"/root/.ssh/id_ed25519", "/root/.ssh/id_rsa", "/data/id_ed25519", "/data/id_rsa", "/data/ssh/id_ed25519", "/data/ssh/id_rsa"} {
		if _, err := os.Stat(k); err == nil {
			sshArgs = append(sshArgs, "-i", k)
			break
		}
	}
	remoteCmd := fmt.Sprintf("sudo sh -c '%s' gbnt-sync '%s'", remoteMirrorScript, dirPath)
	sshArgs = append(sshArgs, fmt.Sprintf("ubuntu@%s", workerIP), remoteCmd)
	cmd := exec.Command("ssh", sshArgs...)
	cmd.Stdin = &tarBuf
	return cmd.Run()
}

// FetchComposeFileFromGit fetches a raw docker-compose.yml file from a GitOps repository.
func FetchComposeFileFromGit(stackName, repoURL, branch, composePath, authAlias string) (content, commitSHA string, err error) {
	if composePath == "" {
		composePath = "docker-compose.yml"
	}
	if strings.Contains(composePath, "..") {
		return "", "", fmt.Errorf("invalid compose path %q", composePath)
	}
	mirrorDir, sha, _, _, err := EnsureMirror(stackName+"-compose", repoURL, branch, authAlias, "")
	if err != nil {
		return "", "", err
	}
	cmd := exec.Command("git", "show", fmt.Sprintf("%s:%s", sha, strings.TrimPrefix(composePath, "/")))
	cmd.Dir = mirrorDir
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		return "", "", fmt.Errorf("read %s at %s: %s", composePath, sha[:7], strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), sha, nil
}
