package compose

import (
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/gubernator-org/gubernator/internal/db"
)

// Lenient leaves Value empty when the node cannot be decoded, for parsers that
// accepted such files while they did not read the key.
type Lenient[T any] struct{ Value T }

func (l *Lenient[T]) UnmarshalYAML(value *yaml.Node) error {
	var v T
	if err := value.Decode(&v); err == nil {
		l.Value = v
	}
	return nil
}

// FlexString handles both scalar strings ("1.0", "2G") and numbers (1.0, 2, 512) in YAML.
type FlexString string

func (f *FlexString) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind == yaml.ScalarNode {
		*f = FlexString(value.Value)
	}
	return nil
}

// StringOrSlice handles both scalar string (e.g. "192.168.252.39") and sequence list (e.g. ["192.168.252.39", "8.8.8.8"]) formats in YAML.
type StringOrSlice []string

func (s *StringOrSlice) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind == yaml.ScalarNode {
		if strings.TrimSpace(value.Value) != "" {
			*s = []string{strings.TrimSpace(value.Value)}
		} else {
			*s = []string{}
		}
		return nil
	}
	if value.Kind == yaml.SequenceNode {
		var list []string
		if err := value.Decode(&list); err != nil {
			return err
		}
		var clean []string
		for _, item := range list {
			t := strings.TrimSpace(item)
			if t != "" {
				clean = append(clean, t)
			}
		}
		*s = clean
		return nil
	}
	return nil
}

// Servers returns the entries that can be passed to Docker: those with an
// unsubstituted variable cannot.
func (s StringOrSlice) Servers() []string {
	var out []string
	for _, item := range s {
		if !strings.Contains(item, "$") {
			out = append(out, item)
		}
	}
	return out
}

// HealthcheckTest parses Docker Compose healthcheck.test in either scalar string or list form.
type HealthcheckTest []string

func (h *HealthcheckTest) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind == yaml.ScalarNode {
		t := strings.TrimSpace(value.Value)
		if t != "" {
			*h = []string{"CMD-SHELL", t}
		}
		return nil
	}
	if value.Kind == yaml.SequenceNode {
		var list []string
		if err := value.Decode(&list); err != nil {
			return err
		}
		*h = list
		return nil
	}
	return nil
}

// Healthcheck mirrors standard Docker Compose healthcheck configuration.
type Healthcheck struct {
	Test        HealthcheckTest `yaml:"test"`
	Interval    string          `yaml:"interval"`
	Timeout     string          `yaml:"timeout"`
	StartPeriod string          `yaml:"start_period"`
	Retries     int             `yaml:"retries"`
	Disable     bool            `yaml:"disable"`
}

// Config returns the stored form of the healthcheck, or nil when it sets nothing.
func (hc *Healthcheck) Config() *db.HealthcheckConfig {
	if hc == nil {
		return nil
	}
	if !hc.Disable && len(hc.Test) == 0 && hc.Interval == "" && hc.Timeout == "" && hc.StartPeriod == "" && hc.Retries == 0 {
		return nil
	}
	return &db.HealthcheckConfig{
		Test:        []string(hc.Test),
		Interval:    usable(hc.Interval),
		Timeout:     usable(hc.Timeout),
		StartPeriod: usable(hc.StartPeriod),
		Retries:     hc.Retries,
		Disable:     hc.Disable,
	}
}

// Resources is the deploy.resources block.
type Resources struct {
	Limits       Amounts `yaml:"limits"`
	Reservations Amounts `yaml:"reservations"`
}

// Amounts is one side of deploy.resources.
type Amounts struct {
	Cpus   FlexString `yaml:"cpus"`
	Memory FlexString `yaml:"memory"`
}

// Limits are the resource settings of a service as they are stored.
type Limits struct {
	Cpu, Memory, CpuReservation, MemoryReservation string
}

// Resolve applies the precedence between deploy.resources, the service level
// keys and the gbnt.resources.* service labels.
func (r Resources) Resolve(cpus, memLimit, memReservation FlexString, labels map[string]string) Limits {
	first := func(values ...string) string {
		for _, v := range values {
			if v = usable(v); v != "" {
				return v
			}
		}
		return ""
	}
	return Limits{
		Cpu:               first(string(r.Limits.Cpus), string(cpus), labels["gbnt.resources.cpus"]),
		Memory:            first(string(r.Limits.Memory), string(memLimit), labels["gbnt.resources.memory"]),
		CpuReservation:    first(string(r.Reservations.Cpus)),
		MemoryReservation: first(string(r.Reservations.Memory), string(memReservation)),
	}
}

// usable drops values with an unsubstituted variable, which Docker would reject.
func usable(v string) string {
	if strings.Contains(v, "$") {
		return ""
	}
	return strings.TrimSpace(v)
}
