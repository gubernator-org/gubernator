package gitsync

import (
	"testing"

	"github.com/gubernator-org/gubernator/internal/db"
)

func TestGlusterVolumeCountsAsSharedStorageRoot(t *testing.T) {
	if err := db.Init("file:gluster-shared-root?mode=memory&cache=shared"); err != nil {
		t.Fatalf("db.Init: %v", err)
	}
	if isSharedStorageRoot() {
		t.Fatal("no shared storage configured yet")
	}
	if err := db.DB.Create(&db.ManagedGlusterVolume{Name: "gv0", MountPoint: defaultStorageRoot}).Error; err != nil {
		t.Fatalf("seed: %v", err)
	}
	if !isSharedStorageRoot() {
		t.Error("GlusterFS volume mounted on the storage root is not recognised as shared")
	}
}
