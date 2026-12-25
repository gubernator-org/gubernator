package cli

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"text/tabwriter"

	"github.com/spf13/cobra"
)

var (
	regNodeFlag     string // --node of the image commands, default "manager"
	regSyncNodeFlag string // --node of "registry sync", default "all"
	regTagFlag      string
	regTargetFlag   string
	regAliasFlag    string
	regOutFlag      string
	regNameFlag     string
	regURLFlag      string
	regProviderFlag string
	regUserFlag     string
	regSecretFlag   string
	regInsecureFlag bool
	regDomainFlag   string
)

var imageUploadCmd = &cobra.Command{
	Use:   "upload [archive.tar|archive.tar.gz]",
	Short: "Upload and load a Docker image tarball from your local machine",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		f, err := os.Open(args[0])
		if err != nil {
			fmt.Fprintf(os.Stderr, "Open failed: %v\n", err)
			os.Exit(1)
		}
		defer func() { _ = f.Close() }()

		pr, pw := io.Pipe()
		mw := multipart.NewWriter(pw)
		go func() {
			_ = mw.WriteField("node", regNodeFlag)
			if regTagFlag != "" {
				_ = mw.WriteField("target_tag", regTagFlag)
			}
			part, err := mw.CreateFormFile("file", filepath.Base(args[0]))
			if err == nil {
				_, _ = io.Copy(part, f)
			}
			_ = mw.Close()
			_ = pw.Close()
		}()

		req, err := http.NewRequest("POST", getBaseURL()+"/v1/images/upload", pr)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Request error: %v\n", err)
			os.Exit(1)
		}
		req.Header.Set("Content-Type", mw.FormDataContentType())
		if tok := getAPIToken(); tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Upload failed: %v\n", err)
			os.Exit(1)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK {
			fmt.Fprintf(os.Stderr, "Failed (%d): %s\n", resp.StatusCode, string(b))
			os.Exit(1)
		}
		fmt.Printf("✅ Image uploaded and loaded:\n%s\n", string(b))
	},
}

var imageExportCmd = &cobra.Command{
	Use:   "export [image]",
	Short: "Download a Docker image as a gzipped .tar.gz archive",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		endpoint := fmt.Sprintf("/v1/images/export?image=%s&node=%s", url.QueryEscape(args[0]), url.QueryEscape(regNodeFlag))
		resp, err := DoAPIRequest("GET", endpoint, nil)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Export failed: %v\n", err)
			os.Exit(1)
		}
		defer func() { _ = resp.Body.Close() }()
		if resp.StatusCode != http.StatusOK {
			b, _ := io.ReadAll(resp.Body)
			fmt.Fprintf(os.Stderr, "Export failed (%d): %s\n", resp.StatusCode, string(b))
			os.Exit(1)
		}
		outPath := regOutFlag
		if outPath == "" {
			outPath = "image-export.tar.gz"
		}
		out, err := os.Create(outPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Create file failed: %v\n", err)
			os.Exit(1)
		}
		defer func() { _ = out.Close() }()
		n, err := io.Copy(out, resp.Body)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Write failed: %v\n", err)
			os.Exit(1)
		}
		fmt.Printf("✅ Exported %s to %s (%d bytes)\n", args[0], outPath, n)
	},
}

var imagePullCmd = &cobra.Command{
	Use:   "pull [image]",
	Short: "Pull an image from Docker Hub or a configured registry onto cluster node(s)",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		body, _ := json.Marshal(map[string]string{
			"image":       args[0],
			"registry_id": regAliasFlag,
			"node_id":     regNodeFlag,
		})
		resp, err := DoAPIRequest("POST", "/v1/images/pull", bytes.NewBuffer(body))
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK {
			fmt.Fprintf(os.Stderr, "Pull failed (%d): %s\n", resp.StatusCode, string(b))
			os.Exit(1)
		}
		fmt.Printf("✅ %s\n", string(b))
	},
}

