package rollout

import (
	"context"
	"fmt"
	"log/slog"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"gopkg.in/yaml.v3"
	"gorm.io/gorm"

	"github.com/gubernator-org/gubernator/internal/compose"
	"github.com/gubernator-org/gubernator/internal/db"
	"github.com/gubernator-org/gubernator/internal/gitsync"
	"github.com/gubernator-org/gubernator/internal/storage"
)

// Dependency seams wired by internal/api at startup so rollout stays decoupled and unit-testable.
var (
	ScheduleTaskFn        func(svc *db.Service, targetNode string, slot string, revision int, trafficState string, volOverrides map[string]string) *db.Task
	StopTaskFn            func(task db.Task) error
	GenerateIngressSyncFn func() error
	GenerateHostsFn       func()
	ResolveNodeFn         func(constraints []string, targetNode string) (*db.Node, error)
	GitSyncFn             = gitsync.SyncServiceGitVolumes
	ExecInContainerFn     func(task db.Task, command string) error
	RecreateStackFn       func(stackName, composeRaw, targetNode string) (*db.Stack, error)
)

// stackRolloutLocks serializes rollout/rollback/rollforward/update operations per stack ID.
var stackRolloutLocks sync.Map

func acquireStackLock(stackName string) func() {
	key := strings.ToLower(strings.TrimSpace(stackName))
	v, _ := stackRolloutLocks.LoadOrStore(key, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

// VolumeOverridesStore maps taskID -> hostPath -> immutable releaseDir for release-dir Git mounts,
// and svcOverridesByTask maps taskID -> incoming db.Service snapshot so the executor never runs a stale DB spec.
var (
	volOverridesMu     sync.RWMutex
	volOverridesByTask = make(map[string]map[string]string)
	svcOverridesByTask = make(map[string]db.Service)
)

// SetTaskServiceOverride stores the exact db.Service spec for a task created during rollout.
func SetTaskServiceOverride(taskID string, svc db.Service) {
	if taskID == "" {
		return
	}
	volOverridesMu.Lock()
	defer volOverridesMu.Unlock()
	svcOverridesByTask[taskID] = svc
}

// GetTaskServiceOverride returns the rollout service override for taskID, if any.
func GetTaskServiceOverride(taskID string) (*db.Service, bool) {
	volOverridesMu.RLock()
	defer volOverridesMu.RUnlock()
	svc, ok := svcOverridesByTask[taskID]
	if !ok {
		return nil, false
	}
	copied := svc
	return &copied, true
}

// SetTaskVolumeOverrides records release-dir host path overrides for a task container.
func SetTaskVolumeOverrides(taskID string, overrides map[string]string) {
	if len(overrides) == 0 {
		return
	}
	volOverridesMu.Lock()
	defer volOverridesMu.Unlock()
	copied := make(map[string]string, len(overrides))
	for k, v := range overrides {
		copied[k] = v
	}
	volOverridesByTask[taskID] = copied
}

// GetTaskVolumeOverrides returns any release-dir mount overrides for taskID.
func GetTaskVolumeOverrides(taskID string) map[string]string {
	volOverridesMu.RLock()
	defer volOverridesMu.RUnlock()
	src := volOverridesByTask[taskID]
	if len(src) == 0 {
		return nil
	}
	copied := make(map[string]string, len(src))
	for k, v := range src {
		copied[k] = v
	}
	return copied
}

// ClearTaskVolumeOverrides removes stored volume and service overrides when a task is deleted.
func ClearTaskVolumeOverrides(taskID string) {
	volOverridesMu.Lock()
	defer volOverridesMu.Unlock()
	delete(volOverridesByTask, taskID)
	delete(svcOverridesByTask, taskID)
}

// RolloutRequest configures a rollout/rollback/rollforward execution.
type RolloutRequest struct {
	StackIDOrName   string
	ComposeRaw      string
	Strategy        string // optional override: "blue-green", "rolling", "recreate"
	TriggerSource   string
	Actor           string
	ChangeNote      string
	ParentRevision  int
	RestoreRevision int // When > 0 (rollback/rollforward), activates this existing revision number instead of appending a new one
	PinDigests      bool
	PinnedGitSHAs   map[string]string
	ImageDigests    map[string]string
	TargetNode      string
}

// RolloutResult summarizes the outcome of a rollout or rollback/rollforward.
type RolloutResult struct {
	StackID        string `json:"stack_id"`
	StackName      string `json:"stack_name"`
	RevisionNumber int    `json:"revision_number"`
	Strategy       string `json:"strategy"`
	ActiveSlot     string `json:"active_slot,omitempty"`
	RolloutStatus  string `json:"rollout_status"`
	PreviewHost    string `json:"preview_host,omitempty"`
	InstantSwitch  bool   `json:"instant_switch,omitempty"`
	Warning        string `json:"warning,omitempty"`
	Message        string `json:"message"`
}

func nextSlot(current string) string {
	if current == "blue" {
		return "green"
	}
	return "blue"
}

func setRolloutState(stackID, status, msg, previewHost string) {
	updates := map[string]interface{}{
		"rollout_status":  status,
		"rollout_message": msg,
	}
	if previewHost != "__KEEP__" {
		updates["preview_host"] = previewHost
	}
	_ = db.DB.Model(&db.Stack{}).Where("id = ?", stackID).Updates(updates).Error
}

// ExecuteRollout runs a Blue-Green or Rolling rollout (with Git volume sync, health gate, preview URL support, and revision recording).
func ExecuteRollout(ctx context.Context, req RolloutRequest) (*RolloutResult, error) {
	stack, err := ResolveStack(req.StackIDOrName)
	if err != nil {
		return nil, err
	}
	unlock := acquireStackLock(stack.Name)
	defer unlock()
	return executeRolloutLocked(ctx, stack, req)
}

func executeRolloutLocked(ctx context.Context, stack *db.Stack, req RolloutRequest) (*RolloutResult, error) {
	// Reload latest stack state under lock
	if fresh, err := ResolveStack(stack.ID); err == nil {
		stack = fresh
	}
	composeRaw := req.ComposeRaw
	if strings.TrimSpace(composeRaw) == "" {
		composeRaw = stack.RawComposeFile
	}
	multiHost := stack.NodeID == "multi-host"
	policy := ParseComposeDeployPolicy(composeRaw, req.Strategy, multiHost)
	if policy.Strategy == StrategyRecreate {
		return nil, fmt.Errorf("strategy resolved to recreate: %s", policy.Warning)
	}

	targetSlot := nextSlot(stack.ActiveSlot)
	revNum := req.RestoreRevision
	if revNum <= 0 {
		revNum = NextRevisionNumber(stack.Name)
	}

	// Parse Compose services
	svcDefs, err := parseComposeServicesForRollout(composeRaw)
	if err != nil {
		return nil, err
	}
	compose.LogWarnings(stack.Name, compose.Warnings(composeRaw))

	// Determine target nodes for Git distribution
	var targetNodes []db.Node
	if stack.NodeID != "" && stack.NodeID != "multi-host" {
		var n db.Node
		if db.DB.First(&n, "id = ?", stack.NodeID).Error == nil {
			targetNodes = append(targetNodes, n)
		}
	} else {
		db.DB.Where("status IN ?", []string{"active", "ready"}).Find(&targetNodes)
	}

	setRolloutState(stack.ID, "in_progress", fmt.Sprintf("Starting %s rollout (rev %d -> slot %s)", policy.Strategy, revNum, targetSlot), "")

	// Step 1: Sync Git-backed volumes (immutable release-dir or inplace)
	var gitSnapshots []db.GitVolumeSnapshot
	var volOverrides map[string]string
	gitSpecs, gerr := gitsync.ParseComposeGitVolumes(composeRaw)
	if gerr != nil {
		setRolloutState(stack.ID, "failed", gerr.Error(), "")
		return nil, gerr
	}
	if len(gitSpecs) > 0 {
		setRolloutState(stack.ID, "in_progress", fmt.Sprintf("Syncing %d Git volume(s) for revision %d...", len(gitSpecs), revNum), "")
		gitSnapshots, volOverrides, err = GitSyncFn(stack.Name, revNum, gitSpecs, req.PinnedGitSHAs, targetNodes)
		if err != nil {
			setRolloutState(stack.ID, "failed", "Git sync failed: "+err.Error(), "")
			return nil, fmt.Errorf("git volume sync failed: %w", err)
		}
	}

	// Step 2: Prepare image digests
	imageDigests := req.ImageDigests
	if len(imageDigests) == 0 {
		imageDigests = ResolveImageDigests(composeRaw, stack.NodeID)
	}

	// Enforce max 2 slots: remove any existing tasks in targetSlot (old standby) before launching new ones
	var oldServices []db.Service
	db.DB.Where("stack_id = ?", stack.ID).Find(&oldServices)
	oldSvcByName := make(map[string]db.Service, len(oldServices))
	for _, s := range oldServices {
		oldSvcByName[s.Name] = s
	}

	if policy.Strategy == StrategyBlueGreen {
		return executeBlueGreen(ctx, stack, composeRaw, svcDefs, oldSvcByName, policy, targetSlot, revNum, imageDigests, gitSnapshots, volOverrides, req)
	}
	return executeRolling(ctx, stack, composeRaw, svcDefs, oldSvcByName, policy, targetSlot, revNum, imageDigests, gitSnapshots, volOverrides, req)
}

func executeBlueGreen(
	ctx context.Context,
	stack *db.Stack,
	composeRaw string,
	svcDefs map[string]rolloutServiceDef,
	oldSvcByName map[string]db.Service,
	policy DeployPolicy,
	targetSlot string,
	revNum int,
	imageDigests map[string]string,
	gitSnapshots []db.GitVolumeSnapshot,
	volOverrides map[string]string,
	req RolloutRequest,
) (*RolloutResult, error) {
	// Purge previous standby tasks occupying targetSlot
	var staleTargetTasks []db.Task
	db.DB.Joins("JOIN services ON services.id = tasks.service_id").
		Where("services.stack_id = ? AND (tasks.slot = ? OR tasks.traffic_state = ?)", stack.ID, targetSlot, db.TrafficStandby).
		Find(&staleTargetTasks)
	for _, t := range staleTargetTasks {
		if StopTaskFn != nil {
			_ = StopTaskFn(t)
		}
		ClearTaskVolumeOverrides(t.ID)
		db.DB.Delete(&t)
	}

	// Ensure services exist & update image/config? Wait — keep old service rows intact until switch by updating existing OR keeping task specs.
	// Note: Tasks reference service.ID. Updating the service row directly would change Image for watchdog restarts of the old slot.
	// Since watchdog skips stacks during active rollout, we update services cleanly inside the transaction or update when switching.
	var newTasks []db.Task
	svcForTask := make(map[string]db.Service)
	var updatedServices []db.Service

	for name, def := range svcDefs {
		var svc db.Service
		if existing, ok := oldSvcByName[name]; ok {
			svc = existing
			// Apply updated fields in-memory for scheduling; persist on switch (rollback restores if probe fails)
			svc.Image = def.Image
			svc.Ports = def.Ports
			svc.Env = def.Env
			svc.Volumes = def.Volumes
			svc.Command = def.Command
			svc.DesiredReplicas = def.Replicas
			svc.Constraints = def.Constraints
			svc.CpuLimit = def.CpuLimit
			svc.MemoryLimit = def.MemoryLimit
			svc.CpuReservation, svc.MemoryReservation = def.CpuReservation, def.MemoryReservation
			svc.DNS, svc.DnsSearch = def.DNS, def.DnsSearch
			svc.Healthcheck = def.Healthcheck
			svc.Options = def.Options
		} else {
			svc = db.Service{
				ID:                uuid.New().String(),
				StackID:           stack.ID,
				Name:              name,
				Image:             def.Image,
				Runtime:           db.RuntimeDocker,
				Healthcheck:       def.Healthcheck,
				Options:           def.Options,
				DesiredReplicas:   def.Replicas,
				Constraints:       def.Constraints,
				Ports:             def.Ports,
				Env:               def.Env,
				Volumes:           def.Volumes,
				Command:           def.Command,
				CpuLimit:          def.CpuLimit,
				MemoryLimit:       def.MemoryLimit,
				CpuReservation:    def.CpuReservation,
				MemoryReservation: def.MemoryReservation,
				DNS:               def.DNS,
				DnsSearch:         def.DnsSearch,
			}
			db.DB.Create(&svc)
		}
		updatedServices = append(updatedServices, svc)

		targetNode := req.TargetNode
		if targetNode == "" || targetNode == "auto" {
			if stack.NodeID != "" && stack.NodeID != "multi-host" {
				targetNode = stack.NodeID
			} else {
				targetNode = "auto"
			}
		}

		for r := 0; r < svc.DesiredReplicas; r++ {
			if ScheduleTaskFn == nil {
				continue
			}
			t := ScheduleTaskFn(&svc, targetNode, targetSlot, revNum, db.TrafficVerifying, volOverrides)
			if t == nil || t.NodeID == "none" {
				cleanupFailedTasks(newTasks)
				_, _ = RecordRevision(stack, composeRaw, imageDigests, gitSnapshots, RevisionOptions{
					Strategy:       StrategyBlueGreen,
					Slot:           targetSlot,
					Status:         "failed",
					TriggerSource:  req.TriggerSource,
					Actor:          req.Actor,
					ChangeNote:     "Scheduling failed for slot " + targetSlot,
					ParentRevision: req.ParentRevision,
				})
				setRolloutState(stack.ID, "failed", "Scheduling failed for incoming slot "+targetSlot, "")
				return nil, fmt.Errorf("failed to schedule service %q into slot %s", svc.Name, targetSlot)
			}
			if len(volOverrides) > 0 {
				SetTaskVolumeOverrides(t.ID, volOverrides)
			}
			newTasks = append(newTasks, *t)
			svcForTask[t.ID] = svc
		}
	}

	// Step 3: Readiness Gate
	setRolloutState(stack.ID, "verifying", fmt.Sprintf("Probing readiness of %d task(s) in slot %s...", len(newTasks), targetSlot), "")
	for _, t := range newTasks {
		svc := svcForTask[t.ID]
		if err := ProbeHealthFn(ctx, t, svc, policy); err != nil {
			slog.Warn("rollout: readiness gate failed, aborting incoming slot", "stack", stack.Name, "slot", targetSlot, "service", svc.Name, "err", err)
			cleanupFailedTasks(newTasks)
			_, _ = RecordRevision(stack, composeRaw, imageDigests, gitSnapshots, RevisionOptions{
				Strategy:       StrategyBlueGreen,
				Slot:           targetSlot,
				Status:         "failed",
				TriggerSource:  req.TriggerSource,
				Actor:          req.Actor,
				ChangeNote:     fmt.Sprintf("Healthcheck failed on %s: %v", svc.Name, err),
				ParentRevision: req.ParentRevision,
			})
			setRolloutState(stack.ID, "failed", fmt.Sprintf("Healthcheck failed (%s): %v — production slot untouched", svc.Name, err), "")
			return nil, fmt.Errorf("blue-green readiness check failed for %s: %w", svc.Name, err)
		}
	}

	// Step 4: Manual promotion gate (Preview URL) when auto_promote=false
	if !policy.AutoPromote {
		previewHost := ""
		if len(policy.IngressHosts) > 0 {
			previewHost = fmt.Sprintf("%s.%s", targetSlot, policy.IngressHosts[0])
		}
		for _, t := range newTasks {
			db.DB.Model(&db.Task{}).Where("id = ?", t.ID).Update("traffic_state", db.TrafficPreview)
		}
		// Persist pending services metadata & revision as "preview"
		_, _ = RecordRevision(stack, composeRaw, imageDigests, gitSnapshots, RevisionOptions{
			Strategy:       StrategyBlueGreen,
			Slot:           targetSlot,
			Status:         "preview",
			TriggerSource:  req.TriggerSource,
			Actor:          req.Actor,
			ChangeNote:     req.ChangeNote,
			ParentRevision: req.ParentRevision,
			KeepStandby:    false,
		})
		setRolloutState(stack.ID, "awaiting_promotion", fmt.Sprintf("Slot %s passed healthchecks. Awaiting manual promotion.", targetSlot), previewHost)
		reloadNetworkSync()
		return &RolloutResult{
			StackID:        stack.ID,
			StackName:      stack.Name,
			RevisionNumber: revNum,
			Strategy:       StrategyBlueGreen,
			ActiveSlot:     stack.ActiveSlot,
			RolloutStatus:  "awaiting_promotion",
			PreviewHost:    previewHost,
			Warning:        policy.Warning,
			Message:        fmt.Sprintf("Revision %d ready in preview slot %s (%s). Promote or Abort to complete.", revNum, targetSlot, previewHost),
		}, nil
	}

	// Step 5: Atomic Switch (Workers -> Manager Caddy + CoreDNS)
	return finalizeBlueGreenSwitch(stack, composeRaw, updatedServices, oldSvcByName, svcDefs, newTasks, policy, targetSlot, revNum, imageDigests, gitSnapshots, req)
}

func finalizeBlueGreenSwitch(
	stack *db.Stack,
	composeRaw string,
	updatedServices []db.Service,
	oldSvcByName map[string]db.Service,
	svcDefs map[string]rolloutServiceDef,
	newTasks []db.Task,
	policy DeployPolicy,
	targetSlot string,
	revNum int,
	imageDigests map[string]string,
	gitSnapshots []db.GitVolumeSnapshot,
	req RolloutRequest,
) (*RolloutResult, error) {
	setRolloutState(stack.ID, "switching", fmt.Sprintf("Switching production traffic to slot %s (rev %d)...", targetSlot, revNum), "")

	newTaskIDs := make(map[string]bool, len(newTasks))
	for _, t := range newTasks {
		newTaskIDs[t.ID] = true
	}

	var oldServingTasks []db.Task
	db.DB.Joins("JOIN services ON services.id = tasks.service_id").
		Where("services.stack_id = ? AND (tasks.traffic_state = '' OR tasks.traffic_state = ?)", stack.ID, db.TrafficServing).
		Find(&oldServingTasks)

	err := db.DB.Transaction(func(tx *gorm.DB) error {
		// Persist updated service definitions now that the new slot passed healthchecks
		for i := range updatedServices {
			if err := tx.Save(&updatedServices[i]).Error; err != nil {
				return err
			}
		}
		// Remove services deleted from Compose
		for name, oldSvc := range oldSvcByName {
			if _, exists := svcDefs[name]; !exists {
				tx.Where("service_id = ?", oldSvc.ID).Delete(&db.Task{})
				tx.Delete(&oldSvc)
			}
		}
		// Promote new tasks to serving
		for _, t := range newTasks {
			if err := tx.Model(&db.Task{}).Where("id = ?", t.ID).Updates(map[string]interface{}{
				"traffic_state": db.TrafficServing,
				"slot":          targetSlot,
				"revision":      revNum,
			}).Error; err != nil {
				return err
			}
		}
		// Mark old serving tasks as draining
		for _, ot := range oldServingTasks {
			if newTaskIDs[ot.ID] {
				continue
			}
			_ = tx.Model(&db.Task{}).Where("id = ?", ot.ID).Update("traffic_state", db.TrafficDraining).Error
		}
		return tx.Model(&db.Stack{}).Where("id = ?", stack.ID).Updates(map[string]interface{}{
			"raw_compose_file": composeRaw,
			"active_slot":      targetSlot,
			"preview_host":     "",
		}).Error
	})
	if err != nil {
		setRolloutState(stack.ID, "failed", "DB switch failed: "+err.Error(), "")
		return nil, err
	}

	// Reload Workers FIRST -> Manager Caddyfile + CoreDNS
	reloadNetworkSync()

	// Update atomic symlinks for release-dir Git mounts
	for _, snap := range gitSnapshots {
		if snap.Strategy == "release-dir" && snap.ReleasePath != "" {
			_ = gitsync.UpdateAtomicSymlink(snap.Path, snap.ReleasePath)
		}
	}

	// Record or restore active revision pointer
	prevActiveRev := stack.CurrentRevision
	if req.RestoreRevision > 0 {
		prevStatus := "superseded"
		if policy.KeepStandby && prevActiveRev > 0 && prevActiveRev != req.RestoreRevision {
			prevStatus = "standby"
			_ = db.DB.Model(&db.StackRevision{}).
				Where("stack_name = ? AND status = ?", stack.Name, "standby").
				Update("status", "superseded").Error
		}
		_ = db.DB.Model(&db.StackRevision{}).
			Where("stack_name = ? AND status = ?", stack.Name, "active").
			Update("status", prevStatus).Error
		_ = db.DB.Model(&db.StackRevision{}).
			Where("stack_name = ? AND revision_number = ?", stack.Name, req.RestoreRevision).
			Updates(map[string]interface{}{"status": "active", "slot": targetSlot, "stack_id": stack.ID}).Error
		_ = db.DB.Model(&db.Stack{}).Where("id = ?", stack.ID).Updates(map[string]interface{}{
			"current_revision": req.RestoreRevision,
			"active_slot":      targetSlot,
		}).Error
		stack.CurrentRevision = req.RestoreRevision
		stack.ActiveSlot = targetSlot
	} else {
		_, err = RecordRevision(stack, composeRaw, imageDigests, gitSnapshots, RevisionOptions{
			Strategy:       StrategyBlueGreen,
			Slot:           targetSlot,
			Status:         "active",
			TriggerSource:  req.TriggerSource,
			Actor:          req.Actor,
			ChangeNote:     req.ChangeNote,
			ParentRevision: req.ParentRevision,
			KeepStandby:    policy.KeepStandby && prevActiveRev > 0,
		})
		if err != nil {
			return nil, err
		}
	}

	// Drain & transition old tasks to standby (or remove)
	setRolloutState(stack.ID, "draining", fmt.Sprintf("Draining old slot for %s...", policy.DrainGrace), "")
	if policy.DrainGrace > 0 {
		time.Sleep(policy.DrainGrace)
	}
	for _, ot := range oldServingTasks {
		if newTaskIDs[ot.ID] {
			continue
		}
		if policy.KeepStandby {
			_ = db.DB.Model(&db.Task{}).Where("id = ?", ot.ID).Update("traffic_state", db.TrafficStandby).Error
		} else {
			if StopTaskFn != nil {
				_ = StopTaskFn(ot)
			}
			ClearTaskVolumeOverrides(ot.ID)
			db.DB.Delete(&ot)
		}
	}

	msg := fmt.Sprintf("Blue-Green rollout complete: rev %d live on slot %s", stack.CurrentRevision, targetSlot)
	if policy.KeepStandby && len(oldServingTasks) > 0 {
		msg += " (previous slot kept warm in standby for instant rollback)"
	}
	setRolloutState(stack.ID, "idle", msg, "")

	return &RolloutResult{
		StackID:        stack.ID,
		StackName:      stack.Name,
		RevisionNumber: stack.CurrentRevision,
		Strategy:       StrategyBlueGreen,
		ActiveSlot:     targetSlot,
		RolloutStatus:  "idle",
		Warning:        policy.Warning,
		Message:        msg,
	}, nil
}

func executeRolling(
	ctx context.Context,
	stack *db.Stack,
	composeRaw string,
	svcDefs map[string]rolloutServiceDef,
	oldSvcByName map[string]db.Service,
	policy DeployPolicy,
	targetSlot string,
	revNum int,
	imageDigests map[string]string,
	gitSnapshots []db.GitVolumeSnapshot,
	volOverrides map[string]string,
	req RolloutRequest,
) (*RolloutResult, error) {
	batchSize := policy.BatchSize
	if batchSize <= 0 {
		batchSize = 1
	}

	var allReplaced []db.Task
	var allCreated []db.Task
	var updatedServices []db.Service

	for name, def := range svcDefs {
		var svc db.Service
		var oldTasks []db.Task
		if existing, ok := oldSvcByName[name]; ok {
			svc = existing
			db.DB.Where("service_id = ? AND (traffic_state = '' OR traffic_state = ?)", existing.ID, db.TrafficServing).Find(&oldTasks)
			svc.Image = def.Image
			svc.Ports = def.Ports
			svc.Env = def.Env
			svc.Volumes = def.Volumes
			svc.Command = def.Command
			svc.DesiredReplicas = def.Replicas
			svc.Constraints = def.Constraints
			svc.CpuLimit, svc.MemoryLimit = def.CpuLimit, def.MemoryLimit
			svc.CpuReservation, svc.MemoryReservation = def.CpuReservation, def.MemoryReservation
			svc.DNS, svc.DnsSearch = def.DNS, def.DnsSearch
			svc.Healthcheck = def.Healthcheck
			svc.Options = def.Options
		} else {
			svc = db.Service{
				ID:              uuid.New().String(),
				StackID:         stack.ID,
				Name:            name,
				Image:           def.Image,
				Runtime:         db.RuntimeDocker,
				Healthcheck:     def.Healthcheck,
				Options:         def.Options,
				DesiredReplicas: def.Replicas,
				Constraints:     def.Constraints,
				Ports:           def.Ports,
				Env:             def.Env,
				Volumes:         def.Volumes,
				Command:         def.Command,
				CpuLimit:        def.CpuLimit,
				MemoryLimit:     def.MemoryLimit,

				CpuReservation:    def.CpuReservation,
				MemoryReservation: def.MemoryReservation,
				DNS:               def.DNS,
				DnsSearch:         def.DnsSearch,
			}
			db.DB.Create(&svc)
		}
		updatedServices = append(updatedServices, svc)

		targetNode := stack.NodeID
		if targetNode == "" || targetNode == "multi-host" {
			targetNode = "auto"
		}

		total := svc.DesiredReplicas
		if total <= 0 {
			total = 1
		}
		oldIdx := 0
		for launched := 0; launched < total; launched += batchSize {
			waveCount := batchSize
			if launched+waveCount > total {
				waveCount = total - launched
			}
			setRolloutState(stack.ID, "verifying", fmt.Sprintf("Rolling %s: wave %d/%d", name, launched+waveCount, total), "")

			var waveTasks []db.Task
			for w := 0; w < waveCount; w++ {
				if ScheduleTaskFn == nil {
					continue
				}
				t := ScheduleTaskFn(&svc, targetNode, targetSlot, revNum, db.TrafficVerifying, volOverrides)
				if t == nil || t.NodeID == "none" {
					cleanupFailedTasks(waveTasks)
					if policy.FailureAction == "pause" {
						setRolloutState(stack.ID, "paused", "Rolling wave failed to schedule; rollout paused", "")
						return nil, fmt.Errorf("rolling rollout paused: scheduling failed for %s", name)
					}
					cleanupFailedTasks(allCreated)
					restoreTasksToServing(allReplaced)
					reloadNetworkSync()
					setRolloutState(stack.ID, "failed", "Rolling rollout rolled back after scheduling failure", "")
					return nil, fmt.Errorf("rolling rollout failed and rolled back for %s", name)
				}
				if len(volOverrides) > 0 {
					SetTaskVolumeOverrides(t.ID, volOverrides)
				}
				waveTasks = append(waveTasks, *t)
			}

			// Probe wave health
			for _, wt := range waveTasks {
				if err := ProbeHealthFn(ctx, wt, svc, policy); err != nil {
					cleanupFailedTasks(waveTasks)
					if policy.FailureAction == "pause" {
						setRolloutState(stack.ID, "paused", fmt.Sprintf("Rolling wave paused on %s: %v", name, err), "")
						return nil, fmt.Errorf("rolling rollout paused: %w", err)
					}
					cleanupFailedTasks(allCreated)
					restoreTasksToServing(allReplaced)
					reloadNetworkSync()
					_, _ = RecordRevision(stack, composeRaw, imageDigests, gitSnapshots, RevisionOptions{
						Strategy:       StrategyRolling,
						Slot:           targetSlot,
						Status:         "failed",
						TriggerSource:  req.TriggerSource,
						Actor:          req.Actor,
						ChangeNote:     fmt.Sprintf("Rolling batch failed on %s: %v", name, err),
						ParentRevision: req.ParentRevision,
					})
					setRolloutState(stack.ID, "failed", fmt.Sprintf("Rolling update rolled back (%s): %v", name, err), "")
					return nil, fmt.Errorf("rolling update failed and rolled back: %w", err)
				}
			}

			// Activate wave tasks
			for _, wt := range waveTasks {
				db.DB.Model(&db.Task{}).Where("id = ?", wt.ID).Update("traffic_state", db.TrafficServing)
				allCreated = append(allCreated, wt)
			}

			// Drain matching old tasks for this wave
			var waveOld []db.Task
			for w := 0; w < waveCount && oldIdx < len(oldTasks); w++ {
				db.DB.Model(&db.Task{}).Where("id = ?", oldTasks[oldIdx].ID).Update("traffic_state", db.TrafficDraining)
				waveOld = append(waveOld, oldTasks[oldIdx])
				allReplaced = append(allReplaced, oldTasks[oldIdx])
				oldIdx++
			}
			reloadNetworkSync()

			if policy.DrainGrace > 0 {
				time.Sleep(policy.DrainGrace)
			}
			// Keep replaced tasks warm in standby until the entire rolling update completes
			// so failure_action=rollback can instantly restore all prior waves!
			for _, ot := range waveOld {
				if policy.FailureAction == "rollback" {
					_ = db.DB.Model(&db.Task{}).Where("id = ?", ot.ID).Update("traffic_state", db.TrafficStandby).Error
				} else {
					if StopTaskFn != nil {
						_ = StopTaskFn(ot)
					}
					ClearTaskVolumeOverrides(ot.ID)
					db.DB.Delete(&ot)
				}
			}
			if launched+waveCount < total && policy.Delay > 0 {
				time.Sleep(policy.Delay)
			}
		}
		// Clean up any leftover excess old tasks (e.g. scaled down)
		for ; oldIdx < len(oldTasks); oldIdx++ {
			if StopTaskFn != nil {
				_ = StopTaskFn(oldTasks[oldIdx])
			}
			ClearTaskVolumeOverrides(oldTasks[oldIdx].ID)
			db.DB.Delete(&oldTasks[oldIdx])
		}
	}

	// All waves succeeded — now safely remove replaced standby tasks
	for _, ot := range allReplaced {
		if StopTaskFn != nil {
			_ = StopTaskFn(ot)
		}
		ClearTaskVolumeOverrides(ot.ID)
		db.DB.Delete(&ot)
	}

	for i := range updatedServices {
		db.DB.Save(&updatedServices[i])
	}
	db.DB.Model(&db.Stack{}).Where("id = ?", stack.ID).Updates(map[string]interface{}{
		"raw_compose_file": composeRaw,
		"active_slot":      targetSlot,
		"preview_host":     "",
	})

	if req.RestoreRevision > 0 {
		_ = db.DB.Model(&db.StackRevision{}).
			Where("stack_name = ? AND status = ?", stack.Name, "active").
			Update("status", "superseded").Error
		_ = db.DB.Model(&db.StackRevision{}).
			Where("stack_name = ? AND revision_number = ?", stack.Name, req.RestoreRevision).
			Updates(map[string]interface{}{"status": "active", "slot": targetSlot, "stack_id": stack.ID}).Error
		_ = db.DB.Model(&db.Stack{}).Where("id = ?", stack.ID).Updates(map[string]interface{}{
			"current_revision": req.RestoreRevision,
			"active_slot":      targetSlot,
		}).Error
		stack.CurrentRevision = req.RestoreRevision
		stack.ActiveSlot = targetSlot
	} else {
		_, err := RecordRevision(stack, composeRaw, imageDigests, gitSnapshots, RevisionOptions{
			Strategy:       StrategyRolling,
			Slot:           targetSlot,
			Status:         "active",
			TriggerSource:  req.TriggerSource,
			Actor:          req.Actor,
			ChangeNote:     req.ChangeNote,
			ParentRevision: req.ParentRevision,
			KeepStandby:    false,
		})
		if err != nil {
			return nil, err
		}
	}

	msg := fmt.Sprintf("Rolling update complete: rev %d live on slot %s", stack.CurrentRevision, targetSlot)
	setRolloutState(stack.ID, "idle", msg, "")
	return &RolloutResult{
		StackID:        stack.ID,
		StackName:      stack.Name,
		RevisionNumber: stack.CurrentRevision,
		Strategy:       StrategyRolling,
		ActiveSlot:     targetSlot,
		RolloutStatus:  "idle",
		Warning:        policy.Warning,
		Message:        msg,
	}, nil
}

// PromoteRollout promotes tasks in traffic_state="preview" (awaiting_promotion) to live production serving.
func PromoteRollout(stackIDOrName, actor string) (*RolloutResult, error) {
	stack, err := ResolveStack(stackIDOrName)
	if err != nil {
		return nil, err
	}
	if stack.RolloutStatus != "awaiting_promotion" {
		return nil, fmt.Errorf("stack %q is not awaiting promotion (status=%s)", stack.Name, stack.RolloutStatus)
	}

	var previewTasks []db.Task
	if err := db.DB.Joins("JOIN services ON services.id = tasks.service_id").
		Where("services.stack_id = ? AND tasks.traffic_state = ?", stack.ID, db.TrafficPreview).
		Find(&previewTasks).Error; err != nil || len(previewTasks) == 0 {
		return nil, fmt.Errorf("no preview tasks found for stack %q", stack.Name)
	}
	targetSlot := previewTasks[0].Slot
	targetRevNum := previewTasks[0].Revision

	var previewRev db.StackRevision
	if err := db.DB.Where("stack_name = ? AND revision_number = ?", stack.Name, targetRevNum).First(&previewRev).Error; err != nil {
		return nil, fmt.Errorf("preview revision %d not found", targetRevNum)
	}

	policy := ParseComposeDeployPolicy(previewRev.ComposeRaw, "", stack.NodeID == "multi-host")

	var oldServing []db.Task
	db.DB.Joins("JOIN services ON services.id = tasks.service_id").
		Where("services.stack_id = ? AND (tasks.traffic_state = '' OR tasks.traffic_state = ?)", stack.ID, db.TrafficServing).
		Find(&oldServing)

	// Switch atomically
	_ = db.DB.Transaction(func(tx *gorm.DB) error {
		for _, t := range previewTasks {
			_ = tx.Model(&db.Task{}).Where("id = ?", t.ID).Update("traffic_state", db.TrafficServing).Error
		}
		for _, ot := range oldServing {
			_ = tx.Model(&db.Task{}).Where("id = ?", ot.ID).Update("traffic_state", db.TrafficDraining).Error
		}
		if policy.KeepStandby {
			_ = tx.Model(&db.StackRevision{}).Where("stack_name = ? AND status = ?", stack.Name, "standby").Update("status", "superseded").Error
			_ = tx.Model(&db.StackRevision{}).Where("stack_name = ? AND status = ?", stack.Name, "active").Update("status", "standby").Error
		} else {
			_ = tx.Model(&db.StackRevision{}).Where("stack_name = ? AND status = ?", stack.Name, "active").Update("status", "superseded").Error
		}
		_ = tx.Model(&db.StackRevision{}).Where("id = ?", previewRev.ID).Update("status", "active").Error
		return tx.Model(&db.Stack{}).Where("id = ?", stack.ID).Updates(map[string]interface{}{
			"raw_compose_file": previewRev.ComposeRaw,
			"active_slot":      targetSlot,
			"current_revision": targetRevNum,
			"preview_host":     "",
			"rollout_status":   "draining",
		}).Error
	})

	reloadNetworkSync()
	if policy.DrainGrace > 0 {
		time.Sleep(policy.DrainGrace)
	}
	for _, ot := range oldServing {
		if policy.KeepStandby {
			_ = db.DB.Model(&db.Task{}).Where("id = ?", ot.ID).Update("traffic_state", db.TrafficStandby).Error
		} else {
			if StopTaskFn != nil {
				_ = StopTaskFn(ot)
			}
			ClearTaskVolumeOverrides(ot.ID)
			db.DB.Delete(&ot)
		}
	}

	msg := fmt.Sprintf("Promoted revision %d (slot %s) to production", targetRevNum, targetSlot)
	setRolloutState(stack.ID, "idle", msg, "")
	return &RolloutResult{
		StackID:        stack.ID,
		StackName:      stack.Name,
		RevisionNumber: targetRevNum,
		Strategy:       StrategyBlueGreen,
		ActiveSlot:     targetSlot,
		RolloutStatus:  "idle",
		Message:        msg,
	}, nil
}

// AbortRollout tears down preview/verifying tasks and returns the stack to idle with zero impact on production.
func AbortRollout(stackIDOrName string) error {
	stack, err := ResolveStack(stackIDOrName)
	if err != nil {
		return err
	}
	var previewTasks []db.Task
	db.DB.Joins("JOIN services ON services.id = tasks.service_id").
		Where("services.stack_id = ? AND tasks.traffic_state IN ?", stack.ID, []string{db.TrafficPreview, db.TrafficVerifying}).
		Find(&previewTasks)
	cleanupFailedTasks(previewTasks)
	_ = db.DB.Model(&db.StackRevision{}).Where("stack_name = ? AND status = ?", stack.Name, "preview").Update("status", "failed").Error
	setRolloutState(stack.ID, "idle", "Rollout aborted; production slot remains active.", "")
	reloadNetworkSync()
	return nil
}

// PruneStandby stops and removes all warm standby containers for a stack.
func PruneStandby(stackIDOrName string) (int, error) {
	stack, err := ResolveStack(stackIDOrName)
	if err != nil {
		return 0, err
	}
	var standbyTasks []db.Task
	db.DB.Joins("JOIN services ON services.id = tasks.service_id").
		Where("services.stack_id = ? AND tasks.traffic_state = ?", stack.ID, db.TrafficStandby).
		Find(&standbyTasks)
	for _, t := range standbyTasks {
		if StopTaskFn != nil {
			_ = StopTaskFn(t)
		}
		ClearTaskVolumeOverrides(t.ID)
		db.DB.Delete(&t)
	}
	_ = db.DB.Model(&db.StackRevision{}).Where("stack_name = ? AND status = ?", stack.Name, "standby").Update("status", "superseded").Error
	return len(standbyTasks), nil
}

// NavigateRevision handles both Rollback and Rollforward.
// If healthy warm standby containers already exist for the target revision, it switches traffic in <1s.
func NavigateRevision(ctx context.Context, stackIDOrName string, direction string, toRev int, strategyOverride string, pinDigests bool, actor string) (*RolloutResult, error) {
	stack, err := ResolveStack(stackIDOrName)
	if err != nil {
		return nil, err
	}
	unlock := acquireStackLock(stack.Name)
	defer unlock()
	if fresh, ferr := ResolveStack(stack.ID); ferr == nil {
		stack = fresh
	}

	if toRev <= 0 {
		if direction == "rollforward" {
			toRev = stack.CurrentRevision + 1
		} else {
			toRev = stack.CurrentRevision - 1
		}
	}
	if toRev <= 0 {
		return nil, fmt.Errorf("no previous revision available to rollback for stack %q", stack.Name)
	}

	targetRev, err := GetRevision(stack.Name, toRev)
	if err != nil {
		return nil, err
	}

	// Fast-path: Instant warm-standby switch when running standby tasks already match targetRev!
	var standbyTasks []db.Task
	db.DB.Joins("JOIN services ON services.id = tasks.service_id").
		Where("services.stack_id = ? AND tasks.traffic_state = ? AND tasks.revision = ? AND tasks.status = ?", stack.ID, db.TrafficStandby, toRev, "running").
		Find(&standbyTasks)

	if len(standbyTasks) > 0 {
		policy := ParseComposeDeployPolicy(targetRev.ComposeRaw, strategyOverride, stack.NodeID == "multi-host")
		var currentServing []db.Task
		db.DB.Joins("JOIN services ON services.id = tasks.service_id").
			Where("services.stack_id = ? AND (tasks.traffic_state = '' OR tasks.traffic_state = ?)", stack.ID, db.TrafficServing).
			Find(&currentServing)

		newSlot := standbyTasks[0].Slot
		oldStatus := "superseded"
		if policy.KeepStandby {
			oldStatus = "standby"
		}
		_ = db.DB.Transaction(func(tx *gorm.DB) error {
			for _, st := range standbyTasks {
				_ = tx.Model(&db.Task{}).Where("id = ?", st.ID).Update("traffic_state", db.TrafficServing).Error
			}
			for _, ct := range currentServing {
				nextState := db.TrafficDraining
				if policy.KeepStandby {
					nextState = db.TrafficStandby
				}
				_ = tx.Model(&db.Task{}).Where("id = ?", ct.ID).Update("traffic_state", nextState).Error
			}
			_ = tx.Model(&db.StackRevision{}).Where("stack_name = ? AND status = ?", stack.Name, "standby").Update("status", "superseded").Error
			_ = tx.Model(&db.StackRevision{}).Where("stack_name = ? AND status = ?", stack.Name, "active").Update("status", oldStatus).Error
			_ = tx.Model(&db.StackRevision{}).Where("id = ?", targetRev.ID).Update("status", "active").Error
			return tx.Model(&db.Stack{}).Where("id = ?", stack.ID).Updates(map[string]interface{}{
				"raw_compose_file": targetRev.ComposeRaw,
				"current_revision": toRev,
				"active_slot":      newSlot,
				"rollout_status":   "idle",
				"rollout_message":  fmt.Sprintf("Instant %s to revision %d (warm standby slot %s)", direction, toRev, newSlot),
				"preview_host":     "",
			}).Error
		})
		reloadNetworkSync()
		if !policy.KeepStandby && len(currentServing) > 0 {
			if policy.DrainGrace > 0 {
				time.Sleep(policy.DrainGrace)
			}
			for _, ct := range currentServing {
				if StopTaskFn != nil {
					_ = StopTaskFn(ct)
				}
				ClearTaskVolumeOverrides(ct.ID)
				db.DB.Delete(&ct)
			}
		}
		return &RolloutResult{
			StackID:        stack.ID,
			StackName:      stack.Name,
			RevisionNumber: toRev,
			Strategy:       StrategyBlueGreen,
			ActiveSlot:     newSlot,
			RolloutStatus:  "idle",
			InstantSwitch:  true,
			Message:        fmt.Sprintf("Despliegue %s a v%d completado sin caída", direction, toRev),
		}, nil
	}

	// Cold restore via targetRev Compose + pinned Git SHAs (+ optional pinned image digests)
	composeToUse := targetRev.ComposeRaw
	if pinDigests {
		composeToUse = ApplyPinnedDigests(composeToUse, targetRev.ImageDigests)
	}
	pinnedGit := make(map[string]string)
	for _, g := range targetRev.GitSnapshots {
		pinnedGit[g.Service+":"+g.Path] = g.CommitSHA
		pinnedGit[g.Path] = g.CommitSHA
	}

	policy := ParseComposeDeployPolicy(composeToUse, strategyOverride, stack.NodeID == "multi-host")
	if policy.Strategy == StrategyRecreate {
		if RecreateStackFn == nil {
			return nil, fmt.Errorf("recreate fallback unavailable for stack %q", stack.Name)
		}
		if specs, gerr := gitsync.ParseComposeGitVolumes(composeToUse); gerr == nil && len(specs) > 0 {
			var targetNodes []db.Node
			if stack.NodeID != "" && stack.NodeID != "multi-host" {
				var n db.Node
				if db.DB.First(&n, "id = ?", stack.NodeID).Error == nil {
					targetNodes = append(targetNodes, n)
				}
			} else {
				db.DB.Where("status IN ?", []string{"active", "ready"}).Find(&targetNodes)
			}
			if _, _, err := GitSyncFn(stack.Name, toRev, specs, pinnedGit, targetNodes); err != nil {
				return nil, fmt.Errorf("git volume sync failed during %s: %w", direction, err)
			}
		}
		recreated, err := RecreateStackFn(stack.Name, composeToUse, stack.NodeID)
		if err != nil {
			return nil, err
		}
		_ = db.DB.Model(&db.StackRevision{}).Where("stack_name = ?", stack.Name).Update("stack_id", recreated.ID).Error
		_ = db.DB.Model(&db.StackRevision{}).Where("stack_name = ? AND status = ?", stack.Name, "active").Update("status", "superseded").Error
		_ = db.DB.Model(&db.StackRevision{}).Where("stack_name = ? AND revision_number = ?", stack.Name, toRev).Update("status", "active").Error
		_ = db.DB.Model(&db.Stack{}).Where("id = ?", recreated.ID).Updates(map[string]interface{}{
			"current_revision": toRev,
			"latest_revision":  stack.LatestRevision,
			"rollout_status":   "idle",
			"rollout_message":  fmt.Sprintf("%s a v%d completado", direction, toRev),
		}).Error
		return &RolloutResult{
			StackID:        recreated.ID,
			StackName:      recreated.Name,
			RevisionNumber: toRev,
			Strategy:       StrategyRecreate,
			RolloutStatus:  "idle",
			Warning:        policy.Warning,
			Message:        fmt.Sprintf("%s a v%d completado", direction, toRev),
		}, nil
	}

	res, err := executeRolloutLocked(ctx, stack, RolloutRequest{
		StackIDOrName:   stack.ID,
		ComposeRaw:      composeToUse,
		Strategy:        strategyOverride,
		TriggerSource:   direction,
		Actor:           actor,
		ChangeNote:      fmt.Sprintf("%s to revision %d", direction, toRev),
		ParentRevision:  stack.CurrentRevision,
		RestoreRevision: toRev,
		PinDigests:      pinDigests,
		PinnedGitSHAs:   pinnedGit,
		ImageDigests:    targetRev.ImageDigests,
	})
	if err != nil {
		return nil, err
	}
	return res, nil
}

// ApplyStackUpdate checks for available repository/image updates and applies them with zero downtime via Caddy
// (falling back to minimal-downtime recreate if the stack has no Caddy ingress or binds static ports on a single node).
func ApplyStackUpdate(ctx context.Context, stackIDOrName string, actor string) (*RolloutResult, error) {
	stack, err := ResolveStack(stackIDOrName)
	if err != nil {
		return nil, err
	}
	unlock := acquireStackLock(stack.Name)
	defer unlock()
	if fresh, ferr := ResolveStack(stack.ID); ferr == nil {
		stack = fresh
	}

	report, err := CheckStackUpdates(stack.ID)
	if err != nil {
		return nil, err
	}
	if !report.HasAnyUpdate {
		return nil, fmt.Errorf("el stack ya está actualizado; no hay nuevas versiones en el repositorio")
	}

	composeRaw := stack.RawComposeFile
	newComposeSHA := ""
	if report.ComposeUpdate.HasUpdate && report.ComposeUpdate.Source == "gitops" {
		content, sha, ferr := gitsync.FetchComposeFileFromGit(
			stack.Name,
			stack.GitComposeRepo,
			stack.GitComposeBranch,
			stack.GitComposePath,
			stack.GitComposeAuth,
		)
		if ferr != nil {
			return nil, fmt.Errorf("error descargando docker-compose desde Git: %w", ferr)
		}
		composeRaw = content
		newComposeSHA = sha
	}

	// Pull updated images on target node(s) before launching new containers so new digests take effect
	var targetNodes []db.Node
	if stack.NodeID != "" && stack.NodeID != "multi-host" {
		var n db.Node
		if db.DB.First(&n, "id = ?", stack.NodeID).Error == nil {
			targetNodes = append(targetNodes, n)
		}
	} else {
		db.DB.Where("status IN ?", []string{"active", "ready"}).Find(&targetNodes)
	}
	for _, imgUpd := range report.ImageUpdates {
		if !imgUpd.HasUpdate || imgUpd.Image == "" {
			continue
		}
		pullImageAcrossNodes(imgUpd.Image, targetNodes)
	}

	policy := ParseComposeDeployPolicy(composeRaw, "", stack.NodeID == "multi-host")
	if policy.Strategy == StrategyRecreate {
		if RecreateStackFn == nil {
			return nil, fmt.Errorf("recreate unavailable for stack %q", stack.Name)
		}
		var gitSnaps []db.GitVolumeSnapshot
		if specs, gerr := gitsync.ParseComposeGitVolumes(composeRaw); gerr == nil && len(specs) > 0 {
			gitSnaps, _, err = GitSyncFn(stack.Name, NextRevisionNumber(stack.Name), specs, nil, targetNodes)
			if err != nil {
				return nil, fmt.Errorf("git volume sync failed: %w", err)
			}
		}
		recreated, err := RecreateStackFn(stack.Name, composeRaw, stack.NodeID)
		if err != nil {
			return nil, err
		}
		digests := ResolveImageDigests(composeRaw, recreated.NodeID)
		rev, _ := RecordRevision(recreated, composeRaw, digests, gitSnaps, RevisionOptions{
			Strategy:      StrategyRecreate,
			TriggerSource: "update",
			Actor:         actor,
			ChangeNote:    "Actualización aplicada desde repositorio",
			KeepStandby:   false,
		})
		if newComposeSHA != "" {
			_ = db.DB.Model(&db.Stack{}).Where("id = ?", recreated.ID).Update("git_compose_commit", newComposeSHA).Error
		}
		revNum := recreated.CurrentRevision
		if rev != nil {
			revNum = rev.RevisionNumber
		}
		return &RolloutResult{
			StackID:        recreated.ID,
			StackName:      recreated.Name,
			RevisionNumber: revNum,
			Strategy:       StrategyRecreate,
			RolloutStatus:  "idle",
			Warning:        policy.Warning,
			Message:        fmt.Sprintf("Actualización v%d completada", revNum),
		}, nil
	}

	res, err := executeRolloutLocked(ctx, stack, RolloutRequest{
		StackIDOrName: stack.ID,
		ComposeRaw:    composeRaw,
		TriggerSource: "update",
		Actor:         actor,
		ChangeNote:    "Actualización Zero-Downtime aplicada desde repositorio",
	})
	if err != nil {
		return nil, err
	}
	if newComposeSHA != "" {
		_ = db.DB.Model(&db.Stack{}).Where("id = ?", stack.ID).Update("git_compose_commit", newComposeSHA).Error
	}
	return res, nil
}

func pullImageAcrossNodes(image string, nodes []db.Node) {
	escaped := strings.ReplaceAll(image, "'", "'\\''")
	for _, n := range nodes {
		if n.IP == "" || storage.IsLocalHost(n.IP) || strings.Contains(strings.ToLower(n.ID), "manager") {
			_ = exec.Command("docker", "pull", image).Run()
		} else {
			_, _ = storage.ExecuteRemoteScript(n.IP, fmt.Sprintf("sudo docker pull '%s' >/dev/null 2>&1 || true", escaped))
		}
	}
	if len(nodes) == 0 {
		_ = exec.Command("docker", "pull", image).Run()
	}
}

func cleanupFailedTasks(tasks []db.Task) {
	for _, t := range tasks {
		if StopTaskFn != nil {
			_ = StopTaskFn(t)
		}
		ClearTaskVolumeOverrides(t.ID)
		db.DB.Delete(&t)
	}
}

func restoreTasksToServing(tasks []db.Task) {
	for _, t := range tasks {
		_ = db.DB.Model(&db.Task{}).Where("id = ?", t.ID).Update("traffic_state", db.TrafficServing).Error
	}
}

func reloadNetworkSync() {
	if GenerateIngressSyncFn != nil {
		if err := GenerateIngressSyncFn(); err != nil {
			slog.Warn("rollout: ingress sync returned error", "err", err)
		}
	}
	if GenerateHostsFn != nil {
		GenerateHostsFn()
	}
}

type rolloutServiceDef struct {
	Image       string
	Replicas    int
	Ports       []string
	Env         []string
	Volumes     []string
	Command     string
	Constraints []string
	CpuLimit    string
	MemoryLimit string
	Healthcheck *db.HealthcheckConfig
	Options     *db.ContainerOptions

	CpuReservation    string
	MemoryReservation string
	DNS               []string
	DnsSearch         []string
}

func parseComposeServicesForRollout(composeRaw string) (map[string]rolloutServiceDef, error) {
	var doc struct {
		Services map[string]struct {
			compose.Options `yaml:",inline"`

			DNS            compose.Lenient[compose.StringOrSlice] `yaml:"dns"`
			DnsSearch      compose.Lenient[compose.StringOrSlice] `yaml:"dns_search"`
			MemReservation compose.FlexString                     `yaml:"mem_reservation"`

			Image       string             `yaml:"image"`
			Ports       []string           `yaml:"ports"`
			Environment interface{}        `yaml:"environment"`
			Volumes     []string           `yaml:"volumes"`
			Command     interface{}        `yaml:"command"`
			Labels      interface{}        `yaml:"labels"`
			Cpus        compose.FlexString `yaml:"cpus"`
			MemLimit    compose.FlexString `yaml:"mem_limit"`
			Healthcheck *struct {
				Test        interface{} `yaml:"test"`
				Interval    string      `yaml:"interval"`
				Timeout     string      `yaml:"timeout"`
				StartPeriod string      `yaml:"start_period"`
				Retries     int         `yaml:"retries"`
				Disable     bool        `yaml:"disable"`
			} `yaml:"healthcheck"`
			Deploy struct {
				Replicas  int         `yaml:"replicas"`
				Labels    interface{} `yaml:"labels"`
				Placement struct {
					Constraints []string `yaml:"constraints"`
				} `yaml:"placement"`
				Resources compose.Lenient[compose.Resources] `yaml:"resources"`
			} `yaml:"deploy"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal([]byte(composeRaw), &doc); err != nil {
		return nil, fmt.Errorf("parse compose YAML: %w", err)
	}
	out := make(map[string]rolloutServiceDef, len(doc.Services))
	entrypointCommands := compose.EntrypointCommands(composeRaw)
	for name, s := range doc.Services {
		replicas := s.Deploy.Replicas
		if replicas <= 0 {
			replicas = 1
		}
		constraints := append([]string{}, s.Deploy.Placement.Constraints...)
		for k, v := range flattenAnyLabels(s.Labels) {
			constraints = append(constraints, fmt.Sprintf("%s=%s", k, v))
		}
		for k, v := range flattenAnyLabels(s.Deploy.Labels) {
			constraints = append(constraints, fmt.Sprintf("%s=%s", k, v))
		}
		var env []string
		switch e := s.Environment.(type) {
		case []interface{}:
			for _, item := range e {
				env = append(env, fmt.Sprintf("%v", item))
			}
		case map[string]interface{}:
			for k, v := range e {
				env = append(env, fmt.Sprintf("%s=%v", k, v))
			}
		}
		cmd := ""
		switch c := s.Command.(type) {
		case string:
			cmd = c
		case []interface{}:
			parts := make([]string, 0, len(c))
			for _, p := range c {
				parts = append(parts, fmt.Sprintf("%v", p))
			}
			cmd = strings.Join(parts, " ")
		}
		limits := s.Deploy.Resources.Value.Resolve(s.Cpus, s.MemLimit, s.MemReservation, flattenAnyLabels(s.Labels))
		var hc *db.HealthcheckConfig
		if s.Healthcheck != nil {
			var testSlice []string
			switch tv := s.Healthcheck.Test.(type) {
			case string:
				if strings.TrimSpace(tv) != "" {
					testSlice = []string{"CMD-SHELL", strings.TrimSpace(tv)}
				}
			case []interface{}:
				for _, item := range tv {
					testSlice = append(testSlice, fmt.Sprintf("%v", item))
				}
			}
			if s.Healthcheck.Disable || len(testSlice) > 0 || s.Healthcheck.Interval != "" || s.Healthcheck.Timeout != "" || s.Healthcheck.StartPeriod != "" || s.Healthcheck.Retries > 0 {
				hc = &db.HealthcheckConfig{
					Test:        testSlice,
					Interval:    strings.TrimSpace(s.Healthcheck.Interval),
					Timeout:     strings.TrimSpace(s.Healthcheck.Timeout),
					StartPeriod: strings.TrimSpace(s.Healthcheck.StartPeriod),
					Retries:     s.Healthcheck.Retries,
					Disable:     s.Healthcheck.Disable,
				}
			}
		}
		out[name] = rolloutServiceDef{
			Image:       s.Image,
			Replicas:    replicas,
			Ports:       s.Ports,
			Env:         env,
			Volumes:     s.Volumes,
			Command:     cmd,
			Constraints: constraints,
			CpuLimit:    limits.Cpu,
			MemoryLimit: limits.Memory,
			Healthcheck: hc,
			Options:     s.Container(),

			CpuReservation:    limits.CpuReservation,
			MemoryReservation: limits.MemoryReservation,
			DNS:               s.DNS.Value.Servers(),
			DnsSearch:         s.DnsSearch.Value.Servers(),
		}
		if quoted, ok := entrypointCommands[name]; ok {
			def := out[name]
			def.Command = quoted
			out[name] = def
		}
	}
	return out, nil
}
