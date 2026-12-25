package compose

import (
	"strings"

	"gopkg.in/yaml.v3"
)

// Command handles both scalar string (e.g. "caddy run") and sequence list
// (e.g. ["caddy", "run"]) formats for command in YAML. List items that need it
// are quoted so that they are split back into the same arguments.
type Command string

func (c *Command) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind == yaml.ScalarNode {
		*c = Command(value.Value)
		return nil
	}
	if value.Kind == yaml.SequenceNode {
		var list []string
		if err := value.Decode(&list); err != nil {
			return err
		}
		var parts []string
		for _, item := range list {
			if strings.ContainsAny(item, " \t\n\"'") {
				escaped := strings.ReplaceAll(item, "'", "'\\''")
				parts = append(parts, "'"+escaped+"'")
			} else {
				parts = append(parts, item)
			}
		}
		*c = Command(strings.Join(parts, " "))
		return nil
	}
	return nil
}

// EntrypointCommands returns the quoted command of each service that sets an
// entrypoint. The dashboard and rollout parsers join list commands without
// quoting, which would break the usual `entrypoint: [sh, -c]` once applied.
func EntrypointCommands(raw string) map[string]string {
	var doc struct {
		Services map[string]struct {
			Options `yaml:",inline"`
			Command Command `yaml:"command"`
		} `yaml:"services"`
	}
	out := map[string]string{}
	if err := yaml.Unmarshal([]byte(raw), &doc); err != nil {
		return out
	}
	for name, s := range doc.Services {
		o := s.Container()
		if o != nil && (o.ResetEntrypoint || o.EntrypointLine != "" || len(o.Entrypoint) > 0) && s.Command != "" {
			out[name] = string(s.Command)
		}
	}
	return out
}
