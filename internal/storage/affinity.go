package storage

import (
	"errors"
	"fmt"
	"log/slog"
	"path"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/gubernator-org/gubernator/internal/db"
)

// Storage affinity keeps a service on the node that holds its host-local
// volumes. The label gbnt.storage.affinity is preferred (default), required or none.
const (
	affinityLabel     = "gbnt.storage.affinity"
	affinityPreferred = "preferred"
	affinityRequired  = "required"
	affinityNone      = "none"

	placementRefresh = time.Minute
)

var (
	systemPaths  = []string{"/var/run", "/run", "/proc", "/sys", "/dev", "/etc", "/tmp", "/usr", "/lib"}
	gitPathLabel = regexp.MustCompile(`^gbnt\.git\.(\d+\.)?path$`)
)

// serviceLabels reads the "k=v" and "k==v" entries of a service's constraints.
func serviceLabels(constraints []string) map[string]string {
	labels := make(map[string]string, len(constraints))
	for _, c := range constraints {
		k, v, ok := strings.Cut(c, "=")
		if !ok {
			continue
		}
		v = strings.TrimPrefix(v, "=")
		labels[strings.ToLower(strings.Trim(k, "\"' "))] = strings.Trim(v, "\"' ")
	}
	return labels
}

func affinityMode(constraints []string) string {
	switch v := strings.ToLower(serviceLabels(constraints)[affinityLabel]); v {
	case "", affinityPreferred:
		return affinityPreferred
	case affinityNone, affinityRequired:
		return v
	default:
		// A typo must not let a database start on an empty volume.
		slog.Warn("storage affinity: unknown value, treating as required", "value", v)
		return affinityRequired
	}
}

// within reports whether p is dir or lies below it.
func within(p, dir string) bool {
	return p == dir || strings.HasPrefix(p, strings.TrimSuffix(dir, "/")+"/")
}

// sharedMountPoints lists the paths every node sees with the same content.
func sharedMountPoints() []string {
	if db.DB == nil {
		return nil
	}
	var points []string
	var mounts []db.StorageMount
	if err := db.DB.Where("status = ? AND target_node IN ?", "mounted", []string{"all", ""}).Find(&mounts).Error; err != nil {
		slog.Warn("storage: cannot list storage mounts", "err", err)
	}
	for _, m := range mounts {
		fsType := strings.ToLower(m.FSType)
		for _, prefix := range []string{"nfs", "cifs", "smb", "glusterfs", "ceph", "fuse.", "rclone"} {
			if strings.HasPrefix(fsType, prefix) {
				points = append(points, path.Clean(m.MountPoint))
				break
			}
		}
	}
	var volumes []db.ManagedGlusterVolume
	if err := db.DB.Where("mount_point != ''").Find(&volumes).Error; err != nil {
		slog.Warn("storage: cannot list gluster volumes", "err", err)
	}
	for _, v := range volumes {
		points = append(points, path.Clean(v.MountPoint))
	}
	return points
}

// IsSharedPath reports whether p is at or below cluster-wide shared storage.
func IsSharedPath(p string) bool {
	p = path.Clean(p)
	return slices.ContainsFunc(sharedMountPoints(), func(mp string) bool { return within(p, mp) })
}

// localVolumes returns the sources of the service's volumes whose data stays on one host.
func localVolumes(service *db.Service) []string {
	var gitPaths []string
	for k, v := range serviceLabels(service.Constraints) {
		if gitPathLabel.MatchString(k) && v != "" {
			gitPaths = append(gitPaths, path.Clean(v))
		}
	}

	var sources []string
	for _, spec := range service.Volumes {
		parts := strings.Split(strings.TrimSpace(spec), ":")
		if len(parts) < 2 || parts[0] == "" {
			continue // anonymous volume
		}
		if len(parts) > 2 && slices.Contains(strings.Split(parts[2], ","), "ro") {
			continue
		}
		src := parts[0]
		if strings.ContainsAny(src[:1], "/.~") {
			clean := path.Clean(src)
			below := func(dir string) bool { return within(clean, dir) }
			if slices.ContainsFunc(systemPaths, below) || slices.ContainsFunc(gitPaths, below) || IsSharedPath(clean) {
				continue
			}
		}
		sources = append(sources, src)
	}
	return sources
}

type serviceData struct {
	required bool
	volumes  []string
	nodes    []db.Node // nodes holding the data, latest first
}

