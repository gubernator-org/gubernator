package unikernel

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/gubernator-org/gubernator/internal/db"
)

// InstanceNamePrefix is used for all Gubernator-managed Unikernel instances,
// cleanly isolating them from Docker containers ("gbnt-*").
const InstanceNamePrefix = "gbnt-uk-"

// InstanceConfig holds all runtime parameters required to boot a unikernel instance.
type InstanceConfig struct {
	TaskID      string              `json:"task_id"`
	Image       string              `json:"image"`
	Ports       []string            `json:"ports,omitempty"`
	Env         []string            `json:"env,omitempty"`
	Volumes     []string            `json:"volumes,omitempty"`
	DNS         []string            `json:"dns,omitempty"`
	DnsSearch   []string            `json:"dns_search,omitempty"`
	Command     string              `json:"command,omitempty"`
	CpuLimit    string              `json:"cpu_limit,omitempty"`
	MemoryLimit string              `json:"memory_limit,omitempty"`
	ServiceName string              `json:"service_name,omitempty"`
	StackName   string              `json:"stack_name,omitempty"`
	Unikernel   *db.UnikernelConfig `json:"unikernel,omitempty"`
}

// InstanceCapabilities describes which operational actions are allowed on a unikernel.
type InstanceCapabilities struct {
	Shell   bool `json:"shell"`
	Pause   bool `json:"pause"`
	Logs    bool `json:"logs"`
	Inspect bool `json:"inspect"`
}

// InstanceDetails describes the persisted and live state of a unikernel instance.
type InstanceDetails struct {
	Name         string               `json:"name"`
	TaskID       string               `json:"task_id"`
	Runtime      string               `json:"runtime"`
	Driver       string               `json:"driver"`
	Platform     string               `json:"platform"`
	Arch         string               `json:"arch"`
	Status       string               `json:"status"`
	IPAddress    string               `json:"ip_address"`
	PID          int                  `json:"pid,omitempty"`
	VCPUs        int                  `json:"vcpus"`
	Memory       string               `json:"memory"`
	KVM          bool                 `json:"kvm"`
	Image        string               `json:"image"`
	Ports        []string             `json:"ports,omitempty"`
	RootfsType   string               `json:"rootfs_type,omitempty"`
	NetworkMode  string               `json:"network_mode,omitempty"`
	StartedAt    time.Time            `json:"started_at"`
	Error        string               `json:"error,omitempty"`
	Capabilities InstanceCapabilities `json:"capabilities"`
}

// Driver defines the runtime contract for a Unikernel execution backend (e.g., KraftKit).
type Driver interface {
	Name() string
	SupportsPause() bool
	PullImage(image string) error
	StartInstance(cfg InstanceConfig) (name string, ip string, err error)
	StopInstance(name string) error
	RestartInstance(name string) error
	RemoveInstance(name string) error
	InspectStatus(name string) (string, error)
	InspectJSON(name string) ([]byte, error)
	GetLogs(name string, tail int) (string, error)
	ListManagedInstances() ([]string, error)
}

var (
	driverMu     sync.RWMutex
	activeDriver Driver = NewKraftDriver()
)

// ActiveDriver returns the currently configured unikernel runtime driver.
func ActiveDriver() Driver {
	driverMu.RLock()
	defer driverMu.RUnlock()
	return activeDriver
}

// SetActiveDriver overrides the active unikernel driver (primarily for testing or custom drivers).
func SetActiveDriver(d Driver) {
	if d == nil {
		return
	}
	driverMu.Lock()
	defer driverMu.Unlock()
	activeDriver = d
}

// InstanceName returns the canonical unikernel instance name for a given task ID.
func InstanceName(taskID string) string {
	if strings.HasPrefix(taskID, InstanceNamePrefix) {
		return taskID
	}
	return InstanceNamePrefix + taskID
}

// IsUnikernelInstanceName reports whether name uses the Gubernator unikernel prefix.
func IsUnikernelInstanceName(name string) bool {
	return strings.HasPrefix(name, InstanceNamePrefix)
}

