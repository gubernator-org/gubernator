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
	revToFlag       int
	revStrategyFlag string
	revPinDigests   bool
	gitBranchFlag   string
	gitNoRedeploy   bool

	gitCredName   string
	gitCredType   string
	gitCredUser   string
	gitCredSecret string
	gitTestRepo   string
	gitTestBranch string
	gitTestAuth   string
)

var stackHistoryCmd = &cobra.Command{
	Use:   "history [stack]",
	Short: "List immutable revision history for a stack (rollback / rollforward)",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		resp, err := DoAPIRequest("GET", "/v1/stack/"+args[0]+"/revisions", nil)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			b, _ := io.ReadAll(resp.Body)
			fmt.Fprintf(os.Stderr, "Failed (%d): %s\n", resp.StatusCode, string(b))
			os.Exit(1)
		}
		var data struct {
			StackName       string `json:"stack_name"`
			CurrentRevision int    `json:"current_revision"`
			LatestRevision  int    `json:"latest_revision"`
			ActiveSlot      string `json:"active_slot"`
			RolloutStatus   string `json:"rollout_status"`
			PreviewHost     string `json:"preview_host"`
			HasStandby      bool   `json:"has_standby"`
			Revisions       []struct {
				RevisionNumber int    `json:"revision_number"`
				ParentRevision int    `json:"parent_revision"`
				Strategy       string `json:"strategy"`
				Slot           string `json:"slot"`
				Status         string `json:"status"`
				TriggerSource  string `json:"trigger_source"`
				Actor          string `json:"actor"`
				CreatedAt      string `json:"created_at"`
				GitSnapshots   []struct {
					CommitSHA string `json:"commit_sha"`
				} `json:"git_snapshots"`
			} `json:"revisions"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&data); err != nil {
			fmt.Fprintf(os.Stderr, "Decode error: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("Stack: %s | Current: v%d | Latest: v%d | Slot: %s | Rollout: %s | Warm Standby: %v\n",
			data.StackName, data.CurrentRevision, data.LatestRevision, data.ActiveSlot, data.RolloutStatus, data.HasStandby)
		if data.PreviewHost != "" {
			fmt.Printf("Preview URL: https://%s\n", data.PreviewHost)
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 3, ' ', 0)
		fmt.Fprintln(w, "REV\tSTATUS\tSTRATEGY\tSLOT\tTRIGGER\tGIT\tACTOR\tCREATED")
		for _, r := range data.Revisions {
			marker := fmt.Sprintf("v%d", r.RevisionNumber)
			if r.RevisionNumber == data.CurrentRevision {
				marker = "*" + marker
			}
			gitCol := "-"
			if len(r.GitSnapshots) > 0 && len(r.GitSnapshots[0].CommitSHA) >= 7 {
				gitCol = r.GitSnapshots[0].CommitSHA[:7]
			}
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
				marker, r.Status, r.Strategy, r.Slot, r.TriggerSource, gitCol, r.Actor, r.CreatedAt)
		}
		_ = w.Flush()
	},
}

func makeNavigateCmd(direction, shortDesc string) *cobra.Command {
	c := &cobra.Command{
		Use:   direction + " [stack]",
		Short: shortDesc,
		Args:  cobra.ExactArgs(1),
		Run: func(cmd *cobra.Command, args []string) {
			payload := map[string]interface{}{
				"to_revision": revToFlag,
				"strategy":    revStrategyFlag,
				"pin_digests": revPinDigests,
			}
			body, _ := json.Marshal(payload)
			resp, err := DoAPIRequest("POST", "/v1/stack/"+args[0]+"/"+direction, bytes.NewBuffer(body))
			if err != nil {
				fmt.Fprintf(os.Stderr, "Error: %v\n", err)
				os.Exit(1)
			}
			defer func() { _ = resp.Body.Close() }()
			b, _ := io.ReadAll(resp.Body)
			if resp.StatusCode != http.StatusOK {
				fmt.Fprintf(os.Stderr, "%s failed (%d): %s\n", direction, resp.StatusCode, string(b))
				os.Exit(1)
			}
			var res map[string]interface{}
			_ = json.Unmarshal(b, &res)
			fmt.Printf("✅ %v\n", res["message"])
		},
	}
	c.Flags().IntVar(&revToFlag, "to", 0, "Target revision number (default: previous/next)")
	c.Flags().StringVar(&revStrategyFlag, "strategy", "", "Rollout strategy override (blue-green, rolling, recreate)")
	c.Flags().BoolVar(&revPinDigests, "pin-digests", false, "Pin exact recorded image digests (sha256)")
	return c
}

var stackPromoteCmd = &cobra.Command{
	Use:   "promote [stack]",
	Short: "Promote a Blue-Green preview slot awaiting manual approval to production",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		postSimpleStackAction(args[0], "promote")
	},
}

var stackAbortCmd = &cobra.Command{
	Use:   "abort [stack]",
	Short: "Abort an awaiting_promotion or paused rollout without touching production",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		postSimpleStackAction(args[0], "abort")
	},
}

var stackPruneStandbyCmd = &cobra.Command{
	Use:   "prune-standby [stack]",
	Short: "Stop and remove warm standby containers kept for instant rollback",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		postSimpleStackAction(args[0], "prune-standby")
	},
}

func postSimpleStackAction(stack, action string) {
	resp, err := DoAPIRequest("POST", "/v1/stack/"+stack+"/"+action, nil)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
	defer func() { _ = resp.Body.Close() }()
	b, _ := io.ReadAll(resp.Body)
	if resp.StatusCode != http.StatusOK {
		fmt.Fprintf(os.Stderr, "Failed (%d): %s\n", resp.StatusCode, string(b))
		os.Exit(1)
	}
	fmt.Printf("✅ %s completed: %s\n", action, string(b))
}

var stackUpdatesCmd = &cobra.Command{
	Use:   "updates [stack]",
	Short: "Run 3-layer update check (Compose, Image Digests, Git Volumes)",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		resp, err := DoAPIRequest("GET", "/v1/stack/"+args[0]+"/updates", nil)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK {
			fmt.Fprintf(os.Stderr, "Failed (%d): %s\n", resp.StatusCode, string(b))
			os.Exit(1)
		}
		var pretty bytes.Buffer
		if json.Indent(&pretty, b, "", "  ") == nil {
			fmt.Println(pretty.String())
		} else {
			fmt.Println(string(b))
		}
	},
}

var stackGitSyncCmd = &cobra.Command{
	Use:   "git-sync [stack]",
	Short: "Sync Git-backed volumes for a stack and apply rollout or post_reload",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		redeploy := !gitNoRedeploy
		body, _ := json.Marshal(map[string]interface{}{
			"branch":   gitBranchFlag,
			"strategy": revStrategyFlag,
			"redeploy": redeploy,
		})
		resp, err := DoAPIRequest("POST", "/v1/stack/"+args[0]+"/git-sync", bytes.NewBuffer(body))
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK {
			fmt.Fprintf(os.Stderr, "git-sync failed (%d): %s\n", resp.StatusCode, string(b))
			os.Exit(1)
		}
		fmt.Printf("✅ %s\n", string(b))
	},
}

var gitCmd = &cobra.Command{
	Use:   "git",
	Short: "Manage encrypted Git credentials and test repository connectivity",
}

var gitCredCmd = &cobra.Command{
	Use:   "cred",
	Short: "Manage Git credentials stored encrypted in the Gubernator Vault",
}

var gitCredLsCmd = &cobra.Command{
	Use:   "ls",
	Short: "List Git credential aliases",
	Run: func(cmd *cobra.Command, args []string) {
		resp, err := DoAPIRequest("GET", "/v1/git/credentials", nil)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		defer func() { _ = resp.Body.Close() }()
		var creds []struct {
			ID         string `json:"id"`
			Name       string `json:"name"`
			AuthType   string `json:"auth_type"`
			Username   string `json:"username"`
			SecretHint string `json:"secret_hint"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&creds); err != nil {
			fmt.Fprintf(os.Stderr, "Decode error: %v\n", err)
			os.Exit(1)
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 3, ' ', 0)
		fmt.Fprintln(w, "ID\tNAME\tTYPE\tUSERNAME\tHINT")
		for _, c := range creds {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", c.ID, c.Name, c.AuthType, c.Username, c.SecretHint)
		}
		_ = w.Flush()
	},
}

