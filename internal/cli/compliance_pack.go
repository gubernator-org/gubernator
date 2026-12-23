package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"text/tabwriter"

	"github.com/spf13/cobra"
)

var (
	complianceReportFlag   bool
	complianceFormatFlag   string
	complianceStandardFlag string
	complianceControlFlag  string
)

var pcidssCmd = &cobra.Command{
	Use:   "pcidss",
	Short: "Audit PCI-DSS v4.0 compliance posture and export readiness reports",
	Run: func(cmd *cobra.Command, args []string) {
		path := "/v1/security/pcidss/status"
		if complianceReportFlag {
			path = "/v1/security/pcidss/report?format=" + complianceFormatFlag
		}
		resp, err := DoAPIRequest(http.MethodGet, path, nil)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		defer func() { _ = resp.Body.Close() }()
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode >= 400 {
			fmt.Fprintf(os.Stderr, "API error (%d): %s\n", resp.StatusCode, string(body))
			os.Exit(1)
		}
		if complianceReportFlag {
			fmt.Println(string(body))
			return
		}
		var out struct {
			OverallScore float64 `json:"overall_score"`
			PostureGrade string  `json:"posture_grade"`
			Readiness    string  `json:"readiness"`
			Controls     []struct {
				Requirement string  `json:"requirement"`
				Title       string  `json:"title"`
				Status      string  `json:"status"`
				Score       float64 `json:"score"`
			} `json:"controls"`
		}
		_ = json.Unmarshal(body, &out)
		fmt.Printf("PCI-DSS v4.0 — Overall: %.1f%% (Grade %s, %s)\n\n", out.OverallScore, out.PostureGrade, out.Readiness)
		tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		_, _ = fmt.Fprintln(tw, "REQ\tSTATUS\tSCORE\tTITLE")
		for _, c := range out.Controls {
			_, _ = fmt.Fprintf(tw, "%s\t%s\t%.0f%%\t%s\n", c.Requirement, c.Status, c.Score, c.Title)
		}
		_ = tw.Flush()
	},
}

var soc2Cmd = &cobra.Command{
	Use:   "soc2",
	Short: "Audit AICPA SOC 2 Type II readiness posture and export reports",
	Run: func(cmd *cobra.Command, args []string) {
		path := "/v1/security/soc2/status"
		if complianceReportFlag {
			path = "/v1/security/soc2/report?format=" + complianceFormatFlag
		}
		resp, err := DoAPIRequest(http.MethodGet, path, nil)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		defer func() { _ = resp.Body.Close() }()
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode >= 400 {
			fmt.Fprintf(os.Stderr, "API error (%d): %s\n", resp.StatusCode, string(body))
			os.Exit(1)
		}
		if complianceReportFlag {
			fmt.Println(string(body))
			return
		}
		var out struct {
			OverallScore float64 `json:"overall_score"`
			PostureGrade string  `json:"posture_grade"`
			Readiness    string  `json:"readiness"`
			Controls     []struct {
				Criteria string  `json:"criteria"`
				Category string  `json:"category"`
				Title    string  `json:"title"`
				Status   string  `json:"status"`
				Score    float64 `json:"score"`
			} `json:"controls"`
		}
		_ = json.Unmarshal(body, &out)
		fmt.Printf("SOC 2 Type II — Overall: %.1f%% (Grade %s, %s)\n\n", out.OverallScore, out.PostureGrade, out.Readiness)
		tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		_, _ = fmt.Fprintln(tw, "CRITERIA\tCATEGORY\tSTATUS\tSCORE\tTITLE")
		for _, c := range out.Controls {
			_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%.0f%%\t%s\n", c.Criteria, c.Category, c.Status, c.Score, c.Title)
		}
		_ = tw.Flush()
	},
}

var complianceCmd = &cobra.Command{
	Use:   "compliance",
	Short: "Manage unified compliance governance and universal 1-click auto-remediation",
}

var complianceRemediateCmd = &cobra.Command{
	Use:   "remediate",
	Short: "Apply safe 1-click auto-remediations across one or all compliance standards",
	Run: func(cmd *cobra.Command, args []string) {
		payload, _ := json.Marshal(map[string]string{
			"standard":   complianceStandardFlag,
			"control_id": complianceControlFlag,
		})
		resp, err := DoAPIRequest(http.MethodPost, "/v1/security/compliance/remediate", bytes.NewReader(payload))
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		defer func() { _ = resp.Body.Close() }()
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode >= 400 {
			fmt.Fprintf(os.Stderr, "API error (%d): %s\n", resp.StatusCode, string(body))
			os.Exit(1)
		}
		var out struct {
			Message      string   `json:"message"`
			ActionsTaken []string `json:"actions_taken"`
		}
		_ = json.Unmarshal(body, &out)
		fmt.Println(out.Message)
		for _, a := range out.ActionsTaken {
			fmt.Printf("  - %s\n", a)
		}
	},
}

func init() {
	pcidssCmd.Flags().BoolVarP(&complianceReportFlag, "report", "r", false, "Export full readiness report")
	pcidssCmd.Flags().StringVarP(&complianceFormatFlag, "format", "f", "md", "Report format (md or json)")
	soc2Cmd.Flags().BoolVarP(&complianceReportFlag, "report", "r", false, "Export full readiness report")
	soc2Cmd.Flags().StringVarP(&complianceFormatFlag, "format", "f", "md", "Report format (md or json)")
	complianceRemediateCmd.Flags().StringVar(&complianceStandardFlag, "standard", "ALL", "Standard (ALL, PCIDSS, SOC2, NIS2, CIS, ENS, ISO27001, DORA, OWASP)")
	complianceRemediateCmd.Flags().StringVar(&complianceControlFlag, "control", "", "Optional specific control ID")

	complianceCmd.AddCommand(complianceRemediateCmd)
	rootCmd.AddCommand(pcidssCmd, soc2Cmd, complianceCmd)
}
