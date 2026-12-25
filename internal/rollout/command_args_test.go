package rollout

import (
	"slices"
	"testing"

	"github.com/gubernator-org/gubernator/internal/docker"
)

func TestRolloutCommandListReachesArgvUnchanged(t *testing.T) {
	defs, err := parseComposeServicesForRollout("services:\n  app:\n    image: busybox\n    command: [\"sh\", \"-c\", \"echo hi\", \"\"]\n")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"sh", "-c", "echo hi", ""}
	if got := docker.SplitCommand(defs["app"].Command); !slices.Equal(got, want) {
		t.Errorf("argv = %q, want %q", got, want)
	}
}