var gitCredAddCmd = &cobra.Command{
	Use:   "add",
	Short: "Store a new encrypted Git credential (PAT or SSH deploy key)",
	Run: func(cmd *cobra.Command, args []string) {
		body, _ := json.Marshal(map[string]string{
			"name":      gitCredName,
			"auth_type": gitCredType,
			"username":  gitCredUser,
			"secret":    gitCredSecret,
		})
		resp, err := DoAPIRequest("POST", "/v1/git/credentials", bytes.NewBuffer(body))
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusCreated && resp.StatusCode != http.StatusOK {
			fmt.Fprintf(os.Stderr, "Failed (%d): %s\n", resp.StatusCode, string(b))
			os.Exit(1)
		}
		fmt.Printf("✅ Git credential stored: %s\n", string(b))
	},
}

var gitCredRmCmd = &cobra.Command{
	Use:   "rm [id-or-name]",
	Short: "Delete a stored Git credential",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		resp, err := DoAPIRequest("DELETE", "/v1/git/credentials/"+args[0], nil)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			b, _ := io.ReadAll(resp.Body)
			fmt.Fprintf(os.Stderr, "Failed (%d): %s\n", resp.StatusCode, string(b))
			os.Exit(1)
		}
		fmt.Printf("✅ Deleted Git credential %s\n", args[0])
	},
}

