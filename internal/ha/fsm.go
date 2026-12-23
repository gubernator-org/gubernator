package ha

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/hashicorp/raft"

	"github.com/gubernator-org/gubernator/internal/db"
)

// Command represents a replicated state mutation committed through The Senate Raft log.
type Command struct {
	Op        string          `json:"op"`
	Key       string          `json:"key"`
	Payload   json.RawMessage `json:"payload,omitempty"`
	Timestamp time.Time       `json:"timestamp"`
}

// RaftFSM implements raft.FSM backed by Gubernator's local SQLite state.
type RaftFSM struct {
	mu           sync.RWMutex
	dbPath       string
	lastIndex    uint64
	lastTerm     uint64
	appliedCount uint64
	lastCommand  string
	kv           map[string]json.RawMessage
}

// NewRaftFSM creates a new RaftFSM associated with an optional SQLite file path.
func NewRaftFSM(dbPath string) *RaftFSM {
	return &RaftFSM{
		dbPath: dbPath,
		kv:     make(map[string]json.RawMessage),
	}
}

// LastApplied returns the highest applied Raft index, term, and total applied command count.
func (f *RaftFSM) LastApplied() (index, term, count uint64) {
	f.mu.RLock()
	defer f.mu.RUnlock()
	return f.lastIndex, f.lastTerm, f.appliedCount
}

// Apply executes a committed Raft log entry against local FSM state.
func (f *RaftFSM) Apply(l *raft.Log) interface{} {
	var cmd Command
	if err := json.Unmarshal(l.Data, &cmd); err != nil {
		return fmt.Errorf("ha fsm: unmarshal command: %w", err)
	}

	f.mu.Lock()
	defer f.mu.Unlock()
	f.lastIndex = l.Index
	f.lastTerm = l.Term
	f.appliedCount++
	f.lastCommand = cmd.Op

	if cmd.Op == "delete" {
		delete(f.kv, cmd.Key)
	} else if cmd.Key != "" {
		f.kv[cmd.Key] = append(json.RawMessage(nil), cmd.Payload...)
	}
	return nil
}

type fsmSnapshotState struct {
	LastIndex    uint64                     `json:"last_index"`
	LastTerm     uint64                     `json:"last_term"`
	AppliedCount uint64                     `json:"applied_count"`
	KV           map[string]json.RawMessage `json:"kv"`
	CapturedAt   time.Time                  `json:"captured_at"`
}

type sqliteFSMSnapshot struct {
	fileData []byte
	metaData []byte
}

func (s *sqliteFSMSnapshot) Persist(sink raft.SnapshotSink) error {
	payload := s.metaData
	if len(s.fileData) > 0 {
		payload = s.fileData
	}
	if _, err := sink.Write(payload); err != nil {
		_ = sink.Cancel()
		return err
	}
	return sink.Close()
}

func (s *sqliteFSMSnapshot) Release() {}

// Snapshot captures a consistent SQLite snapshot (via VACUUM INTO when file-backed)
// or a JSON FSM state snapshot when running against an in-memory database.
func (f *RaftFSM) Snapshot() (raft.FSMSnapshot, error) {
	f.mu.RLock()
	state := fsmSnapshotState{
		LastIndex:    f.lastIndex,
		LastTerm:     f.lastTerm,
		AppliedCount: f.appliedCount,
		KV:           make(map[string]json.RawMessage, len(f.kv)),
		CapturedAt:   time.Now().UTC(),
	}
	for k, v := range f.kv {
		state.KV[k] = append(json.RawMessage(nil), v...)
	}
	dbPath := f.dbPath
	f.mu.RUnlock()

	metaBytes, err := json.Marshal(state)
	if err != nil {
		return nil, err
	}

	snap := &sqliteFSMSnapshot{metaData: metaBytes}

	if dbPath != "" && dbPath != ":memory:" && db.DB != nil {
		tmpDir, err := os.MkdirTemp("", "gbnt-raft-snap-*")
		if err == nil {
			defer func() { _ = os.RemoveAll(tmpDir) }()
			tmpFile := filepath.Join(tmpDir, "snapshot.db")
			if execErr := db.DB.Exec(fmt.Sprintf("VACUUM INTO '%s'", tmpFile)).Error; execErr == nil {
				if raw, readErr := os.ReadFile(tmpFile); readErr == nil && len(raw) > 0 {
					snap.fileData = raw
				}
			}
		}
	}

	return snap, nil
}

// Restore restores FSM state from a Raft snapshot stream.
func (f *RaftFSM) Restore(rc io.ReadCloser) error {
	defer func() { _ = rc.Close() }()
	data, err := io.ReadAll(rc)
	if err != nil {
		return err
	}
	if len(data) == 0 {
		return nil
	}

	var state fsmSnapshotState
	if err := json.Unmarshal(data, &state); err == nil && state.KV != nil {
		f.mu.Lock()
		f.lastIndex = state.LastIndex
		f.lastTerm = state.LastTerm
		f.appliedCount = state.AppliedCount
		f.kv = state.KV
		f.mu.Unlock()
		return nil
	}

	// Raw SQLite snapshot payload (file-backed cluster restore)
	if f.dbPath != "" && f.dbPath != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(f.dbPath), 0755); err == nil {
			_ = os.WriteFile(f.dbPath+".raft-restore", data, 0600)
		}
	}
	return nil
}
