package ha

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/hashicorp/raft"
	raftboltdb "github.com/hashicorp/raft-boltdb/v2"

	"github.com/gubernator-org/gubernator/internal/db"
	"github.com/gubernator-org/gubernator/internal/secrets"
)

const (
	// DefaultRaftPort is the TCP port used by The Senate Raft RPC transport.
	DefaultRaftPort = "4003"
)

// Config configures an embedded HashiCorp Raft node (The Senate).
type Config struct {
	NodeID        string
	BindAddr      string
	AdvertiseAddr string
	DataDir       string
	DBPath        string
	Bootstrap     bool
}

// PeerInfo describes a voting or non-voting member of The Senate.
type PeerInfo struct {
	ID       string `json:"id"`
	Address  string `json:"address"`
	Suffrage string `json:"suffrage"`
	IsLeader bool   `json:"is_leader"`
}

// HAStatus represents the live runtime and quorum status of The Senate.
type HAStatus struct {
	Enabled       bool       `json:"enabled"`
	Running       bool       `json:"running"`
	NodeID        string     `json:"node_id"`
	Role          string     `json:"role"` // "Leader", "Follower", "Candidate", "Stopped"
	LeaderID      string     `json:"leader_id"`
	LeaderAddr    string     `json:"leader_addr"`
	BindAddr      string     `json:"bind_addr"`
	AdvertiseAddr string     `json:"advertise_addr"`
	Term          uint64     `json:"term"`
	CommitIndex   uint64     `json:"commit_index"`
	AppliedIndex  uint64     `json:"applied_index"`
	AppliedCount  uint64     `json:"applied_count"`
	Peers         []PeerInfo `json:"peers"`
	ActiveHosts   int64      `json:"active_hosts"`
	HAEligible    bool       `json:"ha_eligible"`
	HARecommended bool       `json:"ha_recommended"`
	QuorumHealthy bool       `json:"quorum_healthy"`
	Warning       string     `json:"warning,omitempty"`
}

// HeartbeatHAInfo is returned in /v1/node/heartbeat so workers track Raft leadership.
type HeartbeatHAInfo struct {
	Enabled    bool     `json:"enabled"`
	Leader     string   `json:"leader"`
	LeaderAddr string   `json:"leader_addr"`
	Peers      []string `json:"peers"`
}

type senateNode struct {
	raft      *raft.Raft
	fsm       *RaftFSM
	logStore  *raftboltdb.BoltStore
	transport *raft.NetworkTransport
	cfg       Config
}

var (
	senateMu sync.Mutex
	active   *senateNode
)

func init() {
	secrets.OnHAToggledHook = func(enabled bool) error {
		if enabled {
			return StartDefaultSenate()
		}
		return StopSenate()
	}
	secrets.GetHARuntimeStateHook = func() (bool, string) {
		senateMu.Lock()
		n := active
		senateMu.Unlock()
		if n == nil || n.raft == nil {
			return false, "Stopped"
		}
		return true, n.raft.State().String()
	}
}

func resolveDefaultConfig() Config {
	nodeID := "node-local-manager"
	managerIP := "127.0.0.1"
	if db.DB != nil {
		var mgr db.Node
		if err := db.DB.Where("role = ?", "manager").First(&mgr).Error; err == nil {
			if mgr.ID != "" {
				nodeID = mgr.ID
			}
			if mgr.IP != "" && mgr.IP != "127.0.0.1" {
				managerIP = mgr.IP
			}
		}
	}

	bindAddr := strings.TrimSpace(os.Getenv("GBNT_RAFT_BIND"))
	if bindAddr == "" {
		bindAddr = "0.0.0.0:" + DefaultRaftPort
	}
	advAddr := strings.TrimSpace(os.Getenv("GBNT_RAFT_ADVERTISE"))
	if advAddr == "" {
		advAddr = managerIP + ":" + DefaultRaftPort
	}

	dataBase := strings.TrimSpace(os.Getenv("GBNT_DATA_DIR"))
	if dataBase == "" {
		if _, err := os.Stat("/data"); err == nil {
			dataBase = "/data"
		} else if home, hErr := os.UserHomeDir(); hErr == nil {
			dataBase = filepath.Join(home, ".gbnt")
		} else {
			dataBase = "."
		}
	}
	dbFile := filepath.Join(dataBase, "gubernator.db")
	if _, err := os.Stat(dbFile); err != nil {
		dbFile = ""
	}

	return Config{
		NodeID:        nodeID,
		BindAddr:      bindAddr,
		AdvertiseAddr: advAddr,
		DataDir:       filepath.Join(dataBase, "raft"),
		DBPath:        dbFile,
		Bootstrap:     true,
	}
}

