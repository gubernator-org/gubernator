package compose

import (
	"fmt"
	"log/slog"
	"regexp"
	"slices"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/gubernator-org/gubernator/internal/db"
)

// Service keys the parsers apply. The keys of Options are reported by parse.
var appliedKeys = wordSet(`image runtime x-gbnt-runtime x-runtime ports environment volumes dns dns_search command
	labels healthcheck cpus mem_limit mem_reservation deploy expose restart security_opt
	entrypoint user working_dir hostname cap_drop extra_hosts tmpfs shm_size init read_only tty stdin_open
	stop_signal stop_grace_period ulimits sysctls`)

// Compose keys that exist but are not applied.
var unsupportedKeys = wordSet(`annotations attach blkio_config build cap_add cgroup cgroup_parent configs
	container_name cpu_count cpu_percent cpu_period cpu_quota cpu_rt_period cpu_rt_runtime cpu_shares cpuset
	credential_spec depends_on develop device_cgroup_rules devices dns_opt domainname env_file environment_map extends
	external_links gpus group_add ipc isolation label_file links logging mac_address mem_swappiness memswap_limit
	models network_mode networks oom_kill_disable oom_score_adj pid pids_limit platform post_start pre_stop privileged
	profiles provider pull_policy scale secrets storage_opt use_api_socket userns_mode uts volume_driver volumes_from`)

const hostAccess = "is not applied, because it would give the container access to the host"

var keyNotes = func() map[string]string {
	notes := map[string]string{
		"env_file":       "is not supported: the file is not on the manager; use environment",
		"build":          "is not supported: the build context is not on the manager; use a prebuilt image",
		"networks":       "is ignored: every service joins gbnt-net and is reachable by its service name",
		"container_name": "is ignored: every service joins gbnt-net and is reachable by its service name",
		"depends_on":     "is not supported and is ignored: services start in any order",
	}
	for _, k := range strings.Fields("privileged cap_add devices pid ipc network_mode userns_mode cgroup_parent group_add") {
		notes[k] = hostAccess
	}
	return notes
}()

// A ${...} reference that is neither escaped ($${) nor a Gubernator secret.
var variableRe = regexp.MustCompile(`(^|[^$])(\$\$)*\$\{[^}]*\}`)
var secretRe = regexp.MustCompile(`\$\{secret:[^}]*\}`)

// Warnings returns one line for each part of the compose file that has no
// effect. unikernels names the services that will run as unikernels.
func Warnings(raw string, unikernels ...string) []string {
	var doc map[string]any
	if err := yaml.Unmarshal([]byte(raw), &doc); err != nil {
		return nil
	}
	var parsed struct {
		Services map[string]struct {
			Options `yaml:",inline"`
			Runtime runtimeKeys `yaml:",inline"`
		} `yaml:"services"`
	}
	// The deploy already parsed the file; a failure here only loses option details.
	_ = yaml.Unmarshal([]byte(raw), &parsed)

	var out []string
	for _, key := range sortedKeys(doc) {
		switch {
		case key == "services", key == "version", key == "name", strings.HasPrefix(key, "x-"):
		case key == "volumes":
			out = append(out, volumeWarnings(doc[key])...)
		case key == "networks", key == "secrets", key == "configs", key == "include":
			out = append(out, fmt.Sprintf("top-level %q is not supported and is ignored", key))
		default:
			out = append(out, fmt.Sprintf("top-level %q is not a known Compose key", key))
		}
	}

	services, _ := doc["services"].(map[string]any)
	for _, name := range sortedKeys(services) {
		def, _ := services[name].(map[string]any)
		add := func(key, note string) {
			out = append(out, fmt.Sprintf("service %q: %q %s", name, key, note))
		}
		_, problems := parsed.Services[name].Options.parse()
		unikernel := slices.Contains(unikernels, name)
		for key, value := range def {
			switch {
			case strings.HasPrefix(key, "x-"):
			case unikernel && optionKey(key):
				add(key, "is not supported for unikernel services and is ignored")
			case problems[key] != "":
				add(key, problems[key])
			case key == "restart":
				if s, _ := value.(string); value != nil && s != "always" && s != "unless-stopped" {
					add(key, "is treated as unless-stopped: the watchdog keeps every replica running")
				}
			case key == "runtime":
				if s, _ := value.(string); !knownRuntime(s) {
					add(key, "selects no supported runtime and is ignored")
				}
			case appliedKeys[key]:
			case keyNotes[key] != "":
				add(key, keyNotes[key])
			case unsupportedKeys[key]:
				add(key, "is not supported and is ignored")
			default:
				add(key, "is not a known Compose key")
			}
		}
		for key, note := range runtimeProblems(parsed.Services[name].Runtime) {
			add(key, note)
		}
		for _, key := range []string{"image", "ports", "volumes", "environment"} {
			if usesVariable(def[key]) {
				add(key, "uses ${...} variables, which are not substituted")
			}
		}
		for _, key := range ignoredDeployKeys(def["deploy"]) {
			add(key, "is not supported and is ignored")
		}
		if hc, ok := def["healthcheck"].(map[string]any); ok {
			for key := range hc {
				if !slices.Contains([]string{"test", "interval", "timeout", "start_period", "retries", "disable"}, key) && !strings.HasPrefix(key, "x-") {
					add("healthcheck."+key, "is not supported and is ignored")
				}
			}
		}
	}
	sort.Strings(out)
	return out
}

