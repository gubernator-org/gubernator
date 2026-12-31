package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"text/tabwriter"

	"github.com/spf13/cobra"
)

var (
	secretScopeFlag string
	secretDescFlag  string
)

var secretCmd = &cobra.Command{
	Use:     "secret",
	Aliases: []string{"secrets", "vault"},
	Short:   "Manage encrypted secrets and OpenBao (The Praetorian Guard)",
}

var secretStatusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show Praetorian Guard module and OpenBao vault status",
	Run: func(cmd *cobra.Command, args []string) {
		resp, err := DoAPIRequest(http.MethodGet, "/v1/secrets/vault/status", nil)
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
		var st map[string]interface{}
		_ = json.Unmarshal(body, &st)
		fmt.Printf("Enabled:      %v\n", st["enabled"])
		fmt.Printf("Running:      %v\n", st["running"])
		fmt.Printf("Healthy:      %v (latency %vms, version %v)\n", st["healthy"], st["latency_ms"], st["version"])
		fmt.Printf("Internal URL: %v\n", st["internal_url"])
		fmt.Printf("Ingress URL:  %v\n", st["ingress_url"])
		fmt.Printf("Secrets:      %v\n", st["secret_count"])
		if msg, _ := st["error"].(string); msg != "" {
			fmt.Printf("Last Error:   %s\n", msg)
		}
	},
}

func toggleSecretsModule(enabled bool) {
	payload, _ := json.Marshal(map[string]bool{"enabled": enabled})
	resp, err := DoAPIRequest(http.MethodPost, "/v1/modules/secrets/toggle", bytes.NewReader(payload))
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
	if enabled {
		fmt.Println("Praetorian Guard (OpenBao) enabled and synced with CoreDNS/Caddy.")
	} else {
		fmt.Println("Praetorian Guard (OpenBao) disabled (encrypted SQLite secrets preserved).")
	}
}

var secretEnableCmd = &cobra.Command{
	Use:   "enable",
	Short: "Enable Praetorian Guard and launch OpenBao on gbnt-net",
	Run: func(cmd *cobra.Command, args []string) {
		toggleSecretsModule(true)
	},
}

var secretDisableCmd = &cobra.Command{
	Use:   "disable",
	Short: "Disable Praetorian Guard and stop OpenBao container",
	Run: func(cmd *cobra.Command, args []string) {
		toggleSecretsModule(false)
	},
}

var secretLsCmd = &cobra.Command{
	Use:   "ls",
	Short: "List encrypted secrets stored in The Praetorian Guard",
	Run: func(cmd *cobra.Command, args []string) {
		path := "/v1/secrets"
		if secretScopeFlag != "" {
			path += "?scope=" + url.QueryEscape(secretScopeFlag)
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
		var out struct {
			Secrets []struct {
				Name        string `json:"name"`
				Scope       string `json:"scope"`
				Version     int    `json:"version"`
				ValueHint   string `json:"value_hint"`
				SyncedToBao bool   `json:"synced_to_bao"`
				UpdatedAt   string `json:"updated_at"`
			} `json:"secrets"`
		}
		_ = json.Unmarshal(body, &out)
		tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		_, _ = fmt.Fprintln(tw, "NAME\tSCOPE\tVERSION\tHINT\tOPENBAO\tUPDATED")
		for _, s := range out.Secrets {
			bao := "pending"
			if s.SyncedToBao {
				bao = "synced"
			}
			_, _ = fmt.Fprintf(tw, "%s\t%s\tv%d\t%s\t%s\t%s\n", s.Name, s.Scope, s.Version, s.ValueHint, bao, s.UpdatedAt)
		}
		_ = tw.Flush()
	},
}

var secretSetCmd = &cobra.Command{
	Use:   "set <NAME> <VALUE>",
	Short: "Create or rotate an encrypted secret",
	Args:  cobra.ExactArgs(2),
	Run: func(cmd *cobra.Command, args []string) {
		payload, _ := json.Marshal(map[string]string{
			"name":        args[0],
			"value":       args[1],
			"scope":       secretScopeFlag,
			"description": secretDescFlag,
		})
		resp, err := DoAPIRequest(http.MethodPost, "/v1/secrets", bytes.NewReader(payload))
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
			Name    string `json:"name"`
			Version int    `json:"version"`
			Scope   string `json:"scope"`
		}
		_ = json.Unmarshal(body, &out)
		fmt.Printf("Secret %s (v%d, scope=%s) saved.\n", out.Name, out.Version, out.Scope)
	},
}

var secretRmCmd = &cobra.Command{
	Use:   "rm <NAME|ID>",
	Short: "Delete a secret from SQLite and OpenBao",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		resp, err := DoAPIRequest(http.MethodDelete, "/v1/secrets/"+url.PathEscape(args[0]), nil)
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
		fmt.Printf("Deleted secret %s.\n", args[0])
	},
}

var secretSyncCmd = &cobra.Command{
	Use:   "sync",
	Short: "Sync all encrypted SQLite secrets into OpenBao KV v2",
	Run: func(cmd *cobra.Command, args []string) {
		resp, err := DoAPIRequest(http.MethodPost, "/v1/secrets/vault/sync", nil)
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
		fmt.Printf("Sync completed: %s\n", string(body))
	},
}

func init() {
	secretLsCmd.Flags().StringVar(&secretScopeFlag, "scope", "", "Filter by scope (global or stack name)")
	secretSetCmd.Flags().StringVar(&secretScopeFlag, "scope", "", "Secret scope: global or stack name (default: global for a new secret, unchanged when rotating)")
	secretSetCmd.Flags().StringVar(&secretDescFlag, "desc", "", "Optional description")

	secretCmd.AddCommand(secretStatusCmd, secretEnableCmd, secretDisableCmd, secretLsCmd, secretSetCmd, secretRmCmd, secretSyncCmd)
	rootCmd.AddCommand(secretCmd)
}
