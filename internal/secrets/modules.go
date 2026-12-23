package secrets

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/gubernator-org/gubernator/internal/db"
)

// OnVaultTopologyChangedHook is registered by internal/aqueducts to regenerate
// CoreDNS hosts and Caddyfile whenever OpenBao is toggled on or off (avoids import cycles).
var OnVaultTopologyChangedHook func()

// OnCompliancePackToggledHook is registered by internal/security to invalidate cached
// compliance overview results whenever the Compliance Pack toggle changes.
var OnCompliancePackToggledHook func()

// OnHAToggledHook is registered by internal/ha to start/stop the embedded Raft engine.
var OnHAToggledHook func(enabled bool) error

// GetHARuntimeStateHook is registered by internal/ha to report live (running, role).
var GetHARuntimeStateHook func() (bool, string)

// ClusterModulesState summarizes all optional cluster modules and live runtime readiness.
type ClusterModulesState struct {
	SecretsEnabled        bool   `json:"secrets_enabled"`
	CompliancePackEnabled bool   `json:"compliance_pack_enabled"`
	HAEnabled             bool   `json:"ha_enabled"`
	HARunning             bool   `json:"ha_running"`
	HARole                string `json:"ha_role"`
	VaultRunning          bool   `json:"vault_running"`
	VaultURL              string `json:"vault_url"`
	VaultDNS              string `json:"vault_dns"`
	VaultContainerIP      string `json:"vault_container_ip"`
	SecretCount           int64  `json:"secret_count"`
	NodeCount             int64  `json:"node_count"`
	HAEligible            bool   `json:"ha_eligible"`
	HARecommended         bool   `json:"ha_recommended"`
}

func activeNodeCount() int64 {
	if db.DB == nil {
		return 0
	}
	var count int64
	_ = db.DB.Model(&db.Node{}).Where("status != ?", "left").Count(&count).Error
	return count
}

// BuildClusterModulesState computes the live state of all optional modules.
func BuildClusterModulesState() ClusterModulesState {
	secretsEnabled := db.IsModuleSecretsEnabled()
	nodeCount := activeNodeCount()
	vaultRunning := false
	vaultIP := ""
	if secretsEnabled {
		vaultRunning = IsVaultRunning()
		if vaultRunning {
			vaultIP = VaultContainerIP()
		}
	}
	haRunning := false
	haRole := "Stopped"
	if GetHARuntimeStateHook != nil {
		haRunning, haRole = GetHARuntimeStateHook()
	}
	return ClusterModulesState{
		SecretsEnabled:        secretsEnabled,
		CompliancePackEnabled: db.IsModuleCompliancePackEnabled(),
		HAEnabled:             db.IsModuleHAEnabled(),
		HARunning:             haRunning,
		HARole:                haRole,
		VaultRunning:          vaultRunning,
		VaultURL:              VaultIngressURL(),
		VaultDNS:              fmt.Sprintf("%s:%s", VaultDNSName(), VaultPort),
		VaultContainerIP:      vaultIP,
		SecretCount:           CountSecrets(),
		NodeCount:             nodeCount,
		HAEligible:            nodeCount >= 2,
		HARecommended:         nodeCount >= 3,
	}
}

// ToggleClusterModule enables or disables an optional cluster module and returns the updated state,
// an HTTP status code, and any error.
func ToggleClusterModule(module string, enabled bool) (ClusterModulesState, int, error) {
	mod := strings.ToLower(strings.TrimSpace(module))
	switch mod {
	case "secrets":
		if enabled {
			if err := EnableVault(); err != nil {
				return BuildClusterModulesState(), http.StatusInternalServerError, err
			}
			if err := db.SetClusterModuleFlag("secrets", true); err != nil {
				return BuildClusterModulesState(), http.StatusInternalServerError, err
			}
		} else {
			if err := db.SetClusterModuleFlag("secrets", false); err != nil {
				return BuildClusterModulesState(), http.StatusInternalServerError, err
			}
			_ = DisableVault()
		}
		if OnVaultTopologyChangedHook != nil {
			OnVaultTopologyChangedHook()
		}
		return BuildClusterModulesState(), http.StatusOK, nil

	case "compliance_pack":
		if err := db.SetClusterModuleFlag("compliance_pack", enabled); err != nil {
			return BuildClusterModulesState(), http.StatusInternalServerError, err
		}
		if OnCompliancePackToggledHook != nil {
			OnCompliancePackToggledHook()
		}
		return BuildClusterModulesState(), http.StatusOK, nil

	case "ha":
		if enabled {
			nodes := activeNodeCount()
			if nodes < 2 {
				return BuildClusterModulesState(), http.StatusBadRequest, fmt.Errorf(
					"High Availability (The Senate) requires at least 2 active hosts (3 recommended for Raft quorum); currently %d",
					nodes,
				)
			}
		}
		if OnHAToggledHook != nil {
			if err := OnHAToggledHook(enabled); err != nil {
				return BuildClusterModulesState(), http.StatusInternalServerError, err
			}
		}
		if err := db.SetClusterModuleFlag("ha", enabled); err != nil {
			return BuildClusterModulesState(), http.StatusInternalServerError, err
		}
		return BuildClusterModulesState(), http.StatusOK, nil

	default:
		return BuildClusterModulesState(), http.StatusBadRequest, fmt.Errorf("unknown module %q (valid: secrets, compliance_pack, ha)", module)
	}
}
