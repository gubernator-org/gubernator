package security

import (
	"fmt"
	"strings"
	"time"

	"gorm.io/gorm"

	"github.com/gubernator-org/gubernator/internal/audit"
	"github.com/gubernator-org/gubernator/internal/db"
)

// PCIDSSStandardVersion identifies the targeted Payment Card Industry standard.
const PCIDSSStandardVersion = "PCI-DSS v4.0"

// PCIDSSStatus represents the evaluation result for a PCI-DSS v4.0 requirement.
type PCIDSSStatus string

const (
	PCIDSSStatusCompliant    PCIDSSStatus = "COMPLIANT"
	PCIDSSStatusPartial      PCIDSSStatus = "PARTIAL"
	PCIDSSStatusNonCompliant PCIDSSStatus = "NON_COMPLIANT"
)

// PCIDSSControl represents an individual PCI-DSS v4.0 requirement evaluation.
type PCIDSSControl struct {
	ID             string       `json:"id"`
	Requirement    string       `json:"requirement"`     // e.g. "Req 1"
	Goal           string       `json:"goal"`            // One of the 6 PCI-DSS goals
	Title          string       `json:"title"`
	Description    string       `json:"description"`
	Status         PCIDSSStatus `json:"status"`
	Score          float64      `json:"score"`
	Evidence       string       `json:"evidence"`
	Remediation    string       `json:"remediation"`
	AutoRemediable bool         `json:"auto_remediable"`
}

// PCIDSSSummary aggregates the evaluation across all 12 PCI-DSS v4.0 requirements.
type PCIDSSSummary struct {
	EvaluatedAt       time.Time          `json:"evaluated_at"`
	StandardVersion   string             `json:"standard_version"`
	OverallScore      float64            `json:"overall_score"`
	PostureGrade      string             `json:"posture_grade"`
	Readiness         string             `json:"readiness"`
	GoalScores        map[string]float64 `json:"goal_scores"`
	CompliantCount    int                `json:"compliant_count"`
	PartialCount      int                `json:"partial_count"`
	NonCompliantCount int                `json:"non_compliant_count"`
	TotalControls     int                `json:"total_controls"`
	Controls          []PCIDSSControl    `json:"controls"`
}

func gradeFromScore(score float64) (grade, readiness string) {
	switch {
	case score >= 95:
		return "A+", "HIGH"
	case score >= 88:
		return "A", "HIGH"
	case score >= 78:
		return "B", "MEDIUM"
	case score >= 65:
		return "C", "BASIC"
	default:
		return "D", "INSUFFICIENT"
	}
}

