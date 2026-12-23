package web

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"

	"github.com/gubernator-org/gubernator/internal/auth"
	"github.com/gubernator-org/gubernator/internal/db"
	"github.com/gubernator-org/gubernator/internal/security"
)

func pcidssStatusHandler(c *gin.Context) {
	c.JSON(http.StatusOK, security.EvaluatePCIDSSCompliance(db.DB))
}

func pcidssReportHandler(c *gin.Context) {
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

func soc2StatusHandler(c *gin.Context) {
	c.JSON(http.StatusOK, security.EvaluateSOC2Compliance(db.DB))
}

func soc2ReportHandler(c *gin.Context) {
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

func complianceRemediateHandler(c *gin.Context) {
	var req struct {
		Standard  string `json:"standard"`
		ControlID string `json:"control_id"`
	}
	_ = c.ShouldBindJSON(&req)
	actor := "admin"
	if sess := auth.ExtractUserSession(c); sess != nil && sess.Username != "" {
		actor = sess.Username
	}
	res, err := security.RemediateCompliance(db.DB, req.Standard, req.ControlID, actor)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, res)
}

func complianceRemediateAllHandler(c *gin.Context) {
	actor := "admin"
	if sess := auth.ExtractUserSession(c); sess != nil && sess.Username != "" {
		actor = sess.Username
	}
	res, err := security.RemediateCompliance(db.DB, "ALL", "", actor)
	if err != nil {
		c.JSON(http.StatusInternalServerError, gin.H{"error": err.Error()})
		return
	}
	c.JSON(http.StatusOK, res)
}
