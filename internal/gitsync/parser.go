package gitsync

import (
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// GitVolumeSpec represents a parsed gbnt.git.* configuration for a service volume.
type GitVolumeSpec struct {
	Service    string        `json:"service"`
	Index      int           `json:"index"` // -1 for unindexed simple form
	Repo       string        `json:"repo"`
	Branch     string        `json:"branch"`
	Path       string        `json:"path"`
	Subpath    string        `json:"subpath,omitempty"`
	Auth       string        `json:"auth,omitempty"`
	Strategy   string        `json:"strategy"` // "release-dir" (default) or "inplace"
	Sync       string        `json:"sync"`     // "on-deploy" (default), "manual", "poll", "webhook"
	Interval   time.Duration `json:"interval"`
	PostReload string        `json:"post_reload,omitempty"`
}

var indexedGitKeyRe = regexp.MustCompile(`^gbnt\.git\.(\d+)\.([a-z_]+)$`)

// ParseServiceGitLabels extracts one or more GitVolumeSpecs from a service's labels and volumes.
// Supports both simple form (gbnt.git.repo, gbnt.git.path, ...) and indexed form (gbnt.git.0.repo, ...).
func ParseServiceGitLabels(serviceName string, labels map[string]string, volumes []string) ([]GitVolumeSpec, error) {
	if len(labels) == 0 {
		return nil, nil
	}

	simple := make(map[string]string)
	indexed := make(map[int]map[string]string)

	for rawK, rawV := range labels {
		k := strings.ToLower(strings.TrimSpace(rawK))
		v := strings.TrimSpace(rawV)
		if !strings.HasPrefix(k, "gbnt.git.") {
			continue
		}
		if m := indexedGitKeyRe.FindStringSubmatch(k); len(m) == 3 {
			idx, err := strconv.Atoi(m[1])
			if err != nil {
				continue
			}
			if indexed[idx] == nil {
				indexed[idx] = make(map[string]string)
			}
			indexed[idx][m[2]] = v
		} else {
			field := strings.TrimPrefix(k, "gbnt.git.")
			simple[field] = v
		}
	}

	var specs []GitVolumeSpec
	if repo := simple["repo"]; repo != "" {
		spec, err := buildSpec(serviceName, -1, simple, volumes)
		if err != nil {
			return nil, err
		}
		specs = append(specs, spec)
	}

	if len(indexed) > 0 {
		indices := make([]int, 0, len(indexed))
		for idx := range indexed {
			indices = append(indices, idx)
		}
		sort.Ints(indices)
		for _, idx := range indices {
			fields := indexed[idx]
			if fields["repo"] == "" {
				continue
			}
			spec, err := buildSpec(serviceName, idx, fields, volumes)
			if err != nil {
				return nil, err
			}
			specs = append(specs, spec)
		}
	}

	return specs, nil
}

func buildSpec(serviceName string, idx int, fields map[string]string, volumes []string) (GitVolumeSpec, error) {
	spec := GitVolumeSpec{
		Service:    serviceName,
		Index:      idx,
		Repo:       strings.TrimSpace(fields["repo"]),
		Branch:     strings.TrimSpace(fields["branch"]),
		Path:       strings.TrimSpace(fields["path"]),
		Subpath:    strings.TrimSpace(fields["subpath"]),
		Auth:       strings.TrimSpace(fields["auth"]),
		Strategy:   strings.ToLower(strings.TrimSpace(fields["strategy"])),
		Sync:       strings.ToLower(strings.TrimSpace(fields["sync"])),
		PostReload: strings.TrimSpace(fields["post_reload"]),
	}

	if spec.Branch == "" {
		spec.Branch = "main"
	}
	if spec.Strategy == "" {
		spec.Strategy = "release-dir"
	}
	if spec.Strategy != "release-dir" && spec.Strategy != "inplace" {
		return spec, fmt.Errorf("service %q: invalid gbnt.git.strategy %q (must be 'release-dir' or 'inplace')", serviceName, spec.Strategy)
	}
	if spec.Sync == "" {
		spec.Sync = "on-deploy"
	}
	if spec.Sync != "on-deploy" && spec.Sync != "manual" && spec.Sync != "poll" && spec.Sync != "webhook" {
		return spec, fmt.Errorf("service %q: invalid gbnt.git.sync %q", serviceName, spec.Sync)
	}

	intervalStr := strings.TrimSpace(fields["interval"])
	if intervalStr == "" {
		spec.Interval = 5 * time.Minute
	} else if d, err := time.ParseDuration(intervalStr); err == nil && d >= 10*time.Second {
		spec.Interval = d
	} else {
		spec.Interval = 5 * time.Minute
	}

	// Reject path traversal in subpath
	if spec.Subpath != "" {
		cleanSub := filepath.ToSlash(filepath.Clean(spec.Subpath))
		if strings.HasPrefix(cleanSub, "..") || strings.HasPrefix(cleanSub, "/") {
			return spec, fmt.Errorf("service %q: invalid gbnt.git.subpath %q (path traversal or absolute path disallowed)", serviceName, spec.Subpath)
		}
		spec.Subpath = cleanSub
	}

	// Reject path traversal in host path
	if spec.Path == "" {
		return spec, fmt.Errorf("service %q: gbnt.git.path is required for repo %q", serviceName, spec.Repo)
	}
	if strings.Contains(spec.Path, "..") {
		return spec, fmt.Errorf("service %q: invalid gbnt.git.path %q (path traversal disallowed)", serviceName, spec.Path)
	}
	spec.Path = filepath.Clean(spec.Path)

	// Ensure path matches or is parent of a host bind mount in volumes (when volumes list is provided)
	if len(volumes) > 0 {
		matched := false
		for _, v := range volumes {
			hostSrc := extractVolumeHostSource(v)
			if hostSrc == "" {
				continue
			}
			cleanSrc := filepath.Clean(hostSrc)
			if cleanSrc == spec.Path || strings.HasPrefix(cleanSrc, spec.Path+string(filepath.Separator)) {
				matched = true
				break
			}
		}
		if !matched {
			return spec, fmt.Errorf("service %q: gbnt.git.path %q does not match any host bind volume mount", serviceName, spec.Path)
		}
	}

	return spec, nil
}

func extractVolumeHostSource(vol string) string {
	v := strings.TrimSpace(vol)
	if v == "" {
		return ""
	}
	parts := strings.Split(v, ":")
	if len(parts) < 2 {
		return ""
	}
	src := strings.TrimSpace(parts[0])
	if strings.HasPrefix(src, "/") {
		return src
	}
	return ""
}

// ParseLabelsFromConstraints converts ["k=v", "k2==v2"] slices into a map.
func ParseLabelsFromConstraints(constraints []string) map[string]string {
	m := make(map[string]string)
	for _, c := range constraints {
		c = strings.TrimSpace(c)
		if parts := strings.SplitN(c, "==", 2); len(parts) == 2 {
			m[strings.TrimSpace(parts[0])] = strings.Trim(strings.TrimSpace(parts[1]), "\"'")
		} else if parts := strings.SplitN(c, "=", 2); len(parts) == 2 {
			m[strings.TrimSpace(parts[0])] = strings.Trim(strings.TrimSpace(parts[1]), "\"'")
		}
	}
	return m
}

// ParseComposeGitVolumes parses all services in a raw docker-compose YAML and returns every GitVolumeSpec.
func ParseComposeGitVolumes(composeRaw string) ([]GitVolumeSpec, error) {
	var doc struct {
		Services map[string]struct {
			Volumes []string    `yaml:"volumes"`
			Labels  interface{} `yaml:"labels"`
			Deploy  struct {
				Labels interface{} `yaml:"labels"`
			} `yaml:"deploy"`
		} `yaml:"services"`
	}
	if err := yaml.Unmarshal([]byte(composeRaw), &doc); err != nil {
		return nil, fmt.Errorf("parse compose YAML for git volumes: %w", err)
	}

	names := make([]string, 0, len(doc.Services))
	for name := range doc.Services {
		names = append(names, name)
	}
	sort.Strings(names)

	var all []GitVolumeSpec
	for _, name := range names {
		svc := doc.Services[name]
		labels := flattenLabels(svc.Labels)
		for k, v := range flattenLabels(svc.Deploy.Labels) {
			labels[k] = v
		}
		specs, err := ParseServiceGitLabels(name, labels, svc.Volumes)
		if err != nil {
			return nil, err
		}
		all = append(all, specs...)
	}
	return all, nil
}

func flattenLabels(raw interface{}) map[string]string {
	out := make(map[string]string)
	switch t := raw.(type) {
	case map[string]interface{}:
		for k, v := range t {
			out[strings.TrimSpace(k)] = strings.TrimSpace(fmt.Sprintf("%v", v))
		}
	case []interface{}:
		for _, item := range t {
			s := fmt.Sprintf("%v", item)
			if parts := strings.SplitN(s, "=", 2); len(parts) == 2 {
				out[strings.TrimSpace(parts[0])] = strings.Trim(strings.TrimSpace(parts[1]), "\"'")
			}
		}
	}
	return out
}
