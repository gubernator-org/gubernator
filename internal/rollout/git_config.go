package rollout

import (
	"fmt"
	"path/filepath"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/gubernator-org/gubernator/internal/db"
	"github.com/gubernator-org/gubernator/internal/gitsync"
)

// GitRepoConfigRequest binds a Git repository to a stack so updates can be detected and rolled out cleanly.
type GitRepoConfigRequest struct {
	Mode          string `json:"mode"`           // "volume" or "compose"
	Service       string `json:"service"`        // target service name for volume mode
	Repo          string `json:"repo"`           // Git URL or local bare repo path
	Branch        string `json:"branch"`         // default "main"
	HostPath      string `json:"host_path"`      // e.g. /var/contenedores/<stack>-repo
	ContainerPath string `json:"container_path"` // optional container mount path, e.g. /usr/share/nginx/html
	Subpath       string `json:"subpath"`        // optional subfolder inside repo
	Auth          string `json:"auth"`           // optional GitCredential alias
	ComposePath   string `json:"compose_path"`   // for compose mode, default "docker-compose.yml"
	PollInterval  string `json:"poll_interval"`  // default "60s"
}

// ConfigureStackGitRepo validates remote Git connectivity, persists repository metadata on the stack
// (either GitOps Compose fields or gbnt.git.* service labels + optional volume mount), and runs an immediate update check.
func ConfigureStackGitRepo(stackIDOrName string, req GitRepoConfigRequest) (*db.Stack, *StackUpdateReport, error) {
	stack, err := ResolveStack(stackIDOrName)
	if err != nil {
		return nil, nil, err
	}

	repo := strings.TrimSpace(req.Repo)
	if repo == "" {
		return nil, nil, fmt.Errorf("la URL del repositorio Git es obligatoria")
	}
	branch := strings.TrimSpace(req.Branch)
	if branch == "" {
		branch = "main"
	}
	mode := strings.ToLower(strings.TrimSpace(req.Mode))
	if mode == "" {
		mode = "volume"
	}
	authAlias := strings.TrimSpace(req.Auth)
	poll := strings.TrimSpace(req.PollInterval)
	if poll == "" {
		poll = "60s"
	}

	// Validate remote connectivity before mutating DB/Compose so typos fail cleanly.
	if _, err := gitsync.ResolveRemoteHead(repo, branch, authAlias); err != nil {
		return nil, nil, fmt.Errorf("no se pudo conectar con el repositorio %q (rama %q): %w", repo, branch, err)
	}

	switch mode {
	case "compose":
		composePath := strings.TrimSpace(req.ComposePath)
		if composePath == "" {
			composePath = "docker-compose.yml"
		}
		updates := map[string]interface{}{
			"git_compose_repo":   repo,
			"git_compose_branch": branch,
			"git_compose_path":   composePath,
			"git_compose_auth":   authAlias,
		}
		if err := db.DB.Model(&db.Stack{}).Where("id = ?", stack.ID).Updates(updates).Error; err != nil {
			return nil, nil, err
		}
		stack.GitComposeRepo = repo
		stack.GitComposeBranch = branch
		stack.GitComposePath = composePath
		stack.GitComposeAuth = authAlias

	case "volume":
		hostPath := strings.TrimSpace(req.HostPath)
		if hostPath == "" {
			hostPath = filepath.Join("/var/contenedores", sanitizePathSlug(stack.Name)+"-repo")
		}
		hostPath = filepath.Clean(hostPath)
		containerPath := strings.TrimSpace(req.ContainerPath)
		subpath := strings.TrimSpace(req.Subpath)

		updatedCompose, err := injectGitVolumeLabels(stack.RawComposeFile, strings.TrimSpace(req.Service), map[string]string{
			"gbnt.git.repo":     repo,
			"gbnt.git.branch":   branch,
			"gbnt.git.path":     hostPath,
			"gbnt.git.strategy": "release-dir",
			"gbnt.git.poll":     poll,
			"gbnt.git.subpath":  subpath,
			"gbnt.git.auth":     authAlias,
		}, hostPath, containerPath)
		if err != nil {
			return nil, nil, err
		}
		if err := db.DB.Model(&db.Stack{}).Where("id = ?", stack.ID).Update("raw_compose_file", updatedCompose).Error; err != nil {
			return nil, nil, err
		}
		stack.RawComposeFile = updatedCompose

	default:
		return nil, nil, fmt.Errorf("modo no válido %q: usa 'volume' o 'compose'", mode)
	}

	report, err := CheckStackUpdates(stack.ID)
	if err != nil {
		return stack, nil, err
	}
	return stack, report, nil
}