// StackWarnings is Warnings for a stored stack, aware of its unikernel services.
func StackWarnings(stack *db.Stack) []string {
	var names []string
	var services []db.Service
	if err := db.DB.Where("stack_id = ? AND runtime = ?", stack.ID, db.RuntimeUnikernel).Find(&services).Error; err != nil {
		slog.Warn("could not list unikernel services for compose warnings", "stack", stack.Name, "err", err)
	}
	for _, s := range services {
		names = append(names, s.Name)
	}
	return Warnings(stack.RawComposeFile, names...)
}

// LogWarnings writes the warnings of a deploy to the manager log.
func LogWarnings(stack string, warnings []string) {
	for _, w := range warnings {
		slog.Warn("compose file setting has no effect", "stack", stack, "warning", w)
	}
}

func optionKey(key string) bool {
	return slices.Contains(strings.Fields("entrypoint user working_dir hostname cap_drop security_opt extra_hosts tmpfs shm_size init read_only tty stdin_open stop_signal stop_grace_period ulimits sysctls"), key)
}

func knownRuntime(s string) bool {
	return slices.Contains(strings.Fields("docker runc container containers unikernel unikernels unikraft kraft qemu firecracker fc urunc io.containerd.urunc.v2 hybrid mixed"),
		strings.ToLower(strings.TrimSpace(s))) || strings.TrimSpace(s) == ""
}

func usesVariable(v any) bool {
	switch t := v.(type) {
	case string:
		return variableRe.MatchString(secretRe.ReplaceAllString(t, ""))
	case []any:
		return slices.ContainsFunc(t, usesVariable)
	case map[string]any:
		for _, item := range t {
			if usesVariable(item) {
				return true
			}
		}
	}
	return false
}

// ignoredDeployKeys lists the deploy settings no parser reads.
func ignoredDeployKeys(deploy any) []string {
	var out []string
	var walk func(prefix string, v any, known map[string]any)
	walk = func(prefix string, v any, known map[string]any) {
		m, ok := v.(map[string]any)
		if !ok {
			return
		}
		for key, value := range m {
			sub, read := known[key]
			switch {
			case strings.HasPrefix(key, "x-"):
			case prefix == "deploy." && key == "mode" && value == "replicated":
			case !read:
				out = append(out, prefix+key)
			case sub != nil:
				walk(prefix+key+".", value, sub.(map[string]any))
			}
		}
	}
	amounts := map[string]any{"cpus": nil, "memory": nil}
	walk("deploy.", deploy, map[string]any{
		"replicas":  nil,
		"labels":    nil,
		"placement": map[string]any{"constraints": nil, "preferences": nil},
		"resources": map[string]any{"limits": amounts, "reservations": amounts},
	})
	return out
}

func volumeWarnings(v any) []string {
	volumes, _ := v.(map[string]any)
	var out []string
	for _, name := range sortedKeys(volumes) {
		def, _ := volumes[name].(map[string]any)
		driver, _ := def["driver"].(string)
		switch {
		case def["driver_opts"] != nil || (driver != "" && driver != "local"):
			out = append(out, fmt.Sprintf("volume %q: its driver settings are ignored and a local volume is created", name))
		case def["name"] != nil && def["name"] != name:
			out = append(out, fmt.Sprintf("volume %q: \"name\" is ignored and the volume is called %q", name, name))
		}
	}
	return out
}

// runtimeKeys are the applied keys whose values can still be unusable.
type runtimeKeys struct {
	DNS            yaml.Node `yaml:"dns"`
	DnsSearch      yaml.Node `yaml:"dns_search"`
	Cpus           yaml.Node `yaml:"cpus"`
	MemLimit       yaml.Node `yaml:"mem_limit"`
	MemReservation yaml.Node `yaml:"mem_reservation"`
	Healthcheck    yaml.Node `yaml:"healthcheck"`
	Deploy         struct {
		Resources yaml.Node `yaml:"resources"`
	} `yaml:"deploy"`
}

func runtimeProblems(k runtimeKeys) map[string]string {
	out := map[string]string{}
	check := func(key string, node yaml.Node, dst any) {
		if node.IsZero() {
			return
		}
		var v any
		if node.Decode(dst) != nil || node.Decode(&v) != nil {
			out[key] = "has an invalid value and is ignored"
			return
		}
		// StringOrSlice takes a map as empty without an error.
		if _, isMap := v.(map[string]any); isMap && strings.HasPrefix(key, "dns") {
			out[key] = "has an invalid value and is ignored"
			return
		}
		// A healthcheck test runs in the container's shell, which expands it.
		if m, ok := v.(map[string]any); ok && key == "healthcheck" {
			delete(m, "test")
		}
		if hasDollar(v) {
			out[key] = "uses a variable, which is not substituted, and is ignored"
		}
	}
	check("dns", k.DNS, &StringOrSlice{})
	check("dns_search", k.DnsSearch, &StringOrSlice{})
	check("cpus", k.Cpus, new(FlexString))
	check("mem_limit", k.MemLimit, new(FlexString))
	check("mem_reservation", k.MemReservation, new(FlexString))
	check("healthcheck", k.Healthcheck, &Healthcheck{})
	check("deploy.resources", k.Deploy.Resources, &Resources{})
	return out
}