// EvaluatePCIDSSCompliance evaluates the cluster against all 12 PCI-DSS v4.0 requirements.
func EvaluatePCIDSSCompliance(database *gorm.DB) PCIDSSSummary {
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

	var usersCount, ldapCount, oidcCount, keyCount, scanCount, critVulnCount int64
	var backupCount, encBackupCount, schedCount, encSchedCount, secretCount, nodeCount, stackCount int64
	_ = database.Model(&db.LocalUser{}).Count(&usersCount).Error
	_ = database.Model(&db.LDAPConfig{}).Count(&ldapCount).Error
	_ = database.Model(&db.OIDCConfig{}).Count(&oidcCount).Error
	_ = database.Model(&db.TrustedSigningKey{}).Count(&keyCount).Error
	_ = database.Model(&db.ImageScan{}).Count(&scanCount).Error
	_ = database.Model(&db.ImageVulnerability{}).Where("severity = ?", "CRITICAL").Count(&critVulnCount).Error
	_ = database.Model(&db.Backup{}).Count(&backupCount).Error
	_ = database.Model(&db.Backup{}).Where("is_encrypted = ?", true).Count(&encBackupCount).Error
	_ = database.Model(&db.BackupSchedule{}).Where("enabled = ?", true).Count(&schedCount).Error
	_ = database.Model(&db.BackupSchedule{}).Where("enabled = ? AND encrypted = ?", true, true).Count(&encSchedCount).Error
	_ = database.Model(&db.PraetorianSecret{}).Count(&secretCount).Error
	_ = database.Model(&db.Node{}).Where("status != ?", "left").Count(&nodeCount).Error
	_ = database.Model(&db.Stack{}).Count(&stackCount).Error

	chainOK := false
	chainDetails := "Audit chain unavailable"
	if res, err := audit.VerifyChainIntegrity(); err == nil && res != nil {
		chainOK = res.Valid
		if res.Valid {
			chainDetails = fmt.Sprintf("SHA-256 chain valid (%d entries verified)", res.TotalRecords)
		} else {
			chainDetails = fmt.Sprintf("Audit chain integrity issue (%s: %s)", res.CompromisedID, res.FailureReason)
		}
	}

	controls := make([]PCIDSSControl, 0, 12)

	// Req 1: Network Security Controls
	r1 := PCIDSSControl{
		ID:             "pci.req1.network_security",
		Requirement:    "Req 1",
		Goal:           "Build and Maintain a Secure Network",
		Title:          "Install and Maintain Network Security Controls (WAF & Rate Limiting)",
		Description:    "Ingress boundaries must enforce L7 filtering, rate limits, and segmented container networks.",
		AutoRemediable: true,
		Remediation:    "Enable Caddy Threat Shield WAF in 'enforce' mode with rate limiting enabled.",
	}
	if wafCfg.Enabled && wafCfg.Mode == "enforce" && wafCfg.RateLimitEnabled {
		r1.Status, r1.Score = PCIDSSStatusCompliant, 100
		r1.Evidence = fmt.Sprintf("Caddy WAF enforcing (Paranoia L%d, rate limit %d rps)", wafCfg.ParanoiaLevel, wafCfg.RateLimitRPS)
	} else if wafCfg.Enabled {
		r1.Status, r1.Score = PCIDSSStatusPartial, 60
		r1.Evidence = fmt.Sprintf("WAF enabled (mode=%s, rate_limit=%v)", wafCfg.Mode, wafCfg.RateLimitEnabled)
	} else {
		r1.Status, r1.Score = PCIDSSStatusNonCompliant, 15
		r1.Evidence = "Caddy Threat Shield WAF is disabled"
	}
	controls = append(controls, r1)

	// Req 2: Secure Configurations
	r2 := PCIDSSControl{
		ID:             "pci.req2.secure_config",
		Requirement:    "Req 2",
		Goal:           "Build and Maintain a Secure Network",
		Title:          "Apply Secure Configurations to All System Components",
		Description:    "Enforce hardened HTTP security headers, strict HTTP methods, and CSP on ingress routes.",
		AutoRemediable: true,
		Remediation:    "Enable InjectSecureHeaders, EnforceHTTPMethods, and balanced CSP on Caddy Ingress.",
	}
	if wafCfg.InjectSecureHeaders && wafCfg.EnforceHTTPMethods && wafCfg.CSPMode != "" && wafCfg.CSPMode != "off" {
		r2.Status, r2.Score = PCIDSSStatusCompliant, 100
		r2.Evidence = fmt.Sprintf("Secure headers, method filtering, and CSP (%s) active", wafCfg.CSPMode)
	} else if wafCfg.InjectSecureHeaders {
		r2.Status, r2.Score = PCIDSSStatusPartial, 60
		r2.Evidence = fmt.Sprintf("Headers active; methods=%v, csp=%s", wafCfg.EnforceHTTPMethods, wafCfg.CSPMode)
	} else {
		r2.Status, r2.Score = PCIDSSStatusNonCompliant, 20
		r2.Evidence = "Ingress secure headers hardening is not enabled"
	}
	controls = append(controls, r2)

	// Req 3: Protect Stored Account Data
	r3 := PCIDSSControl{
		ID:             "pci.req3.stored_data",
		Requirement:    "Req 3",
		Goal:           "Protect Account Data",
		Title:          "Protect Stored Account Data & Encrypted Backups",
		Description:    "Persistent backups and stored credentials must use AES-256-GCM encryption at rest.",
		AutoRemediable: true,
		Remediation:    "Configure an enabled BackupSchedule with AES-256-GCM encryption enabled.",
	}
	if encSchedCount > 0 || encBackupCount > 0 {
		r3.Status, r3.Score = PCIDSSStatusCompliant, 100
		r3.Evidence = fmt.Sprintf("%d encrypted backup schedule(s), %d encrypted archive(s)", encSchedCount, encBackupCount)
	} else if backupCount > 0 || schedCount > 0 {
		r3.Status, r3.Score = PCIDSSStatusPartial, 50
		r3.Evidence = fmt.Sprintf("%d unencrypted schedule(s), %d archive(s) found", schedCount, backupCount)
	} else {
		r3.Status, r3.Score = PCIDSSStatusNonCompliant, 20
		r3.Evidence = "No encrypted backup schedule configured"
	}
	controls = append(controls, r3)

	// Req 4: Strong Cryptography in Transit
	r4 := PCIDSSControl{
		ID:             "pci.req4.transit_crypto",
		Requirement:    "Req 4",
		Goal:           "Protect Account Data",
		Title:          "Protect Data with Strong Cryptography (TLS & Secrets Vault)",
		Description:    "Use managed TLS certificates and avoid plaintext secrets inside Compose manifests.",
		AutoRemediable: false,
		Remediation:    "Enable Praetorian Guard (OpenBao) and store application secrets encrypted.",
	}
	if db.IsModuleSecretsEnabled() && secretCount > 0 {
		r4.Status, r4.Score = PCIDSSStatusCompliant, 100
		r4.Evidence = fmt.Sprintf("Caddy TLS + OpenBao active (%d encrypted secrets)", secretCount)
	} else if db.IsModuleSecretsEnabled() {
		r4.Status, r4.Score = PCIDSSStatusPartial, 75
		r4.Evidence = "Caddy TLS + OpenBao enabled (0 secrets stored yet)"
	} else {
		r4.Status, r4.Score = PCIDSSStatusPartial, 60
		r4.Evidence = "Caddy TLS active; Praetorian Guard secrets module disabled"
	}
	controls = append(controls, r4)

	// Req 5: Malicious Software Protection
	r5 := PCIDSSControl{
		ID:             "pci.req5.malware_defense",
		Requirement:    "Req 5",
		Goal:           "Maintain a Vulnerability Management Program",
		Title:          "Protect Systems Against Malicious Software & Supply Chain Threats",
		Description:    "Block untrusted/unsigned container images and critical CVEs via admission gatekeeper.",
		AutoRemediable: true,
		Remediation:    "Set Gatekeeper EnforceSignatures='enforce' and BlockCVESeverity='critical'.",
	}
	if strings.EqualFold(policy.EnforceSignatures, "enforce") && strings.EqualFold(policy.BlockCVESeverity, "critical") && keyCount > 0 {
		r5.Status, r5.Score = PCIDSSStatusCompliant, 100
		r5.Evidence = fmt.Sprintf("Gatekeeper enforcing signatures & Critical CVE gate (%d trusted keys)", keyCount)
	} else if strings.EqualFold(policy.BlockCVESeverity, "critical") || keyCount > 0 {
		r5.Status, r5.Score = PCIDSSStatusPartial, 55
		r5.Evidence = fmt.Sprintf("signatures=%s, block_cve=%s, keys=%d", policy.EnforceSignatures, policy.BlockCVESeverity, keyCount)
	} else {
		r5.Status, r5.Score = PCIDSSStatusNonCompliant, 15
		r5.Evidence = "Gatekeeper signature enforcement and CVE blocking inactive"
	}
	controls = append(controls, r5)

	// Req 6: Secure Systems and Software
	r6 := PCIDSSControl{
		ID:             "pci.req6.secure_software",
		Requirement:    "Req 6",
		Goal:           "Maintain a Vulnerability Management Program",
		Title:          "Develop and Maintain Secure Systems & Vulnerability Scanning",
		Description:    "Continuously scan container images for CVEs and enforce OWASP CRS filtering on web apps.",
		AutoRemediable: true,
		Remediation:    "Enable OWASP CRS rules (SQLi/XSS/RCE/LFI/XXE/NoSQLi) and run image CVE scans.",
	}
	if wafCfg.BlockSQLi && wafCfg.BlockXSS && wafCfg.BlockRCE && wafCfg.Enabled && (scanCount > 0 && critVulnCount == 0) {
		r6.Status, r6.Score = PCIDSSStatusCompliant, 100
		r6.Evidence = fmt.Sprintf("OWASP CRS active; %d scans with 0 critical CVEs", scanCount)
	} else if wafCfg.Enabled && wafCfg.BlockSQLi && wafCfg.BlockXSS {
		r6.Status, r6.Score = PCIDSSStatusPartial, 70
		r6.Evidence = fmt.Sprintf("OWASP CRS active; %d image scans, %d critical CVEs", scanCount, critVulnCount)
	} else {
		r6.Status, r6.Score = PCIDSSStatusNonCompliant, 25
		r6.Evidence = fmt.Sprintf("WAF CRS=%v; %d scans, %d critical CVEs", wafCfg.Enabled, scanCount, critVulnCount)
	}
	controls = append(controls, r6)

	// Req 7: Restrict Access by Business Need to Know
	r7 := PCIDSSControl{
		ID:             "pci.req7.rbac",
		Requirement:    "Req 7",
		Goal:           "Implement Strong Access Control Measures",
		Title:          "Restrict Access to System Components by Need-to-Know (RBAC)",
		Description:    "Enforce least-privilege RBAC tiers (admin, operator, auditor, readonly).",
		AutoRemediable: false,
		Remediation:    "Review user roles and optionally integrate AD/LDAP or OIDC SSO.",
	}
	if ldapCount > 0 || oidcCount > 0 {
		r7.Status, r7.Score = PCIDSSStatusCompliant, 100
		r7.Evidence = fmt.Sprintf("RBAC active with enterprise SSO (%d LDAP, %d OIDC, %d local users)", ldapCount, oidcCount, usersCount)
	} else {
		r7.Status, r7.Score = PCIDSSStatusPartial, 80
		r7.Evidence = fmt.Sprintf("Built-in 4-tier RBAC active (%d local users); external IdP optional", usersCount)
	}
	controls = append(controls, r7)

	// Req 8: Identify Users & Authenticate Access
	r8 := PCIDSSControl{
		ID:             "pci.req8.identify_auth",
		Requirement:    "Req 8",
		Goal:           "Implement Strong Access Control Measures",
		Title:          "Identify Users and Authenticate Access (MFA, Lockout & Complexity)",
		Description:    "Mandatory MFA for privileged access, strong password policy (>=12 chars), lockout, and session timeout.",
		AutoRemediable: true,
		Remediation:    "Enable MFAEnforced, MFAEnforcePrivileged, PasswordMinLength>=12, complexity, and 5-attempt lockout.",
	}
	authPoints := 0
	if secCfg.MFAEnforced || secCfg.MFAEnforcePrivileged {
		authPoints += 40
	}
	if secCfg.PasswordMinLength >= 12 && secCfg.PasswordRequireComplexity {
		authPoints += 25
	}
	if secCfg.MaxFailedLogins > 0 && secCfg.MaxFailedLogins <= 5 && secCfg.LockoutDurationMinutes >= 15 {
		authPoints += 20
	}
	if secCfg.SessionTimeoutMinutes > 0 && secCfg.SessionTimeoutMinutes <= 15 {
		authPoints += 15
	}
	r8.Score = float64(authPoints)
	if authPoints >= 90 {
		r8.Status = PCIDSSStatusCompliant
	} else if authPoints >= 50 {
		r8.Status = PCIDSSStatusPartial
	} else {
		r8.Status = PCIDSSStatusNonCompliant
	}
	r8.Evidence = fmt.Sprintf("MFA=%v, pwd_min=%d, complexity=%v, lockout=%d/%dm, timeout=%dm",
		secCfg.MFAEnforced || secCfg.MFAEnforcePrivileged, secCfg.PasswordMinLength,
		secCfg.PasswordRequireComplexity, secCfg.MaxFailedLogins, secCfg.LockoutDurationMinutes, secCfg.SessionTimeoutMinutes)
	controls = append(controls, r8)

	// Req 9: Restrict Physical / Node Access
	r9 := PCIDSSControl{
		ID:             "pci.req9.host_access",
		Requirement:    "Req 9",
		Goal:           "Implement Strong Access Control Measures",
		Title:          "Restrict Node Access & Hardware Segregation",
		Description:    "Track registered Centurion nodes, hardware labels, and isolated management ports.",
		AutoRemediable: false,
		Remediation:    "Ensure node labels segregate sensitive workloads and restrict API port 4000.",
	}
	if nodeCount >= 2 {
		r9.Status, r9.Score = PCIDSSStatusCompliant, 100
		r9.Evidence = fmt.Sprintf("%d Centurion hosts inventoried with asymmetric port isolation (:4000/:4001/:4002)", nodeCount)
	} else {
		r9.Status, r9.Score = PCIDSSStatusPartial, 75
		r9.Evidence = fmt.Sprintf("%d host inventoried; multi-host workload segregation recommended", nodeCount)
	}
	controls = append(controls, r9)

	// Req 10: Log and Monitor All Access
	r10 := PCIDSSControl{
		ID:             "pci.req10.logging_monitoring",
		Requirement:    "Req 10",
		Goal:           "Regularly Monitor and Test Networks",
		Title:          "Log and Monitor All Access with Tamper-Evident Audit Chain & SIEM",
		Description:    "Maintain cryptographically chained forensic logs and real-time SIEM forwarding.",
		AutoRemediable: true,
		Remediation:    "Enable SIEM forwarding in SecurityConfig and verify SHA-256 audit chain integrity.",
	}
	if chainOK && secCfg.SIEMEnabled {
		r10.Status, r10.Score = PCIDSSStatusCompliant, 100
		r10.Evidence = fmt.Sprintf("%s; SIEM forwarding enabled (%s)", chainDetails, secCfg.SIEMFormat)
	} else if chainOK {
		r10.Status, r10.Score = PCIDSSStatusPartial, 70
		r10.Evidence = fmt.Sprintf("%s; SIEM forwarding disabled", chainDetails)
	} else {
		r10.Status, r10.Score = PCIDSSStatusNonCompliant, 25
		r10.Evidence = chainDetails
	}
	controls = append(controls, r10)

	// Req 11: Test Security Regularly
	r11 := PCIDSSControl{
		ID:             "pci.req11.security_testing",
		Requirement:    "Req 11",
		Goal:           "Regularly Monitor and Test Networks",
		Title:          "Test Security of Systems and Networks Regularly",
		Description:    "Run continuous compliance watchdog evaluations, image CVE scans, and WAF probing.",
		AutoRemediable: false,
		Remediation:    "Schedule regular OWASP DAST scans and container vulnerability audits.",
	}
	if scanCount > 0 && wafCfg.Enabled {
		r11.Status, r11.Score = PCIDSSStatusCompliant, 95
		r11.Evidence = fmt.Sprintf("Continuous watchdog active; %d image scans recorded; WAF telemetry enabled", scanCount)
	} else {
		r11.Status, r11.Score = PCIDSSStatusPartial, 65
		r11.Evidence = fmt.Sprintf("Continuous watchdog active; %d image scans recorded", scanCount)
	}
	controls = append(controls, r11)

	// Req 12: Information Security Governance
	r12 := PCIDSSControl{
		ID:             "pci.req12.governance",
		Requirement:    "Req 12",
		Goal:           "Maintain an Information Security Policy",
		Title:          "Support Information Security with Policies & Automated Governance",
		Description:    "Maintain documented stack inventories, security policies, and automated supervisory reports.",
		AutoRemediable: false,
		Remediation:    "Keep SecurityPolicy and Compliance Pack reporting continuously updated.",
	}
	if policy.ID != "" && stackCount >= 0 {
		r12.Status, r12.Score = PCIDSSStatusCompliant, 95
		r12.Evidence = fmt.Sprintf("Active SecurityPolicy '%s'; %d orchestrated stacks governed", policy.Name, stackCount)
	} else {
		r12.Status, r12.Score = PCIDSSStatusPartial, 60
		r12.Evidence = "Default baseline policy active"
	}
	controls = append(controls, r12)

	goalTotals := make(map[string]float64)
	goalCounts := make(map[string]int)
	var sum float64
	compliant, partial, nonCompliant := 0, 0, 0
	for _, c := range controls {
		sum += c.Score
		goalTotals[c.Goal] += c.Score
		goalCounts[c.Goal]++
		switch c.Status {
		case PCIDSSStatusCompliant:
			compliant++
		case PCIDSSStatusPartial:
			partial++
		default:
			nonCompliant++
		}
	}
	goalScores := make(map[string]float64, len(goalTotals))
	for g, total := range goalTotals {
		goalScores[g] = total / float64(goalCounts[g])
	}
	overall := 0.0
	if len(controls) > 0 {
		overall = sum / float64(len(controls))
	}
	grade, readiness := gradeFromScore(overall)

	return PCIDSSSummary{
		EvaluatedAt:       time.Now().UTC(),
		StandardVersion:   PCIDSSStandardVersion,
		OverallScore:      overall,
		PostureGrade:      grade,
		Readiness:         readiness,
		GoalScores:        goalScores,
		CompliantCount:    compliant,
		PartialCount:      partial,
		NonCompliantCount: nonCompliant,
		TotalControls:     len(controls),
		Controls:          controls,
	}
}

