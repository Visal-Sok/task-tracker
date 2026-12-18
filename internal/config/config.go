// Package config reads the data root and its per-project project.yaml files.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"
)

// JiraConfig is a project's optional jira block.
type JiraConfig struct {
	Project    string            `yaml:"project"`
	IssueTypes map[string]string `yaml:"issue_types"`
	StatusMap  map[string]string `yaml:"status_map"`
}

// Project is one <root>/<key>/project.yaml; Key is the folder name.
type Project struct {
	Key   string      `yaml:"-"`
	Name  string      `yaml:"name"`
	Paths []string    `yaml:"paths"`
	Jira  *JiraConfig `yaml:"jira,omitempty"`
	Tags  []string    `yaml:"tags,omitempty"`
}

// Config is every project under Root.
type Config struct {
	Root     string
	Projects map[string]Project
}

var keyRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

// Root is $TT_HOME, else ~/.task-tracker.
func Root() string {
	if r := os.Getenv("TT_HOME"); r != "" {
		return r
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".task-tracker")
}

func expand(p string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, _ := os.UserHomeDir()
		p = filepath.Join(home, strings.TrimPrefix(p, "~"))
	}
	return filepath.Clean(p)
}

func readProject(file, key string) (Project, error) {
	data, err := os.ReadFile(file)
	if err != nil {
		return Project{}, err
	}
	var p Project
	if err := yaml.Unmarshal(data, &p); err != nil {
		return Project{}, fmt.Errorf("%s: %w", file, err)
	}
	p.Key = key
	for i, path := range p.Paths {
		p.Paths[i] = expand(path)
	}
	return p, nil
}

// Load reads every <root>/*/project.yaml.
func Load(root string) (Config, error) {
	c := Config{Root: root, Projects: map[string]Project{}}
	files, err := filepath.Glob(filepath.Join(root, "*", "project.yaml"))
	if err != nil {
		return c, err
	}
	for _, f := range files {
		key := filepath.Base(filepath.Dir(f))
		p, err := readProject(f, key)
		if err != nil {
			return c, err
		}
		c.Projects[key] = p
	}
	return c, nil
}

// Project returns the project with this key.
func (c Config) Project(key string) (Project, error) {
	p, ok := c.Projects[key]
	if !ok {
		return Project{}, fmt.Errorf("unknown project %q", key)
	}
	return p, nil
}

// Keys returns the project keys, sorted.
func (c Config) Keys() []string {
	keys := make([]string, 0, len(c.Projects))
	for k := range c.Projects {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func under(dir, path string) bool {
	return dir == path || strings.HasPrefix(dir, strings.TrimSuffix(path, "/")+"/")
}

// ProjectFor returns the project whose registered path is the longest
// prefix of dir.
func (c Config) ProjectFor(dir string) (Project, error) {
	dir = filepath.Clean(dir)
	best, bestLen := Project{}, -1
	for _, k := range c.Keys() {
		p := c.Projects[k]
		for _, path := range p.Paths {
			if under(dir, path) && len(path) > bestLen {
				best, bestLen = p, len(path)
			}
		}
	}
	if bestLen < 0 {
		return Project{}, fmt.Errorf("no project for %s; run tt init or pass -p", dir)
	}
	return best, nil
}

// Register creates <root>/<key>/project.yaml for dir. The key is name, or
// the base name of dir. Registering the same dir again is a no-op.
func Register(root, dir, name string) (Project, error) {
	dir = filepath.Clean(dir)
	key := name
	if key == "" {
		key = strings.ToLower(filepath.Base(dir))
	}
	if !keyRe.MatchString(key) {
		return Project{}, fmt.Errorf("invalid project key %q: use lowercase letters, digits and dashes; pass --name", key)
	}
	file := filepath.Join(root, key, "project.yaml")
	if existing, err := readProject(file, key); err == nil {
		for _, p := range existing.Paths {
			if p == dir {
				return existing, nil
			}
		}
		where := "another path"
		if len(existing.Paths) > 0 {
			where = existing.Paths[0]
		}
		return Project{}, fmt.Errorf("project %q already exists for %s; pass --name", key, where)
	} else if !errors.Is(err, os.ErrNotExist) {
		return Project{}, err
	}
	p := Project{Key: key, Name: key, Paths: []string{dir}}
	data, err := yaml.Marshal(p)
	if err != nil {
		return Project{}, err
	}
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		return Project{}, err
	}
	if err := os.WriteFile(file, data, 0o644); err != nil {
		return Project{}, err
	}
	return p, nil
}