// StartDefaultSenate starts the embedded Raft node using environment and Manager node defaults.
func StartDefaultSenate() error {
	return StartSenate(resolveDefaultConfig())
}

func openSenate(cfg Config) (*senateNode, error) {
	if err := os.MkdirAll(cfg.DataDir, 0750); err != nil {
		return nil, fmt.Errorf("create raft data dir: %w", err)
	}

	rCfg := raft.DefaultConfig()
	rCfg.LocalID = raft.ServerID(cfg.NodeID)
	rCfg.HeartbeatTimeout = 1000 * time.Millisecond
	rCfg.ElectionTimeout = 1500 * time.Millisecond
	rCfg.LeaderLeaseTimeout = 500 * time.Millisecond
	rCfg.SnapshotInterval = 24 * time.Hour
	rCfg.SnapshotThreshold = 10000
	rCfg.LogLevel = "WARN"

	advAddr, err := net.ResolveTCPAddr("tcp", cfg.AdvertiseAddr)
	if err != nil {
		// Fall back to loopback resolution if advertise host is non-resolvable locally
		advAddr, err = net.ResolveTCPAddr("tcp", "127.0.0.1:"+DefaultRaftPort)
		if err != nil {
			return nil, fmt.Errorf("resolve raft advertise addr: %w", err)
		}
	}

	transport, err := raft.NewTCPTransport(cfg.BindAddr, advAddr, 3, 10*time.Second, os.Stderr)
	if err != nil {
		return nil, fmt.Errorf("create raft tcp transport on %s: %w", cfg.BindAddr, err)
	}

	// Ensure advertise address uses the actual bound port when ephemeral port :0 is used
	if actualAddr := string(transport.LocalAddr()); strings.HasSuffix(cfg.AdvertiseAddr, ":0") && actualAddr != "" {
		cfg.AdvertiseAddr = actualAddr
	}

	boltPath := filepath.Join(cfg.DataDir, "raft.db")
	store, err := raftboltdb.NewBoltStore(boltPath)
	if err != nil {
		_ = transport.Close()
		return nil, fmt.Errorf("open raft bolt store: %w", err)
	}

	snaps, err := raft.NewFileSnapshotStore(cfg.DataDir, 3, os.Stderr)
	if err != nil {
		_ = store.Close()
		_ = transport.Close()
		return nil, fmt.Errorf("open raft snapshot store: %w", err)
	}

	fsm := NewRaftFSM(cfg.DBPath)
	r, err := raft.NewRaft(rCfg, fsm, store, store, snaps, transport)
	if err != nil {
		_ = store.Close()
		_ = transport.Close()
		return nil, fmt.Errorf("start raft engine: %w", err)
	}

	hasState, err := raft.HasExistingState(store, store, snaps)
	if err == nil && !hasState && cfg.Bootstrap {
		bootstrapCfg := raft.Configuration{
			Servers: []raft.Server{
				{
					ID:      rCfg.LocalID,
					Address: transport.LocalAddr(),
				},
			},
		}
		if f := r.BootstrapCluster(bootstrapCfg); f.Error() != nil && f.Error() != raft.ErrCantBootstrap {
			slog.Warn("the senate: bootstrap returned error", "err", f.Error())
		}
		// Wait briefly for initial single-node election
		deadline := time.Now().Add(5 * time.Second)
		for time.Now().Before(deadline) {
			if r.State() == raft.Leader {
				break
			}
			time.Sleep(50 * time.Millisecond)
		}
	}

	return &senateNode{
		raft:      r,
		fsm:       fsm,
		logStore:  store,
		transport: transport,
		cfg:       cfg,
	}, nil
}

func (n *senateNode) close() error {
	if n == nil {
		return nil
	}
	var shutdownErr error
	if n.raft != nil {
		shutdownErr = n.raft.Shutdown().Error()
	}
	if n.logStore != nil {
		_ = n.logStore.Close()
	}
	if n.transport != nil {
		_ = n.transport.Close()
	}
	return shutdownErr
}

