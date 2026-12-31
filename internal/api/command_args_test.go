package api

import (
	"slices"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/gubernator-org/gubernator/internal/docker"
)

func TestComposeCommandListReachesArgvUnchanged(t *testing.T) {
	var svc ComposeService
	if err := yaml.Unmarshal([]byte(`command: ["redis-server", "--save", "", '\d+', "café", "a&b"]`), &svc); err != nil {
		t.Fatal(err)
	}
	want := []string{"redis-server", "--save", "", `\d+`, "café", "a&b"}
	if got := docker.SplitCommand(string(svc.Command)); !slices.Equal(got, want) {
		t.Errorf("argv = %q, want %q", got, want)
	}
}
