package storage

import (
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/gubernator-org/gubernator/internal/db"
)

func initAffinityDB(t *testing.T) {
	t.Helper()
	if err := db.Init(fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())); err != nil {
		t.Fatalf("db.Init: %v", err)
	}
}

func create(t *testing.T, records ...any) {
	t.Helper()
	for _, r := range records {
		if err := db.DB.Create(r).Error; err != nil {
			t.Fatalf("seed %T: %v", r, err)
		}
	}
}

func TestLocalVolumes(t *testing.T) {
	initAffinityDB(t)
	create(t,
		&db.StorageMount{ID: "nfs", Name: "nfs", Device: "x:/y", MountPoint: "/mnt/nfs", FSType: "nfs4", Status: "mounted", TargetNode: "all"},
		&db.ManagedGlusterVolume{Name: "gv", MountPoint: "/mnt/gluster"},
	)
	tests := []struct {
		spec  string
		local bool
	}{
		{"pgdata:/var/lib/postgresql/data", true},
		{"/srv/db:/data", true},
		{"./data:/data", true},
		{"pgdata:/data:rw,z", true},
		{"/development/x:/data", true},
		{"/srv/db:/data:ro", false},
		{"pgdata:/data:z,ro", false},
		{"/data", false},
		{":/data", false},
		{"/var/run/docker.sock:/var/run/docker.sock", false},
		{"/etc:/host/etc", false},
		{"/dev/shm:/dev/shm", false},
		{"/tmp/x:/x", false},
		{"/usr/lib/x:/x", false},
		{"/mnt/nfs:/data", false},
		{"/mnt/nfs/app:/data", false},
		{"/mnt/nfs-local:/data", true},
		{"/mnt/gluster/app:/data", false},
		{"/srv/site:/www", false},
		{"/srv/site/sub:/www2", false},
		{"/srv/other:/www3", false},
	}
	for _, tt := range tests {
		svc := &db.Service{Volumes: []string{tt.spec}, Constraints: []string{"gbnt.git.path=/srv/site", "gbnt.git.2.path==/srv/other"}}
		if got := len(localVolumes(svc)) == 1; got != tt.local {
			t.Errorf("%q: local=%v, want %v", tt.spec, got, tt.local)
		}
	}
}

func TestSharedMountDetection(t *testing.T) {
	initAffinityDB(t)
	for i, m := range []db.StorageMount{
		{MountPoint: "/a", FSType: "cifs", Status: "mounted", TargetNode: "all"},
		{MountPoint: "/b", FSType: "fuse.s3fs", Status: "mounted"},
		{MountPoint: "/c", FSType: "ext4", Status: "mounted", TargetNode: "all"},
		{MountPoint: "/d", FSType: "nfs", Status: "unmounted", TargetNode: "all"},
		{MountPoint: "/e", FSType: "nfs", Status: "mounted", TargetNode: "node-1"},
	} {
		m.ID, m.Name, m.Device = fmt.Sprint(i), "m", "dev"
		create(t, &m)
	}
	for path, want := range map[string]bool{"/a": true, "/a/x": true, "/ab": false, "/b": true, "/c": false, "/d": false, "/e": false} {
		if got := IsSharedPath(path); got != want {
			t.Errorf("IsSharedPath(%q)=%v, want %v", path, got, want)
		}
	}
}

func TestAffinityMode(t *testing.T) {
	for constraint, want := range map[string]string{
		"node.role == worker":               affinityPreferred,
		"gbnt.storage.affinity=preferred":   affinityPreferred,
		"gbnt.storage.affinity=required":    affinityRequired,
		"gbnt.storage.affinity == Required": affinityRequired,
		"gbnt.storage.affinity=none":        affinityNone,
		`"gbnt.storage.affinity" == "none"`: affinityNone,
		"gbnt.storage.affinity=requried":    affinityRequired,
	} {
		if got := affinityMode([]string{constraint}); got != want {
			t.Errorf("affinityMode(%q)=%q, want %q", constraint, got, want)
		}
	}
}

func placements(t *testing.T) map[string]time.Time {
	t.Helper()
	var rows []db.DataPlacement
	if err := db.DB.Find(&rows).Error; err != nil {
		t.Fatalf("placements: %v", err)
	}
	seen := map[string]time.Time{}
	for _, r := range rows {
		seen[r.ServiceName+"@"+r.NodeID] = r.LastSeenAt
	}
	return seen
}

func TestRecordPlacements(t *testing.T) {
	initAffinityDB(t)
	stack := db.Stack{ID: "s", Name: "shop"}
	create(t, &stack,
		&db.Node{ID: "n1", IP: "10.1.0.1", Status: "active"},
		&db.Node{ID: "n2", IP: "10.1.0.2", Status: "ready"},
		&db.Node{ID: "n3", IP: "10.1.0.3", Status: "down"},
		&db.Service{ID: "db", StackID: "s", Name: "db", Image: "postgres", DesiredReplicas: 2, Volumes: []string{"pgdata:/data"}},
		&db.Service{ID: "web", StackID: "s", Name: "web", Image: "nginx", DesiredReplicas: 1},
		&db.Task{ID: "t1", ServiceID: "db", NodeID: "n1", Status: "running"},
		&db.Task{ID: "t2", ServiceID: "db", NodeID: "n2", Status: "running", TrafficState: db.TrafficServing},
		&db.Task{ID: "t3", ServiceID: "db", NodeID: "n3", Status: "running"},
		&db.Task{ID: "t4", ServiceID: "db", NodeID: "n1", Status: "pending"},
		&db.Task{ID: "t5", ServiceID: "web", NodeID: "n1", Status: "running"},
	)

	RecordPlacements(stack)
	first := placements(t)
	if len(first) != 2 || first["db@n1"].IsZero() || first["db@n2"].IsZero() {
		t.Fatalf("placements = %v, want db on n1 and n2", first)
	}

	age := func(node string, by time.Duration) {
		db.DB.Model(&db.DataPlacement{}).Where("node_id = ?", node).Update("last_seen_at", time.Now().Add(-by))
	}
	age("n1", 30*time.Second)
	age("n2", 2*time.Minute)
	RecordPlacements(stack)
	after := placements(t)
	if time.Since(after["db@n1"]) < 25*time.Second {
		t.Errorf("fresh row was rewritten")
	}
	if time.Since(after["db@n2"]) > 10*time.Second {
		t.Errorf("old row was not refreshed")
	}
}

func TestRecordPlacementRefreshesAtOnceAfterMovingBack(t *testing.T) {
	initAffinityDB(t)
	svc := db.Service{Name: "db", DesiredReplicas: 1}
	for _, node := range []string{"n1", "n2", "n1"} {
		if err := recordPlacement("shop", svc, node); err != nil {
			t.Fatal(err)
		}
		time.Sleep(20 * time.Millisecond) // distinct timestamps on coarse clocks
	}
	got := placements(t)
	if !got["db@n1"].After(got["db@n2"]) {
		t.Errorf("n1 must be the latest again: %v", got)
	}
}

func TestPlaceHoldsRequiredServiceWhenStackIsUnreadable(t *testing.T) {
	initAffinityDB(t)
	svc := &db.Service{ID: "db", StackID: "missing", Name: "db", Volumes: []string{"pgdata:/data"}, Constraints: []string{"gbnt.storage.affinity=required"}}
	node, wait := Place(svc, "", []db.Node{{ID: "n1"}})
	if node != nil || wait == "" {
		t.Errorf("Place = %v, %q; want a hold", node, wait)
	}
	if !slices.Contains(localVolumes(svc), "pgdata") {
		t.Errorf("pgdata not classified as local")
	}
}