// StartSenate initializes and starts the global singleton Senate Raft node (idempotent).
func StartSenate(cfg Config) error {
	senateMu.Lock()
	defer senateMu.Unlock()
	if active != nil && active.raft != nil {
		return nil
	}
	n, err := openSenate(cfg)
	if err != nil {
		return err
	}
	active = n
	slog.Info("the senate: embedded Raft started", "node_id", cfg.NodeID, "bind", cfg.BindAddr, "advertise", n.cfg.AdvertiseAddr, "role", n.raft.State().String())
	return nil
}

// StopSenate cleanly shuts down the global embedded Raft node.
func StopSenate() error {
	senateMu.Lock()
	n := active
	active = nil
	senateMu.Unlock()
	if n == nil {
		return nil
	}
	err := n.close()
	slog.Info("the senate: embedded Raft stopped")
	return err
}

func countActiveHosts() int64 {
	if db.DB == nil {
		return 0
	}
	var count int64
	_ = db.DB.Model(&db.Node{}).Where("status != ?", "left").Count(&count).Error
	return count
}

// Status returns the live quorum and replication status of The Senate.
func Status() HAStatus {
	hosts := countActiveHosts()
	st := HAStatus{
		Enabled:       db.IsModuleHAEnabled(),
		Role:          "Stopped",
		Peers:         []PeerInfo{},
		ActiveHosts:   hosts,
		HAEligible:    hosts >= 2,
		HARecommended: hosts >= 3,
	}
	if hosts < 2 {
		st.Warning = fmt.Sprintf("Minimum 2 hosts required for High Availability (currently %d). 3 hosts recommended for Raft quorum.", hosts)
	} else if hosts == 2 {
		st.Warning = "Minimum 2 hosts met. Add a 3rd Manager host for optimal odd-numbered Raft quorum tolerance."
	}

	senateMu.Lock()
	n := active
	senateMu.Unlock()
	if n == nil || n.raft == nil {
		return st
	}

	st.Running = true
	st.NodeID = n.cfg.NodeID
	st.BindAddr = n.cfg.BindAddr
	st.AdvertiseAddr = n.cfg.AdvertiseAddr
	st.Role = n.raft.State().String()
	leaderAddr, leaderID := n.raft.LeaderWithID()
	st.LeaderAddr = string(leaderAddr)
	st.LeaderID = string(leaderID)

	stats := n.raft.Stats()
	if term, err := strconv.ParseUint(stats["term"], 10, 64); err == nil {
		st.Term = term
	}
	if commitIdx, err := strconv.ParseUint(stats["commit_index"], 10, 64); err == nil {
		st.CommitIndex = commitIdx
	}
	if appliedIdx, err := strconv.ParseUint(stats["applied_index"], 10, 64); err == nil {
		st.AppliedIndex = appliedIdx
	}
	if n.fsm != nil {
		_, _, cnt := n.fsm.LastApplied()
		st.AppliedCount = cnt
	}

	if cfgFut := n.raft.GetConfiguration(); cfgFut.Error() == nil {
		for _, srv := range cfgFut.Configuration().Servers {
			st.Peers = append(st.Peers, PeerInfo{
				ID:       string(srv.ID),
				Address:  string(srv.Address),
				Suffrage: srv.Suffrage.String(),
				IsLeader: srv.ID == leaderID && leaderID != "",
			})
		}
	}
	st.QuorumHealthy = st.LeaderID != "" && len(st.Peers) > 0
	return st
}

// ClusterHAHeartbeatInfo returns HA cluster metadata for worker heartbeat responses, or nil if inactive.
func ClusterHAHeartbeatInfo() *HeartbeatHAInfo {
	st := Status()
	if !st.Enabled || !st.Running {
		return nil
	}
	peers := make([]string, 0, len(st.Peers))
	for _, p := range st.Peers {
		peers = append(peers, p.Address)
	}
	return &HeartbeatHAInfo{
		Enabled:    true,
		Leader:     st.LeaderID,
		LeaderAddr: st.LeaderAddr,
		Peers:      peers,
	}
}

// AddVoter adds a peer Manager node as a Raft Voter in The Senate.
func AddVoter(nodeID, raftAddr string) error {
	senateMu.Lock()
	n := active
	senateMu.Unlock()
	if n == nil || n.raft == nil {
		return fmt.Errorf("the senate Raft engine is not running")
	}
	return n.raft.AddVoter(raft.ServerID(nodeID), raft.ServerAddress(raftAddr), 0, 10*time.Second).Error()
}

