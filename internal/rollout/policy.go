package rollout

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

const (
	StrategyAuto      = "auto"
	StrategyBlueGreen = "blue-green"
	StrategyRolling   = "rolling"
	StrategyRecreate  = "recreate"
)

// DeployPolicy captures resolved gbnt.deploy.* settings for a stack or service.
type DeployPolicy struct {
	Strategy       string        `json:"strategy"` // "blue-green", "rolling", "recreate"
	RequestedStrat string        `json:"requested_strategy"`
	HealthURI      string        `json:"health_uri"`
	HealthTimeout  time.Duration `json:"health_timeout"`
	HealthRetries  int           `json:"health_retries"`
	HealthInterval time.Duration `json:"health_interval"`
	DrainGrace     time.Duration `json:"drain_grace"`
	KeepStandby    bool          `json:"keep_standby"`
	AutoPromote    bool          `json:"auto_promote"`
	BatchSize      int           `json:"batch_size"`
	MaxSurge       int           `json:"max_surge"`
	Delay          time.Duration `json:"delay"`
	FailureAction  string        `json:"failure_action"` // "rollback" or "pause"
	HasIngress     bool          `json:"has_ingress"`
	IngressHosts   []string      `json:"ingress_hosts"`
	HasStaticPorts bool          `json:"has_static_ports"`
	Warning        string        `json:"warning,omitempty"`
}

// DefaultDeployPolicy returns the Gubernator zero-downtime defaults:
// KeepStandby=false (new containers run alongside old until healthy and Caddy switches, then old containers are removed).
func DefaultDeployPolicy() DeployPolicy {
	return DeployPolicy{
		Strategy:       StrategyAuto,
		RequestedStrat: StrategyAuto,
		HealthTimeout:  30 * time.Second,
		HealthRetries:  5,
		HealthInterval: 2 * time.Second,
		DrainGrace:     5 * time.Second,
		KeepStandby:    false,
		AutoPromote:    true,
		BatchSize:      1,
		MaxSurge:       1,
		Delay:          5 * time.Second,
		FailureAction:  "rollback",
	}
}