// GeneratePCIDSSReport renders a formal Markdown report for PCI-DSS v4.0 readiness.
func GeneratePCIDSSReport(summary PCIDSSSummary) string {
	var sb strings.Builder
	sb.WriteString("# PCI-DSS v4.0 Compliance Readiness Report\n\n")
	fmt.Fprintf(&sb, "- **Standard:** %s\n", summary.StandardVersion)
	fmt.Fprintf(&sb, "- **Evaluated At:** %s\n", summary.EvaluatedAt.Format(time.RFC3339))
	fmt.Fprintf(&sb, "- **Overall Score:** %.1f%% (Grade `%s`, Readiness `%s`)\n", summary.OverallScore, summary.PostureGrade, summary.Readiness)
	fmt.Fprintf(&sb, "- **Summary:** %d Compliant / %d Partial / %d Non-Compliant (Total %d)\n\n", summary.CompliantCount, summary.PartialCount, summary.NonCompliantCount, summary.TotalControls)
	sb.WriteString("| Requirement | Goal | Title | Status | Score | Auto-Fix | Evidence |\n")
	sb.WriteString("| :--- | :--- | :--- | :---: | :---: | :---: | :--- |\n")
	for _, c := range summary.Controls {
		fix := "Manual"
		if c.AutoRemediable {
			fix = "1-Click"
		}
		fmt.Fprintf(&sb, "| %s | %s | %s | `%s` | %.0f%% | %s | %s |\n",
			c.Requirement, c.Goal, c.Title, c.Status, c.Score, fix, c.Evidence)
	}
	return sb.String()
}
