package db

import (
	"reflect"
	"testing"
)

func TestServiceOptionsRoundTrip(t *testing.T) {
	if err := Init("file:options-roundtrip?mode=memory&cache=shared"); err != nil {
		t.Fatal(err)
	}
	grace := 0
	want := &ContainerOptions{User: "1000", CapDrop: []string{"ALL"}, Init: true, StopTimeoutSeconds: &grace, ResetEntrypoint: true}
	if err := DB.Create(&Service{ID: "with", StackID: "s", Name: "a", Image: "i", Options: want}).Error; err != nil {
		t.Fatal(err)
	}
	if err := DB.Create(&Service{ID: "without", StackID: "s", Name: "b", Image: "i"}).Error; err != nil {
		t.Fatal(err)
	}
	var with, without Service
	DB.First(&with, "id = ?", "with")
	DB.First(&without, "id = ?", "without")
	if !reflect.DeepEqual(with.Options, want) {
		t.Fatalf("options = %+v", with.Options)
	}
	if without.Options != nil {
		t.Fatalf("service without options got %+v", without.Options)
	}
	with.Options = nil
	DB.Save(&with)
	var cleared Service
	DB.First(&cleared, "id = ?", "with")
	if cleared.Options != nil {
		t.Fatalf("options not cleared: %+v", cleared.Options)
	}
}