// lookupData returns a zero value when affinity does not apply to the service.
func lookupData(stackName string, service *db.Service) (serviceData, error) {
	var data serviceData
	mode := affinityMode(service.Constraints)
	if mode == affinityNone {
		return data, nil
	}
	if data.volumes = localVolumes(service); len(data.volumes) == 0 {
		return data, nil
	}
	data.required = mode == affinityRequired

	var rows []db.DataPlacement
	if err := db.DB.Where("stack_name = ? AND service_name = ?", stackName, service.Name).Find(&rows).Error; err != nil {
		return data, fmt.Errorf("read data placements: %w", err)
	}
	// Sorted here: SQLite would compare the timestamps as text.
	sort.Slice(rows, func(a, b int) bool { return rows[a].LastSeenAt.After(rows[b].LastSeenAt) })
	for _, row := range rows {
		// Only as many copies as there are replicas count: older ones are stale.
		if len(data.nodes) >= max(service.DesiredReplicas, 1) {
			break
		}
		var node db.Node
		if err := db.DB.First(&node, "id = ?", row.NodeID).Error; err != nil {
			if !errors.Is(err, gorm.ErrRecordNotFound) {
				return data, fmt.Errorf("read node %s: %w", row.NodeID, err)
			}
			if !data.required {
				continue
			}
			// Keep waiting: only the user can decide that the data is gone for good.
			node = db.Node{ID: row.NodeID, Status: "removed from the cluster"}
		}
		data.nodes = append(data.nodes, node)
	}
	return data, nil
}

func lookupServiceData(service *db.Service) (serviceData, error) {
	if len(service.Volumes) == 0 {
		return serviceData{}, nil
	}
	var stack db.Stack
	if err := db.DB.First(&stack, "id = ?", service.StackID).Error; err != nil {
		mode := affinityMode(service.Constraints)
		data := serviceData{required: mode == affinityRequired && len(localVolumes(service)) > 0}
		return data, fmt.Errorf("read stack %s: %w", service.StackID, err)
	}
	return lookupData(stack.Name, service)
}

func nodeUp(node db.Node) bool {
	return node.Status == "active" || node.Status == "ready"
}

func nodeName(node db.Node) string {
	if h := node.Labels["gbnt.node.hostname"]; h != "" {
		return h
	}
	return node.ID
}

func waitingMessage(node db.Node, volumes []string) string {
	return fmt.Sprintf("waiting for node %s (%s), which holds the data of: %s", nodeName(node), node.Status, strings.Join(volumes, ", "))
}

// liveReplicaNodes returns the nodes running a replica. A rollout slot only sees
// its own replicas, so the incoming one can start next to the data.
func liveReplicaNodes(serviceID, slot string) (map[string]bool, error) {
	q := db.DB.Where("service_id = ? AND status IN ?", serviceID, []string{"running", "pending", "pulling", "starting"})
	if slot != "" {
		q = q.Where("slot = ? AND traffic_state NOT IN ?", slot, []string{db.TrafficStandby, db.TrafficDraining})
	} else {
		q = q.Where("traffic_state IN ?", []string{"", db.TrafficServing})
	}
	var tasks []db.Task
	if err := q.Find(&tasks).Error; err != nil {
		return nil, fmt.Errorf("read replicas: %w", err)
	}
	nodes := make(map[string]bool, len(tasks))
	for _, t := range tasks {
		nodes[t.NodeID] = true
	}
	return nodes, nil
}

// Place decides where the next replica of a service goes, given the nodes that
// satisfy its constraints. A non-nil node holds its data. A non-empty wait means
// a required service must not start yet. Otherwise schedule it as usual.
func Place(service *db.Service, slot string, candidates []db.Node) (node *db.Node, wait string) {
	data, err := lookupServiceData(service)
	var live map[string]bool
	if err == nil && len(data.nodes) > 0 {
		live, err = liveReplicaNodes(service.ID, slot)
	}
	if err != nil {
		slog.Warn("storage affinity: cannot locate data", "service", service.Name, "err", err)
		if data.required {
			return nil, "waiting: cannot determine which node holds the data: " + err.Error()
		}
		return nil, ""
	}

	for _, n := range data.nodes {
		if nodeUp(n) && live[n.ID] {
			continue
		}
		reason := waitingMessage(n, data.volumes)
		if nodeUp(n) {
			if i := slices.IndexFunc(candidates, func(c db.Node) bool { return c.ID == n.ID }); i >= 0 {
				return &candidates[i], ""
			}
			reason += " (it does not match the placement constraints)"
		}
		if wait == "" {
			wait = reason
		}
	}
	if wait != "" && !data.required {
		slog.Warn("storage affinity: data node not usable, placing elsewhere with empty volumes", "service", service.Name, "reason", wait)
		wait = ""
	}
	return nil, wait
}

