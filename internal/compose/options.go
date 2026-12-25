// Package compose holds the parts of the Compose format shared by the API,
// dashboard and rollout parsers.
package compose

import (
	"fmt"
	"math"
	"net"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/gubernator-org/gubernator/internal/db"
)

// Options are the service keys that only change how the container is run.
// Fields are raw nodes so that an unexpected value never fails the parse: it is
// left out and reported by Warnings. Embed it with `yaml:",inline"`.
type Options struct {
	Entrypoint      yaml.Node `yaml:"entrypoint"`
	User            yaml.Node `yaml:"user"`
	WorkingDir      yaml.Node `yaml:"working_dir"`
	Hostname        yaml.Node `yaml:"hostname"`
	CapDrop         yaml.Node `yaml:"cap_drop"`
	SecurityOpt     yaml.Node `yaml:"security_opt"`
	ExtraHosts      yaml.Node `yaml:"extra_hosts"`
	Tmpfs           yaml.Node `yaml:"tmpfs"`
	ShmSize         yaml.Node `yaml:"shm_size"`
	Init            yaml.Node `yaml:"init"`
	ReadOnly        yaml.Node `yaml:"read_only"`
	Tty             yaml.Node `yaml:"tty"`
	StdinOpen       yaml.Node `yaml:"stdin_open"`
	StopSignal      yaml.Node `yaml:"stop_signal"`
	StopGracePeriod yaml.Node `yaml:"stop_grace_period"`
	Ulimits         yaml.Node `yaml:"ulimits"`
	Sysctls         yaml.Node `yaml:"sysctls"`
}

// Container returns the normalized options, or nil when none is set.
func (o Options) Container() *db.ContainerOptions {
	c, _ := o.parse()
	return c
}

var (
	userRe     = regexp.MustCompile(`^[^\s:]+(:[^\s:]+)?$`)
	hostRe     = regexp.MustCompile(`^[A-Za-z0-9_]([A-Za-z0-9_-]{0,62})?(\.[A-Za-z0-9_]([A-Za-z0-9_-]{0,62})?)*$`)
	sizeRe     = regexp.MustCompile(`^\d+(\.\d+)? ?([kKmMgGtTpP])?[iI]?[bB]?$`)
	tmpfsOptRe = regexp.MustCompile(`^[A-Za-z0-9=,%_.+-]*$`)
	signalRe   = regexp.MustCompile(`^(SIG)?(HUP|INT|QUIT|ILL|TRAP|ABRT|IOT|BUS|FPE|KILL|USR1|SEGV|USR2|PIPE|ALRM|TERM|STKFLT|CHLD|CONT|STOP|TSTP|TTIN|TTOU|URG|XCPU|XFSZ|VTALRM|PROF|WINCH|IO|POLL|PWR|SYS|RTMIN(\+\d+)?|RTMAX(-\d+)?)$|^([1-9]|[1-5]\d|6[0-4])$`)
)

var capabilities = wordSet(`ALL AUDIT_CONTROL AUDIT_READ AUDIT_WRITE BLOCK_SUSPEND BPF CHECKPOINT_RESTORE CHOWN
	DAC_OVERRIDE DAC_READ_SEARCH FOWNER FSETID IPC_LOCK IPC_OWNER KILL LEASE LINUX_IMMUTABLE MAC_ADMIN MAC_OVERRIDE
	MKNOD NET_ADMIN NET_BIND_SERVICE NET_BROADCAST NET_RAW PERFMON SETFCAP SETGID SETPCAP SETUID SYSLOG SYS_ADMIN
	SYS_BOOT SYS_CHROOT SYS_MODULE SYS_NICE SYS_PACCT SYS_PTRACE SYS_RAWIO SYS_RESOURCE SYS_TIME SYS_TTY_CONFIG WAKE_ALARM`)

var ulimitNames = wordSet(`core cpu data fsize locks memlock msgqueue nice nofile nproc rss rtprio rttime sigpending stack`)

// Sysctls outside the container's namespaces make docker run fail.
var namespacedSysctls = wordSet(`kernel.msgmax kernel.msgmnb kernel.msgmni kernel.sem kernel.shmall kernel.shmmax
	kernel.shmmni kernel.shm_rmid_forced kernel.domainname`)

func wordSet(s string) map[string]bool {
	m := map[string]bool{}
	for _, w := range strings.Fields(s) {
		m[w] = true
	}
	return m
}