// RemoveServer removes a server from the Raft configuration.
func RemoveServer(nodeID string) error {
	senateMu.Lock()
	n := active
	senateMu.Unlock()
	if n == nil || n.raft == nil {
		return fmt.Errorf("the senate Raft engine is not running")
	}
	return n.raft.RemoveServer(raft.ServerID(nodeID), 0, 10*time.Second).Error()
}

// PromoteNodeToVoter promotes a cluster node to Manager role and registers it as a Raft voter.
func PromoteNodeToVoter(nodeID string) error {
	if db.DB == nil {
		return fmt.Errorf("database is not initialized")
	}
	var node db.Node
	if err := db.DB.First(&node, "id = ?", nodeID).Error; err != nil {
		return fmt.Errorf("node %q not found", nodeID)
	}
	if err := db.DB.Model(&node).Update("role", "manager").Error; err != nil {
		return err
	}
	senateMu.Lock()
	running := active != nil && active.raft != nil
	senateMu.Unlock()
	if running && node.IP != "" {
		addr := node.IP
		if !strings.Contains(addr, ":") {
			addr = addr + ":" + DefaultRaftPort
		}
		if err := AddVoter(node.ID, addr); err != nil {
			return fmt.Errorf("node promoted in DB, but failed to add Raft voter %s: %w", addr, err)
		}
	}
	return nil
}

// DemoteNodeFromVoter demotes a Manager node back to Worker role and removes it from Raft quorum.
func DemoteNodeFromVoter(nodeID string) error {
	if db.DB == nil {
		return fmt.Errorf("database is not initialized")
	}
	var mgrCount int64
	_ = db.DB.Model(&db.Node{}).Where("role = ? AND status != ?", "manager", "left").Count(&mgrCount).Error
	if mgrCount <= 1 {
		return fmt.Errorf("cannot demote the last remaining Manager node")
	}
	var node db.Node
	if err := db.DB.First(&node, "id = ?", nodeID).Error; err != nil {
		return fmt.Errorf("node %q not found", nodeID)
	}
	senateMu.Lock()
	running := active != nil && active.raft != nil
	senateMu.Unlock()
	if running {
		if err := RemoveServer(node.ID); err != nil {
			slog.Warn("the senate: remove voter returned error during demote", "node", node.ID, "err", err)
		}
	}
	return db.DB.Model(&node).Update("role", "worker").Error
}

// TriggerFailover initiates a controlled leadership transfer to another voting peer.
func TriggerFailover() error {
	senateMu.Lock()
	n := active
	senateMu.Unlock()
	if n == nil || n.raft == nil {
		return fmt.Errorf("the senate Raft engine is not running")
	}
	return n.raft.LeadershipTransfer().Error()
}

// TriggerSnapshot forces an immediate Raft snapshot (and SQLite VACUUM INTO if file-backed).
func TriggerSnapshot() error {
	senateMu.Lock()
	n := active
	senateMu.Unlock()
	if n == nil || n.raft == nil {
		return fmt.Errorf("the senate Raft engine is not running")
	}
	return n.raft.Snapshot().Error()
}

// RecoverSingle performs emergency single-node quorum recovery on the local Manager.
func RecoverSingle() error {
	cfg := resolveDefaultConfig()
	senateMu.Lock()
	if active != nil {
		_ = active.close()
		active = nil
	}
	senateMu.Unlock()
	if err := os.RemoveAll(cfg.DataDir); err != nil {
		return fmt.Errorf("clear raft state: %w", err)
	}
	cfg.Bootstrap = true
	return StartSenate(cfg)
}

// ReplicateCommand commits a JSON command through The Senate Raft log when running as Leader.
// It is a safe no-op when HA mode is disabled.
func ReplicateCommand(op, key string, payload interface{}) error {
	senateMu.Lock()
	n := active
	senateMu.Unlock()
	if n == nil || n.raft == nil || n.raft.State() != raft.Leader {
		return nil
	}
	var raw json.RawMessage
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		raw = b
	}
	cmdBytes, err := json.Marshal(Command{
		Op:        op,
		Key:       key,
		Payload:   raw,
		Timestamp: time.Now().UTC(),
	})
	if err != nil {
		return err
	}
	return n.raft.Apply(cmdBytes, 5*time.Second).Error()
}
