package gitsync

import (
	"context"
	"log/slog"
	"sync"
	"time"

	"github.com/gubernator-org/gubernator/internal/db"
)

// OnGitUpdateFn is invoked by the poller when a stack's polled Git volume or GitOps Compose repo has a new commit SHA.
var OnGitUpdateFn func(stackID string, reason string, newCompose string, newSHA string)

var (
	pollerMu     sync.Mutex
	lastPollTime = make(map[string]time.Time)
)

// StartGitPoller periodically checks stacks with gbnt.git.sync=poll or GitComposeRepo configured.
func StartGitPoller(ctx context.Context) {
	slog.Info("gitsync: background git poller started")
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			slog.Info("gitsync: background git poller stopped")
			return
		case <-ticker.C:
			pollOnce()
		}
	}
}

func pollOnce() {
	if db.DB == nil || OnGitUpdateFn == nil {
		return
	}
	var stacks []db.Stack
	if err := db.DB.Where("rollout_status = ? OR rollout_status = ?", "idle", "").Find(&stacks).Error; err != nil {
		return
	}

	now := time.Now()
	for _, st := range stacks {
		// 1. Optional GitOps Compose repo polling
		if st.GitComposeRepo != "" {
			key := "compose:" + st.ID
			if shouldPoll(key, 2*time.Minute, now) {
				branch := st.GitComposeBranch
				if branch == "" {
					branch = "main"
				}
				sha, err := ResolveRemoteHead(st.GitComposeRepo, branch, st.GitComposeAuth)
				if err == nil && sha != "" && sha != st.GitComposeCommit {
					content, fetchedSHA, ferr := FetchComposeFileFromGit(st.Name, st.GitComposeRepo, branch, st.GitComposePath, st.GitComposeAuth)
					if ferr == nil {
						slog.Info("gitsync: detected Compose update in GitOps repo", "stack", st.Name, "new_sha", fetchedSHA[:minInt(7, len(fetchedSHA))])
						OnGitUpdateFn(st.ID, "compose-git", content, fetchedSHA)
						continue
					}
				}
			}
		}

		// 2. Git-backed volume polling (gbnt.git.sync=poll)
		specs, err := ParseComposeGitVolumes(st.RawComposeFile)
		if err != nil || len(specs) == 0 {
			continue
		}

		var activeRev db.StackRevision
		hasRev := db.DB.Where("stack_name = ? AND revision_number = ?", st.Name, st.CurrentRevision).First(&activeRev).Error == nil
		snapshotByPath := make(map[string]db.GitVolumeSnapshot)
		if hasRev {
			for _, snap := range activeRev.GitSnapshots {
				snapshotByPath[snap.Service+":"+snap.Path] = snap
				snapshotByPath[snap.Path] = snap
			}
		}

		for _, spec := range specs {
			if spec.Sync != "poll" {
				continue
			}
			key := "vol:" + st.ID + ":" + spec.Service + ":" + spec.Path
			if !shouldPoll(key, spec.Interval, now) {
				continue
			}
			sha, err := ResolveRemoteHead(spec.Repo, spec.Branch, spec.Auth)
			if err != nil {
				slog.Debug("gitsync: poll failed", "stack", st.Name, "repo", spec.Repo, "err", err)
				continue
			}
			prev := snapshotByPath[spec.Service+":"+spec.Path]
			if prev.CommitSHA == "" {
				prev = snapshotByPath[spec.Path]
			}
			if sha != "" && sha != prev.CommitSHA {
				slog.Info("gitsync: detected new commit for git volume", "stack", st.Name, "service", spec.Service, "repo", spec.Repo, "new_sha", sha[:minInt(7, len(sha))])
				OnGitUpdateFn(st.ID, "git-sync", "", sha)
				break
			}
		}
	}
}

func shouldPoll(key string, interval time.Duration, now time.Time) bool {
	pollerMu.Lock()
	defer pollerMu.Unlock()
	if interval < 10*time.Second {
		interval = 5 * time.Minute
	}
	if last, ok := lastPollTime[key]; ok && now.Sub(last) < interval {
		return false
	}
	lastPollTime[key] = now
	return true
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
