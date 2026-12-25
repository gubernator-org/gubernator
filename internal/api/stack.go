package api

import (
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"gopkg.in/yaml.v3"
	"gorm.io/gorm"

	"github.com/gubernator-org/gubernator/internal/aqueducts"
	composespec "github.com/gubernator-org/gubernator/internal/compose"
	"github.com/gubernator-org/gubernator/internal/db"
	"github.com/gubernator-org/gubernator/internal/examples"
	"github.com/gubernator-org/gubernator/internal/gitsync"
	"github.com/gubernator-org/gubernator/internal/monitor"
	"github.com/gubernator-org/gubernator/internal/rollout"
	"github.com/gubernator-org/gubernator/internal/slo"
	"github.com/gubernator-org/gubernator/internal/storage"
	"github.com/gubernator-org/gubernator/internal/unikernel"
)

func init() {
	examples.DeployStackFn = DeployStackRaw
}

// EnvSlice handles both sequence/list (e.g. ["FOO=bar"]) and map (e.g. FOO: bar) formats for environment variables in YAML.
type EnvSlice []string

func (e *EnvSlice) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind == yaml.SequenceNode {
		var list []string
		if err := value.Decode(&list); err != nil {
			return err
		}
		*e = list
		return nil
	}

	if value.Kind == yaml.MappingNode {
		var m map[string]string
		if err := value.Decode(&m); err != nil {
			return err
		}
		list := make([]string, 0, len(m))
		for k, v := range m {
			list = append(list, fmt.Sprintf("%s=%s", k, v))
		}
		*e = list
		return nil
	}

	return fmt.Errorf("invalid environment format: must be a list or map")
}

// LabelsMap handles both sequence/list (e.g. ["gbnt.slo.enable=true"]) and map (e.g. gbnt.slo.enable: "true") formats for labels in YAML.
type LabelsMap map[string]string

func (l *LabelsMap) UnmarshalYAML(value *yaml.Node) error {
	*l = make(map[string]string)
	if value.Kind == yaml.SequenceNode {
		var list []string
		if err := value.Decode(&list); err != nil {
			return err
		}
		for _, item := range list {
			parts := strings.SplitN(item, "=", 2)
			if len(parts) == 2 {
				(*l)[strings.TrimSpace(parts[0])] = strings.TrimSpace(parts[1])
			} else if len(parts) == 1 {
				(*l)[strings.TrimSpace(parts[0])] = "true"
			}
		}
		return nil
	}

	if value.Kind == yaml.MappingNode {
		var mAny map[string]interface{}
		if err := value.Decode(&mAny); err == nil {
			for k, val := range mAny {
				(*l)[strings.TrimSpace(k)] = fmt.Sprintf("%v", val)
			}
			return nil
		}
		return nil
	}

	return fmt.Errorf("invalid labels format: must be a list or map")
}

// CommandVal handles both scalar string and sequence list formats for command in YAML.
type CommandVal = composespec.Command

// FlexString handles both scalar strings ("1.0", "2G") and numbers (1.0, 2, 512) in YAML.
type FlexString string

func (f *FlexString) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind == yaml.ScalarNode {
		*f = FlexString(value.Value)
		return nil
	}
	return nil
}

type ComposeFile struct {
	Name       string                    `yaml:"name"`           // Top-level name in compose file
	RuntimeExt string                    `yaml:"x-gbnt-runtime"` // Optional Gubernator runtime hint ("docker", "unikernel", "hybrid")
	XRuntime   string                    `yaml:"x-runtime"`      // Alternative Compose extension runtime hint
	Services   map[string]ComposeService `yaml:"services"`
}

// PlacementPreference captures Docker Compose deploy.placement.preferences entries (e.g. spread: node.id).
type PlacementPreference struct {
	Spread string `yaml:"spread"`
}

// PlacementPreferences handles unmarshaling of placement preferences from YAML sequences or mappings.
type PlacementPreferences []PlacementPreference