// parse normalizes the options. The second result explains, per Compose key,
// what was left out.
func (o Options) parse() (*db.ContainerOptions, map[string]string) {
	out := &db.ContainerOptions{}
	problems := map[string]string{}
	set := false

	// read decodes one key and hands it to apply, which returns a problem or "".
	read := func(key string, node yaml.Node, variables bool, apply func(v any) string) {
		if node.IsZero() {
			return
		}
		var v any
		if err := node.Decode(&v); err != nil {
			problems[key] = "has an invalid value and is ignored"
			return
		}
		if v == nil {
			return
		}
		if !variables && hasDollar(v) {
			problems[key] = "uses a variable, which is not substituted, and is ignored"
			return
		}
		if p := apply(v); p != "" {
			problems[key] = p
		}
	}
	const invalid = "has an invalid value and is ignored"

	text := func(key string, node yaml.Node, dst *string, valid func(string) bool) {
		read(key, node, false, func(v any) string {
			s, ok := scalar(v)
			if !ok || !valid(s) {
				return invalid
			}
			*dst, set = s, true
			return ""
		})
	}
	flag := func(key string, node yaml.Node, dst *bool) {
		read(key, node, false, func(v any) string {
			b, ok := boolean(v)
			if !ok {
				return invalid
			}
			if b {
				*dst, set = true, true
			}
			return ""
		})
	}

	read("entrypoint", o.Entrypoint, true, func(v any) string {
		if s, ok := v.(string); ok {
			if strings.TrimSpace(s) == "" {
				out.ResetEntrypoint = true
			} else {
				out.EntrypointLine = s
			}
			set = true
			return ""
		}
		list, ok := stringList(v)
		if !ok {
			return invalid
		}
		if len(list) == 0 || (len(list) == 1 && list[0] == "") {
			out.ResetEntrypoint = true
		} else {
			out.Entrypoint = list
		}
		set = true
		return ""
	})

	text("user", o.User, &out.User, userRe.MatchString)
	text("working_dir", o.WorkingDir, &out.WorkingDir, func(s string) bool { return strings.HasPrefix(s, "/") })
	text("hostname", o.Hostname, &out.Hostname, hostRe.MatchString)
	text("shm_size", o.ShmSize, &out.ShmSize, sizeRe.MatchString)
	text("stop_signal", o.StopSignal, &out.StopSignal, func(s string) bool { return signalRe.MatchString(strings.ToUpper(s)) })
	flag("init", o.Init, &out.Init)
	flag("read_only", o.ReadOnly, &out.ReadOnly)
	flag("tty", o.Tty, &out.Tty)
	flag("stdin_open", o.StdinOpen, &out.StdinOpen)

	// list applies each entry on its own, so one bad entry does not drop the rest.
	list := func(key string, items []string, dst *[]string, bad string, convert func(string) (string, bool)) string {
		var rejected []string
		for _, item := range items {
			if c, ok := convert(item); ok {
				*dst, set = append(*dst, c), true
			} else {
				rejected = append(rejected, strconv.Quote(item))
			}
		}
		if len(rejected) == 0 {
			return ""
		}
		return bad + ": " + strings.Join(rejected, ", ")
	}

	read("cap_drop", o.CapDrop, false, func(v any) string {
		items, ok := scalarOrList(v)
		if !ok {
			return invalid
		}
		return list("cap_drop", items, &out.CapDrop, "ignores unknown capabilities", func(s string) (string, bool) {
			return s, capabilities[strings.TrimPrefix(strings.ToUpper(s), "CAP_")]
		})
	})

	read("security_opt", o.SecurityOpt, false, func(v any) string {
		items, ok := scalarOrList(v)
		if !ok {
			return invalid
		}
		var rejected []string
		for _, item := range items {
			switch item {
			case "no-new-privileges", "no-new-privileges:true", "no-new-privileges=true":
				out.NoNewPrivileges, set = true, true
			default:
				rejected = append(rejected, strconv.Quote(item))
			}
		}
		if len(rejected) == 0 {
			return ""
		}
		return "only applies no-new-privileges; other values could give the container access to the host and are ignored: " + strings.Join(rejected, ", ")
	})

	read("extra_hosts", o.ExtraHosts, false, func(v any) string {
		var items []string
		if m, ok := v.(map[string]any); ok {
			for _, host := range sortedKeys(m) {
				ips, ok := scalarOrList(m[host])
				if !ok {
					return invalid
				}
				for _, ip := range ips {
					items = append(items, host+"="+ip)
				}
			}
		} else if items, ok = stringList(v); !ok {
			return invalid
		}
		return list("extra_hosts", items, &out.ExtraHosts, "ignores invalid entries", func(s string) (string, bool) {
			sep := ":"
			if strings.Contains(s, "=") {
				sep = "="
			}
			host, ip, _ := strings.Cut(s, sep)
			ip = strings.TrimSuffix(strings.TrimPrefix(ip, "["), "]")
			return host + ":" + ip, hostRe.MatchString(host) && (ip == "host-gateway" || net.ParseIP(ip) != nil)
		})
	})

	read("tmpfs", o.Tmpfs, false, func(v any) string {
		items, ok := scalarOrList(v)
		if !ok {
			return invalid
		}
		return list("tmpfs", items, &out.Tmpfs, "ignores invalid entries", func(s string) (string, bool) {
			path, opts, _ := strings.Cut(s, ":")
			return s, strings.HasPrefix(path, "/") && path != "/" && tmpfsOptRe.MatchString(opts)
		})
	})

	read("stop_grace_period", o.StopGracePeriod, false, func(v any) string {
		s, _ := v.(string)
		d, err := time.ParseDuration(s)
		if err != nil || d < 0 {
			return `has an invalid value (use a duration such as "30s" or "1m30s") and is ignored`
		}
		secs := int(math.Ceil(d.Seconds()))
		out.StopTimeoutSeconds, set = &secs, true
		return ""
	})

	read("ulimits", o.Ulimits, false, func(v any) string {
		m, ok := v.(map[string]any)
		if !ok {
			return invalid
		}
		return list("ulimits", sortedKeys(m), &out.Ulimits, "ignores invalid limits", func(name string) (string, bool) {
			soft, hard := m[name], m[name]
			if pair, ok := m[name].(map[string]any); ok {
				soft, hard = pair["soft"], pair["hard"]
			}
			s, okS := integer(soft)
			h, okH := integer(hard)
			if !ulimitNames[name] || !okS || !okH || (h != -1 && (s > h || s == -1)) {
				return name, false
			}
			return fmt.Sprintf("%s=%d:%d", name, s, h), true
		})
	})

	read("sysctls", o.Sysctls, false, func(v any) string {
		var items []string
		if m, ok := v.(map[string]any); ok {
			for _, k := range sortedKeys(m) {
				val, ok := scalar(m[k])
				if !ok {
					return invalid
				}
				items = append(items, k+"="+val)
			}
		} else if items, ok = stringList(v); !ok {
			return invalid
		}
		return list("sysctls", items, &out.Sysctls, "ignores settings that cannot be set per container", func(s string) (string, bool) {
			k, _, ok := strings.Cut(s, "=")
			return s, ok && (namespacedSysctls[k] || strings.HasPrefix(k, "net.") || strings.HasPrefix(k, "fs.mqueue."))
		})
	})

	if !set {
		return nil, problems
	}
	return out, problems
}

