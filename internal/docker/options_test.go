package docker

import (
	"slices"
	"testing"

	"github.com/gubernator-org/gubernator/internal/db"
)

func TestOptionArgs(t *testing.T) {
	flags, args := OptionArgs(nil, `sh -c 'echo hi'`)
	if flags != nil || !slices.Equal(args, []string{"sh", "-c", "echo hi"}) {
		t.Fatalf("without options: flags %q args %q", flags, args)
	}
	if flags, args = OptionArgs(nil, ""); flags != nil || args != nil {
		t.Fatalf("without options or command: flags %q args %q", flags, args)
	}

	grace := 90
	flags, args = OptionArgs(&db.ContainerOptions{
		Entrypoint: []string{"/bin/sh", "-c"}, User: "1000", WorkingDir: "/srv", Hostname: "h",
		CapDrop: []string{"ALL"}, NoNewPrivileges: true, ExtraHosts: []string{"a:10.0.0.1"}, Tmpfs: []string{"/run"},
		ShmSize: "1g", Init: true, ReadOnly: true, Tty: true, StdinOpen: true, StopSignal: "SIGINT",
		StopTimeoutSeconds: &grace, Ulimits: []string{"nofile=1:2"}, Sysctls: []string{"net.core.somaxconn=1"},
	}, "run")
	want := []string{
		"--entrypoint=/bin/sh", "--user=1000", "--workdir=/srv", "--hostname=h", "--cap-drop=ALL",
		"--security-opt=no-new-privileges", "--add-host=a:10.0.0.1", "--tmpfs=/run", "--shm-size=1g",
		"--init", "--read-only", "--tty", "--interactive", "--stop-signal=SIGINT", "--stop-timeout=90",
		"--ulimit=nofile=1:2", "--sysctl=net.core.somaxconn=1",
	}
	if !slices.Equal(flags, want) || !slices.Equal(args, []string{"-c", "run"}) {
		t.Fatalf("flags %q\nargs %q", flags, args)
	}

	flags, args = OptionArgs(&db.ContainerOptions{EntrypointLine: `python -m "my app"`}, "")
	if !slices.Equal(flags, []string{"--entrypoint=python"}) || !slices.Equal(args, []string{"-m", "my app"}) {
		t.Fatalf("string entrypoint: flags %q args %q", flags, args)
	}
	if flags, _ = OptionArgs(&db.ContainerOptions{ResetEntrypoint: true}, ""); !slices.Equal(flags, []string{"--entrypoint="}) {
		t.Fatalf("reset: %q", flags)
	}

	// A value that looks like a flag stays the value of its own flag.
	flags, _ = OptionArgs(&db.ContainerOptions{User: "--privileged", Entrypoint: []string{"--privileged"}}, "")
	if !slices.Equal(flags, []string{"--entrypoint=--privileged", "--user=--privileged"}) {
		t.Fatalf("flag-like values: %q", flags)
	}
}