var imagePushCmd = &cobra.Command{
	Use:   "push [source-image]",
	Short: "Tag and push a host image to Docker Hub or a configured registry",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		body, _ := json.Marshal(map[string]string{
			"source_image": args[0],
			"target_image": regTargetFlag,
			"registry_id":  regAliasFlag,
			"node_id":      regNodeFlag,
		})
		resp, err := DoAPIRequest("POST", "/v1/images/push", bytes.NewBuffer(body))
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK {
			fmt.Fprintf(os.Stderr, "Push failed (%d): %s\n", resp.StatusCode, string(b))
			os.Exit(1)
		}
		fmt.Printf("✅ %s\n", string(b))
	},
}

var registryCmd = &cobra.Command{
	Use:   "registry",
	Short: "Manage Docker registries, encrypted credentials, and local registry:2",
}

var registryLsCmd = &cobra.Command{
	Use:   "ls",
	Short: "List saved Docker registry credentials",
	Run: func(cmd *cobra.Command, args []string) {
		resp, err := DoAPIRequest("GET", "/v1/registries", nil)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		defer func() { _ = resp.Body.Close() }()
		var creds []struct {
			ID           string `json:"id"`
			Name         string `json:"name"`
			RegistryURL  string `json:"registry_url"`
			Provider     string `json:"provider"`
			Username     string `json:"username"`
			SecretHint   string `json:"secret_hint"`
			InsecureHTTP bool   `json:"insecure_http"`
		}
		if err := json.NewDecoder(resp.Body).Decode(&creds); err != nil {
			fmt.Fprintf(os.Stderr, "Decode error: %v\n", err)
			os.Exit(1)
		}
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 3, ' ', 0)
		fmt.Fprintln(w, "ID\tNAME\tPROVIDER\tURL\tUSER\tHINT\tHTTP")
		for _, c := range creds {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%v\n", c.ID, c.Name, c.Provider, c.RegistryURL, c.Username, c.SecretHint, c.InsecureHTTP)
		}
		_ = w.Flush()
	},
}

var registryAddCmd = &cobra.Command{
	Use:   "add",
	Short: "Add a new encrypted Docker registry credential",
	Run: func(cmd *cobra.Command, args []string) {
		body, _ := json.Marshal(map[string]interface{}{
			"name":          regNameFlag,
			"registry_url":  regURLFlag,
			"provider":      regProviderFlag,
			"username":      regUserFlag,
			"secret":        regSecretFlag,
			"insecure_http": regInsecureFlag,
		})
		resp, err := DoAPIRequest("POST", "/v1/registries", bytes.NewBuffer(body))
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
		fmt.Printf("✅ Registry saved: %s\n", string(b))
	},
}

var registryRmCmd = &cobra.Command{
	Use:   "rm [id-or-name]",
	Short: "Delete a saved registry credential",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		resp, err := DoAPIRequest("DELETE", "/v1/registries/"+args[0], nil)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		defer func() { _ = resp.Body.Close() }()
		fmt.Printf("✅ Deleted registry %s (HTTP %d)\n", args[0], resp.StatusCode)
	},
}

var registryTestCmd = &cobra.Command{
	Use:   "test [id-or-name]",
	Short: "Test login and connectivity for a saved registry",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		resp, err := DoAPIRequest("POST", "/v1/registries/"+args[0]+"/test", nil)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		fmt.Println(string(b))
	},
}

var registrySyncCmd = &cobra.Command{
	Use:   "sync [id-or-name]",
	Short: "Sync docker login credentials to cluster Centurion nodes",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		body, _ := json.Marshal(map[string]string{"node": regSyncNodeFlag})
		resp, err := DoAPIRequest("POST", "/v1/registries/"+args[0]+"/sync", bytes.NewBuffer(body))
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		fmt.Println(string(b))
	},
}