func sanitizePathSlug(name string) string {
	s := strings.ToLower(strings.TrimSpace(name))
	var b strings.Builder
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			b.WriteRune(r)
		} else if r == ' ' || r == '/' || r == '.' {
			b.WriteRune('-')
		}
	}
	out := strings.Trim(b.String(), "-")
	if out == "" {
		return "stack"
	}
	return out
}

func injectGitVolumeLabels(composeRaw, targetService string, gitLabels map[string]string, hostPath, containerPath string) (string, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(composeRaw), &doc); err != nil {
		return "", fmt.Errorf("no se pudo parsear el docker-compose.yml: %w", err)
	}
	if doc.Kind != yaml.DocumentNode || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return "", fmt.Errorf("el docker-compose.yml no tiene un objeto raíz válido")
	}
	root := doc.Content[0]
	servicesNode := findMappingValue(root, "services")
	if servicesNode == nil || servicesNode.Kind != yaml.MappingNode || len(servicesNode.Content) < 2 {
		return "", fmt.Errorf("el docker-compose.yml no contiene servicios")
	}

	var svcNode *yaml.Node
	for i := 0; i < len(servicesNode.Content); i += 2 {
		name := servicesNode.Content[i].Value
		val := servicesNode.Content[i+1]
		if targetService == "" || name == targetService {
			svcNode = val
			break
		}
	}
	if svcNode == nil || svcNode.Kind != yaml.MappingNode {
		return "", fmt.Errorf("servicio %q no encontrado en docker-compose.yml", targetService)
	}

	// Update or create labels node (supporting both sequence and mapping formats)
	labelsNode := findMappingValue(svcNode, "labels")
	if labelsNode == nil {
		labelsNode = &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		svcNode.Content = append(svcNode.Content,
			&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "labels"},
			labelsNode,
		)
	}

	orderedKeys := []string{
		"gbnt.git.repo",
		"gbnt.git.branch",
		"gbnt.git.path",
		"gbnt.git.subpath",
		"gbnt.git.auth",
		"gbnt.git.strategy",
		"gbnt.git.poll",
	}

	switch labelsNode.Kind {
	case yaml.MappingNode:
		for _, k := range orderedKeys {
			v := gitLabels[k]
			if v == "" {
				deleteMappingKey(labelsNode, k)
				continue
			}
			setMappingScalar(labelsNode, k, v)
		}
	case yaml.SequenceNode:
		var kept []*yaml.Node
		for _, item := range labelsNode.Content {
			parts := strings.SplitN(item.Value, "=", 2)
			key := strings.TrimSpace(parts[0])
			if _, managed := gitLabels[key]; managed {
				continue
			}
			kept = append(kept, item)
		}
		for _, k := range orderedKeys {
			v := gitLabels[k]
			if v == "" {
				continue
			}
			kept = append(kept, &yaml.Node{
				Kind:  yaml.ScalarNode,
				Tag:   "!!str",
				Style: yaml.DoubleQuotedStyle,
				Value: fmt.Sprintf("%s=%s", k, v),
			})
		}
		labelsNode.Content = kept
	default:
		return "", fmt.Errorf("formato de labels no soportado en docker-compose.yml")
	}

	// Optionally append hostPath:containerPath mount if requested and not already mapped
	if containerPath != "" {
		volNode := findMappingValue(svcNode, "volumes")
		if volNode == nil {
			volNode = &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
			svcNode.Content = append(svcNode.Content,
				&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "volumes"},
				volNode,
			)
		}
		if volNode.Kind == yaml.SequenceNode {
			alreadyMapped := false
			for _, item := range volNode.Content {
				parts := strings.Split(item.Value, ":")
				if len(parts) >= 2 && (filepath.Clean(strings.TrimSpace(parts[0])) == hostPath || strings.TrimSpace(parts[1]) == containerPath) {
					alreadyMapped = true
					break
				}
			}
			if !alreadyMapped {
				volNode.Content = append(volNode.Content, &yaml.Node{
					Kind:  yaml.ScalarNode,
					Tag:   "!!str",
					Value: fmt.Sprintf("%s:%s", hostPath, containerPath),
				})
			}
		}
	}

	var buf strings.Builder
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(&doc); err != nil {
		return "", fmt.Errorf("error serializando docker-compose.yml: %w", err)
	}
	_ = enc.Close()
	return buf.String(), nil
}

func findMappingValue(mapping *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			return mapping.Content[i+1]
		}
	}
	return nil
}

func setMappingScalar(mapping *yaml.Node, key, value string) {
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			mapping.Content[i+1] = &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value}
			return
		}
	}
	mapping.Content = append(mapping.Content,
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value},
	)
}

func deleteMappingKey(mapping *yaml.Node, key string) {
	for i := 0; i+1 < len(mapping.Content); i += 2 {
		if mapping.Content[i].Value == key {
			mapping.Content = append(mapping.Content[:i], mapping.Content[i+2:]...)
			return
		}
	}
}