var gitCredTestCmd = &cobra.Command{
	Use:   "test",
	Short: "Test connectivity and list branches/tags for a Git repository",
	Run: func(cmd *cobra.Command, args []string) {
		body, _ := json.Marshal(map[string]string{
			"repo":   gitTestRepo,
			"branch": gitTestBranch,
			"auth":   gitTestAuth,
		})
		resp, err := DoAPIRequest("POST", "/v1/git/test", bytes.NewBuffer(body))
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		var pretty bytes.Buffer
		if json.Indent(&pretty, b, "", "  ") == nil {
			fmt.Println(pretty.String())
		} else {
			fmt.Println(string(b))
		}
	},
}

func init() {
	stackCmd.AddCommand(stackHistoryCmd)
	stackCmd.AddCommand(makeNavigateCmd("rollback", "Roll a stack back to a previous revision"))
	stackCmd.AddCommand(makeNavigateCmd("rollforward", "Roll a stack forward to a newer revision"))
	stackCmd.AddCommand(stackPromoteCmd)
	stackCmd.AddCommand(stackAbortCmd)
	stackCmd.AddCommand(stackPruneStandbyCmd)
	stackCmd.AddCommand(stackUpdatesCmd)
	stackCmd.AddCommand(stackGitSyncCmd)

	stackGitSyncCmd.Flags().StringVar(&gitBranchFlag, "branch", "", "Override branch/tag/SHA to sync")
	stackGitSyncCmd.Flags().StringVar(&revStrategyFlag, "strategy", "", "Rollout strategy override")
	stackGitSyncCmd.Flags().BoolVar(&gitNoRedeploy, "no-redeploy", false, "Sync inplace volumes and run post_reload without recreating containers")

	rootCmd.AddCommand(gitCmd)
	gitCmd.AddCommand(gitCredCmd)
	gitCredCmd.AddCommand(gitCredLsCmd)
	gitCredCmd.AddCommand(gitCredAddCmd)
	gitCredCmd.AddCommand(gitCredRmCmd)
	gitCredCmd.AddCommand(gitCredTestCmd)

	gitCredAddCmd.Flags().StringVar(&gitCredName, "name", "", "Credential alias referenced by gbnt.git.auth")
	gitCredAddCmd.Flags().StringVar(&gitCredType, "type", "https_token", "Auth type: https_token or ssh_key")
	gitCredAddCmd.Flags().StringVar(&gitCredUser, "username", "git", "Username for https_token")
	gitCredAddCmd.Flags().StringVar(&gitCredSecret, "secret", "", "PAT token or SSH private key content")
	_ = gitCredAddCmd.MarkFlagRequired("name")
	_ = gitCredAddCmd.MarkFlagRequired("secret")

	gitCredTestCmd.Flags().StringVar(&gitTestRepo, "repo", "", "Repository URL")
	gitCredTestCmd.Flags().StringVar(&gitTestBranch, "branch", "", "Optional branch/tag to check")
	gitCredTestCmd.Flags().StringVar(&gitTestAuth, "auth", "", "Optional credential alias")
	_ = gitCredTestCmd.MarkFlagRequired("repo")
}
