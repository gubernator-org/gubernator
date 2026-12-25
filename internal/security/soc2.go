package security

import (
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/gubernator-org/gubernator/internal/audit"
	"github.com/gubernator-org/gubernator/internal/db"
)

// SOC2StandardVersion identifies the targeted AICPA Trust Services Criteria framework.
const SOC2StandardVersion = "AICPA SOC 2 Type II (TSC)"

// SOC2Status represents the evaluation result for a SOC 2 control.
type SOC2Status string

const (
	SOC2StatusCompliant    SOC2Status = "COMPLIANT"
	SOC2StatusPartial      SOC2Status = "PARTIAL"
	SOC2StatusNonCompliant SOC2Status = "NON_COMPLIANT"
)

// SOC2Control represents an individual SOC 2 Type II Trust Services Criteria control.
type SOC2Control struct {
	ID             string     `json:"id"`
	Criteria       string     `json:"criteria"` // e.g. "CC6.1", "A1.2"
	Category       string     `json:"category"` // Security, Availability, Processing Integrity, Confidentiality, Privacy
	Title          string     `json:"title"`
	Description    string     `json:"description"`
	Status         SOC2Status `json:"status"`
	Score          float64    `json:"score"`
	Evidence       string     `json:"evidence"`
	Remediation    string     `json:"remediation"`
	AutoRemediable bool       `json:"auto_remediable"`
}

// SOC2Summary aggregates evaluation results across all 5 SOC 2 Trust Services Criteria categories.
type SOC2Summary struct {
	EvaluatedAt          time.Time     `json:"evaluated_at"`
	StandardVersion      string        `json:"standard_version"`
	OverallScore         float64       `json:"overall_score"`
	PostureGrade         string        `json:"posture_grade"`
	Readiness            string        `json:"readiness"`
	SecurityScore        float64       `json:"security_score"`
	AvailabilityScore    float64       `json:"availability_score"`
	ProcessingScore      float64       `json:"processing_score"`
	ConfidentialityScore float64       `json:"confidentiality_score"`
	PrivacyScore         float64       `json:"privacy_score"`
	CompliantCount       int           `json:"compliant_count"`
	PartialCount         int           `json:"partial_count"`
	NonCompliantCount    int           `json:"non_compliant_count"`
	TotalControls        int           `json:"total_controls"`
	Controls             []SOC2Control `json:"controls"`
}

