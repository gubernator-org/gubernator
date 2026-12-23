package api

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/gubernator-org/gubernator/internal/db"
	"github.com/gubernator-org/gubernator/internal/security"
)

// SecurityPCIDSSStatusHandler returns the live PCI-DSS v4.0 compliance posture.
func SecurityPCIDSSStatusHandler(c *gin.Context) {
	c.JSON(http.StatusOK, security.EvaluatePCIDSSCompliance(db.DB))
}

// SecurityPCIDSSReportHandler exports a PCI-DSS v4.0 Markdown or JSON readiness report.
func SecurityPCIDSSReportHandler(c *gin.Context) {
	summary := security.EvaluatePCIDSSCompliance(db.DB)
	ts := time.Now().UTC().Format("20060102-150405")
	if strings.EqualFold(c.Query("format"), "json") {
		c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=pcidss-v4-report-%s.json", ts))
		c.JSON(http.StatusOK, summary)
		return
	}
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=pcidss-v4-report-%s.md", ts))
	c.Data(http.StatusOK, "text/markdown; charset=utf-8", []byte(security.GeneratePCIDSSReport(summary)))
}

// SecuritySOC2StatusHandler returns the live AICPA SOC 2 Type II readiness posture.
func SecuritySOC2StatusHandler(c *gin.Context) {
	c.JSON(http.StatusOK, security.EvaluateSOC2Compliance(db.DB))
}

// SecuritySOC2ReportHandler exports a SOC 2 Type II Markdown or JSON readiness report.
func SecuritySOC2ReportHandler(c *gin.Context) {
	summary := security.EvaluateSOC2Compliance(db.DB)
	ts := time.Now().UTC().Format("20060102-150405")
	if strings.EqualFold(c.Query("format"), "json") {
		c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=soc2-type2-report-%s.json", ts))
		c.JSON(http.StatusOK, summary)
		return
	}
	c.Header("Content-Disposition", fmt.Sprintf("attachment; filename=soc2-type2-report-%s.md", ts))
	c.Data(http.StatusOK, "text/markdown; charset=utf-8", []byte(security.GenerateSOC2Report(summary)))
}

// SecurityComplianceRemediateHandler runs 1-click auto-remediation for a standard or control.
func SecurityComplianceRemediateHandler(c *gin.Context) {
	var req struct {
		Standard  string `json:"standard"`
		ControlID string `json:"control_id"`
	}
	_ = c.ShouldBindJSON(&req)
	res, err := security.RemediateCompliance(db.DB, req.Standard, req.ControlID, "api")
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, res)
}

// SecurityComplianceRemediateAllHandler applies all safe 1-click remediations across all standards.
func SecurityComplianceRemediateAllHandler(c *gin.Context) {
	res, err := security.RemediateCompliance(db.DB, "ALL", "", "api")
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, res)
}
