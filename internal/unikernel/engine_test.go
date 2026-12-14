package unikernel

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/gubernator-org/gubernator/internal/db"
)

func TestInstanceNaming(t *testing.T) {
	if got := InstanceName("abc-123"); got != "gbnt-uk-abc-123" {
		t.Fatalf("InstanceName mismatch: %q", got)
	}
	if got := InstanceName("gbnt-uk-abc-123"); got != "gbnt-uk-abc-123" {
		t.Fatalf("InstanceName double prefix mismatch: %q", got)
	}
	if !IsUnikernelInstanceName("gbnt-uk-abc-123") {
		t.Error("expected IsUnikernelInstanceName to be true for gbnt-uk-abc-123")
	}
	if IsUnikernelInstanceName("gbnt-abc-123") {
		t.Error("expected IsUnikernelInstanceName to be false for docker container gbnt-abc-123")
	}
}

func TestKraftDriverCapabilitiesAndArgs(t *testing.T) {
	d := NewKraftDriver()
	if d.Name() != "kraft" {
		t.Fatalf("expected driver name kraft, got %q", d.Name())
	}
	if d.SupportsPause() {
		t.Fatal("expected KraftDriver.SupportsPause() == false")
	}

	cfg := InstanceConfig{
		TaskID: "task-1",
		Image:  "unikraft.org/nginx:1.15",
		Ports:  []string{"8080:80"},
		Env:    []string{"ENV=prod"},
		Unikernel: &db.UnikernelConfig{
			Platform:    "qemu",
			Arch:        "arm64",
			VCPUs:       2,
			Memory:      "512M",
			KVM:         "auto",
			RootfsType:  "erofs",
			NetworkMode: "bridge",
			Args:        []string{"/nginx", "-c", "/nginx/conf/nginx.conf"},
		},
	}

	// Without KVM -> should add --disable-acceleration (and never --vcpus or --network bridge:gbnt-uk0)
	argsNoKVM := d.BuildRunArgs(cfg, "gbnt-uk-task-1", NodeCapabilities{
		KVMAvailable: false,
		BridgeName:   "gbnt-uk0",
	})
	joinedNoKVM := strings.Join(argsNoKVM, " ")
	for _, want := range []string{"--name gbnt-uk-task-1", "--plat qemu", "--arch arm64", "--memory 512M", "--disable-acceleration", "--rootfs-type erofs", "-p 8080:80", "-e ENV=prod", "unikraft.org/nginx:1.15", "-- /nginx -c /nginx/conf/nginx.conf"} {
		if !strings.Contains(joinedNoKVM, want) {
			t.Errorf("args without KVM missing %q in %q", want, joinedNoKVM)
		}
	}
	for _, forbidden := range []string{"--no-kvm", "--vcpus", "--network bridge:"} {
		if strings.Contains(joinedNoKVM, forbidden) {
			t.Errorf("forbidden legacy Kraft flag %q found in %q", forbidden, joinedNoKVM)
		}
	}

	// With KVM (on same arch) -> should NOT add --disable-acceleration
	sameArchCfg := cfg
	ukCopy := *cfg.Unikernel
	ukCopy.Arch = normalizeKraftArch(db.DetectArch())
	sameArchCfg.Unikernel = &ukCopy
	argsKVM := d.BuildRunArgs(sameArchCfg, "gbnt-uk-task-1", NodeCapabilities{
		KVMAvailable: true,
		BridgeName:   "gbnt-uk0",
	})
	if strings.Contains(strings.Join(argsKVM, " "), "--disable-acceleration") {
		t.Errorf("unexpected --disable-acceleration when KVM is available on host arch: %v", argsKVM)
	}
}

func TestInstanceMetaAndInspectJSONAndPrune(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("GBNT_UNIKERNEL_DIR", tmp)

	meta := InstanceDetails{
		Name:      "gbnt-uk-test-1",
		TaskID:    "test-1",
		Runtime:   db.RuntimeUnikernel,
		Driver:    "kraft",
		Platform:  "qemu",
		Arch:      "x86_64",
		Status:    "running",
		IPAddress: "10.42.0.5",
		VCPUs:     1,
		Memory:    "256M",
		Image:     "unikraft.org/hello:latest",
		Capabilities: InstanceCapabilities{
			Shell:   false,
			Pause:   false,
			Logs:    true,
			Inspect: true,
		},
	}
	if err := SaveInstanceMeta(meta); err != nil {
		t.Fatalf("SaveInstanceMeta: %v", err)
	}

	raw, err := InspectJSON("gbnt-uk-test-1")
	if err != nil {
		t.Fatalf("InspectJSON: %v", err)
	}
	var decoded InstanceDetails
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("json.Unmarshal: %v", err)
	}
	if decoded.Capabilities.Shell || decoded.Capabilities.Pause || !decoded.Capabilities.Logs || !decoded.Capabilities.Inspect {
		t.Fatalf("unexpected capabilities in InspectJSON: %+v", decoded.Capabilities)
	}

	// Create an orphan instance metadata dir and verify PruneOrphanInstances cleans only the orphan
	orphan := meta
	orphan.Name = "gbnt-uk-orphan-99"
	orphan.TaskID = "orphan-99"
	if err := SaveInstanceMeta(orphan); err != nil {
		t.Fatalf("SaveInstanceMeta orphan: %v", err)
	}

	pruned := PruneOrphanInstances(map[string]bool{"gbnt-uk-test-1": true})
	if pruned != 1 {
		t.Fatalf("expected 1 pruned orphan, got %d", pruned)
	}
	if _, err := LoadInstanceMeta("gbnt-uk-test-1"); err != nil {
		t.Fatalf("expected valid instance to remain, got err: %v", err)
	}
	if _, err := LoadInstanceMeta("gbnt-uk-orphan-99"); err == nil {
		t.Fatal("expected orphan instance metadata to be removed")
	}
}

func TestRemoteCommands(t *testing.T) {
	cfg := InstanceConfig{
		TaskID: "remote-1",
		Image:  "unikraft.org/redis:7.0",
		Ports:  []string{"6379:6379"},
	}
	startCmd := RemoteStartCommand(cfg, "gbnt-uk-remote-1")
	for _, want := range []string{"kraft", "pkg pull", "--runtime-dir", "--disable-acceleration", "gbnt-uk-remote-1"} {
		if !strings.Contains(startCmd, want) {
			t.Fatalf("expected %q in RemoteStartCommand: %s", want, startCmd)
		}
	}
	stopCmd := RemoteStopCommand("gbnt-uk-remote-1")
	if !strings.Contains(stopCmd, "stop 'gbnt-uk-remote-1'") || !strings.Contains(stopCmd, "rm 'gbnt-uk-remote-1'") {
		t.Fatalf("unexpected RemoteStopCommand: %s", stopCmd)
	}
	if !strings.Contains(RemoteLogsCommand("gbnt-uk-remote-1", 50), "tail -n 50") {
		t.Fatal("expected RemoteLogsCommand to respect tail count")
	}
}
