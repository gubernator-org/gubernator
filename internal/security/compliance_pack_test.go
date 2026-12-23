package security

import (
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"

	"github.com/gubernator-org/gubernator/internal/db"
)

func setupCompliancePackTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	database, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	if err != nil {
		t.Fatalf("open sqlite: %v", err)
	}
	if sqlDB, err := database.DB(); err == nil {
		sqlDB.SetMaxOpenConns(1)
	}
	err = database.AutoMigrate(
		&db.ClusterConfig{}, &db.Node{}, &db.Stack{}, &db.Service{}, &db.Task{},
		&db.StackRevision{}, &db.LocalUser{}, &db.LDAPConfig{}, &db.OIDCConfig{},
		&db.AuditLog{}, &db.SecurityConfig{}, &db.ManagedWAFConfig{}, &db.ManagedRouteWAF{},
		&db.WAFSecurityEvent{}, &db.SecurityPolicy{}, &db.TrustedSigningKey{},
		&db.ImageScan{}, &db.ImageVulnerability{}, &db.ImageSBOM{},
		&db.Backup{}, &db.BackupSchedule{}, &db.PraetorianSecret{},
	)
	if err != nil {
		t.Fatalf("migrate: %v", err)
	}
	database.Create(&db.ClusterConfig{
		ID:            "global",
		JoinToken:     "join-tok",
		APIToken:      "api-tok",
		ClusterDomain: "gbnt.local",
	})
	db.DB = database
	return database
}

func TestPCIDSSAndSOC2EvaluationAndReports(t *testing.T) {
	database := setupCompliancePackTestDB(t)

	pci := EvaluatePCIDSSCompliance(database)
	if pci.TotalControls != 12 {
		t.Fatalf("expected 12 PCI-DSS controls, got %d", pci.TotalControls)
	}
	pciReport := GeneratePCIDSSReport(pci)
	if !strings.Contains(pciReport, "PCI-DSS v4.0") {
		t.Errorf("PCI-DSS report missing title")
	}

	soc2 := EvaluateSOC2Compliance(database)
	if soc2.TotalControls != 13 {
		t.Fatalf("expected 13 SOC 2 controls, got %d", soc2.TotalControls)
	}
	soc2Report := GenerateSOC2Report(soc2)
	if !strings.Contains(soc2Report, "SOC 2 Type II") {
		t.Errorf("SOC 2 report missing title")
	}
}

func TestEvaluateAllComplianceAlwaysIncludesAllEightStandards(t *testing.T) {
	database := setupCompliancePackTestDB(t)

	overview := EvaluateAllCompliance(database, "TEST_ALWAYS_ON")
	if len(overview.Standards) != 8 {
		t.Fatalf("expected 8 standards always enabled, got %d", len(overview.Standards))
	}
	if overview.PCIDSS == nil || overview.SOC2 == nil {
		t.Fatalf("expected PCIDSS/SOC2 populated by default")
	}
}

func TestUniversalRemediateCompliance(t *testing.T) {
	database := setupCompliancePackTestDB(t)

	// Single control fix
	single, err := RemediateCompliance(database, "PCIDSS", "pci.req8.identify_auth", "admin")
	if err != nil {
		t.Fatalf("single control remediation failed: %v", err)
	}
	if len(single.ActionsTaken) != 1 {
		t.Fatalf("expected 1 action for single control, got %d", len(single.ActionsTaken))
	}

	// Full cluster bundle
	allRes, err := RemediateCompliance(database, "ALL", "", "admin")
	if err != nil {
		t.Fatalf("ALL remediation failed: %v", err)
	}
	if !allRes.Success || allRes.AfterOverall <= allRes.BeforeOverall-0.1 {
		t.Fatalf("expected score improvement or maintained high score: before=%.1f after=%.1f", allRes.BeforeOverall, allRes.AfterOverall)
	}
	if len(allRes.ActionsTaken) != 5 {
		t.Fatalf("expected 5 actions in ALL bundle, got %d", len(allRes.ActionsTaken))
	}
	if len(allRes.StandardsImpacted) != 8 {
		t.Fatalf("expected 8 standards impacted, got %d", len(allRes.StandardsImpacted))
	}

	var cfg db.SecurityConfig
	_ = database.First(&cfg, "id = ?", "default").Error
	if !cfg.MFAEnforced || !cfg.SIEMEnabled || cfg.PasswordMinLength < 12 {
		t.Errorf("expected hardened SecurityConfig, got %+v", cfg)
	}

	var schedCount int64
	_ = database.Model(&db.BackupSchedule{}).Where("enabled = ? AND encrypted = ?", true, true).Count(&schedCount).Error
	if schedCount == 0 {
		t.Errorf("expected encrypted BackupSchedule to be created")
	}
}
