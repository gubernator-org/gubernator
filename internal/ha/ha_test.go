package ha

import (
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/hashicorp/raft"
	"gorm.io/gorm"

	"github.com/gubernator-org/gubernator/internal/db"
	"github.com/gubernator-org/gubernator/internal/secrets"
)

func setupHATestDB(t *testing.T, nodeCount int) {
	t.Helper()
	database, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if sqlDB, err := database.DB(); err == nil {
		sqlDB.SetMaxOpenConns(1)
	}
	if err := database.AutoMigrate(&db.ClusterConfig{}, &db.Node{}, &db.PraetorianSecret{}); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	database.Create(&db.ClusterConfig{
		ID:            "global",
		JoinToken:     "join-tok",
		APIToken:      "api-tok",
		ClusterDomain: "gbnt.local",
	})
	for i := 0; i < nodeCount; i++ {
		role := "worker"
		if i == 0 {
			role = "manager"
		}
		database.Create(&db.Node{
			ID:     "node-" + string(rune('1'+i)),
			IP:     "127.0.0.1",
			Role:   role,
			Status: "active",
		})
	}
	db.DB = database
}

func TestSenateBootstrapApplyAndSnapshot(t *testing.T) {
	t.Cleanup(func() { _ = StopSenate() })
	setupHATestDB(t, 3)

	cfg := Config{
		NodeID:        "mgr-1",
		BindAddr:      "127.0.0.1:0",
		AdvertiseAddr: "127.0.0.1:0",
		DataDir:       t.TempDir(),
		Bootstrap:     true,
	}
	if err := StartSenate(cfg); err != nil {
		t.Fatalf("StartSenate failed: %v", err)
	}
	if err := ReplicateCommand("upsert", "stack/demo", map[string]string{"name": "demo"}); err != nil {
		t.Fatalf("ReplicateCommand failed: %v", err)
	}
	if err := TriggerSnapshot(); err != nil {
		t.Fatalf("TriggerSnapshot failed: %v", err)
	}

	st := Status()
	if !st.Running || st.Role != "Leader" {
		t.Fatalf("expected running Leader, got running=%v role=%s", st.Running, st.Role)
	}
	if !st.QuorumHealthy || !st.HARecommended {
		t.Errorf("expected healthy quorum and 3-host recommendation met, got %+v", st)
	}
	if st.AppliedCount < 1 {
		t.Errorf("expected at least 1 applied command, got %d", st.AppliedCount)
	}
}

func freeLoopbackAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen ephemeral port: %v", err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

func TestSenateTwoNodeClusterAndFailover(t *testing.T) {
	addr1 := freeLoopbackAddr(t)
	addr2 := freeLoopbackAddr(t)

	n1, err := openSenate(Config{
		NodeID:        "mgr-a",
		BindAddr:      addr1,
		AdvertiseAddr: addr1,
		DataDir:       t.TempDir(),
		Bootstrap:     true,
	})
	if err != nil {
		t.Fatalf("openSenate n1: %v", err)
	}
	defer func() { _ = n1.close() }()

	n2, err := openSenate(Config{
		NodeID:        "mgr-b",
		BindAddr:      addr2,
		AdvertiseAddr: addr2,
		DataDir:       t.TempDir(),
		Bootstrap:     false,
	})
	if err != nil {
		t.Fatalf("openSenate n2: %v", err)
	}
	defer func() { _ = n2.close() }()

	if err := n1.raft.AddVoter(raft.ServerID("mgr-b"), n2.transport.LocalAddr(), 0, 10*time.Second).Error(); err != nil {
		t.Fatalf("AddVoter failed: %v", err)
	}

	cfgFut := n1.raft.GetConfiguration()
	if cfgFut.Error() != nil || len(cfgFut.Configuration().Servers) != 2 {
		t.Fatalf("expected 2 voters in configuration, got %d (err=%v)", len(cfgFut.Configuration().Servers), cfgFut.Error())
	}

	// Verify controlled leadership transfer to mgr-b (wait briefly for n2 to replicate log)
	time.Sleep(300 * time.Millisecond)
	if err := n1.raft.LeadershipTransfer().Error(); err != nil {
		t.Fatalf("LeadershipTransfer failed: %v", err)
	}
}

func TestHAToggleRequiresTwoHosts(t *testing.T) {
	t.Cleanup(func() { _ = StopSenate() })
	setupHATestDB(t, 1)

	_, code, err := secrets.ToggleClusterModule("ha", true)
	if err == nil || code != http.StatusBadRequest {
		t.Fatalf("expected HTTP 400 with 1 host, got code=%d err=%v", code, err)
	}

	// Add a second host and enable using ephemeral loopback port
	t.Setenv("GBNT_RAFT_BIND", "127.0.0.1:0")
	t.Setenv("GBNT_RAFT_ADVERTISE", "127.0.0.1:0")
	t.Setenv("GBNT_DATA_DIR", t.TempDir())
	db.DB.Create(&db.Node{ID: "node-2", IP: "127.0.0.1", Role: "worker", Status: "active"})

	state, code, err := secrets.ToggleClusterModule("ha", true)
	if err != nil || code != http.StatusOK {
		t.Fatalf("expected HTTP 200 with 2 hosts, got code=%d err=%v", code, err)
	}
	if !state.HAEnabled || !state.HARunning || state.HARole != "Leader" {
		t.Fatalf("expected HA enabled and running as Leader, got %+v", state)
	}
	if ClusterHAHeartbeatInfo() == nil {
		t.Errorf("expected heartbeat HA info when running")
	}

	offState, _, err := secrets.ToggleClusterModule("ha", false)
	if err != nil || offState.HAEnabled || offState.HARunning {
		t.Fatalf("expected HA disabled and stopped, got %+v (err=%v)", offState, err)
	}
}
