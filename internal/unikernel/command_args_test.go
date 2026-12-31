package unikernel

import (
	"slices"
	"strings"
	"testing"
)

func TestUnikernelCommandKeepsQuotedArguments(t *testing.T) {
	const command = `nginx -g 'daemon off;'`
	want := []string{"nginx", "-g", "daemon off;"}

	if got := parseUnikernelConfig(nil, "", "", command).Args; !slices.Equal(got, want) {
		t.Errorf("parsed args = %q, want %q", got, want)
	}

	remote := RemoteStartCommand(InstanceConfig{TaskID: "t1", Image: "nginx", Command: command}, "gbnt-uk-t1")
	if !strings.Contains(remote, " -- 'nginx' '-g' 'daemon off;'") {
		t.Errorf("remote start command does not carry the arguments: %s", remote)
	}
}