func (p *PlacementPreferences) UnmarshalYAML(value *yaml.Node) error {
	if value.Kind == yaml.SequenceNode {
		var list []map[string]string
		if err := value.Decode(&list); err == nil {
			var prefs []PlacementPreference
			for _, m := range list {
				if s, ok := m["spread"]; ok {
					prefs = append(prefs, PlacementPreference{Spread: s})
				}
			}
			*p = prefs
			return nil
		}
	} else if value.Kind == yaml.MappingNode {
		var m map[string]string
		if err := value.Decode(&m); err == nil {
			if s, ok := m["spread"]; ok {
				*p = []PlacementPreference{{Spread: s}}
				return nil
			}
		}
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

// ComposeHealthcheck mirrors standard Docker Compose healthcheck configuration.
type ComposeHealthcheck struct {
	Test        HealthcheckTest `yaml:"test"`
	Interval    string          `yaml:"interval"`
	Timeout     string          `yaml:"timeout"`
	StartPeriod string          `yaml:"start_period"`
	Retries     int             `yaml:"retries"`
	Disable     bool            `yaml:"disable"`
}

func convertComposeHealthcheck(hc *ComposeHealthcheck) *db.HealthcheckConfig {
	if hc == nil {
		return nil
	}
	if !hc.Disable && len(hc.Test) == 0 && hc.Interval == "" && hc.Timeout == "" && hc.StartPeriod == "" && hc.Retries == 0 {
		return nil
	}
	return &db.HealthcheckConfig{
		Test:        []string(hc.Test),
		Interval:    strings.TrimSpace(hc.Interval),
		Timeout:     strings.TrimSpace(hc.Timeout),
		StartPeriod: strings.TrimSpace(hc.StartPeriod),
		Retries:     hc.Retries,
		Disable:     hc.Disable,
	}
}

// ComposeService maps a docker-compose service definition, capturing all
// fields needed to run a container or unikernel: image, runtime, replicas, ports, env, volumes, command, placement.
type ComposeService struct {
	composespec.Options `yaml:",inline"`

	Image          string              `yaml:"image"`
	Runtime        string              `yaml:"runtime"`        // Standard Compose runtime field (e.g. "unikernel", "runc", "docker")
	RuntimeExt     string              `yaml:"x-gbnt-runtime"` // Optional Gubernator service runtime extension
	XRuntime       string              `yaml:"x-runtime"`      // Alternative service runtime extension
	Ports          []string            `yaml:"ports"`          // e.g. ["8080:80"]
	Environment    EnvSlice            `yaml:"environment"`    // handles both list and map formats
	EnvMap         map[string]string   `yaml:"environment_map,omitempty"`
	Volumes        []string            `yaml:"volumes"`     // e.g. ["./data:/app/data"]
	DNS            StringOrSlice       `yaml:"dns"`         // e.g. ["192.168.252.39"] or "192.168.252.39"
	DnsSearch      StringOrSlice       `yaml:"dns_search"`  // e.g. ["gbnt.local"]
	Command        CommandVal          `yaml:"command"`     // handles both string and list formats
	Labels         LabelsMap           `yaml:"labels"`      // handles service labels (e.g. gbnt.slo.*, gbnt.unikernel.*)
	Healthcheck    *ComposeHealthcheck `yaml:"healthcheck"` // Standard Compose healthcheck block
	Cpus           FlexString          `yaml:"cpus"`
	MemLimit       FlexString          `yaml:"mem_limit"`
	MemReservation FlexString          `yaml:"mem_reservation"`
	Deploy         struct {
		Replicas  int       `yaml:"replicas"`
		Labels    LabelsMap `yaml:"labels"`
		Placement struct {
			Constraints []string             `yaml:"constraints"`
			Preferences PlacementPreferences `yaml:"preferences"`
		} `yaml:"placement"`
		Resources struct {
			Limits struct {
				Cpus   FlexString `yaml:"cpus"`
				Memory FlexString `yaml:"memory"`
			} `yaml:"limits"`
			Reservations struct {
				Cpus   FlexString `yaml:"cpus"`
				Memory FlexString `yaml:"memory"`
			} `yaml:"reservations"`
		} `yaml:"resources"`
	} `yaml:"deploy"`
}

type StackDeployRequest struct {
	Name           string `json:"name"` // Optional if provided in compose file
	ComposeRaw     string `json:"compose_raw" binding:"required"`
	TargetNode     string `json:"target_node"`
	Runtime        string `json:"runtime"`          // Optional explicit stack runtime ("docker", "unikernel", "hybrid")
	Force          bool   `json:"force"`            // Bypass port conflict verification
	AutoRemapPorts bool   `json:"auto_remap_ports"` // Automatically remap conflicting host ports to suggested free ports
}

// StackDeployHandler Deploy a Stack.
// @Summary Deploy a Stack
// @Description Parse a docker-compose yaml and schedule tasks to nodes
// @Tags stack
// @Accept json
// @Produce json
// @Param request body StackDeployRequest true "Stack Deploy Request"
// @Success 200 {object} map[string]interface{} "stack_id, name and, when settings have no effect, warnings"
// @Failure 400 {object} map[string]string
// @Failure 409 {object} map[string]interface{}
// @Router /v1/stack/deploy [post]
func StackDeployHandler(c *gin.Context) {
	var req StackDeployRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	force := req.Force || c.Query("force") == "true"
	autoRemap := req.AutoRemapPorts || c.Query("auto_remap_ports") == "true"

	stack, conflicts, err := DeployStackWithRuntimeOptions(req.Name, req.ComposeRaw, req.TargetNode, req.Runtime, force, autoRemap)
	if err != nil {
		if len(conflicts) > 0 {
			c.JSON(http.StatusConflict, gin.H{
				"error":     "port_conflict",
				"message":   fmt.Sprintf("Port conflict detected: %d host port(s) already in use by active stacks on target node(s)", len(conflicts)),
				"conflicts": conflicts,
			})
			return
		}
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	resp := gin.H{
		"message":  "Stack deployed successfully",
		"stack_id": stack.ID,
		"name":     stack.Name,
	}
	if len(conflicts) > 0 {
		resp["remapped_conflicts"] = conflicts
	}
	if warnings := composespec.StackWarnings(stack); len(warnings) > 0 {
		resp["warnings"] = warnings
	}
	c.JSON(http.StatusOK, resp)
}

// StackSaveHandler Save Stack Definition (Draft / Without Deploying).
// @Summary Save Stack Definition (Draft / Without Deploying)
// @Description Save or update stack compose definition in database and server files without deploying containers
// @Tags stacks
// @Accept json
// @Produce json
// @Param request body StackDeployRequest true "Stack Save Request"
// @Success 200 {object} map[string]interface{}
// @Router /v1/stack/save [post]
func StackSaveHandler(c *gin.Context) {
	var req StackDeployRequest
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	stack, err := SaveStackRaw(req.Name, req.ComposeRaw, req.TargetNode)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	resp := gin.H{
		"message":  "Stack saved successfully (draft mode, containers not deployed)",
		"stack_id": stack.ID,
		"name":     stack.Name,
		"status":   "saved",
	}
	if warnings := composespec.StackWarnings(stack); len(warnings) > 0 {
		resp["warnings"] = warnings
	}
	c.JSON(http.StatusOK, resp)
}

// SaveStackRaw parses compose YAML, creates or updates the db.Stack and db.Service records,
// saves the .yml file on the server, but DOES NOT schedule or launch containers.
func SaveStackRaw(reqName, composeRawInput, targetNode string) (*db.Stack, error) {
	stackName := strings.TrimSpace(reqName)

	var tempCompose ComposeFile
	if err := yaml.Unmarshal([]byte(composeRawInput), &tempCompose); err == nil {
		extractedName := ""
		for _, srv := range tempCompose.Services {
			for _, constraint := range srv.Deploy.Placement.Constraints {
				var key, val string
				if parts := strings.Split(constraint, "=="); len(parts) == 2 {
					key, val = strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
				} else if parts := strings.SplitN(constraint, "=", 2); len(parts) == 2 {
					key, val = strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
				}
				if key == "stack.name" || key == "gbnt.stack.name" {
					extractedName = val
					break
				}
			}
			if extractedName == "" {
				if n, ok := srv.Labels["stack.name"]; ok {
					extractedName = n
				} else if n, ok := srv.Labels["gbnt.stack.name"]; ok {
					extractedName = n
				}
			}
			if extractedName != "" {
				break
			}
		}
		if extractedName != "" {
			stackName = extractedName
		} else if stackName == "" && tempCompose.Name != "" {
			stackName = tempCompose.Name
		}
	}

	if stackName == "" {
		return nil, fmt.Errorf("stack name must be provided or defined in compose file as 'name: <name>' or 'stack.name == <name>' constraint")
	}

	composeRaw := strings.ReplaceAll(composeRawInput, "{{stack.name}}", stackName)

	var compose ComposeFile
	if err := yaml.Unmarshal([]byte(composeRaw), &compose); err != nil {
		return nil, fmt.Errorf("failed to parse compose YAML: %w", err)
	}

	var stack db.Stack
	isNew := true
	if err := db.DB.Where("name = ?", stackName).First(&stack).Error; err == nil {
		isNew = false
	}

	if isNew {
		stackID := uuid.New().String()
		nodeID := ""
		if targetNode != "" && targetNode != "auto" {
			nodeID = targetNode
		}
		stack = db.Stack{
			ID:             stackID,
			Name:           stackName,
			RawComposeFile: composeRaw,
			NodeID:         nodeID,
			Runtime:        db.RuntimeDocker,
		}
		if err := db.DB.Create(&stack).Error; err != nil {
			return nil, fmt.Errorf("failed to save stack: %w", err)
		}
	} else {
		stack.Name = stackName
		stack.RawComposeFile = composeRaw
		if targetNode != "" && targetNode != "auto" {
			stack.NodeID = targetNode
		}
	}

	stackHint := compose.RuntimeExt
	if stackHint == "" {
		stackHint = compose.XRuntime
	}

	var existingTasks []db.Task
	db.DB.Joins("JOIN services ON services.id = tasks.service_id").Where("services.stack_id = ?", stack.ID).Find(&existingTasks)

	var serviceRuntimes []string
	if len(existingTasks) == 0 {
		db.DB.Where("stack_id = ?", stack.ID).Delete(&db.Service{})

		for srvName, srvDef := range compose.Services {
			replicas := srvDef.Deploy.Replicas
			if replicas == 0 {
				if rStr, ok := srvDef.Labels["gbnt.replicas"]; ok {
					if rVal, err := strconv.Atoi(strings.TrimSpace(rStr)); err == nil && rVal > 0 {
						replicas = rVal
					}
				}
			}
			if replicas == 0 {
				replicas = 1
			}

			constraints := append([]string{}, srvDef.Deploy.Placement.Constraints...)
			for k, v := range srvDef.Labels {
				constraints = append(constraints, fmt.Sprintf("%s=%s", k, v))
			}
			for k, v := range srvDef.Deploy.Labels {
				constraints = append(constraints, fmt.Sprintf("%s=%s", k, v))
			}

			cpuLimit := string(srvDef.Deploy.Resources.Limits.Cpus)
			if cpuLimit == "" {
				cpuLimit = string(srvDef.Cpus)
			}
			if cpuLimit == "" {
				cpuLimit = srvDef.Labels["gbnt.resources.cpus"]
			}
			memLimit := string(srvDef.Deploy.Resources.Limits.Memory)
			if memLimit == "" {
				memLimit = string(srvDef.MemLimit)
			}
			if memLimit == "" {
				memLimit = srvDef.Labels["gbnt.resources.memory"]
			}
			cpuRes := string(srvDef.Deploy.Resources.Reservations.Cpus)
			memRes := string(srvDef.Deploy.Resources.Reservations.Memory)

			svcXRuntime := srvDef.RuntimeExt
			if svcXRuntime == "" {
				svcXRuntime = srvDef.XRuntime
			}
			svcRuntime, ukCfg := unikernel.ResolveServiceRuntime(
				stackHint, srvDef.Runtime, svcXRuntime, srvDef.Image,
				srvDef.Labels, srvDef.Deploy.Labels, srvDef.Deploy.Placement.Constraints,
				cpuLimit, memLimit, string(srvDef.Command),
			)
			serviceRuntimes = append(serviceRuntimes, svcRuntime)

			service := db.Service{
				ID:                uuid.New().String(),
				StackID:           stack.ID,
				Name:              srvName,
				Image:             srvDef.Image,
				Runtime:           svcRuntime,
				UnikernelConfig:   ukCfg,
				Healthcheck:       convertComposeHealthcheck(srvDef.Healthcheck),
				Options:           srvDef.Container(),
				DesiredReplicas:   replicas,
				Constraints:       constraints,
				Ports:             srvDef.Ports,
				Env:               []string(srvDef.Environment),
				Volumes:           srvDef.Volumes,
				DNS:               []string(srvDef.DNS),
				DnsSearch:         []string(srvDef.DnsSearch),
				Command:           string(srvDef.Command),
				CpuLimit:          cpuLimit,
				MemoryLimit:       memLimit,
				CpuReservation:    cpuRes,
				MemoryReservation: memRes,
			}
			db.DB.Create(&service)
		}
	} else {
		for _, srvDef := range compose.Services {
			svcXRuntime := srvDef.RuntimeExt
			if svcXRuntime == "" {
				svcXRuntime = srvDef.XRuntime
			}
			rt, _ := unikernel.ResolveServiceRuntime(
				stackHint, srvDef.Runtime, svcXRuntime, srvDef.Image,
				srvDef.Labels, srvDef.Deploy.Labels, srvDef.Deploy.Placement.Constraints,
				string(srvDef.Cpus), string(srvDef.MemLimit), string(srvDef.Command),
			)
			serviceRuntimes = append(serviceRuntimes, rt)
		}
	}

	stack.Runtime = unikernel.ComputeStackRuntime(serviceRuntimes, stackHint)
	db.DB.Save(&stack)

	stacksDir := examples.DefaultServerStacksDir()
	if err := os.MkdirAll(stacksDir, 0755); err == nil {
		filePath := filepath.Join(stacksDir, fmt.Sprintf("%s.yml", stackName))
		_ = os.WriteFile(filePath, []byte(composeRaw), 0644)
	}

	return &stack, nil
}

// isMultiHostStack determines whether a Docker Compose stack should have its services
// and replicas distributed across multiple Centurion cluster nodes (multi-host)
// rather than scheduled atomically to a single host.
func isMultiHostStack(compose *ComposeFile, requestedTargetNode string) bool {
	// If user explicitly picked "multi-host" or "spread" from UI or CLI
	if strings.EqualFold(requestedTargetNode, "multi-host") || strings.EqualFold(requestedTargetNode, "spread") {
		return true
	}

	// If user explicitly targeted a single host (e.g. "gbnt-worker1"), honor atomic placement
	if requestedTargetNode != "" && requestedTargetNode != "auto" {
		return false
	}

	var hasExplicitSpread bool
	nodeConstraintsByService := make(map[string][]string)

	for srvName, srv := range compose.Services {
		// 1. Check deploy.placement.preferences for spread
		for _, pref := range srv.Deploy.Placement.Preferences {
			if pref.Spread != "" {
				hasExplicitSpread = true
			}
		}

		// 2. Check labels for placement strategy
		for k, v := range srv.Labels {
			if (k == "gbnt.placement.strategy" || k == "gbnt.placement") && (v == "spread" || v == "multi-host") {
				hasExplicitSpread = true
			}
		}
		for k, v := range srv.Deploy.Labels {
			if (k == "gbnt.placement.strategy" || k == "gbnt.placement") && (v == "spread" || v == "multi-host") {
				hasExplicitSpread = true
			}
		}

		// 3. Check if service has multiple replicas AND caddy load balancing configured
		srvReplicas := srv.Deploy.Replicas
		if srvReplicas == 0 {
			if rStr, ok := srv.Labels["gbnt.replicas"]; ok {
				if rVal, err := strconv.Atoi(strings.TrimSpace(rStr)); err == nil && rVal > 0 {
					srvReplicas = rVal
				}
			}
		}
		if srvReplicas > 1 {
			for k := range srv.Labels {
				if strings.HasPrefix(k, "gbnt.caddy.lb") || k == "ingress.lb" {
					hasExplicitSpread = true
				}
			}
		}

		// 4. Collect node targeting constraints per service
		for _, c := range srv.Deploy.Placement.Constraints {
			var leftSide, val string
			if parts := strings.Split(c, "=="); len(parts) == 2 {
				leftSide, val = strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
			} else if parts := strings.SplitN(c, "=", 2); len(parts) == 2 {
				leftSide, val = strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
			}
			leftSide = strings.ToLower(strings.Trim(leftSide, "\"' "))
			val = strings.Trim(val, "\"' ")
			if leftSide == "node.hostname" || leftSide == "node.id" || leftSide == "gbnt.node.hostname" || leftSide == "gbnt.node.id" {
				nodeConstraintsByService[srvName] = append(nodeConstraintsByService[srvName], val)
			}
		}
		for k, v := range srv.Labels {
			kLower := strings.ToLower(strings.Trim(k, "\"' "))
			vTrim := strings.Trim(v, "\"' ")
			if kLower == "node.hostname" || kLower == "node.id" || kLower == "gbnt.node.hostname" || kLower == "gbnt.node.id" {
				nodeConstraintsByService[srvName] = append(nodeConstraintsByService[srvName], vTrim)
			}
		}
		for k, v := range srv.Deploy.Labels {
			kLower := strings.ToLower(strings.Trim(k, "\"' "))
			vTrim := strings.Trim(v, "\"' ")
			if kLower == "node.hostname" || kLower == "node.id" || kLower == "gbnt.node.hostname" || kLower == "gbnt.node.id" {
				nodeConstraintsByService[srvName] = append(nodeConstraintsByService[srvName], vTrim)
			}
		}
	}

	if hasExplicitSpread {
		return true
	}

	// If different services explicitly target different nodes (e.g. srv1 -> worker1, srv2 -> worker2)
	var firstTarget string
	for _, targets := range nodeConstraintsByService {
		for _, t := range targets {
			if firstTarget == "" {
				firstTarget = t
			} else if !strings.EqualFold(firstTarget, t) {
				return true // Distinct host targets across services in the same stack!
			}
		}
	}

	return false
}

// PortConflict describes an overlapping published host port collision.
type PortConflict struct {
	HostPort           int    `json:"host_port"`
	Protocol           string `json:"protocol"` // "tcp" or "udp"
	Service            string `json:"service"`
	ConflictingStack   string `json:"conflicting_stack"`
	ConflictingService string `json:"conflicting_service"`
	NodeID             string `json:"node_id"`
	NodeIP             string `json:"node_ip"`
	SuggestedPort      int    `json:"suggested_port"`
}

// ParsePortMapping parses a compose port string into hostPort, containerPort, protocol, and whether a host port is bound.
func ParsePortMapping(portSpec string) (hostPort int, containerPort int, protocol string, isHostBound bool) {
	protocol = "tcp"
	spec := strings.TrimSpace(portSpec)
	if idx := strings.Index(spec, "/"); idx != -1 {
		protocol = strings.ToLower(spec[idx+1:])
		spec = spec[:idx]
	}

	parts := strings.Split(spec, ":")
	switch len(parts) {
	case 1:
		// Just container port, e.g. "80" (ephemeral host port)
		cp, err := strconv.Atoi(parts[0])
		if err == nil {
			return 0, cp, protocol, false
		}
	case 2:
		// Host:Container, e.g. "8080:80" or "8080:8080"
		hStr := parts[0]
		if hRange := strings.Split(hStr, "-"); len(hRange) == 2 {
			hStr = hRange[0]
		}
		cStr := parts[1]
		if cRange := strings.Split(cStr, "-"); len(cRange) == 2 {
			cStr = cRange[0]
		}
		hp, err1 := strconv.Atoi(hStr)
		cp, err2 := strconv.Atoi(cStr)
		if err1 == nil && err2 == nil {
			return hp, cp, protocol, true
		}
	case 3:
		// IP:Host:Container, e.g. "0.0.0.0:8080:80"
		hStr := parts[1]
		if hRange := strings.Split(hStr, "-"); len(hRange) == 2 {
			hStr = hRange[0]
		}
		cStr := parts[2]
		if cRange := strings.Split(cStr, "-"); len(cRange) == 2 {
			cStr = cRange[0]
		}
		hp, err1 := strconv.Atoi(hStr)
		cp, err2 := strconv.Atoi(cStr)
		if err1 == nil && err2 == nil {
			return hp, cp, protocol, true
		}
	}
	return 0, 0, protocol, false
}

// AutoRemapComposePorts replaces conflicting host ports in Compose YAML with suggested free ports.
func AutoRemapComposePorts(composeRaw string, conflicts []PortConflict) string {
	res := composeRaw
	for _, c := range conflicts {
		if c.SuggestedPort > 0 && c.HostPort != c.SuggestedPort {
			oldPortStr := strconv.Itoa(c.HostPort)
			newPortStr := strconv.Itoa(c.SuggestedPort)

			re := regexp.MustCompile(fmt.Sprintf(`(?m)(["']?)(?:(\d+\.\d+\.\d+\.\d+):)?%s:(\d+)(/?(?:tcp|udp)?)(["']?)`, oldPortStr))
			res = re.ReplaceAllStringFunc(res, func(match string) string {
				sub := re.FindStringSubmatch(match)
				quote1 := sub[1]
				ip := sub[2]
				containerPort := sub[3]
				proto := sub[4]
				quote2 := sub[5]

				if ip != "" {
					return fmt.Sprintf("%s%s:%s:%s%s%s", quote1, ip, newPortStr, containerPort, proto, quote2)
				}
				return fmt.Sprintf("%s%s:%s%s%s", quote1, newPortStr, containerPort, proto, quote2)
			})
		}
	}
	return res
}

// DetectPortConflicts checks if any published host ports in compose collide with active services in the cluster.
func DetectPortConflicts(compose *ComposeFile, targetNodeID string, currentStackName string) []PortConflict {
	var conflicts []PortConflict

	type allocatedPort struct {
		stackName   string
		serviceName string
		nodeID      string
		nodeIP      string
	}

	allocated := make(map[string]allocatedPort)
	usedPortsCluster := make(map[int]bool)

	// Fetch all nodes to resolve IPs
	var nodes []db.Node
	db.DB.Find(&nodes)
	nodeMap := make(map[string]db.Node)
	for _, n := range nodes {
		nodeMap[n.ID] = n
		nodeMap[n.IP] = n
	}

	// Fetch all active tasks
	var tasks []db.Task
	db.DB.Where("status != ?", "dead").Find(&tasks)

	// Fetch all services
	var services []db.Service
	db.DB.Find(&services)
	serviceMap := make(map[string]db.Service)
	for _, s := range services {
		serviceMap[s.ID] = s
	}

	// Fetch all stacks
	var stacks []db.Stack
	db.DB.Find(&stacks)
	stackMap := make(map[string]db.Stack)
	for _, st := range stacks {
		stackMap[st.ID] = st
	}

	for _, t := range tasks {
		svc, hasSvc := serviceMap[t.ServiceID]
		if !hasSvc {
			continue
		}
		stk, hasStk := stackMap[svc.StackID]
		if hasStk && stk.Name == currentStackName {
			continue
		}
		stkName := "unknown"
		if hasStk {
			stkName = stk.Name
		}

		nodeIP := t.NodeID
		if n, ok := nodeMap[t.NodeID]; ok && n.IP != "" {
			nodeIP = n.IP
		}

		for _, pStr := range svc.Ports {
			hp, _, proto, isHost := ParsePortMapping(pStr)
			if isHost && hp > 0 {
				usedPortsCluster[hp] = true
				key := fmt.Sprintf("%s:%d/%s", t.NodeID, hp, proto)
				allocated[key] = allocatedPort{
					stackName:   stkName,
					serviceName: svc.Name,
					nodeID:      t.NodeID,
					nodeIP:      nodeIP,
				}
			}
		}
	}

	// Reserved well-known ports on managers
	managerReserved := []int{80, 443, 53, 5354, 3000, 3100, 4317, 4318, 8081, 9090, 16686}
	for _, p := range managerReserved {
		usedPortsCluster[p] = true
	}

	// Helper to find a free port
	findFreePort := func(start int) int {
		p := start + 1
		for p < 65535 {
			if !usedPortsCluster[p] {
				usedPortsCluster[p] = true
				return p
			}
			p++
		}
		return start + 1000
	}

	// Intra-compose tracking
	type composePortEntry struct {
		serviceName string
		hostPort    int
		proto       string
	}
	var requestedPorts []composePortEntry

	for srvName, srv := range compose.Services {
		for _, pStr := range srv.Ports {
			hp, _, proto, isHost := ParsePortMapping(pStr)
			if !isHost || hp <= 0 {
				continue
			}

			// Check intra-compose conflict
			for _, prev := range requestedPorts {
				if prev.hostPort == hp && prev.proto == proto {
					suggested := findFreePort(hp)
					conflicts = append(conflicts, PortConflict{
						HostPort:           hp,
						Protocol:           proto,
						Service:            srvName,
						ConflictingStack:   currentStackName + " (same compose)",
						ConflictingService: prev.serviceName,
						NodeID:             targetNodeID,
						SuggestedPort:      suggested,
					})
				}
			}
			requestedPorts = append(requestedPorts, composePortEntry{
				serviceName: srvName,
				hostPort:    hp,
				proto:       proto,
			})

			// Check cluster / target node conflict
			if targetNodeID != "" && targetNodeID != "auto" && targetNodeID != "multi-host" {
				key := fmt.Sprintf("%s:%d/%s", targetNodeID, hp, proto)
				if alloc, exists := allocated[key]; exists {
					suggested := findFreePort(hp)
					conflicts = append(conflicts, PortConflict{
						HostPort:           hp,
						Protocol:           proto,
						Service:            srvName,
						ConflictingStack:   alloc.stackName,
						ConflictingService: alloc.serviceName,
						NodeID:             alloc.nodeID,
						NodeIP:             alloc.nodeIP,
						SuggestedPort:      suggested,
					})
				}
			} else {
				for key, alloc := range allocated {
					if strings.HasSuffix(key, fmt.Sprintf(":%d/%s", hp, proto)) {
						suggested := findFreePort(hp)
						conflicts = append(conflicts, PortConflict{
							HostPort:           hp,
							Protocol:           proto,
							Service:            srvName,
							ConflictingStack:   alloc.stackName,
							ConflictingService: alloc.serviceName,
							NodeID:             alloc.nodeID,
							NodeIP:             alloc.nodeIP,
							SuggestedPort:      suggested,
						})
						break
					}
				}
			}
		}
	}

	return conflicts
}

// DeployStackRaw parses compose YAML and schedules services across cluster nodes (compatibility wrapper).
func DeployStackRaw(stackName string, composeRawInput string, targetNode string) (*db.Stack, error) {
	stack, _, err := DeployStackWithOptions(stackName, composeRawInput, targetNode, false, false)
	return stack, err
}

// DeployStackWithOptions parses compose YAML, detects port collisions, and schedules services across cluster nodes.
func DeployStackWithOptions(stackName string, composeRawInput string, targetNode string, force bool, autoRemap bool) (*db.Stack, []PortConflict, error) {
	return DeployStackWithRuntimeOptions(stackName, composeRawInput, targetNode, "", force, autoRemap)
}

// DeployStackWithRuntimeOptions deploys a stack with an optional explicit runtime hint ("docker", "unikernel", "hybrid").
func DeployStackWithRuntimeOptions(stackName string, composeRawInput string, targetNode string, runtimeHint string, force bool, autoRemap bool) (*db.Stack, []PortConflict, error) {
	if strings.TrimSpace(composeRawInput) == "" {
		return nil, nil, fmt.Errorf("empty compose file")
	}

	// Auto-generate stack name or infer from constraints/name
	if strings.TrimSpace(stackName) == "" {
		var tempCompose ComposeFile
		if err := yaml.Unmarshal([]byte(composeRawInput), &tempCompose); err == nil {
			for _, srv := range tempCompose.Services {
				for _, constraint := range srv.Deploy.Placement.Constraints {
					var key, val string
					if parts := strings.Split(constraint, "=="); len(parts) == 2 {
						key, val = strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
					} else if parts := strings.SplitN(constraint, "=", 2); len(parts) == 2 {
						key, val = strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
					}
					if key == "stack.name" || key == "gbnt.stack.name" {
						stackName = val
						break
					}
				}
				if stackName == "" {
					if n, ok := srv.Labels["stack.name"]; ok {
						stackName = n
					} else if n, ok := srv.Labels["gbnt.stack.name"]; ok {
						stackName = n
					}
				}
				if stackName != "" {
					break
				}
			}
			if stackName == "" && tempCompose.Name != "" {
				stackName = tempCompose.Name
			}
		}
		if stackName == "" {
			stackName = "stack-" + uuid.New().String()[:8]
		}
	}

	// Replace placeholders like {{stack.name}} with the actual stack name
	composeRaw := strings.ReplaceAll(composeRawInput, "{{stack.name}}", stackName)

	// Parse YAML for actual deployment
	var compose ComposeFile
	if err := yaml.Unmarshal([]byte(composeRaw), &compose); err != nil {
		return nil, nil, fmt.Errorf("failed to parse compose YAML: %w", err)
	}

	// Detect published host port conflicts before scheduling
	var conflicts []PortConflict
	if !force {
		conflicts = DetectPortConflicts(&compose, targetNode, stackName)
		if len(conflicts) > 0 {
			if autoRemap {
				slog.Info("auto-remapping conflicting host ports in stack compose", "stack", stackName, "conflicts", len(conflicts))
				composeRaw = AutoRemapComposePorts(composeRaw, conflicts)
				if err := yaml.Unmarshal([]byte(composeRaw), &compose); err != nil {
					return nil, conflicts, fmt.Errorf("failed to re-parse compose after port remapping: %w", err)
				}
			} else {
				return nil, conflicts, fmt.Errorf("port conflict detected: %d host port(s) already in use", len(conflicts))
			}
		}
	}

	// Look up an existing stack with the same name without touching it yet: the node
	// must be chosen before anything is torn down, so a scheduling failure leaves the
	// running stack intact.
	var existingStack db.Stack
	hasExisting := false
	if err := db.DB.Where("name = ?", stackName).First(&existingStack).Error; err == nil {
		hasExisting = true
	} else if !errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil, fmt.Errorf("failed to look up existing stack %q: %w", stackName, err)
	}

	// Determine stack runtime hint & per-service runtimes (supports Docker, Unikernel, and Hybrid stacks)
	stackHint := strings.TrimSpace(runtimeHint)
	if stackHint == "" {
		stackHint = compose.RuntimeExt
	}
	if stackHint == "" {
		stackHint = compose.XRuntime
	}

	type resolvedSvcMeta struct {
		runtime string
		ukCfg   *db.UnikernelConfig
	}
	resolvedByService := make(map[string]resolvedSvcMeta, len(compose.Services))
	var serviceRuntimes []string
	for srvName, srvDef := range compose.Services {
		svcXRuntime := srvDef.RuntimeExt
		if svcXRuntime == "" {
			svcXRuntime = srvDef.XRuntime
		}
		cpuLim := string(srvDef.Deploy.Resources.Limits.Cpus)
		if cpuLim == "" {
			cpuLim = string(srvDef.Cpus)
		}
		memLim := string(srvDef.Deploy.Resources.Limits.Memory)
		if memLim == "" {
			memLim = string(srvDef.MemLimit)
		}
		rt, ukCfg := unikernel.ResolveServiceRuntime(
			stackHint, srvDef.Runtime, svcXRuntime, srvDef.Image,
			srvDef.Labels, srvDef.Deploy.Labels, srvDef.Deploy.Placement.Constraints,
			cpuLim, memLim, string(srvDef.Command),
		)
		resolvedByService[srvName] = resolvedSvcMeta{runtime: rt, ukCfg: ukCfg}
		serviceRuntimes = append(serviceRuntimes, rt)
	}
	stackRuntime := unikernel.ComputeStackRuntime(serviceRuntimes, stackHint)

	// Determine if this stack requires Multi-Host Service Placement
	multiHost := isMultiHostStack(&compose, targetNode)

	var selectedNode *db.Node
	var stackNodeID string

	// Fail before anything is torn down if a required service cannot reach its data.
	userChoseNode := isUserChosenNode(targetNode)
	dataNodeID := ""
	if !userChoseNode {
		var err error
		if dataNodeID, err = storage.StackDataNode(stackName, affinityServices(&compose), nodeFitsService); err != nil {
			return nil, nil, fmt.Errorf("stack scheduling failed: %w", err)
		}
	}

	if multiHost {
		stackNodeID = MultiHostNodeID
		slog.Info("scheduling stack in multi-host distributed mode", "stack", stackName, "runtime", stackRuntime)
	} else {
		// 1. Collect all constraints across all services to schedule the Stack as an atomic unit
		var allStackConstraints []string
		for srvName, srvDef := range compose.Services {
			allStackConstraints = append(allStackConstraints, srvDef.Deploy.Placement.Constraints...)
			for k, v := range srvDef.Labels {
				allStackConstraints = append(allStackConstraints, fmt.Sprintf("%s=%s", k, v))
			}
			for k, v := range srvDef.Deploy.Labels {
				allStackConstraints = append(allStackConstraints, fmt.Sprintf("%s=%s", k, v))
			}
			if meta := resolvedByService[srvName]; meta.runtime == db.RuntimeUnikernel {
				allStackConstraints = append(allStackConstraints, "gbnt.node.runtime.unikernel=true")
				if meta.ukCfg != nil && meta.ukCfg.KVM == "true" {
					allStackConstraints = append(allStackConstraints, "gbnt.node.unikernel.kvm=true")
				}
			}
		}

		// 2. Select the optimal node for the ENTIRE Stack (keeps sticky placement on redeploy if still eligible)
		if hasExisting && (targetNode == "" || targetNode == "auto") {
			selectedNode = stickyNodeForStack(&existingStack, allStackConstraints)
		}
		if selectedNode == nil && dataNodeID != "" {
			selectedNode = stickyNodeForStack(&db.Stack{Name: stackName, NodeID: dataNodeID}, allStackConstraints)
		}
		if selectedNode == nil {
			var err error
			selectedNode, err = SelectOptimalNodeForStack(allStackConstraints, targetNode)
			if err != nil {
				// For Hybrid stacks with auto placement, gracefully fall back to per-service multi-host scheduling
				// so Docker services land on Docker nodes and Unikernel services land on Unikernel nodes.
				if stackRuntime == db.RuntimeHybrid && (targetNode == "" || targetNode == "auto") {
					multiHost = true
					stackNodeID = MultiHostNodeID
					slog.Info("hybrid stack split across specialized nodes (no single node matched all constraints)", "stack", stackName)
				} else {
					return nil, nil, fmt.Errorf("stack scheduling failed: %w", err)
				}
			} else {
				stackNodeID = selectedNode.ID
				slog.Info("scheduled stack atomically to host", "stack", stackName, "runtime", stackRuntime, "node_id", selectedNode.ID, "node_ip", selectedNode.IP, "role", selectedNode.Role)
			}
		} else {
			stackNodeID = selectedNode.ID
			slog.Info("scheduled stack atomically to its current or data host", "stack", stackName, "runtime", stackRuntime, "node_id", selectedNode.ID, "node_ip", selectedNode.IP, "role", selectedNode.Role)
		}
	}

	// Scheduling succeeded. Stop old containers/unikernels while their rows still exist and
	// before new services are committed, narrowing the watchdog repair window.
	var oldTasks []db.Task
	stoppedTasks := map[string]bool{}
	if hasExisting {
		if err := db.DB.Joins("JOIN services ON services.id = tasks.service_id").
			Where("services.stack_id = ?", existingStack.ID).
			Find(&oldTasks).Error; err != nil {
			return nil, nil, fmt.Errorf("failed to load tasks of existing stack %q: %w", stackName, err)
		}
		slog.Info("redeploying existing stack, stopping previous workloads", "name", stackName, "old_id", existingStack.ID)
		for _, task := range oldTasks {
			_ = stopTaskOnNode(task)
			stoppedTasks[task.ID] = true
		}
	}
	var lateTasks []db.Task

	// Create Stack record
	stackID := uuid.New().String()
	stack := db.Stack{
		ID:             stackID,
		Name:           stackName,
		RawComposeFile: composeRaw,
		NodeID:         stackNodeID,
		Runtime:        stackRuntime,
	}

	// Services are built first and scheduled only after the transaction commits,
	// because the schedulers use the global db.DB handle.
	type pendingService struct {
		service db.Service
		srvDef  ComposeService
	}
	var pending []pendingService

	// Process Services
	for srvName, srvDef := range compose.Services {
		replicas := srvDef.Deploy.Replicas
		if replicas == 0 {
			if rStr, ok := srvDef.Labels["gbnt.replicas"]; ok {
				if rVal, err := strconv.Atoi(strings.TrimSpace(rStr)); err == nil && rVal > 0 {
					replicas = rVal
				}
			}
		}
		if replicas == 0 {
			replicas = 1 // default
		}

		constraints := append([]string{}, srvDef.Deploy.Placement.Constraints...)
		for k, v := range srvDef.Labels {
			constraints = append(constraints, fmt.Sprintf("%s=%s", k, v))
		}
		for k, v := range srvDef.Deploy.Labels {
			constraints = append(constraints, fmt.Sprintf("%s=%s", k, v))
		}

		slog.Info("parsed compose service labels", "name", srvName, "labels", srvDef.Labels, "deploy_labels", srvDef.Deploy.Labels, "constraints", constraints)

		cpuLimit := string(srvDef.Deploy.Resources.Limits.Cpus)
		if cpuLimit == "" {
			cpuLimit = string(srvDef.Cpus)
		}
		if cpuLimit == "" {
			cpuLimit = srvDef.Labels["gbnt.resources.cpus"]
		}
		memLimit := string(srvDef.Deploy.Resources.Limits.Memory)
		if memLimit == "" {
			memLimit = string(srvDef.MemLimit)
		}
		if memLimit == "" {
			memLimit = srvDef.Labels["gbnt.resources.memory"]
		}
		cpuRes := string(srvDef.Deploy.Resources.Reservations.Cpus)
		memRes := string(srvDef.Deploy.Resources.Reservations.Memory)
		if memRes == "" {
			memRes = string(srvDef.MemReservation)
		}

		meta := resolvedByService[srvName]
		service := db.Service{
			ID:                uuid.New().String(),
			StackID:           stackID,
			Name:              srvName,
			Image:             srvDef.Image,
			Runtime:           meta.runtime,
			UnikernelConfig:   meta.ukCfg,
			Healthcheck:       convertComposeHealthcheck(srvDef.Healthcheck),
			Options:           srvDef.Container(),
			DesiredReplicas:   replicas,
			Constraints:       constraints,
			Ports:             srvDef.Ports,
			Env:               []string(srvDef.Environment),
			Volumes:           srvDef.Volumes,
			DNS:               []string(srvDef.DNS),
			DnsSearch:         []string(srvDef.DnsSearch),
			Command:           string(srvDef.Command),
			CpuLimit:          cpuLimit,
			MemoryLimit:       memLimit,
			CpuReservation:    cpuRes,
			MemoryReservation: memRes,
		}
		pending = append(pending, pendingService{service: service, srvDef: srvDef})
	}

	err := db.DB.Transaction(func(tx *gorm.DB) error {
		if hasExisting {
			// Write first: a read-then-write upgrade in a deferred transaction gets
			// SQLITE_BUSY without the busy timeout, so take the write lock up front.
			res := tx.Where("id = ?", existingStack.ID).Delete(&db.Stack{})
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected != 1 {
				return fmt.Errorf("stack %q was modified concurrently, retry", stackName)
			}
			var oldServices []db.Service
			if err := tx.Where("stack_id = ?", existingStack.ID).Find(&oldServices).Error; err != nil {
				return err
			}
			// Tasks created after the snapshot (e.g. by the watchdog) are deleted
			// below too, so remember them to stop their containers/unikernels after commit.
			for _, s := range oldServices {
				var current []db.Task
				if err := tx.Where("service_id = ?", s.ID).Find(&current).Error; err != nil {
					return err
				}
				for _, t := range current {
					if !stoppedTasks[t.ID] {
						lateTasks = append(lateTasks, t)
					}
				}
				if err := tx.Where("service_id = ?", s.ID).Delete(&db.Task{}).Error; err != nil {
					return err
				}
			}
			if err := tx.Where("stack_id = ?", existingStack.ID).Delete(&db.Service{}).Error; err != nil {
				return err
			}
		}
		if err := tx.Create(&stack).Error; err != nil {
			return err
		}
		for i := range pending {
			if err := tx.Create(&pending[i].service).Error; err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		if hasExisting {
			return nil, nil, fmt.Errorf("failed to persist stack %q (previous workloads were already stopped; run `gbnt stack start` or redeploy to restore them): %w", stackName, err)
		}
		return nil, nil, fmt.Errorf("failed to persist stack %q: %w", stackName, err)
	}

	// Sync Git-backed volumes BEFORE scheduling tasks so initial v1 mounts the immutable release directory.
	var gitSnaps []db.GitVolumeSnapshot
	var gitVolOverrides map[string]string
	initialRevNum := rollout.NextRevisionNumber(stack.Name)
	if gitSpecs, gerr := gitsync.ParseComposeGitVolumes(composeRaw); gerr == nil && len(gitSpecs) > 0 {
		var nodes []db.Node
		db.DB.Where("status IN ?", []string{"active", "ready"}).Find(&nodes)
		if sn, ov, serr := gitsync.SyncServiceGitVolumes(stack.Name, initialRevNum, gitSpecs, nil, nodes); serr == nil {
			gitSnaps = sn
			gitVolOverrides = ov
		} else {
			slog.Error("git volume sync failed, deploying without updated content", "stack", stack.Name, "err", serr)
		}
	}

	for i := range pending {
		service := &pending[i].service
		srvDef := pending[i].srvDef
		replicas := service.DesiredReplicas
		constraints := service.Constraints

		if multiHost {
			// Multi-Host placement: evaluate service-specific constraints & spread
			serviceTargetNode := "auto"
			serviceSpread := false

			for _, pref := range srvDef.Deploy.Placement.Preferences {
				if pref.Spread != "" {
					serviceSpread = true
				}
			}
			if srvDef.Labels["gbnt.placement.strategy"] == "spread" || srvDef.Deploy.Labels["gbnt.placement.strategy"] == "spread" || srvDef.Labels["gbnt.placement"] == "spread" {
				serviceSpread = true
			}
			if replicas > 1 {
				serviceSpread = true
			}

			// Check if service targets a specific node
			for _, c := range constraints {
				var leftSide, val string
				if parts := strings.Split(c, "=="); len(parts) == 2 {
					leftSide, val = strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
				} else if parts := strings.SplitN(c, "=", 2); len(parts) == 2 {
					leftSide, val = strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
				}
				leftSide = strings.ToLower(strings.Trim(leftSide, "\"' "))
				val = strings.Trim(val, "\"' ")
				if leftSide == "node.hostname" || leftSide == "node.id" || leftSide == "gbnt.node.hostname" || leftSide == "gbnt.node.id" {
					serviceTargetNode = val
					serviceSpread = false
					break
				}
			}

			if !userChoseNode {
				serviceTargetNode = storage.PlacementTarget(service, "", serviceTargetNode)
			}

			if len(gitVolOverrides) > 0 {
				for r := 0; r < replicas; r++ {
					ScheduleRolloutTask(service, serviceTargetNode, "blue", initialRevNum, db.TrafficServing, gitVolOverrides)
				}
			} else {
				ScheduleServiceWithSpread(service, serviceTargetNode, serviceSpread)
			}
		} else {
			// Single-host atomic placement
			tn := ""
			if selectedNode != nil {
				tn = selectedNode.ID
			}
			if !userChoseNode {
				tn = storage.PlacementTarget(service, "", tn)
			}
			if len(gitVolOverrides) > 0 {
				for r := 0; r < replicas; r++ {
					ScheduleRolloutTask(service, tn, "blue", initialRevNum, db.TrafficServing, gitVolOverrides)
				}
			} else {
				ScheduleService(service, tn)
			}
		}
	}

	// Stop late tasks only after every new service is scheduled: while the new
	// services have no tasks the watchdog fills them in, so slow stops here would
	// widen that window and let it create replicas that this deploy duplicates.
	for _, task := range lateTasks {
		_ = stopTaskOnNode(task)
	}

	// Record immutable StackRevision for Rollback/Rollforward history (preserving Stack.ID rotation behavior for recreate)
	imgDigests := make(map[string]string, len(pending))
	for _, p := range pending {
		imgDigests[p.service.Name] = p.service.Image
	}
	trigger := "deploy"
	if hasExisting {
		trigger = "redeploy"
	}
	initialSlot := ""
	if len(gitVolOverrides) > 0 {
		initialSlot = "blue"
	}
	_, _ = rollout.RecordRevision(&stack, composeRaw, imgDigests, gitSnaps, rollout.RevisionOptions{
		Strategy:       rollout.StrategyRecreate,
		Slot:           initialSlot,
		TriggerSource:  trigger,
		Actor:          "api",
		ParentRevision: existingStack.CurrentRevision,
	})

	// Trigger generation of Prometheus SLO rules
	_ = slo.SyncSLORulesToPrometheus(db.DB)

	composespec.LogWarnings(stackName, composespec.StackWarnings(&stack))

	stacksDir := examples.DefaultServerStacksDir()
	if err := os.MkdirAll(stacksDir, 0755); err == nil {
		filePath := filepath.Join(stacksDir, fmt.Sprintf("%s.yml", stackName))
		_ = os.WriteFile(filePath, []byte(composeRaw), 0644)
	}

	return &stack, conflicts, nil
}

// isUserChosenNode reports whether a deploy target names a node, as opposed to
// leaving the choice to the scheduler.
func isUserChosenNode(target string) bool {
	switch strings.ToLower(target) {
	case "", "auto", MultiHostNodeID, "spread":
		return false
	}
	return true
}

// affinityServices returns the parts of each compose service that storage affinity reads.
func affinityServices(compose *ComposeFile) []db.Service {
	services := make([]db.Service, 0, len(compose.Services))
	for name, def := range compose.Services {
		constraints := append([]string{}, def.Deploy.Placement.Constraints...)
		for _, labels := range []LabelsMap{def.Labels, def.Deploy.Labels} {
			for k, v := range labels {
				constraints = append(constraints, fmt.Sprintf("%s=%s", k, v))
			}
		}
		replicas := def.Deploy.Replicas
		if replicas == 0 {
			replicas, _ = strconv.Atoi(strings.TrimSpace(def.Labels["gbnt.replicas"]))
		}
		services = append(services, db.Service{Name: name, Volumes: def.Volumes, Constraints: constraints, DesiredReplicas: replicas})
	}
	return services
}

func nodeFitsService(node db.Node, service db.Service) bool {
	for _, c := range service.Constraints {
		if matched, isNodeConstraint := matchSingleNodeConstraint(&node, c); isNodeConstraint && !matched {
			return false
		}
	}
	return true
}

// stopTaskOnNode is a seam so tests can observe container/unikernel teardown without Docker/Kraft.
var stopTaskOnNode = StopTaskOnNode

// stickyNodeForStack returns the node an existing stack currently runs on when
// it is still active/ready and satisfies every placement constraint (including
// runtime requirements), or nil when the stack should be placed from scratch.
func stickyNodeForStack(existing *db.Stack, constraints []string) *db.Node {
	if existing.NodeID == "" || existing.NodeID == MultiHostNodeID {
		return nil
	}
	var n db.Node
	if err := db.DB.First(&n, "id = ?", existing.NodeID).Error; err != nil {
		slog.Info("sticky placement skipped: current node lookup failed", "stack", existing.Name, "node_id", existing.NodeID, "error", err)
		return nil
	}
	if n.Status != "active" && n.Status != "ready" {
		slog.Info("sticky placement skipped: current node not eligible", "stack", existing.Name, "node_id", n.ID, "status", n.Status)
		return nil
	}
	for _, c := range constraints {
		if matched, isNodeConstraint := matchSingleNodeConstraint(&n, c); isNodeConstraint && !matched {
			slog.Info("sticky placement skipped: current node violates constraint", "stack", existing.Name, "node_id", n.ID, "constraint", c)
			return nil
		}
	}
	slog.Info("redeploy keeps stack on its current node", "stack", existing.Name, "node_id", n.ID)
	return &n
}

// matchSingleNodeConstraint evaluates whether a candidate cluster node satisfies
// a placement constraint, hardware affinity, or label directive.
// Returns (matched, isNodeConstraint). If isNodeConstraint is false, the constraint is
// non-placement metadata (e.g. ingress.host, stack.name, gbnt.caddy.port, gbnt.placement.strategy).
func matchSingleNodeConstraint(node *db.Node, constraint string) (matched bool, isNodeConstraint bool) {
	var leftSide, val string
	if parts := strings.Split(constraint, "=="); len(parts) == 2 {
		leftSide, val = strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
	} else if parts := strings.SplitN(constraint, "=", 2); len(parts) == 2 {
		leftSide, val = strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
	} else if parts := strings.SplitN(constraint, ":", 2); len(parts) == 2 {
		leftSide, val = strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
	} else {
		return true, false
	}

	leftSide = strings.ToLower(strings.Trim(leftSide, "\"' "))
	val = strings.Trim(val, "\"' ")

	// 1. Role matching: node.role == worker / gbnt.node.role=worker / manager
	if leftSide == "node.role" || leftSide == "node.labels.node.role" || leftSide == "node.labels.gbnt.node.role" || leftSide == "gbnt.node.role" {
		isMatch := strings.EqualFold(node.Role, val) || strings.EqualFold(node.Labels["gbnt.node.role"], val)
		return isMatch, true
	}

	// 2. Hostname / ID / IP pinning: node.hostname == ... / gbnt.node.hostname=...
	if leftSide == "node.hostname" || leftSide == "gbnt.node.hostname" || leftSide == "node.labels.gbnt.node.hostname" || leftSide == "node.id" || leftSide == "gbnt.node.id" {
		isMatch := strings.EqualFold(node.Labels["gbnt.node.hostname"], val) || strings.EqualFold(node.ID, val) || strings.EqualFold(node.IP, val)
		return isMatch, true
	}

	// 3. GPU Hardware Affinity: gbnt.node.gpu=nvidia / node.gpu == nvidia
	if leftSide == "gbnt.node.gpu" || leftSide == "node.gpu" || leftSide == "node.labels.gbnt.node.gpu" {
		isMatch := strings.EqualFold(node.Labels["gbnt.node.gpu"], val) || strings.EqualFold(node.Labels["gpu"], val)
		return isMatch, true
	}

	// 4. CPU Architecture: gbnt.node.arch=arm64 / node.arch == amd64
	if leftSide == "gbnt.node.arch" || leftSide == "node.arch" || leftSide == "node.labels.gbnt.node.arch" {
		isMatch := strings.EqualFold(node.Labels["gbnt.node.arch"], val) || strings.EqualFold(node.Labels["arch"], val)
		return isMatch, true
	}

	// 5. Zone Affinity: gbnt.node.zone=europe-1 / node.zone == ...
	if leftSide == "gbnt.node.zone" || leftSide == "node.zone" || leftSide == "node.labels.gbnt.node.zone" {
		isMatch := strings.EqualFold(node.Labels["gbnt.node.zone"], val) || strings.EqualFold(node.Labels["zone"], val)
		return isMatch, true
	}

	// 6. Runtime Capability Affinity: gbnt.node.runtime.unikernel=true, gbnt.node.runtime.docker=true, gbnt.node.unikernel.kvm=true
	if leftSide == "gbnt.node.runtime.unikernel" || leftSide == "node.runtime.unikernel" || leftSide == "node.labels.gbnt.node.runtime.unikernel" {
		nodeVal, exists := node.Labels["gbnt.node.runtime.unikernel"]
		if !exists {
			// Legacy/test nodes without runtime labels are skipped only if explicit constraint requires true
			return false, true
		}
		return strings.EqualFold(nodeVal, val), true
	}
	if leftSide == "gbnt.node.runtime.docker" || leftSide == "node.runtime.docker" || leftSide == "node.labels.gbnt.node.runtime.docker" {
		nodeVal, exists := node.Labels["gbnt.node.runtime.docker"]
		if !exists {
			// Default nodes are Docker-capable unless explicitly false
			return strings.EqualFold("true", val), true
		}
		return strings.EqualFold(nodeVal, val), true
	}
	if leftSide == "gbnt.node.unikernel.kvm" || leftSide == "node.unikernel.kvm" || leftSide == "node.labels.gbnt.node.unikernel.kvm" {
		nodeVal, exists := node.Labels["gbnt.node.unikernel.kvm"]
		if !exists {
			return false, true
		}
		return strings.EqualFold(nodeVal, val), true
	}
	if leftSide == "gbnt.node.unikernel.driver" || leftSide == "node.unikernel.driver" || leftSide == "node.labels.gbnt.node.unikernel.driver" {
		nodeVal := node.Labels["gbnt.node.unikernel.driver"]
		return strings.EqualFold(nodeVal, val), true
	}

	// Skip non-node metadata directives (e.g. ingress.host, stack.name, gbnt.caddy.port, gbnt.placement.strategy)
	if !strings.HasPrefix(leftSide, "node.labels.") && !strings.HasPrefix(leftSide, "gbnt.node.") {
		return true, false
	}

	key := strings.TrimPrefix(leftSide, "node.labels.")
	key = strings.TrimPrefix(key, "gbnt.node.")
	nodeVal, exists := node.Labels[key]
	if !exists {
		nodeVal, exists = node.Labels["gbnt.node."+key]
	}
	if !exists {
		return false, true
	}
	return strings.EqualFold(nodeVal, val), true
}

// SelectOptimalNodeForStack selects a single host node for an entire Docker Compose stack.
// Gubernator balances STACKS across cluster nodes (not individual containers).
// All containers belonging to the same stack run together on this single host.
func SelectOptimalNodeForStack(constraints []string, targetNode string) (*db.Node, error) {
	// 1. Explicit target node requested (e.g. from UI dropdown or CLI flag)
	if targetNode != "" && targetNode != "auto" {
		var n db.Node
		if err := db.DB.First(&n, "id = ? OR ip = ?", targetNode, targetNode).Error; err == nil {
			if n.Status == "active" || n.Status == "ready" {
				return &n, nil
			}
			return nil, fmt.Errorf("requested node %s is not active (status: %s)", targetNode, n.Status)
		}
		return nil, fmt.Errorf("requested node %s not found in cluster", targetNode)
	}

	// 2. Query all healthy candidate nodes (excluding drain, pause, maintenance)
	var allNodes []db.Node
	if err := db.DB.Where("status IN ?", []string{"active", "ready"}).Find(&allNodes).Error; err != nil || len(allNodes) == 0 {
		return nil, fmt.Errorf("no active or ready cluster nodes available for scheduling")
	}
	monitor.PopulateNodeMetrics(allNodes)

	// 3. Count active STACKS and tasks per candidate node to balance stacks across hosts
	type nodeWithStackLoad struct {
		node       db.Node
		stackCount int64
		taskCount  int64
	}
	var workerLoads []nodeWithStackLoad
	var managerLoads []nodeWithStackLoad

	for _, n := range allNodes {
		var stackCount int64
		db.DB.Model(&db.Stack{}).Where("node_id = ?", n.ID).Count(&stackCount)

		var taskCount int64
		db.DB.Model(&db.Task{}).Where("node_id = ? AND status IN ?", n.ID, []string{"running", "pending", "pulling", "starting"}).Count(&taskCount)

		nl := nodeWithStackLoad{
			node:       n,
			stackCount: stackCount,
			taskCount:  taskCount,
		}

		if strings.ToLower(n.Role) == "manager" {
			managerLoads = append(managerLoads, nl)
		} else {
			workerLoads = append(workerLoads, nl)
		}
	}

	// Sort workers: avoid nodes under critical disk pressure (DiskPercent >= 90.0 or free < 1GB)
	sort.SliceStable(workerLoads, func(a, b int) bool {
		aFull := workerLoads[a].node.DiskPercent >= 90.0 || (workerLoads[a].node.DiskTotalBytes > 0 && workerLoads[a].node.DiskFreeBytes < 1024*1024*1024)
		bFull := workerLoads[b].node.DiskPercent >= 90.0 || (workerLoads[b].node.DiskTotalBytes > 0 && workerLoads[b].node.DiskFreeBytes < 1024*1024*1024)
		if aFull != bFull {
			return !aFull // Prefer nodes with available disk capacity
		}
		if workerLoads[a].stackCount != workerLoads[b].stackCount {
			return workerLoads[a].stackCount < workerLoads[b].stackCount
		}
		return workerLoads[a].taskCount < workerLoads[b].taskCount
	})

	// Sort managers ascending
	sort.SliceStable(managerLoads, func(a, b int) bool {
		aFull := managerLoads[a].node.DiskPercent >= 90.0 || (managerLoads[a].node.DiskTotalBytes > 0 && managerLoads[a].node.DiskFreeBytes < 1024*1024*1024)
		bFull := managerLoads[b].node.DiskPercent >= 90.0 || (managerLoads[b].node.DiskTotalBytes > 0 && managerLoads[b].node.DiskFreeBytes < 1024*1024*1024)
		if aFull != bFull {
			return !aFull
		}
		if managerLoads[a].stackCount != managerLoads[b].stackCount {
			return managerLoads[a].stackCount < managerLoads[b].stackCount
		}
		return managerLoads[a].taskCount < managerLoads[b].taskCount
	})

	// Workers ALWAYS prioritized over Manager
	var orderedNodes []db.Node
	for _, wl := range workerLoads {
		orderedNodes = append(orderedNodes, wl.node)
	}
	for _, ml := range managerLoads {
		orderedNodes = append(orderedNodes, ml.node)
	}

	// 4. Constraint matching with Worker-First priority and Least-Loaded Stack Spread
	// Note: If constraints include gbnt.node.runtime.unikernel=true and no node explicitly advertises it
	// (e.g. minimal cluster or test fixture without runtime labels), fall back to non-explicitly-disabled nodes.
	hasExplicitUnikernelConstraint := false
	for _, c := range constraints {
		if strings.Contains(strings.ToLower(c), "gbnt.node.runtime.unikernel") {
			hasExplicitUnikernelConstraint = true
			break
		}
	}

	for _, node := range orderedNodes {
		matchesAll := true
		for _, constraint := range constraints {
			matched, isNodeConstraint := matchSingleNodeConstraint(&node, constraint)
			if isNodeConstraint && !matched {
				matchesAll = false
				break
			}
		}

		if matchesAll {
			return &node, nil
		}
	}

	if hasExplicitUnikernelConstraint {
		for _, node := range orderedNodes {
			if strings.EqualFold(node.Labels["gbnt.node.runtime.unikernel"], "false") {
				continue
			}
			matchesOthers := true
			for _, constraint := range constraints {
				if strings.Contains(strings.ToLower(constraint), "gbnt.node.runtime.unikernel") {
					continue
				}
				matched, isNodeConstraint := matchSingleNodeConstraint(&node, constraint)
				if isNodeConstraint && !matched {
					matchesOthers = false
					break
				}
			}
			if matchesOthers {
				return &node, nil
			}
		}
	}

	return nil, fmt.Errorf("no active cluster node matches all stack placement constraints: %v", constraints)
}

// MigrateStack moves an entire stack atomically from its current host to targetNodeID.
func MigrateStack(stackID string, targetNodeID string) (*db.Stack, error) {
	var stack db.Stack
	if err := db.DB.Where("id = ? OR name = ?", stackID, stackID).First(&stack).Error; err != nil {
		return nil, fmt.Errorf("stack not found: %s", stackID)
	}

	var targetNode *db.Node
	if targetNodeID == "" || targetNodeID == "auto" {
		// Pick an optimal active node other than the current node
		var services []db.Service
		db.DB.Where("stack_id = ?", stack.ID).Find(&services)
		var constraints []string
		for _, s := range services {
			constraints = append(constraints, s.Constraints...)
		}
		var err error
		targetNode, err = SelectOptimalNodeForStack(constraints, "auto")
		if err != nil {
			return nil, fmt.Errorf("auto-migration failed: %w", err)
		}
	} else {
		var n db.Node
		if err := db.DB.First(&n, "id = ? OR ip = ?", targetNodeID, targetNodeID).Error; err != nil {
			return nil, fmt.Errorf("target node %s not found", targetNodeID)
		}
		if n.Status != "active" && n.Status != "ready" {
			return nil, fmt.Errorf("target node %s is not active (status: %s)", n.ID, n.Status)
		}
		targetNode = &n
	}

	slog.Info("migrating stack atomically to target node", "stack", stack.Name, "old_node", stack.NodeID, "new_node", targetNode.ID)

	// 1. Stop and remove all existing containers/tasks for this stack
	StopStackContainers(stack.ID)

	// 2. Update stack.NodeID in DB
	stack.NodeID = targetNode.ID
	db.DB.Model(&stack).Update("node_id", targetNode.ID)

	// 3. Reschedule all services onto targetNode.ID
	var services []db.Service
	db.DB.Where("stack_id = ?", stack.ID).Find(&services)
	for _, svc := range services {
		db.DB.Where("service_id = ?", svc.ID).Delete(&db.Task{})
		target := targetNode.ID
		if !isUserChosenNode(targetNodeID) {
			target = storage.PlacementTarget(&svc, "", target)
		}
		ScheduleService(&svc, target)
	}

	// 4. Regenerate DNS & Caddy routes
	aqueducts.GenerateAllAsync()

	return &stack, nil
}

// StackMigrateHandler migrates an entire stack atomically to a new host via REST API.
func StackMigrateHandler(c *gin.Context) {
	id := c.Param("id")
	var req struct {
		TargetNode string `json:"target_node"`
	}
	if err := c.ShouldBindJSON(&req); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": "invalid request body"})
		return
	}

	stack, err := MigrateStack(id, req.TargetNode)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}

	c.JSON(http.StatusOK, gin.H{
		"status":      "migrated",
		"stack_id":    stack.ID,
		"stack_name":  stack.Name,
		"target_node": stack.NodeID,
	})
}

// ScheduleService assigns desired replicas of a service to cluster nodes.
func ScheduleService(service *db.Service, targetNode string) {
	ScheduleServiceWithSpread(service, targetNode, false)
}

// ScheduleServiceWithSpread assigns desired replicas of a service to cluster nodes,
// supporting anti-affinity spread across distinct Centurion nodes.
func ScheduleServiceWithSpread(service *db.Service, targetNode string, spread bool) {
	assignedNodeIDs := make(map[string]int)
	for i := 0; i < service.DesiredReplicas; i++ {
		ScheduleSingleReplicaWithSpread(service, targetNode, spread, assignedNodeIDs)
	}
}

// ScheduleSingleReplica assigns one replica of a service to the optimal cluster node.
func ScheduleSingleReplica(service *db.Service, targetNode string) *db.Task {
	return ScheduleSingleReplicaWithSpread(service, targetNode, false, make(map[string]int))
}

// ScheduleSingleReplicaWithSpread assigns one replica of a service to a cluster node,
// respecting hardware affinity (GPU, arch, role), host constraints, and anti-affinity spread.
func ScheduleSingleReplicaWithSpread(service *db.Service, targetNode string, spread bool, assignedNodeIDs map[string]int) *db.Task {
	return scheduleTaskInternal(service, targetNode, spread, assignedNodeIDs, "", 0, "", nil)
}

// ScheduleRolloutTask atomically registers volume and service overrides BEFORE inserting the pending task row,
// preventing the executor from racing and launching the container with stale volumes or service spec.
func ScheduleRolloutTask(service *db.Service, targetNode string, slot string, revision int, trafficState string, volOverrides map[string]string) *db.Task {
	return scheduleTaskInternal(service, targetNode, false, make(map[string]int), slot, revision, trafficState, volOverrides)
}

func scheduleTaskInternal(service *db.Service, targetNode string, spread bool, assignedNodeIDs map[string]int, slot string, revision int, trafficState string, volOverrides map[string]string) *db.Task {
	var selectedNode *db.Node
	var dataWait string // why a required service cannot start yet

	if targetNode != "" && targetNode != "auto" {
		var n db.Node
		if err := db.DB.First(&n, "id = ? OR ip = ?", targetNode, targetNode).Error; err == nil {
			// Check if targeted node is not in pause/drain/no_schedule status
			if n.Status == "active" || n.Status == "ready" {
				selectedNode = &n
			}
		}
	}

	if selectedNode == nil {
		var allNodes []db.Node
		// Fetch all active or ready nodes (excluding drain, pause, no_schedule, maintenance)
		db.DB.Where("status IN ?", []string{"active", "ready"}).Find(&allNodes)

		type candidateNode struct {
			node            db.Node
			serviceReplicas int
			totalTaskLoad   int64
			isManager       bool
		}

		var candidates []candidateNode

		for _, node := range allNodes {
			matchesAll := true
			for _, constraint := range service.Constraints {
				matched, isNodeConstraint := matchSingleNodeConstraint(&node, constraint)
				if isNodeConstraint && !matched {
					matchesAll = false
					break
				}
			}

			// Enforce runtime compatibility for unikernel services
			if matchesAll && service.Runtime == db.RuntimeUnikernel {
				if strings.EqualFold(node.Labels["gbnt.node.runtime.unikernel"], "false") {
					// Only exclude explicitly disabled nodes if at least one active node is not disabled
					hasEnabled := false
					for _, cand := range allNodes {
						if !strings.EqualFold(cand.Labels["gbnt.node.runtime.unikernel"], "false") {
							hasEnabled = true
							break
						}
					}
					if hasEnabled {
						matchesAll = false
					}
				}
				if matchesAll && service.UnikernelConfig != nil && service.UnikernelConfig.KVM == "true" {
					hasKVMNode := false
					for _, cand := range allNodes {
						if strings.EqualFold(cand.Labels["gbnt.node.unikernel.kvm"], "true") {
							hasKVMNode = true
							break
						}
					}
					if hasKVMNode && !strings.EqualFold(node.Labels["gbnt.node.unikernel.kvm"], "true") {
						matchesAll = false
					}
				}
			}

			if !matchesAll {
				continue
			}

			var totalLoad int64
			db.DB.Model(&db.Task{}).Where("node_id = ? AND status IN ?", node.ID, []string{"running", "pending", "pulling", "starting"}).Count(&totalLoad)

			var svcTaskCount int64
			db.DB.Model(&db.Task{}).Where("service_id = ? AND node_id = ? AND status != 'dead'", service.ID, node.ID).Count(&svcTaskCount)
			inMemoryReplicas := assignedNodeIDs[node.ID]
			totalSvcReplicas := int(svcTaskCount) + inMemoryReplicas

			candidates = append(candidates, candidateNode{
				node:            node,
				serviceReplicas: totalSvcReplicas,
				totalTaskLoad:   totalLoad,
				isManager:       strings.ToLower(node.Role) == "manager",
			})
		}

		eligible := make([]db.Node, 0, len(candidates))
		for _, c := range candidates {
			eligible = append(eligible, c.node)
		}
		dataNode, wait := storage.Place(service, slot, eligible)

		if dataNode != nil {
			selectedNode = dataNode
		} else if wait != "" {
			dataWait = wait
		} else if len(candidates) > 0 {
			sort.SliceStable(candidates, func(a, b int) bool {
				// 0. If unikernel service, prefer nodes explicitly advertising unikernel capability
				if service.Runtime == db.RuntimeUnikernel {
					aUK := strings.EqualFold(candidates[a].node.Labels["gbnt.node.runtime.unikernel"], "true")
					bUK := strings.EqualFold(candidates[b].node.Labels["gbnt.node.runtime.unikernel"], "true")
					if aUK != bUK {
						return aUK
					}
				}
				// 1. If spread is enabled, prioritize nodes with fewer replicas of THIS service (anti-affinity)
				if spread {
					if candidates[a].serviceReplicas != candidates[b].serviceReplicas {
						return candidates[a].serviceReplicas < candidates[b].serviceReplicas
					}
				}
				// 2. Prioritize Workers before Manager
				if candidates[a].isManager != candidates[b].isManager {
					return !candidates[a].isManager && candidates[b].isManager
				}
				// 3. Least loaded node first (total tasks)
				return candidates[a].totalTaskLoad < candidates[b].totalTaskLoad
			})

			selectedNode = &candidates[0].node
		}
	}

	taskRuntime := service.Runtime
	if taskRuntime == "" {
		taskRuntime = db.RuntimeDocker
	}

	if selectedNode != nil {
		assignedNodeIDs[selectedNode.ID]++
		taskID := uuid.New().String()
		if len(volOverrides) > 0 {
			rollout.SetTaskVolumeOverrides(taskID, volOverrides)
		}
		if slot != "" || revision > 0 || len(volOverrides) > 0 {
			rollout.SetTaskServiceOverride(taskID, *service)
		}
		task := db.Task{
			ID:                taskID,
			ServiceID:         service.ID,
			NodeID:            selectedNode.ID,
			Runtime:           taskRuntime,
			Status:            "pending", // executor will pick this up
			Slot:              slot,
			Revision:          revision,
			TrafficState:      trafficState,
			CpuLimit:          service.CpuLimit,
			MemoryLimit:       service.MemoryLimit,
			CpuReservation:    service.CpuReservation,
			MemoryReservation: service.MemoryReservation,
		}
		db.DB.Create(&task)
		slog.Info("scheduled service replica", "service", service.Name, "runtime", taskRuntime, "task_id", task.ID[:8], "node_id", selectedNode.ID, "node_ip", selectedNode.IP, "spread", spread)
		return &task
	}

	reason := dataWait
	if reason == "" {
		reason = "No suitable node found for placement constraints"
	}
	slog.Warn("could not find suitable node for service", "service", service.Name, "constraints", service.Constraints, "reason", reason)
	task := db.Task{
		ID:                uuid.New().String(),
		ServiceID:         service.ID,
		NodeID:            "none",
		Runtime:           taskRuntime,
		Status:            "dead",
		CpuLimit:          service.CpuLimit,
		MemoryLimit:       service.MemoryLimit,
		CpuReservation:    service.CpuReservation,
		MemoryReservation: service.MemoryReservation,
		Error:             reason,
	}
	db.DB.Create(&task)
	return &task
}