// AwaitsData reports whether the next replica of a required service belongs on
// a data node, so no automatically chosen node may be forced on it.
func AwaitsData(service *db.Service, slot string) bool {
	data, err := lookupServiceData(service)
	var live map[string]bool
	if err == nil && len(data.nodes) > 0 {
		live, err = liveReplicaNodes(service.ID, slot)
	}
	if err != nil {
		slog.Warn("storage affinity: cannot locate data", "service", service.Name, "err", err)
		return data.required
	}
	for _, n := range data.nodes {
		if nodeUp(n) && live[n.ID] {
			continue
		}
		if data.required {
			return true
		}
		if !nodeUp(n) {
			slog.Warn("storage affinity: data node unavailable, the replica may start with empty volumes", "service", service.Name, "node", nodeName(n))
		}
	}
	return false
}

// PlacementTarget filters a target the orchestrator chose on its own (never one
// the user asked for): a required service awaiting its data gets "auto" instead.
func PlacementTarget(service *db.Service, slot, target string) string {
	if AwaitsData(service, slot) {
		return "auto"
	}
	return target
}

// BoundToData reports whether a required service has data on a known node.
func BoundToData(stackName string, service *db.Service) bool {
	data, err := lookupData(stackName, service)
	return data.required && (err != nil || len(data.nodes) > 0)
}

// StackDataNode returns the node an automatically placed stack should prefer
// ("" if none). It fails when a required service cannot reach its data, so the
// caller can stop before tearing anything down.
func StackDataNode(stackName string, services []db.Service, fits func(db.Node, db.Service) bool) (string, error) {
	sorted := slices.Clone(services)
	sort.Slice(sorted, func(a, b int) bool { return sorted[a].Name < sorted[b].Name })

	var required, preferred string
	for _, svc := range sorted {
		data, err := lookupData(stackName, &svc)
		if err != nil {
			if data.required {
				return "", fmt.Errorf("service %q: cannot determine which node holds its data: %w", svc.Name, err)
			}
			slog.Warn("storage affinity: cannot locate data", "service", svc.Name, "err", err)
			continue
		}
		for i, n := range data.nodes {
			usable := nodeUp(n) && fits(n, svc)
			if data.required && !usable {
				return "", fmt.Errorf("service %q requires its data (%s), held by node %s (status %s), which is unavailable or does not match its constraints; choose a target node explicitly to override",
					svc.Name, strings.Join(data.volumes, ", "), nodeName(n), n.Status)
			}
			if i > 0 || !usable {
				continue
			}
			if data.required && required == "" {
				required = n.ID
			} else if preferred == "" {
				preferred = n.ID
			}
		}
	}
	if required != "" {
		return required, nil
	}
	return preferred, nil
}

// RecordPlacements remembers on which nodes the stack's local volumes are in use.
// Rows outlive tasks, services and the stack itself, just like the volumes.
func RecordPlacements(stack db.Stack) {
	var services []db.Service
	if err := db.DB.Where("stack_id = ?", stack.ID).Find(&services).Error; err != nil {
		slog.Warn("storage affinity: cannot list services", "stack", stack.Name, "err", err)
		return
	}
	for _, svc := range services {
		if len(localVolumes(&svc)) == 0 {
			continue
		}
		var tasks []db.Task
		if err := db.DB.Where("service_id = ? AND status = ? AND traffic_state IN ?", svc.ID, "running", []string{"", db.TrafficServing}).Find(&tasks).Error; err != nil {
			slog.Warn("storage affinity: cannot list tasks", "service", svc.Name, "err", err)
			continue
		}
		for _, t := range tasks {
			var node db.Node
			if db.DB.First(&node, "id = ?", t.NodeID).Error != nil || !nodeUp(node) {
				continue
			}
			if err := recordPlacement(stack.Name, svc, node.ID); err != nil {
				slog.Warn("storage affinity: cannot record data placement", "service", svc.Name, "err", err)
			}
		}
	}
}

func recordPlacement(stackName string, service db.Service, nodeID string) error {
	var rows []db.DataPlacement
	if err := db.DB.Where("stack_name = ? AND service_name = ?", stackName, service.Name).Find(&rows).Error; err != nil {
		return err
	}
	now := time.Now()
	for _, row := range rows {
		if row.NodeID != nodeID {
			continue
		}
		newer := 0
		for _, other := range rows {
			if other.LastSeenAt.After(row.LastSeenAt) {
				newer++
			}
		}
		// Refresh at once if the row fell out of the latest ones.
		if newer < max(service.DesiredReplicas, 1) && now.Sub(row.LastSeenAt) < placementRefresh {
			return nil
		}
	}
	return db.DB.Save(&db.DataPlacement{StackName: stackName, ServiceName: service.Name, NodeID: nodeID, LastSeenAt: now}).Error
}