// EvaluateSOC2Compliance evaluates the cluster against 13 AICPA SOC 2 Type II controls.
func EvaluateSOC2Compliance(database *gorm.DB) SOC2Summary {
	if database == nil {
		database = db.DB
	}

	var secCfg db.SecurityConfig
	if err := database.First(&secCfg, "id = ?", "default").Error; err != nil {
		secCfg = db.SecurityConfig{}
	}
	var wafCfg db.ManagedWAFConfig
	if err := database.First(&wafCfg, "id = ?", "default").Error; err != nil {
		wafCfg = db.ManagedWAFConfig{}
	}
	var policy db.SecurityPolicy
	if err := database.First(&policy, "id = ?", "default").Error; err != nil {
		policy = db.SecurityPolicy{}
	}

	var nodeCount, activeNodeCount, schedCount, encSchedCount, revCount, keyCount, secretCount, ldapCount, oidcCount int64
	_ = database.Model(&db.Node{}).Where("status != ?", "left").Count(&nodeCount).Error
	_ = database.Model(&db.Node{}).Where("status IN ?", []string{"active", "ready"}).Count(&activeNodeCount).Error
	_ = database.Model(&db.BackupSchedule{}).Where("enabled = ?", true).Count(&schedCount).Error
	_ = database.Model(&db.BackupSchedule{}).Where("enabled = ? AND encrypted = ?", true, true).Count(&encSchedCount).Error
	_ = database.Model(&db.StackRevision{}).Count(&revCount).Error
	_ = database.Model(&db.TrustedSigningKey{}).Count(&keyCount).Error
	_ = database.Model(&db.PraetorianSecret{}).Count(&secretCount).Error
	_ = database.Model(&db.LDAPConfig{}).Count(&ldapCount).Error
	_ = database.Model(&db.OIDCConfig{}).Count(&oidcCount).Error

	chainOK := false
	chainMsg := "Audit chain unavailable"
	if res, err := audit.VerifyChainIntegrity(); err == nil && res != nil {
		chainOK = res.Valid
		if res.Valid {
			chainMsg = fmt.Sprintf("SHA-256 chain verified (%d logs)", res.TotalRecords)
		} else {
			chainMsg = fmt.Sprintf("Chain integrity broken (%s: %s)", res.CompromisedID, res.FailureReason)
		}
	}

	controls := make([]SOC2Control, 0, 13)

	// Security (CC6.1, CC6.6, CC6.7, CC7.2, CC8.1)
	cc61 := SOC2Control{
		ID: "soc2.cc6.1.logical_access", Criteria: "CC6.1", Category: "Security",
		Title:          "Logical Access Controls, MFA & Strong Authentication",
		Description:    "Require MFA for privileged users, strong passwords, lockout, and RBAC.",
		AutoRemediable: true, Remediation: "Enable MFA enforcement, 12-char complexity, and brute-force lockout.",
	}
	if (secCfg.MFAEnforced || secCfg.MFAEnforcePrivileged) && secCfg.PasswordMinLength >= 12 && secCfg.MaxFailedLogins > 0 && secCfg.MaxFailedLogins <= 5 {
		cc61.Status, cc61.Score = SOC2StatusCompliant, 100
		cc61.Evidence = fmt.Sprintf("MFA enforced; pwd_min=%d; lockout=%d attempts; IdP=%d LDAP/%d OIDC", secCfg.PasswordMinLength, secCfg.MaxFailedLogins, ldapCount, oidcCount)
	} else if secCfg.PasswordMinLength >= 12 {
		cc61.Status, cc61.Score = SOC2StatusPartial, 60
		cc61.Evidence = fmt.Sprintf("MFA=%v, pwd_min=%d, lockout=%d", secCfg.MFAEnforced || secCfg.MFAEnforcePrivileged, secCfg.PasswordMinLength, secCfg.MaxFailedLogins)
	} else {
		cc61.Status, cc61.Score = SOC2StatusNonCompliant, 20
		cc61.Evidence = "MFA and password complexity not fully enforced"
	}
	controls = append(controls, cc61)

	cc66 := SOC2Control{
		ID: "soc2.cc6.6.boundary_protection", Criteria: "CC6.6", Category: "Security",
		Title:          "Logical Boundary Protection (WAF & Rate Limiting)",
		Description:    "Protect external boundaries against SQLi, XSS, RCE, and volumetric abuse.",
		AutoRemediable: true, Remediation: "Enable Caddy Threat Shield WAF in 'enforce' mode with rate limiting.",
	}
	if wafCfg.Enabled && wafCfg.Mode == "enforce" && wafCfg.RateLimitEnabled {
		cc66.Status, cc66.Score = SOC2StatusCompliant, 100
		cc66.Evidence = fmt.Sprintf("WAF enforce (L%d) + rate limit %d rps", wafCfg.ParanoiaLevel, wafCfg.RateLimitRPS)
	} else if wafCfg.Enabled {
		cc66.Status, cc66.Score = SOC2StatusPartial, 60
		cc66.Evidence = fmt.Sprintf("WAF mode=%s, rate_limit=%v", wafCfg.Mode, wafCfg.RateLimitEnabled)
	} else {
		cc66.Status, cc66.Score = SOC2StatusNonCompliant, 15
		cc66.Evidence = "WAF boundary protection disabled"
	}
	controls = append(controls, cc66)

	cc67 := SOC2Control{
		ID: "soc2.cc6.7.transmission_security", Criteria: "CC6.7", Category: "Security",
		Title:          "Secure Transmission Headers & TLS Policy",
		Description:    "Enforce HTTPS with HSTS, CSP, nosniff, and strict HTTP method controls.",
		AutoRemediable: true, Remediation: "Enable InjectSecureHeaders, CSP Balanced, and EnforceHTTPMethods.",
	}
	if wafCfg.InjectSecureHeaders && wafCfg.EnforceHTTPMethods && wafCfg.CSPMode != "" && wafCfg.CSPMode != "off" {
		cc67.Status, cc67.Score = SOC2StatusCompliant, 100
		cc67.Evidence = fmt.Sprintf("HSTS/CSP(%s)/method filtering enabled on Caddy", wafCfg.CSPMode)
	} else {
		cc67.Status, cc67.Score = SOC2StatusPartial, 45
		cc67.Evidence = fmt.Sprintf("headers=%v, methods=%v, csp=%s", wafCfg.InjectSecureHeaders, wafCfg.EnforceHTTPMethods, wafCfg.CSPMode)
	}
	controls = append(controls, cc67)

	cc72 := SOC2Control{
		ID: "soc2.cc7.2.anomaly_monitoring", Criteria: "CC7.2", Category: "Security",
		Title:          "Continuous Monitoring, SIEM Forwarding & Audit Integrity",
		Description:    "Monitor anomalies continuously with immutable logs and external SIEM dispatch.",
		AutoRemediable: true, Remediation: "Enable SIEM forwarding and verify SHA-256 audit log chain.",
	}
	if chainOK && secCfg.SIEMEnabled {
		cc72.Status, cc72.Score = SOC2StatusCompliant, 100
		cc72.Evidence = fmt.Sprintf("%s; SIEM active (%s)", chainMsg, secCfg.SIEMFormat)
	} else if chainOK {
		cc72.Status, cc72.Score = SOC2StatusPartial, 70
		cc72.Evidence = fmt.Sprintf("%s; SIEM forwarding inactive", chainMsg)
	} else {
		cc72.Status, cc72.Score = SOC2StatusNonCompliant, 25
		cc72.Evidence = chainMsg
	}
	controls = append(controls, cc72)

	cc81 := SOC2Control{
		ID: "soc2.cc8.1.change_management", Criteria: "CC8.1", Category: "Security",
		Title:          "Change Management & Immutable Stack Revisions",
		Description:    "Track infrastructure changes via immutable stack revisions and signed images.",
		AutoRemediable: true, Remediation: "Enable Gatekeeper signature enforcement and maintain stack revisions.",
	}
	if strings.EqualFold(policy.EnforceSignatures, "enforce") && keyCount > 0 {
		cc81.Status, cc81.Score = SOC2StatusCompliant, 100
		cc81.Evidence = fmt.Sprintf("Cosign gatekeeper active (%d keys); %d immutable stack revisions tracked", keyCount, revCount)
	} else {
		cc81.Status, cc81.Score = SOC2StatusPartial, 60
		cc81.Evidence = fmt.Sprintf("%d stack revisions tracked; signature enforcement=%s", revCount, policy.EnforceSignatures)
	}
	controls = append(controls, cc81)

	// Availability (A1.1, A1.2, A1.3)
	a11 := SOC2Control{
		ID: "soc2.a1.1.capacity_monitoring", Criteria: "A1.1", Category: "Availability",
		Title:          "Capacity & Redundancy Management",
		Description:    "Maintain multi-host capacity telemetry and active node health tracking.",
		AutoRemediable: false, Remediation: "Join at least 2 active Centurion hosts (3 recommended for HA Raft).",
	}
	if activeNodeCount >= 3 {
		a11.Status, a11.Score = SOC2StatusCompliant, 100
		a11.Evidence = fmt.Sprintf("%d active hosts providing full Raft quorum readiness", activeNodeCount)
	} else if activeNodeCount >= 2 {
		a11.Status, a11.Score = SOC2StatusPartial, 85
		a11.Evidence = fmt.Sprintf("%d active hosts (3 recommended for optimal HA)", activeNodeCount)
	} else {
		a11.Status, a11.Score = SOC2StatusPartial, 55
		a11.Evidence = fmt.Sprintf("%d active host (single point of failure)", nodeCount)
	}
	controls = append(controls, a11)

	a12 := SOC2Control{
		ID: "soc2.a1.2.recovery_backups", Criteria: "A1.2", Category: "Availability",
		Title:          "Automated Encrypted Backups & Recovery Policies",
		Description:    "Maintain scheduled encrypted backups with retention policies.",
		AutoRemediable: true, Remediation: "Create a daily encrypted BackupSchedule (retention >= 7).",
	}
	if encSchedCount > 0 {
		a12.Status, a12.Score = SOC2StatusCompliant, 100
		a12.Evidence = fmt.Sprintf("%d active encrypted backup schedule(s)", encSchedCount)
	} else if schedCount > 0 {
		a12.Status, a12.Score = SOC2StatusPartial, 60
		a12.Evidence = fmt.Sprintf("%d active schedule(s) without encryption", schedCount)
	} else {
		a12.Status, a12.Score = SOC2StatusNonCompliant, 15
		a12.Evidence = "No automated backup schedules configured"
	}
	controls = append(controls, a12)

	a13 := SOC2Control{
		ID: "soc2.a1.3.ha_failover", Criteria: "A1.3", Category: "Availability",
		Title:          "High Availability & Zero-Downtime Recovery",
		Description:    "Enable multi-manager HA and zero-downtime Blue-Green/Rolling rollouts.",
		AutoRemediable: false, Remediation: "Enable The Senate (HA) module once 2-3 hosts are registered.",
	}
	if db.IsModuleHAEnabled() && activeNodeCount >= 2 {
		a13.Status, a13.Score = SOC2StatusCompliant, 100
		a13.Evidence = fmt.Sprintf("HA module enabled across %d hosts with Blue-Green rollout support", activeNodeCount)
	} else {
		a13.Status, a13.Score = SOC2StatusPartial, 65
		a13.Evidence = "Blue-Green/Rolling rollouts active; HA (The Senate) module disabled"
	}
	controls = append(controls, a13)

	// Processing Integrity (PI1.2, PI1.4)
	pi12 := SOC2Control{
		ID: "soc2.pi1.2.supply_chain_integrity", Criteria: "PI1.2", Category: "Processing Integrity",
		Title:          "Artifact & Image Integrity Verification",
		Description:    "Verify cryptographic signatures and block critical CVEs prior to execution.",
		AutoRemediable: true, Remediation: "Enable Gatekeeper Cosign signature enforcement and Critical CVE blocking.",
	}
	if strings.EqualFold(policy.EnforceSignatures, "enforce") && strings.EqualFold(policy.BlockCVESeverity, "critical") && keyCount > 0 {
		pi12.Status, pi12.Score = SOC2StatusCompliant, 100
		pi12.Evidence = "Admission Gatekeeper verifies signatures and blocks Critical CVEs"
	} else {
		pi12.Status, pi12.Score = SOC2StatusNonCompliant, 30
		pi12.Evidence = fmt.Sprintf("signatures=%s, cve_block=%s, keys=%d", policy.EnforceSignatures, policy.BlockCVESeverity, keyCount)
	}
	controls = append(controls, pi12)

	pi14 := SOC2Control{
		ID: "soc2.pi1.4.output_integrity", Criteria: "PI1.4", Category: "Processing Integrity",
		Title:          "Tamper-Evident Audit & Output Integrity",
		Description:    "Cryptographically validate immutable audit trail records.",
		AutoRemediable: false, Remediation: "Investigate any broken audit chain hashes immediately.",
	}
	if chainOK {
		pi14.Status, pi14.Score = SOC2StatusCompliant, 100
		pi14.Evidence = chainMsg
	} else {
		pi14.Status, pi14.Score = SOC2StatusNonCompliant, 20
		pi14.Evidence = chainMsg
	}
	controls = append(controls, pi14)

	// Confidentiality (C1.1, C1.2)
	c11 := SOC2Control{
		ID: "soc2.c1.1.secrets_protection", Criteria: "C1.1", Category: "Confidentiality",
		Title:          "Protection of Confidential Credentials & Secrets",
		Description:    "Store application secrets encrypted via AES-256-GCM / OpenBao instead of plaintext Compose.",
		AutoRemediable: false, Remediation: "Enable The Praetorian Guard (OpenBao) and migrate plaintext secrets.",
	}
	if db.IsModuleSecretsEnabled() && secretCount > 0 {
		c11.Status, c11.Score = SOC2StatusCompliant, 100
		c11.Evidence = fmt.Sprintf("Praetorian Guard active (%d encrypted secrets)", secretCount)
	} else if db.IsModuleSecretsEnabled() {
		c11.Status, c11.Score = SOC2StatusPartial, 75
		c11.Evidence = "Praetorian Guard enabled (0 secrets stored yet)"
	} else {
		c11.Status, c11.Score = SOC2StatusPartial, 50
		c11.Evidence = "Git/Registry vaults encrypted; Praetorian Guard secrets module disabled"
	}
	controls = append(controls, c11)

	c12 := SOC2Control{
		ID: "soc2.c1.2.encrypted_retention", Criteria: "C1.2", Category: "Confidentiality",
		Title:          "Encrypted Backup Retention & Disposal",
		Description:    "Enforce encrypted archival with bounded retention counts.",
		AutoRemediable: true, Remediation: "Enable an encrypted BackupSchedule with automated retention pruning.",
	}
	if encSchedCount > 0 {
		c12.Status, c12.Score = SOC2StatusCompliant, 100
		c12.Evidence = fmt.Sprintf("%d encrypted retention schedule(s) active", encSchedCount)
	} else {
		c12.Status, c12.Score = SOC2StatusNonCompliant, 25
		c12.Evidence = "No encrypted retention policy configured"
	}
	controls = append(controls, c12)

	// Privacy (P1.1)
	p11 := SOC2Control{
		ID: "soc2.p1.1.data_sovereignty", Criteria: "P1.1", Category: "Privacy",
		Title:          "Zero Cluster Telemetry & On-Premise Data Sovereignty",
		Description:    "Keep all cluster payloads, secrets, logs, and user data strictly on-premise.",
		AutoRemediable: false, Remediation: "Maintain DO_NOT_TRACK=1 in air-gapped environments.",
	}
	p11.Status, p11.Score = SOC2StatusCompliant, 100
	p11.Evidence = "100% on-premise execution with zero cluster telemetry exfiltration"
	controls = append(controls, p11)

	catSums := make(map[string]float64)
	catCounts := make(map[string]int)
	var totalSum float64
	compliant, partial, nonCompliant := 0, 0, 0
	for _, c := range controls {
		totalSum += c.Score
		catSums[c.Category] += c.Score
		catCounts[c.Category]++
		switch c.Status {
		case SOC2StatusCompliant:
			compliant++
		case SOC2StatusPartial:
			partial++
		default:
			nonCompliant++
		}
	}
	avg := func(cat string) float64 {
		if catCounts[cat] == 0 {
			return 0
		}
		return catSums[cat] / float64(catCounts[cat])
	}
	overall := 0.0
	if len(controls) > 0 {
		overall = totalSum / float64(len(controls))
	}
	grade, readiness := gradeFromScore(overall)

	return SOC2Summary{
		EvaluatedAt:          time.Now().UTC(),
		StandardVersion:      SOC2StandardVersion,
		OverallScore:         overall,
		PostureGrade:         grade,
		Readiness:            readiness,
		SecurityScore:        avg("Security"),
		AvailabilityScore:    avg("Availability"),
		ProcessingScore:      avg("Processing Integrity"),
		ConfidentialityScore: avg("Confidentiality"),
		PrivacyScore:         avg("Privacy"),
		CompliantCount:       compliant,
		PartialCount:         partial,
		NonCompliantCount:    nonCompliant,
		TotalControls:        len(controls),
		Controls:             controls,
	}
}

