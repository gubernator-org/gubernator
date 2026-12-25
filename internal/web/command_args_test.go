package web

import (
	"slices"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/gubernator-org/gubernator/internal/docker"
)

func TestWebComposeCommandListReachesArgvUnchanged(t *testing.T) {
	var svc composeService
	if err := yaml.Unmarshal([]byte(`command: ["sh", "-c", "echo hi", "", '\d+', "café"]`), &svc); err != nil {
		t.Fatal(err)
	}
	want := []string{"sh", "-c", "echo hi", "", `\d+`, "café"}
	if got := docker.SplitCommand(string(svc.Command)); !slices.Equal(got, want) {
		t.Errorf("argv = %q, want %q", got, want)
	}
}