// StateDir returns the local directory where Gubernator stores per-unikernel metadata and serial logs.
func StateDir() string {
	if env := strings.TrimSpace(os.Getenv("GBNT_UNIKERNEL_DIR")); env != "" {
		_ = os.MkdirAll(env, 0755)
		return env
	}
	sysDir := "/var/lib/gubernator/unikernels"
	if err := os.MkdirAll(sysDir, 0755); err == nil {
		return sysDir
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		userDir := filepath.Join(home, ".gbnt", "unikernels")
		if err := os.MkdirAll(userDir, 0755); err == nil {
			return userDir
		}
	}
	tmpDir := filepath.Join(os.TempDir(), "gbnt-unikernels")
	_ = os.MkdirAll(tmpDir, 0755)
	return tmpDir
}

func instanceDir(name string) string {
	return filepath.Join(StateDir(), filepath.Base(name))
}

func SaveInstanceMeta(details InstanceDetails) error {
	dir := instanceDir(details.Name)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(details, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, "meta.json"), data, 0644)
}

func LoadInstanceMeta(name string) (*InstanceDetails, error) {
	path := filepath.Join(instanceDir(name), "meta.json")
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var details InstanceDetails
	if err := json.Unmarshal(data, &details); err != nil {
		return nil, err
	}
	return &details, nil
}

func RemoveInstanceMeta(name string) error {
	return os.RemoveAll(instanceDir(name))
}

// Package-level wrappers delegating to ActiveDriver().

func PullImage(image string) error {
	return ActiveDriver().PullImage(image)
}

func StartInstance(cfg InstanceConfig) (string, string, error) {
	return ActiveDriver().StartInstance(cfg)
}

func StopInstance(name string) error {
	return ActiveDriver().StopInstance(name)
}

func RestartInstance(name string) error {
	return ActiveDriver().RestartInstance(name)
}

func RemoveInstance(name string) error {
	return ActiveDriver().RemoveInstance(name)
}

func InspectStatus(name string) (string, error) {
	return ActiveDriver().InspectStatus(name)
}

func InspectJSON(name string) ([]byte, error) {
	return ActiveDriver().InspectJSON(name)
}

func GetLogs(name string, tail int) (string, error) {
	return ActiveDriver().GetLogs(name, tail)
}

func ListManagedInstances() ([]string, error) {
	return ActiveDriver().ListManagedInstances()
}

// PruneOrphanInstances stops and removes any managed gbnt-uk-* unikernel instances
// that are not present in validNames.
func PruneOrphanInstances(validNames map[string]bool) int {
	instances, err := ListManagedInstances()
	if err != nil {
		return 0
	}
	pruned := 0
	for _, name := range instances {
		if !IsUnikernelInstanceName(name) {
			continue
		}
		if !validNames[name] {
			if err := RemoveInstance(name); err == nil {
				pruned++
			}
		}
	}
	return pruned
}

// ExecuteLocalAction runs a lifecycle action ("start", "stop", "restart", "rm") on a local unikernel instance.
func ExecuteLocalAction(instanceName, action string) error {
	switch strings.ToLower(strings.TrimSpace(action)) {
	case "stop":
		return StopInstance(instanceName)
	case "start":
		if meta, err := LoadInstanceMeta(instanceName); err == nil {
			// Try starting/restarting via driver first; if not present in VMM, re-launch from meta
			if err := RestartInstance(instanceName); err == nil {
				return nil
			}
			cfg := InstanceConfig{
				TaskID:      meta.TaskID,
				Image:       meta.Image,
				Ports:       meta.Ports,
				MemoryLimit: meta.Memory,
				Unikernel: &db.UnikernelConfig{
					Driver:      meta.Driver,
					Platform:    meta.Platform,
					Arch:        meta.Arch,
					VCPUs:       meta.VCPUs,
					Memory:      meta.Memory,
					RootfsType:  meta.RootfsType,
					NetworkMode: meta.NetworkMode,
				},
			}
			_, _, err := StartInstance(cfg)
			return err
		}
		return fmt.Errorf("unikernel instance %s metadata not found", instanceName)
	case "restart":
		return RestartInstance(instanceName)
	case "rm", "rm -f", "remove", "delete":
		return RemoveInstance(instanceName)
	case "pause", "unpause":
		if !ActiveDriver().SupportsPause() {
			return fmt.Errorf("action %q is not supported by unikernel driver %s", action, ActiveDriver().Name())
		}
		return fmt.Errorf("action %q not implemented", action)
	default:
		return fmt.Errorf("unknown unikernel action: %s", action)
	}
}