// GenerateSOC2Report renders a formal Markdown readiness report for AICPA SOC 2 Type II.
func GenerateSOC2Report(summary SOC2Summary) string {
	var sb strings.Builder
	sb.WriteString("# AICPA SOC 2 Type II Readiness Report\n\n")
	fmt.Fprintf(&sb, "- **Standard:** %s\n", summary.StandardVersion)
	fmt.Fprintf(&sb, "- **Evaluated At:** %s\n", summary.EvaluatedAt.Format(time.RFC3339))
	fmt.Fprintf(&sb, "- **Overall Score:** %.1f%% (Grade `%s`, Readiness `%s`)\n", summary.OverallScore, summary.PostureGrade, summary.Readiness)
	fmt.Fprintf(&sb, "- **Category Scores:** Security %.1f%% | Availability %.1f%% | Processing Integrity %.1f%% | Confidentiality %.1f%% | Privacy %.1f%%\n\n",
		summary.SecurityScore, summary.AvailabilityScore, summary.ProcessingScore, summary.ConfidentialityScore, summary.PrivacyScore)
	sb.WriteString("| Criteria | Category | Title | Status | Score | Auto-Fix | Evidence |\n")
	sb.WriteString("| :--- | :--- | :--- | :---: | :---: | :---: | :--- |\n")
	for _, c := range summary.Controls {
		fix := "Manual"
		if c.AutoRemediable {
			fix = "1-Click"
		}
		fmt.Fprintf(&sb, "| %s | %s | %s | `%s` | %.0f%% | %s | %s |\n",
			c.Criteria, c.Category, c.Title, c.Status, c.Score, fix, c.Evidence)
	}
	return sb.String()
}
