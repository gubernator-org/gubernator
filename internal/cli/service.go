package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/gubernator-org/gubernator/internal/db"
)

var serviceCmd = &cobra.Command{
	Use:   "service",
	Short: "Manage services",
}

var serviceLsCmd = &cobra.Command{
	Use:   "ls",
	Short: "List services",
	Run: func(cmd *cobra.Command, args []string) {
		resp, err := DoAPIRequest("GET", "/v1/service/ls", nil)
		if err != nil {
			fmt.Printf("Failed to fetch services: %v\n", err)
			return
		}
		defer func() { _ = resp.Body.Close() }()

		var services []db.Service
		_ = json.NewDecoder(resp.Body).Decode(&services)

		w := tabwriter.NewWriter(os.Stdout, 0, 0, 3, ' ', 0)
		_, _ = fmt.Fprintln(w, "ID\tNAME\tIMAGE\tREPLICAS\tSTACK")
		for _, s := range services {
			_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%d\t%s\n", s.ID[:8], s.Name, s.Image, s.DesiredReplicas, s.StackID[:8])
		}
		_ = w.Flush()
	},
}

var servicePsCmd = &cobra.Command{
	Use:   "ps [service_id]",
	Short: "List the tasks of one or more services",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		resp, err := DoAPIRequest("GET", "/v1/service/"+args[0]+"/tasks", nil)
		if err != nil {
			fmt.Printf("Failed to fetch tasks: %v\n", err)
			return
		}
		defer func() { _ = resp.Body.Close() }()

		var tasks []db.Task
		_ = json.NewDecoder(resp.Body).Decode(&tasks)

		w := tabwriter.NewWriter(os.Stdout, 0, 0, 3, ' ', 0)
		_, _ = fmt.Fprintln(w, "ID\tNODE\tSTATUS\tIP")
		for _, t := range tasks {
			_, _ = fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", t.ID[:8], t.NodeID, t.Status, t.ContainerIP)
		}
		_ = w.Flush()
	},
}

var serviceRmCmd = &cobra.Command{
	Use:   "rm [service_id]",
	Short: "Remove one or more services",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		resp, err := DoAPIRequest("DELETE", "/v1/service/"+args[0], nil)
		if err == nil && resp.StatusCode == 200 {
			fmt.Printf("Service %s removed\n", args[0])
		} else {
			fmt.Printf("Failed to remove service\n")
		}
	},
}

var serviceScaleCmd = &cobra.Command{
	Use:   "scale [service_id]=[replicas]",
	Short: "Scale one or multiple replicated services",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		serviceID, replicas, err := parseScaleArg(args[0])
		if err == nil {
			err = scaleService(serviceID, replicas)
		}
		if err != nil {
			_, _ = fmt.Fprintf(os.Stderr, "Failed to scale service: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("Service %s scaled to %d\n", serviceID, replicas)
	},
}

// parseScaleArg splits a "service_id=replicas" argument.
func parseScaleArg(arg string) (string, int, error) {
	i := strings.LastIndex(arg, "=")
	if i < 0 {
		return "", 0, fmt.Errorf("invalid argument %q: expected service_id=replicas", arg)
	}
	id, count := arg[:i], arg[i+1:]
	if id == "" {
		return "", 0, fmt.Errorf("invalid argument %q: missing service ID", arg)
	}
	replicas, err := strconv.Atoi(count)
	if err != nil {
		return "", 0, fmt.Errorf("invalid replicas %q: must be an integer", count)
	}
	if replicas < 1 {
		return "", 0, fmt.Errorf("invalid replicas %d: must be at least 1", replicas)
	}
	return id, replicas, nil
}

func scaleService(serviceID string, replicas int) error {
	payload := fmt.Sprintf(`{"replicas":%d}`, replicas)
	resp, err := DoAPIRequest("POST", "/v1/service/"+serviceID+"/scale", bytes.NewBufferString(payload))
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusOK {
		return nil
	}

	body, _ := io.ReadAll(resp.Body)
	var apiErr struct {
		Error string `json:"error"`
	}
	if json.Unmarshal(body, &apiErr) != nil || apiErr.Error == "" {
		apiErr.Error = strings.TrimSpace(string(body))
	}
	return fmt.Errorf("API error (%d): %s", resp.StatusCode, apiErr.Error)
}

// Basic create stub
var serviceCreateCmd = &cobra.Command{
	Use:   "create",
	Short: "Create a new service (MVP Stub)",
	Run: func(cmd *cobra.Command, args []string) {
		fmt.Println("Direct service creation not fully implemented. Please use 'gbnt stack deploy' for MVP.")
	},
}

var serviceUpdateCmd = &cobra.Command{
	Use:   "update",
	Short: "Update a service (MVP Stub)",
	Run: func(cmd *cobra.Command, args []string) {
		fmt.Println("Direct service update not fully implemented. Please use 'gbnt stack deploy' for MVP.")
	},
}

func init() {
	rootCmd.AddCommand(serviceCmd)
	serviceCmd.AddCommand(serviceLsCmd)
	serviceCmd.AddCommand(servicePsCmd)
	serviceCmd.AddCommand(serviceRmCmd)
	serviceCmd.AddCommand(serviceScaleCmd)
	serviceCmd.AddCommand(serviceCreateCmd)
	serviceCmd.AddCommand(serviceUpdateCmd)
}