func scalar(v any) (string, bool) {
	switch t := v.(type) {
	case string:
		return t, true
	case int, int64, uint64, float64, bool:
		return fmt.Sprint(t), true
	}
	return "", false
}

func stringList(v any) ([]string, bool) {
	items, ok := v.([]any)
	if !ok {
		return nil, false
	}
	out := make([]string, 0, len(items))
	for _, item := range items {
		s, ok := scalar(item)
		if !ok {
			return nil, false
		}
		out = append(out, s)
	}
	return out, true
}

func scalarOrList(v any) ([]string, bool) {
	if s, ok := scalar(v); ok {
		return []string{s}, true
	}
	return stringList(v)
}

func boolean(v any) (bool, bool) {
	switch t := v.(type) {
	case bool:
		return t, true
	case string:
		switch strings.ToLower(t) {
		case "true", "yes", "on":
			return true, true
		case "false", "no", "off":
			return false, true
		}
	}
	return false, false
}

func integer(v any) (int64, bool) {
	s, ok := scalar(v)
	if !ok {
		return 0, false
	}
	n, err := strconv.ParseInt(s, 10, 64)
	return n, err == nil && n >= -1
}

func hasDollar(v any) bool {
	switch t := v.(type) {
	case string:
		return strings.Contains(t, "$")
	case []any:
		for _, item := range t {
			if hasDollar(item) {
				return true
			}
		}
	case map[string]any:
		for k, item := range t {
			if strings.Contains(k, "$") || hasDollar(item) {
				return true
			}
		}
	}
	return false
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