// ParseComposeDeployPolicy extracts deploy policies across all services in a Compose file
// and resolves the effective stack-level strategy.
func ParseComposeDeployPolicy(composeRaw string, explicitStrategy string, multiHost bool) DeployPolicy {
	policy := DefaultDeployPolicy()
	if explicitStrategy != "" {
		policy.RequestedStrat = strings.ToLower(strings.TrimSpace(explicitStrategy))
	}

	var doc struct {
		Services map[string]struct {
			Ports  []string    `yaml:"ports"`
			Labels interface{} `yaml:"labels"`
			Deploy struct {
				Labels interface{} `yaml:"labels"`
			} `yaml:"deploy"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal([]byte(composeRaw), &doc); err != nil {
		policy.Strategy = StrategyRecreate
		return policy
	}

	seenHosts := make(map[string]bool)
	for _, svc := range doc.Services {
		labels := flattenAnyLabels(svc.Labels)
		for k, v := range flattenAnyLabels(svc.Deploy.Labels) {
			labels[k] = v
		}
		applyLabelsToPolicy(&policy, labels, explicitStrategy == "")

		for k, v := range labels {
			lk := strings.ToLower(k)
			if lk == "ingress.host" || lk == "gbnt.ingress.host" || lk == "gbnt.caddy.host" || lk == "node.labels.gbnt.ingress.host" {
				if v != "" && !seenHosts[v] {
					seenHosts[v] = true
					policy.HasIngress = true
					policy.IngressHosts = append(policy.IngressHosts, v)
				}
			}
			if (lk == "gbnt.caddy.health_uri" || lk == "ingress.health_uri") && policy.HealthURI == "" && v != "" {
				policy.HealthURI = v
			}
		}

		for _, p := range svc.Ports {
			if hasStaticHostBinding(p) {
				policy.HasStaticPorts = true
			}
		}
	}

	// Resolve effective strategy
	switch policy.RequestedStrat {
	case StrategyBlueGreen, "blue_green", "bluegreen":
		if policy.HasStaticPorts && !multiHost {
			policy.Strategy = StrategyRecreate
			policy.Warning = "Static host ports bound on single node prevent simultaneous Blue/Green slots; falling back to recreate. Remove host port mapping and route via ingress.host + gbnt.caddy.port for Zero-Downtime."
		} else {
			policy.Strategy = StrategyBlueGreen
		}
	case StrategyRolling, "rolling-update", "rolling_update":
		if policy.HasStaticPorts && !multiHost {
			policy.Strategy = StrategyRecreate
			policy.Warning = "Static host ports bound on single node prevent rolling surge containers; falling back to recreate."
		} else {
			policy.Strategy = StrategyRolling
		}
	case StrategyRecreate:
		policy.Strategy = StrategyRecreate
	default: // "auto"
		if policy.HasIngress && (!policy.HasStaticPorts || multiHost) {
			policy.Strategy = StrategyBlueGreen
		} else {
			policy.Strategy = StrategyRecreate
			if policy.HasIngress && policy.HasStaticPorts && !multiHost {
				policy.Warning = "Stack uses ingress.host with static host port(s) on single node; using recreate. Remove host port bindings for automatic Blue-Green."
			}
		}
	}

	return policy
}

func applyLabelsToPolicy(p *DeployPolicy, labels map[string]string, allowStrategyOverride bool) {
	for rawK, rawV := range labels {
		k := strings.ToLower(strings.TrimSpace(rawK))
		v := strings.TrimSpace(rawV)
		if !strings.HasPrefix(k, "gbnt.deploy.") {
			continue
		}
		field := strings.TrimPrefix(k, "gbnt.deploy.")
		switch field {
		case "strategy":
			if allowStrategyOverride && v != "" {
				p.RequestedStrat = strings.ToLower(v)
			}
		case "health_uri":
			p.HealthURI = v
		case "health_timeout":
			if d, err := time.ParseDuration(v); err == nil && d > 0 {
				p.HealthTimeout = d
			}
		case "health_retries":
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				p.HealthRetries = n
			}
		case "health_interval":
			if d, err := time.ParseDuration(v); err == nil && d > 0 {
				p.HealthInterval = d
			}
		case "drain_grace":
			if d, err := time.ParseDuration(v); err == nil && d >= 0 {
				p.DrainGrace = d
			}
		case "keep_standby":
			p.KeepStandby = parseBool(v, p.KeepStandby)
		case "auto_promote":
			p.AutoPromote = parseBool(v, p.AutoPromote)
		case "batch_size":
			if n, err := strconv.Atoi(v); err == nil && n > 0 {
				p.BatchSize = n
			}
		case "max_surge":
			if n, err := strconv.Atoi(v); err == nil && n >= 0 {
				p.MaxSurge = n
			}
		case "delay":
			if d, err := time.ParseDuration(v); err == nil && d >= 0 {
				p.Delay = d
			}
		case "failure_action":
			lv := strings.ToLower(v)
			if lv == "rollback" || lv == "pause" {
				p.FailureAction = lv
			}
		}
	}
}

func parseBool(v string, fallback bool) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "true", "1", "yes", "on":
		return true
	case "false", "0", "no", "off":
		return false
	default:
		return fallback
	}
}

func hasStaticHostBinding(portSpec string) bool {
	s := strings.TrimSpace(portSpec)
	if idx := strings.Index(s, "/"); idx != -1 {
		s = s[:idx]
	}
	parts := strings.Split(s, ":")
	return len(parts) >= 2 && strings.TrimSpace(parts[len(parts)-2]) != ""
}

func flattenAnyLabels(raw interface{}) map[string]string {
	out := make(map[string]string)
	switch t := raw.(type) {
	case map[string]interface{}:
		for k, v := range t {
			out[strings.TrimSpace(k)] = strings.TrimSpace(fmt.Sprintf("%v", v))
		}
	case []interface{}:
		for _, item := range t {
			s := fmt.Sprintf("%v", item)
			if parts := strings.SplitN(s, "=", 2); len(parts) == 2 {
				out[strings.TrimSpace(parts[0])] = strings.Trim(strings.TrimSpace(parts[1]), "\"'")
			}
		}
	}
	return out
}

// ParseLabelsFromSlice parses ["k=v", "k==v"] into a map.
func ParseLabelsFromSlice(constraints []string) map[string]string {
	m := make(map[string]string)
	for _, c := range constraints {
		c = strings.TrimSpace(c)
		if parts := strings.SplitN(c, "==", 2); len(parts) == 2 {
			m[strings.TrimSpace(parts[0])] = strings.Trim(strings.TrimSpace(parts[1]), "\"'")
		} else if parts := strings.SplitN(c, "=", 2); len(parts) == 2 {
			m[strings.TrimSpace(parts[0])] = strings.Trim(strings.TrimSpace(parts[1]), "\"'")
		}
	}
	return m
}