var registryCatalogCmd = &cobra.Command{
	Use:   "catalog [id-or-name]",
	Short: "List repositories and tags from a Registry v2 server",
	Args:  cobra.ExactArgs(1),
	Run: func(cmd *cobra.Command, args []string) {
		resp, err := DoAPIRequest("GET", "/v1/registries/"+args[0]+"/catalog", nil)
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

var registryDeployLocalCmd = &cobra.Command{
	Use:   "deploy-local",
	Short: "Deploy a local registry:2 stack behind Caddy and register it",
	Run: func(cmd *cobra.Command, args []string) {
		body, _ := json.Marshal(map[string]string{"domain": regDomainFlag})
		resp, err := DoAPIRequest("POST", "/v1/registries/deploy-local", bytes.NewBuffer(body))
		if err != nil {
			fmt.Fprintf(os.Stderr, "Error: %v\n", err)
			os.Exit(1)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		fmt.Println(string(b))
	},
}

func getBaseURL() string {
	cfg := loadConfig()
	for _, c := range cfg.Contexts {
		if c.Name == cfg.CurrentContext && c.Server != "" {
			return c.Server
		}
	}
	return "http://localhost:4000"
}

func getAPIToken() string {
	if env := os.Getenv("GBNT_API_TOKEN"); env != "" {
		return env
	}
	cfg := loadConfig()
	for _, c := range cfg.Contexts {
		if c.Name == cfg.CurrentContext && c.Token != "" {
			return c.Token
		}
	}
	return ""
}

func init() {
	imageCmd.AddCommand(imageUploadCmd)
	imageCmd.AddCommand(imageExportCmd)
	imageCmd.AddCommand(imagePullCmd)
	imageCmd.AddCommand(imagePushCmd)

	imageUploadCmd.Flags().StringVar(&regNodeFlag, "node", "manager", "Target node: manager, all, or worker ID")
	imageUploadCmd.Flags().StringVar(&regTagFlag, "tag", "", "Optional re-tag after loading")

	imageExportCmd.Flags().StringVar(&regOutFlag, "out", "", "Output .tar.gz file path")
	imageExportCmd.Flags().StringVar(&regNodeFlag, "node", "manager", "Source node")

	imagePullCmd.Flags().StringVar(&regAliasFlag, "registry", "", "Registry credential alias/ID")
	imagePullCmd.Flags().StringVar(&regNodeFlag, "node", "manager", "Target node: manager, all, or worker ID")

	imagePushCmd.Flags().StringVar(&regTargetFlag, "target", "", "Target image tag")
	imagePushCmd.Flags().StringVar(&regAliasFlag, "registry", "", "Registry credential alias/ID")
	imagePushCmd.Flags().StringVar(&regNodeFlag, "node", "manager", "Source node")

	rootCmd.AddCommand(registryCmd)
	registryCmd.AddCommand(registryLsCmd)
	registryCmd.AddCommand(registryAddCmd)
	registryCmd.AddCommand(registryRmCmd)
	registryCmd.AddCommand(registryTestCmd)
	registryCmd.AddCommand(registrySyncCmd)
	registryCmd.AddCommand(registryCatalogCmd)
	registryCmd.AddCommand(registryDeployLocalCmd)

	registryAddCmd.Flags().StringVar(&regNameFlag, "name", "", "Alias name")
	registryAddCmd.Flags().StringVar(&regURLFlag, "url", "docker.io", "Registry URL")
	registryAddCmd.Flags().StringVar(&regProviderFlag, "provider", "", "Provider: dockerhub, local, ghcr, harbor, gitlab, custom")
	registryAddCmd.Flags().StringVar(&regUserFlag, "username", "", "Username")
	registryAddCmd.Flags().StringVar(&regSecretFlag, "secret", "", "Password or Personal Access Token")
	registryAddCmd.Flags().BoolVar(&regInsecureFlag, "insecure", false, "Allow HTTP / self-signed TLS")
	_ = registryAddCmd.MarkFlagRequired("name")

	registrySyncCmd.Flags().StringVar(&regSyncNodeFlag, "node", "all", "Target node(s): all, manager, or worker ID")
	registryDeployLocalCmd.Flags().StringVar(&regDomainFlag, "domain", "registry.gbnt.local", "Caddy domain for local registry")
}
