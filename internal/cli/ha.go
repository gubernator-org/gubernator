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

var haCmd = &cobra.Command{
	Use:   "ha",
	Short: "Manage High Availability multi-manager Raft quorum (The Senate)",
}

var haStatusCmd = &cobra.Command{
	Use:   "status",
	Short: "Show The Senate Raft quorum and replication status",
	Run: func(cmd *cobra.Command, args []string) {
		resp, err := DoAPIRequest(http.MethodGet, "/v1/ha/status", nil)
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
		var st struct {
			Enabled       bool   `json:"enabled"`
			Running       bool   `json:"running"`
			Role          string `json:"role"`
			LeaderID      string `json:"leader_id"`
			LeaderAddr    string `json:"leader_addr"`
			Term          uint64 `json:"term"`
			CommitIndex   uint64 `json:"commit_index"`
			AppliedIndex  uint64 `json:"applied_index"`
			ActiveHosts   int64  `json:"active_hosts"`
			QuorumHealthy bool   `json:"quorum_healthy"`
			Warning       string `json:"warning"`
			Peers         []struct {
				ID       string `json:"id"`
				Address  string `json:"address"`
				Suffrage string `json:"suffrage"`
				IsLeader bool   `json:"is_leader"`
			} `json:"peers"`
		}
		_ = json.Unmarshal(body, &st)
		fmt.Printf("Enabled:  %v | Running: %v | Role: %s | Quorum Healthy: %v\n", st.Enabled, st.Running, st.Role, st.QuorumHealthy)
		fmt.Printf("Leader:   %s (%s)\n", st.LeaderID, st.LeaderAddr)
		fmt.Printf("Term:     %d | Commit: %d | Applied: %d | Active Hosts: %d\n", st.Term, st.CommitIndex, st.AppliedIndex, st.ActiveHosts)
		if st.Warning != "" {
			fmt.Printf("Notice:   %s\n", st.Warning)
		}
		if len(st.Peers) > 0 {
			fmt.Println()
			tw := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
			_, _ = fmt.Fprintln(tw, "ID\tADDRESS\tSUFFRAGE\tLEADER")
			for _, p := range st.Peers {
				_, _ = fmt.Fprintf(tw, "%s\t%s\t%s\t%v\n", p.ID, p.Address, p.Suffrage, p.IsLeader)
			}
			_ = tw.Flush()
		}
	},
}

func toggleHAModule(enabled bool) {
	payload, _ := json.Marshal(map[string]bool{"enabled": enabled})
	resp, err := DoAPIRequest(http.MethodPost, "/v1/modules/ha/toggle", bytes.NewReader(payload))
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
		fmt.Println("The Senate (embedded Raft HA) enabled.")
	} else {
		fmt.Println("The Senate (embedded Raft HA) disabled.")
	}
}

var haEnableCmd = &cobra.Command{
	Use:   "enable",
	Short: "Enable The Senate (requires >= 2 hosts, 3 recommended)",
	Run:   func(cmd *cobra.Command, args []string) { toggleHAModule(true) },
}

var haDisableCmd = &cobra.Command{
	Use:   "disable",
	Short: "Disable The Senate embedded Raft engine",
	Run:   func(cmd *cobra.Command, args []string) { toggleHAModule(false) },
}

var haJoinCmd = &cobra.Command{
	Use:   "join <NODE_ID> <RAFT_ADDR>",
	Short: "Add a peer Manager node as a Raft Voter",
	Args:  cobra.ExactArgs(2),
	Run: func(cmd *cobra.Command, args []string) {
		payload, _ := json.Marshal(map[string]string{"node_id": args[0], "raft_addr": args[1]})
		doHASimplePost("/v1/ha/join", payload, "Added Raft voter "+args[0])
	},
}

var haPromoteCmd = &cobra.Command{
	Use:   "promote <NODE_ID>",
	Short: "Promote a node to Manager and register as Raft voter",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		doHASimplePost("/v1/ha/promote/"+args[0], nil, "Promoted "+args[0])
	},
}

var haDemoteCmd = &cobra.Command{
	Use:   "demote <NODE_ID>",
	Short: "Demote a Manager node to Worker and remove from Raft quorum",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		doHASimplePost("/v1/ha/demote/"+args[0], nil, "Demoted "+args[0])
	},
}

var haFailoverCmd = &cobra.Command{
	Use:   "failover",
	Short: "Trigger controlled Raft leadership transfer",
	Run: func(cmd *cobra.Command, args []string) {
		doHASimplePost("/v1/ha/failover", nil, "Leadership transfer triggered.")
	},
}

var haSnapshotCmd = &cobra.Command{
	Use:   "snapshot",
	Short: "Force an immediate Raft + SQLite snapshot",
	Run:   func(cmd *cobra.Command, args []string) { doHASimplePost("/v1/ha/snapshot", nil, "Snapshot completed.") },
}

var haRecoverSingleCmd = &cobra.Command{
	Use:   "recover-single",
	Short: "Emergency single-node Raft quorum recovery",
	Run: func(cmd *cobra.Command, args []string) {
		doHASimplePost("/v1/ha/recover-single", nil, "Single-node quorum recovered.")
	},
}

func doHASimplePost(path string, body []byte, successMsg string) {
	var r io.Reader
	if body != nil {
		r = bytes.NewReader(body)
	}
	resp, err := DoAPIRequest(http.MethodPost, path, r)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
	defer func() { _ = resp.Body.Close() }()
	out, _ := io.ReadAll(resp.Body)
	if resp.StatusCode >= 400 {
		fmt.Fprintf(os.Stderr, "API error (%d): %s\n", resp.StatusCode, string(out))
		os.Exit(1)
	}
	fmt.Println(successMsg)
}

func init() {
	haCmd.AddCommand(
		haStatusCmd,
		haEnableCmd,
		haDisableCmd,
		haJoinCmd,
		haPromoteCmd,
		haDemoteCmd,
		haFailoverCmd,
		haSnapshotCmd,
		haRecoverSingleCmd,
	)
	rootCmd.AddCommand(haCmd)
}
