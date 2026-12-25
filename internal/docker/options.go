package docker

import (
	"strconv"

	"github.com/gubernator-org/gubernator/internal/db"
)

// OptionArgs translates the service options into docker run arguments: flags go
// before the image and args after it, ending with the service command. Values
// use the --flag=value form so that none can be read as another flag.
func OptionArgs(o *db.ContainerOptions, command string) (flags, args []string) {
	if o == nil {
		return nil, splitCommand(command)
	}
	add := func(flag string, values ...string) {
		for _, v := range values {
			if v != "" {
				flags = append(flags, flag+"="+v)
			}
		}
	}

	entrypoint := o.Entrypoint
	if o.EntrypointLine != "" {
		entrypoint = splitCommand(o.EntrypointLine)
	}
	switch {
	case o.ResetEntrypoint:
		flags = append(flags, "--entrypoint=")
	case len(entrypoint) > 0:
		flags = append(flags, "--entrypoint="+entrypoint[0])
		args = append(args, entrypoint[1:]...)
	}

	add("--user", o.User)
	add("--workdir", o.WorkingDir)
	add("--hostname", o.Hostname)
	add("--cap-drop", o.CapDrop...)
	if o.NoNewPrivileges {
		add("--security-opt", "no-new-privileges")
	}
	add("--add-host", o.ExtraHosts...)
	add("--tmpfs", o.Tmpfs...)
	add("--shm-size", o.ShmSize)
	for _, b := range []struct {
		on   bool
		flag string
	}{{o.Init, "--init"}, {o.ReadOnly, "--read-only"}, {o.Tty, "--tty"}, {o.StdinOpen, "--interactive"}} {
		if b.on {
			flags = append(flags, b.flag)
		}
	}
	add("--stop-signal", o.StopSignal)
	if o.StopTimeoutSeconds != nil {
		add("--stop-timeout", strconv.Itoa(*o.StopTimeoutSeconds))
	}
	add("--ulimit", o.Ulimits...)
	add("--sysctl", o.Sysctls...)

	return flags, append(args, splitCommand(command)...)
}
